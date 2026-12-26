package jobs

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/connectors"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/providers"
	"github.com/theo-bnts/aiosources/internal/store"
)

// publishedOccurrences identifies the rows that carry manual identifications: a
// record deleted by one Full and restored by the next gets a new occurrence.
func publishedOccurrences(t *testing.T, ctx context.Context, dsn, provider string) map[string]string {
	t.Helper()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	rows, err := conn.Query(ctx, `SELECT source_id,occurrence_id::text FROM aiosources.torrents WHERE provider_id=$1`, provider)
	if err != nil {
		t.Fatal(err)
	}
	published := map[string]string{}
	var id, occurrence string
	if _, err := pgx.ForEachRow(rows, []any{&id, &occurrence}, func() error { published[id] = occurrence; return nil }); err != nil {
		t.Fatal(err)
	}
	return published
}

func fullInOnePagePasses(t *testing.T, ctx context.Context, manager *Manager, db *store.Store, provider string, want model.RunStatus) (model.Run, bool) {
	t.Helper()
	budget := 1
	run, err := manager.Enqueue(ctx, model.StartRun{ProviderID: provider, Mode: model.ModeFull, MaxPages: &budget})
	if err != nil {
		t.Fatal(err)
	}
	for {
		claimed, err := db.ClaimNext(ctx)
		if err != nil || claimed == nil || claimed.ID != run.ID {
			t.Fatalf("claim collection: %+v %v", claimed, err)
		}
		status, message, reason := manager.collect(ctx, *claimed)
		if run, err = db.FinishRun(ctx, run.ID, status, message, reason); err != nil {
			t.Fatal(err)
		}
		if run.Status != model.StatusPaused {
			break
		}
		if _, err := manager.Resume(ctx, run.ID); err != nil {
			t.Fatal(err)
		}
	}
	if run.Status != want {
		t.Fatalf("collection finished as %s, want %s: %s", run.Status, want, run.Error)
	}
	events, err := db.Runs.Events(ctx, run.ID, model.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return run, slices.ContainsFunc(events.Items, func(event model.Event) bool { return event.Kind == "removals_skipped" })
}

type listingPage struct {
	ids   string
	total int
}

func renderListing(w http.ResponseWriter, adapter string, offset string, page listingPage) {
	ids := strings.Fields(page.ids)
	switch adapter {
	case "http_json":
		items := make([]string, len(ids))
		for i, id := range ids {
			items[i] = fmt.Sprintf(`{"id":%q,"title":"Record %s"}`, id, id)
		}
		_, _ = fmt.Fprintf(w, `{"items":[%s],"total":%d}`, strings.Join(items, ","), page.total)
	case "torznab":
		_, _ = fmt.Fprintf(w, `<rss xmlns:x="http://torznab.com/schemas/2015/feed"><channel><x:response offset="%s" total="%d"/>`, offset, page.total)
		for _, id := range ids {
			_, _ = fmt.Fprintf(w, `<item><guid>%s</guid><title>Record %s</title></item>`, id, id)
		}
		_, _ = fmt.Fprint(w, `</channel></rss>`)
	case "html":
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprintf(w, `<main id="catalog"><b class="total">%d</b>`, page.total)
		for _, id := range ids {
			_, _ = fmt.Fprintf(w, `<article data-id="%s"><span class="title">Record %s</span></article>`, id, id)
		}
		_, _ = fmt.Fprint(w, `</main>`)
	}
}

func listingProvider(adapter, endpoint string) model.Provider {
	p := schedulerProvider("changing-total", endpoint)
	p.Adapter, p.PageSize, p.Schedule = adapter, 2, model.Schedule{}
	switch adapter {
	case "torznab":
		p.HTTP, p.Mapping, p.Pagination = model.HTTPConfig{Method: http.MethodGet}, model.Mapping{}, model.Pagination{}
	case "html":
		p.HTTP, p.Mapping, p.Pagination.TotalPath = model.HTTPConfig{Method: http.MethodGet}, model.Mapping{}, ""
		p.HTML = &model.HTMLConfig{PageSelector: "#catalog", RowsSelector: "article", ID: model.HTMLField{Attribute: "data-id"},
			Total: &model.HTMLField{Selector: ".total", Format: "integer"}, Fields: map[string]model.HTMLField{"title": {Selector: ".title", Required: true}}}
	}
	return p
}

// Records added while a Full reads the listing must neither stop it nor let a
// record that moved between two pages be deleted with its corrections.
func TestFullKeepsMissingRecordsWhenTheTotalRises(t *testing.T) {
	phases := []map[string]listingPage{
		{"0": {"a b", 4}, "2": {"c d", 4}},
		{"0": {"a b", 4}, "2": {"b d", 5}, "4": {"e", 5}},
		{"0": {"a b", 4}, "2": {"d e", 4}},
		{"0": {"a b", 4}, "2": {"d", 3}},
	}
	for _, adapter := range []string{"http_json", "torznab", "html"} {
		t.Run(adapter, func(t *testing.T) {
			ctx, dsn, db := schedulerDatabase(t)
			var phase atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("t") == "caps" {
					_, _ = fmt.Fprint(w, `<caps><limits default="2" max="2"/><searching><search available="yes" supportedParams="q"/></searching></caps>`)
					return
				}
				offset := r.URL.Query().Get("offset")
				page, ok := phases[phase.Load()][offset]
				if !ok {
					t.Errorf("unexpected offset %q", offset)
				}
				renderListing(w, adapter, offset, page)
			}))
			t.Cleanup(server.Close)
			registry, err := providers.New(t.TempDir(), connectors.Validate)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = registry.Close() })
			p := listingProvider(adapter, server.URL)
			saveScheduledProvider(t, registry, p, "")
			manager := New(db, registry, nil, 1)

			fullInOnePagePasses(t, ctx, manager, db, p.ID, model.StatusSucceeded)
			initial := publishedOccurrences(t, ctx, dsn, p.ID)

			phase.Store(1)
			if _, explained := fullInOnePagePasses(t, ctx, manager, db, p.ID, model.StatusSucceeded); !explained {
				t.Fatal("history does not explain the kept records")
			}
			risen := publishedOccurrences(t, ctx, dsn, p.ID)
			if ids := slices.Sorted(maps.Keys(risen)); !slices.Equal(ids, []string{"a", "b", "c", "d", "e"}) || risen["c"] != initial["c"] {
				t.Fatalf("record that moved between pages was lost: %v", ids)
			}

			phase.Store(2)
			if _, explained := fullInOnePagePasses(t, ctx, manager, db, p.ID, model.StatusSucceeded); explained {
				t.Fatal("history reports kept records after an unchanged total")
			}
			settled := []string{"a", "b", "d", "e"}
			if ids := slices.Sorted(maps.Keys(publishedOccurrences(t, ctx, dsn, p.ID))); !slices.Equal(ids, settled) {
				t.Fatalf("record removed from the source is still published: %v", ids)
			}

			phase.Store(3)
			failed, _ := fullInOnePagePasses(t, ctx, manager, db, p.ID, model.StatusFailed)
			if !strings.Contains(failed.Error, "pagination total changed") {
				t.Fatalf("lower total was not explained: %q", failed.Error)
			}
			if ids := slices.Sorted(maps.Keys(publishedOccurrences(t, ctx, dsn, p.ID))); !slices.Equal(ids, settled) {
				t.Fatalf("refused Full changed the catalog: %v", ids)
			}
		})
	}
}

