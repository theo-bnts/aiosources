package aiosources

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/outbound"
)

func TestTMDBChangePagesCannotSilentlySkipOrRepeatHistory(t *testing.T) {
	for _, name := range []string{"empty intermediate", "empty final", "moving total", "repeated page", "zero pages with results", "valid"} {
		t.Run(name, func(t *testing.T) {
			ctx, s, _ := testService(t)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/tv/changes" {
					fmt.Fprint(w, `{"page":1,"total_pages":0,"results":[]}`)
					return
				}
				page, _ := strconv.Atoi(r.URL.Query().Get("page"))
				pages, records := 2, fmt.Sprintf(`[{"id":%d}]`, page)
				switch {
				case name == "empty intermediate" && page == 1, name == "empty final" && page == 2:
					records = `[]`
				case name == "moving total" && page == 2:
					pages = 3
				case name == "repeated page":
					records = `[{"id":1}]`
				case name == "zero pages with results":
					pages = 0
				}
				fmt.Fprintf(w, `{"page":%d,"total_pages":%d,"results":%s}`, page, pages, records)
			}))
			defer server.Close()
			s.Videos.TMDBBase, s.Videos.MetadataHTTP = server.URL, server.Client()
			end := time.Now().UTC().Truncate(time.Microsecond)
			err := s.Videos.changes(ctx, "synthetic", end.Add(-time.Hour), end)
			state, stateErr := s.DB.Metadata.Automation.AIOAutomationStatus(ctx)
			if stateErr != nil {
				t.Fatal(stateErr)
			}
			if name == "valid" {
				if err != nil || state.ChangesThrough == nil || !state.ChangesThrough.Equal(end) {
					t.Fatal("valid pagination was not acknowledged", state, err)
				}
			} else if !errors.Is(err, outbound.ErrInvalidResponse) || state.ChangesThrough != nil {
				t.Fatal("unverifiable change pages advanced freshness", state, err)
			}
		})
	}
}