// Updates keep running while a manual Full is on hold, so its listing cannot
// tell whether the records they added are still at the source.
func TestResumedFullKeepsRecordsAddedByAnUpdate(t *testing.T) {
	ctx, dsn, db := schedulerDatabase(t)
	var changed atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pages := map[string]listingPage{"0": {"d c", 4}, "2": {"b z", 4}}
		if changed.Load() {
			pages = map[string]listingPage{"0": {"e d", 4}, "2": {"b a", 4}}
		}
		renderListing(w, "http_json", "", pages[r.URL.Query().Get("offset")])
	}))
	t.Cleanup(server.Close)
	registry, err := providers.New(t.TempDir(), connectors.Validate)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	p := listingProvider("http_json", server.URL)
	saveScheduledProvider(t, registry, p, "")
	manager := New(db, registry, nil, 1)
	fullInOnePagePasses(t, ctx, manager, db, p.ID, model.StatusSucceeded)

	budget := 1
	full, err := manager.Enqueue(ctx, model.StartRun{ProviderID: p.ID, Mode: model.ModeFull, MaxPages: &budget})
	if err != nil {
		t.Fatal(err)
	}
	collectScheduledAttempt(t, ctx, manager, db, full.ID, model.StatusPaused)
	changed.Store(true)
	update, err := manager.Enqueue(ctx, model.StartRun{ProviderID: p.ID, Mode: model.ModeIncremental})
	if err != nil {
		t.Fatal(err)
	}
	collectScheduledAttempt(t, ctx, manager, db, update.ID, model.StatusSucceeded)
	added := publishedOccurrences(t, ctx, dsn, p.ID)["e"]
	if _, err := manager.Resume(ctx, full.ID); err != nil {
		t.Fatal(err)
	}
	collectScheduledAttempt(t, ctx, manager, db, full.ID, model.StatusSucceeded)
	published := publishedOccurrences(t, ctx, dsn, p.ID)
	if ids := slices.Sorted(maps.Keys(published)); !slices.Equal(ids, []string{"a", "b", "c", "d", "e"}) || published["e"] != added {
		t.Fatalf("resumed Full lost a new record or kept a removed one: %v", ids)
	}
}

// Each listing checks its own total, and the same record can be in both.
func TestListingsShareRecordsAndRememberARisingTotal(t *testing.T) {
	ctx, dsn, db := schedulerDatabase(t)
	var rising atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		offset := r.URL.Query().Get("offset")
		pages := map[string]listingPage{"/video0": {"a b", 3}, "/video2": {"c", 3}, "/audio0": {"a d", 2}}
		if rising.Load() {
			pages = map[string]listingPage{"/video0": {"a b", 3}, "/video2": {"b e", 4}, "/audio0": {"a d", 2}}
		}
		renderListing(w, "html", offset, pages[r.URL.Path+offset])
	}))
	t.Cleanup(server.Close)
	registry, err := providers.New(t.TempDir(), connectors.Validate)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	p := listingProvider("html", server.URL+"/video")
	p.HTTP.ListingPaths = []string{"/audio"}
	saveScheduledProvider(t, registry, p, "")
	manager := New(db, registry, nil, 1)
	fullInOnePagePasses(t, ctx, manager, db, p.ID, model.StatusSucceeded)
	if ids := slices.Sorted(maps.Keys(publishedOccurrences(t, ctx, dsn, p.ID))); !slices.Equal(ids, []string{"a", "b", "c", "d"}) {
		t.Fatalf("listings were not merged: %v", ids)
	}
	rising.Store(true)
	if _, explained := fullInOnePagePasses(t, ctx, manager, db, p.ID, model.StatusSucceeded); !explained {
		t.Fatal("rising total of the first listing was forgotten")
	}
	if ids := slices.Sorted(maps.Keys(publishedOccurrences(t, ctx, dsn, p.ID))); !slices.Equal(ids, []string{"a", "b", "c", "d", "e"}) {
		t.Fatalf("missing record was deleted: %v", ids)
	}
}