func TestTMDBFeedFailureStillAppliesOneRetainedBatchWithoutAdvancingFreshness(t *testing.T) {
	ctx, s, conn := testService(t)
	seedMovie(t, ctx, s, conn, "fixture", "one", strings.Repeat("a", 40))
	if err := s.Vault.Put(ctx, "tmdb", "synthetic-token"); err != nil {
		t.Fatal(err)
	}
	c, _ := s.DB.AIOConfig(ctx)
	c.TMDBSecret = "tmdb"
	if _, err := conn.Exec(ctx, `UPDATE aiosources.aio_state SET changes_through=now()-interval '1 hour',applied_through=now()-interval '1 hour',last_sync=now()-interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	before, _ := s.DB.Metadata.Automation.AIOAutomationStatus(ctx)
	if err := s.DB.Metadata.Videos.QueueAIOMetadata(ctx, "movie", []string{"101"}, true); err != nil {
		t.Fatal(err)
	}
	var details atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/movie/changes":
			fmt.Fprint(w, `{"page":1,"total_pages":2,"results":[]}`)
		case "/movie/101":
			details.Add(1)
			fmt.Fprint(w, strings.ReplaceAll(movieDetail, "Example Movie", "Renamed Synthetic Movie"))
		default:
			t.Errorf("unexpected request during a feed-only failure: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	s.Videos.TMDBBase, s.Videos.MetadataHTTP = server.URL, server.Client()
	if err := s.Videos.Sync(ctx, c); !errors.Is(err, outbound.ErrInvalidResponse) {
		t.Fatal("a failed feed was reported as successful", err)
	}
	var title string
	if err := conn.QueryRow(ctx, `SELECT display_title FROM aiosources.aio_works WHERE media_type='movie' AND tmdb_id='101'`).Scan(&title); err != nil || title != "Renamed Synthetic Movie" || details.Load() != 1 {
		t.Fatal("a failed feed starved retained information jobs", title, details.Load(), err)
	}
	after, err := s.DB.Metadata.Automation.AIOAutomationStatus(ctx)
	if err != nil || after.ChangesThrough == nil || !after.ChangesThrough.Equal(*before.ChangesThrough) || after.AppliedThrough == nil || !after.AppliedThrough.Equal(*before.AppliedThrough) || after.LastSync == nil || !after.LastSync.Equal(*before.LastSync) {
		t.Fatal("a partial pass advanced catalog freshness", before, after, err)
	}
}

func TestTMDBLiveDayTotalPagesShiftQueuesAllIDsWithoutAdvancingCheckpoint(t *testing.T) {
	day1 := time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC)
	day2 := day1.AddDate(0, 0, 1)
	start := day1.Add(12 * time.Hour)
	end := day2.Add(14 * time.Hour)

	for _, tc := range []struct {
		name           string
		start          time.Time
		wantErr        error
		wantCheckpoint *time.Time
		wantIDs        []string
		wantMaxPage    int
	}{
		{
			name:           "shrink_with_tail_pages",
			start:          start,
			wantCheckpoint: &day2,
			wantIDs:        []string{"1", "2", "10", "20", "30", "40"},
			wantMaxPage:    4,
		},
		{
			name:           "shrink_ending_at_lower_total",
			start:          day2.Add(8 * time.Hour),
			wantCheckpoint: nil,
			wantIDs:        []string{"10", "20"},
			wantMaxPage:    3,
		},
		{
			name:           "live_growth_with_boundary_overlap",
			start:          day2.Add(8 * time.Hour),
			wantCheckpoint: nil,
			wantIDs:        []string{"10", "20", "30", "40"},
			wantMaxPage:    3,
		},
		{
			name:           "collapse_to_zero",
			start:          day2.Add(8 * time.Hour),
			wantErr:        outbound.ErrInvalidResponse,
			wantCheckpoint: nil,
			wantIDs:        []string{},
			wantMaxPage:    2,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, s, conn := testService(t)
			var mu sync.Mutex
			maxRequestedPage := 0
			var stabilized atomic.Bool
			day1Requests := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/tv/changes" {
					fmt.Fprint(w, `{"page":1,"total_pages":0,"results":[]}`)
					return
				}
				startDate := r.URL.Query().Get("start_date")
				endDate := r.URL.Query().Get("end_date")
				if startDate != endDate {
					t.Errorf("expected per-day change query, got %s..%s", startDate, endDate)
				}
				page, _ := strconv.Atoi(r.URL.Query().Get("page"))
				if startDate == day1.Format("2006-01-02") {
					mu.Lock()
					day1Requests++
					mu.Unlock()
					fmt.Fprintf(w, `{"page":%d,"total_pages":2,"results":[{"id":%d}]}`, page, page)
					return
				}
				mu.Lock()
				if page > maxRequestedPage {
					maxRequestedPage = page
				}
				mu.Unlock()
				if stabilized.Load() {
					fmt.Fprintf(w, `{"page":%d,"total_pages":4,"results":[{"id":%d}]}`, page, page*10)
					return
				}
				switch tc.name {
				case "shrink_with_tail_pages":
					// Mirrors TMDB CDN skew where page 1 reports 4 pages, page 2 is
					// stale-cached at 2 pages, and pages 3..4 serve fresh tail results.
					pages := 4
					if page == 2 {
						pages = 2
					}
					fmt.Fprintf(w, `{"page":%d,"total_pages":%d,"results":[{"id":%d}]}`, page, pages, page*10)
				case "shrink_ending_at_lower_total":
					switch page {
					case 1:
						fmt.Fprint(w, `{"page":1,"total_pages":4,"results":[{"id":10}]}`)
					case 2:
						fmt.Fprint(w, `{"page":2,"total_pages":2,"results":[{"id":20}]}`)
					default:
						fmt.Fprintf(w, `{"page":%d,"total_pages":2,"results":[]}`, page)
					}
				case "live_growth_with_boundary_overlap":
					switch page {
					case 1:
						fmt.Fprint(w, `{"page":1,"total_pages":2,"results":[{"id":10},{"id":20}]}`)
					case 2:
						fmt.Fprint(w, `{"page":2,"total_pages":3,"results":[{"id":20},{"id":30}]}`)
					default:
						fmt.Fprint(w, `{"page":3,"total_pages":3,"results":[{"id":40}]}`)
					}
				case "collapse_to_zero":
					if page == 1 {
						fmt.Fprint(w, `{"page":1,"total_pages":4,"results":[{"id":10}]}`)
					} else {
						fmt.Fprint(w, `{"page":2,"total_pages":0,"results":[]}`)
					}
				}
			}))
			defer server.Close()
			s.Videos.TMDBBase, s.Videos.MetadataHTTP = server.URL, server.Client()

			err := s.Videos.changes(ctx, "synthetic", tc.start, end)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("expected error %v, got %v", tc.wantErr, err)
				}
			} else if err != nil {
				t.Fatalf("unexpected error on live day shift: %v", err)
			}

			state, stateErr := s.DB.Metadata.Automation.AIOAutomationStatus(ctx)
			if stateErr != nil {
				t.Fatal(stateErr)
			}
			if tc.wantCheckpoint == nil {
				if state.ChangesThrough != nil {
					t.Fatalf("live day shift advanced freshness checkpoint: %+v", state.ChangesThrough)
				}
			} else if state.ChangesThrough == nil || !state.ChangesThrough.Equal(*tc.wantCheckpoint) {
				t.Fatalf("checkpoint = %v, want %v", state.ChangesThrough, *tc.wantCheckpoint)
			}

			var queued []string
			if err := conn.QueryRow(ctx, `SELECT ARRAY(SELECT tmdb_id FROM aiosources.aio_metadata_jobs WHERE media_type='movie' ORDER BY tmdb_id::bigint)`).Scan(&queued); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(queued, tc.wantIDs) {
				t.Fatalf("queued IDs = %v, want %v", queued, tc.wantIDs)
			}
			mu.Lock()
			gotMaxPage := maxRequestedPage
			prevDay1Requests := day1Requests
			mu.Unlock()
			if gotMaxPage != tc.wantMaxPage {
				t.Fatalf("max requested page = %d, want %d", gotMaxPage, tc.wantMaxPage)
			}

			if tc.name == "shrink_with_tail_pages" {
				// Once the live day stabilizes, resuming from the saved checkpoint
				// must not re-fetch the already-closed prior day and must advance
				// ChangesThrough to end.
				stabilized.Store(true)
				nextEnd := end.Add(15 * time.Minute)
				if err := s.Videos.changes(ctx, "synthetic", *state.ChangesThrough, nextEnd); err != nil {
					t.Fatalf("stabilized pass failed: %v", err)
				}
				after, err := s.DB.Metadata.Automation.AIOAutomationStatus(ctx)
				if err != nil || after.ChangesThrough == nil || !after.ChangesThrough.Equal(nextEnd) {
					t.Fatalf("stabilized pass did not advance checkpoint: %+v %v", after, err)
				}
				mu.Lock()
				afterDay1Requests := day1Requests
				mu.Unlock()
				if afterDay1Requests != prevDay1Requests {
					t.Fatalf("already-closed day was re-queried: before=%d after=%d", prevDay1Requests, afterDay1Requests)
				}
			}
		})
	}
}

func TestTMDBClosedDayMovingTotalStillFailsAndPreservesPriorDays(t *testing.T) {
	day1 := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	day2 := day1.AddDate(0, 0, 1)
	day3 := day2.AddDate(0, 0, 1)
	for _, direction := range []string{"decrease", "increase"} {
		t.Run(direction, func(t *testing.T) {
			ctx, s, conn := testService(t)
			var day3Requested atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/tv/changes" {
					fmt.Fprint(w, `{"page":1,"total_pages":0,"results":[]}`)
					return
				}
				day := r.URL.Query().Get("start_date")
				page, _ := strconv.Atoi(r.URL.Query().Get("page"))
				switch day {
				case day1.Format("2006-01-02"):
					fmt.Fprintf(w, `{"page":%d,"total_pages":2,"results":[{"id":%d}]}`, page, page)
				case day2.Format("2006-01-02"):
					pages := 4
					if direction == "decrease" && page == 2 {
						pages = 2
					} else if direction == "increase" && page == 1 {
						pages = 2
					}
					fmt.Fprintf(w, `{"page":%d,"total_pages":%d,"results":[{"id":%d}]}`, page, pages, page*10)
				default:
					day3Requested.Store(true)
					fmt.Fprint(w, `{"page":1,"total_pages":0,"results":[]}`)
				}
			}))
			defer server.Close()
			s.Videos.TMDBBase, s.Videos.MetadataHTTP = server.URL, server.Client()

			err := s.Videos.changes(ctx, "synthetic", day1.Add(10*time.Hour), day3.Add(10*time.Hour))
			if !errors.Is(err, outbound.ErrInvalidResponse) {
				t.Fatalf("closed day moving total was accepted: %v", err)
			}
			if day3Requested.Load() {
				t.Fatal("pagination proceeded past an inconsistent closed day")
			}
			state, stateErr := s.DB.Metadata.Automation.AIOAutomationStatus(ctx)
			if stateErr != nil {
				t.Fatal(stateErr)
			}
			if state.ChangesThrough == nil || !state.ChangesThrough.Equal(day2) {
				t.Fatalf("expected day1 checkpoint %v, got %v", day2, state.ChangesThrough)
			}
			var queued []string
			if err := conn.QueryRow(ctx, `SELECT ARRAY(SELECT tmdb_id FROM aiosources.aio_metadata_jobs WHERE media_type='movie' ORDER BY tmdb_id::bigint)`).Scan(&queued); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(queued, []string{"1", "2"}) {
				t.Fatalf("partial closed day polluted metadata queue: %v", queued)
			}
		})
	}
}

func TestTMDBClosedDayRetriesInconsistentChangePages(t *testing.T) {
	day := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	end := day.Add(30 * time.Hour)
	for _, tc := range []struct {
		name  string
		pages int
	}{
		{name: "complete retry", pages: 3},
		{name: "older retry", pages: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, s, conn := testService(t)
			var retryRequests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				if r.URL.Path == "/tv/changes" || q.Get("start_date") == end.Format("2006-01-02") {
					fmt.Fprint(w, `{"page":1,"total_pages":0,"results":[]}`)
					return
				}
				page, _ := strconv.Atoi(q.Get("page"))
				switch q.Get("page") {
				case "1", "2":
					fmt.Fprintf(w, `{"page":%d,"total_pages":%d,"results":[{"id":%d}]}`, page, 4-page, page)
				case "00001", "00002", "00003":
					retryRequests.Add(1)
					fmt.Fprintf(w, `{"page":%d,"total_pages":%d,"results":[{"id":%d}]}`, page, tc.pages, 10+page)
				default:
					t.Errorf("unexpected change page %q", q.Get("page"))
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer server.Close()
			s.Videos.TMDBBase, s.Videos.MetadataHTTP = server.URL, server.Client()

			err := s.Videos.changes(ctx, "synthetic", day.Add(23*time.Hour), end)
			state, stateErr := s.DB.Metadata.Automation.AIOAutomationStatus(ctx)
			if stateErr != nil {
				t.Fatal(stateErr)
			}
			var queued []string
			if err := conn.QueryRow(ctx, `SELECT ARRAY(SELECT tmdb_id FROM aiosources.aio_metadata_jobs ORDER BY tmdb_id::bigint)`).Scan(&queued); err != nil {
				t.Fatal(err)
			}
			if retryRequests.Load() != int32(tc.pages) {
				t.Fatalf("expected %d retry requests, got %d", tc.pages, retryRequests.Load())
			}
			if tc.pages == 2 {
				if !errors.Is(err, outbound.ErrInvalidResponse) || state.ChangesThrough != nil || len(queued) != 0 {
					t.Fatalf("an older snapshot advanced the checkpoint: %v, %v, %v", err, state.ChangesThrough, queued)
				}
				return
			}
			if err != nil || state.ChangesThrough == nil || !state.ChangesThrough.Equal(end) || !slices.Equal(queued, []string{"11", "12", "13"}) {
				t.Fatalf("a complete retry did not publish its change pages: %v, %v, %v", err, state.ChangesThrough, queued)
			}
		})
	}
}

func TestTMDBFeedFailureDrainsMultipleBatchesWithoutAdvancingFreshness(t *testing.T) {
	for _, failing := range []string{"changes", "export"} {
		t.Run(failing, func(t *testing.T) { testTMDBFeedFailure(t, failing) })
	}
}

func testTMDBFeedFailure(t *testing.T, failing string) {
	ctx, s, conn := testService(t)
	if err := s.Vault.Put(ctx, "tmdb", "synthetic-token"); err != nil {
		t.Fatal(err)
	}
	policy, err := s.DB.Runtime.RuntimeSection(ctx, "metadata")
	if err != nil {
		t.Fatal(err)
	}
	policy.Values["workers"], policy.Values["queue_batch"], policy.Values["publication_batch"] = 2, 2, 2
	if err := s.DB.Runtime.UpdateRuntimeSection(ctx, "metadata", policy); err != nil {
		t.Fatal(err)
	}
	c, _ := s.DB.AIOConfig(ctx)
	c.TMDBSecret = "tmdb"
	if _, err := conn.Exec(ctx, `UPDATE aiosources.aio_state SET changes_through=now()-interval '1 hour',applied_through=now()-interval '1 hour',last_sync=now()-interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	before, _ := s.DB.Metadata.Automation.AIOAutomationStatus(ctx)
	if err := s.DB.Metadata.Videos.QueueAIOMetadata(ctx, "movie", []string{"101", "102", "103", "104", "105"}, true); err != nil {
		t.Fatal(err)
	}
	var details atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case failing == "export" && strings.HasSuffix(r.URL.Path, "/changes"):
			fmt.Fprint(w, `{"page":1,"total_pages":0,"results":[]}`)
		case failing == "export" && strings.HasSuffix(r.URL.Path, ".json.gz"):
			w.WriteHeader(http.StatusBadGateway)
		case r.URL.Path == "/movie/changes":
			fmt.Fprint(w, `{"page":1,"total_pages":2,"results":[]}`)
		case strings.HasPrefix(r.URL.Path, "/movie/"):
			id := strings.TrimPrefix(r.URL.Path, "/movie/")
			details.Add(1)
			fmt.Fprint(w, strings.Replace(movieDetail, `"id":101`, `"id":`+id, 1))
		default:
			t.Errorf("unexpected request during feed-only failure: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	s.Videos.TMDBBase, s.Videos.ExportBase, s.Videos.MetadataHTTP = server.URL, server.URL, server.Client()
	var remote *metadataError
	if err := s.Videos.Sync(ctx, c); !errors.Is(err, outbound.ErrInvalidResponse) && !errors.As(err, &remote) {
		t.Fatalf("the feed failure was hidden: %v", err)
	}
	var saved, pending int
	if err := conn.QueryRow(ctx, `SELECT (SELECT count(*) FROM aiosources.aio_works WHERE media_type='movie'),(SELECT count(*) FROM aiosources.aio_metadata_jobs)`).Scan(&saved, &pending); err != nil || saved != 5 || pending != 0 || details.Load() != 5 {
		t.Fatalf("feed failure starved multi-batch backlog: saved=%d pending=%d details=%d err=%v", saved, pending, details.Load(), err)
	}
	after, err := s.DB.Metadata.Automation.AIOAutomationStatus(ctx)
	changesKept := failing == "export" || after.ChangesThrough != nil && after.ChangesThrough.Equal(*before.ChangesThrough)
	if err != nil || !changesKept || after.InventoryDate != before.InventoryDate || after.AppliedThrough == nil || !after.AppliedThrough.Equal(*before.AppliedThrough) || after.LastSync == nil || !after.LastSync.Equal(*before.LastSync) {
		t.Fatal("feed-only drain advanced freshness checkpoints", before, after, err)
	}
}

func TestTMDBLiveDayShiftDuringFullSyncCompletesBacklogAndRecoversOnNextPass(t *testing.T) {
	ctx, s, conn := testService(t)
	c := prepareMetadataPipeline(t, s)
	prior := utcDay(time.Now().UTC())
	if _, err := conn.Exec(ctx, `UPDATE aiosources.aio_state SET changes_through=$1,applied_through=$1`, prior); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.Metadata.Videos.QueueAIOMetadata(ctx, "movie", []string{"101", "102"}, true); err != nil {
		t.Fatal(err)
	}
	var stabilized atomic.Bool
	var details atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/movie/changes":
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			pages := 4
			if !stabilized.Load() && page == 2 {
				pages = 2
			}
			fmt.Fprintf(w, `{"page":%d,"total_pages":%d,"results":[{"id":%d}]}`, page, pages, 200+page)
		case r.URL.Path == "/tv/changes":
			fmt.Fprint(w, `{"page":1,"total_pages":0,"results":[]}`)
		case strings.HasPrefix(r.URL.Path, "/movie/"):
			details.Add(1)
			id := strings.TrimPrefix(r.URL.Path, "/movie/")
			fmt.Fprint(w, strings.Replace(movieDetail, `"id":101`, `"id":`+id, 1))
		default:
			t.Errorf("unexpected TMDB path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	s.Videos.TMDBBase, s.Videos.MetadataHTTP = server.URL, server.Client()

	if err := s.Videos.Sync(ctx, c); err != nil {
		t.Fatalf("live-day total_pages skew failed full sync: %v", err)
	}
	status, err := s.DB.AIOStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.Pending != 0 || status.Works != 6 || status.SyncFailures != 0 || status.SyncError != "" {
		t.Fatalf("backlog or sync state unexpected after live-day shift: %+v", status)
	}
	if status.ChangesThrough == nil || !status.ChangesThrough.Equal(prior) || status.AppliedThrough == nil || !status.AppliedThrough.Equal(prior) {
		t.Fatalf("live-day shift prematurely advanced freshness: %+v", status)
	}

	stabilized.Store(true)
	if err := s.Videos.Sync(ctx, c); err != nil {
		t.Fatalf("stabilized sync failed: %v", err)
	}
	after, err := s.DB.AIOStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after.Pending != 0 || after.SyncFailures != 0 || after.ChangesThrough == nil || !after.ChangesThrough.After(prior) || after.AppliedThrough == nil || !after.AppliedThrough.After(prior) || !after.AppliedThrough.Before(*after.ChangesThrough) {
		t.Fatalf("stabilized sync did not catch up freshness: %+v", after)
	}
	if calls := details.Load(); calls != 6 {
		t.Fatalf("stabilizing the same day fetched completed details again: %d calls", calls)
	}
}

func TestTMDBChangeRereadsQueueNewIDsAndRefreshOnceAtClosure(t *testing.T) {
	ctx, s, conn := testService(t)
	day := time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC)
	var revision atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/movie/changes", "/tv/changes":
			results := `[]`
			if r.URL.Path == "/movie/changes" && r.URL.Query().Get("start_date") == day.Format("2006-01-02") {
				results = `[{"id":101}]`
				if revision.Load() > 0 {
					results = `[{"id":101},{"id":102}]`
				}
			}
			fmt.Fprintf(w, `{"page":1,"total_pages":1,"results":%s}`, results)
		case "/movie/101":
			body := movieDetail
			if revision.Load() > 0 {
				body = strings.ReplaceAll(body, "Example Movie", "Updated Movie")
			}
			fmt.Fprint(w, body)
		case "/movie/102":
			fmt.Fprint(w, strings.Replace(movieDetail, `"id":101`, `"id":102`, 1))
		default:
			t.Errorf("unexpected TMDB path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	s.Videos.TMDBBase, s.Videos.MetadataHTTP = server.URL, server.Client()

	replay := func(start, end time.Time, want ...string) {
		t.Helper()
		if through, err := s.Videos.syncChanges(ctx, "synthetic", start, end); err != nil || !through.Equal(end) {
			t.Fatal("change discovery did not advance", through, err)
		}
		jobs, err := s.DB.Metadata.Videos.AIOMetadataJobs(ctx)
		if err != nil {
			t.Fatal(err)
		}
		ids := make([]string, 0, len(jobs))
		for _, job := range jobs {
			ids = append(ids, job.ID)
		}
		if !slices.Equal(ids, want) {
			t.Fatal("unexpected change jobs", ids, want)
		}
		for _, job := range jobs {
			if _, err := s.Videos.details(ctx, "synthetic", job); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.DB.Metadata.Videos.AIOCompletedSync(ctx, end.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	first, second, third := day.Add(time.Hour), day.Add(2*time.Hour), day.Add(3*time.Hour)
	replay(day, first, "101")
	revision.Store(1)
	restarted := newService()
	restarted.DB, restarted.Videos.TMDBBase, restarted.Videos.MetadataHTTP = s.DB, server.URL, server.Client()
	s = restarted
	replay(first, second, "102")
	replay(second, third)
	state, err := s.DB.Metadata.Automation.AIOAutomationStatus(ctx)
	if err != nil || state.AppliedThrough == nil || !state.AppliedThrough.Equal(first) {
		t.Fatal("a reread of the open day overstated applied progress", state, err)
	}

	closed := day.AddDate(0, 0, 1).Add(time.Hour)
	replay(third, closed, "101", "102")
	replay(closed, closed.Add(time.Hour))
	var title string
	if err := conn.QueryRow(ctx, `SELECT display_title FROM aiosources.aio_works WHERE media_type='movie' AND tmdb_id='101'`).Scan(&title); err != nil || title != "Updated Movie" {
		t.Fatal("closing refresh missed a second change on the same day", title, err)
	}
	state, err = s.DB.Metadata.Automation.AIOAutomationStatus(ctx)
	if err != nil || state.AppliedThrough == nil || state.ChangesThrough == nil || !state.AppliedThrough.Equal(*state.ChangesThrough) {
		t.Fatal("fully applied closed changes left freshness behind", state, err)
	}
}
