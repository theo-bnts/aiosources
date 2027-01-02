package aiosources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
)

// allDebridAccount keeps the magnets of one account, so a test can tell what a
// check left behind.
type allDebridAccount struct {
	mu             sync.Mutex
	next           int64
	magnets        map[int64]string
	ready          bool
	uploadDelay    time.Duration
	received       chan struct{}
	calls          atomic.Int32
	uploads        atomic.Int32
	deletes        atomic.Int32
	deleteFailures atomic.Int32
}

func newAllDebridAccount() *allDebridAccount {
	return &allDebridAccount{next: 77, magnets: map[int64]string{}, received: make(chan struct{}, 100)}
}

func (a *allDebridAccount) left() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.magnets)
}

func (a *allDebridAccount) serve(w http.ResponseWriter, r *http.Request) bool {
	_ = r.ParseForm()
	switch r.URL.Path {
	case "/v4.1/magnet/status":
		status := 1
		if a.ready {
			status = debrid.ADReadyStatus
		}
		items := []string{}
		a.mu.Lock()
		for id, hash := range a.magnets {
			items = append(items, fmt.Sprintf(`{"id":%d,"hash":%q,"statusCode":%d}`, id, hash, status))
		}
		a.mu.Unlock()
		fmt.Fprintf(w, `{"status":"success","data":{"magnets":[%s]}}`, strings.Join(items, ","))
	case "/v4/magnet/upload":
		a.uploads.Add(1)
		hash := r.Form.Get("magnets[]")
		if at := strings.Index(hash, "btih:"); at >= 0 {
			hash = hash[at+5 : at+45]
		}
		a.mu.Lock()
		id := a.next
		a.next++
		a.magnets[id] = hash
		a.mu.Unlock()
		a.received <- struct{}{}
		select {
		case <-r.Context().Done():
			return true
		case <-time.After(a.uploadDelay):
		}
		fmt.Fprintf(w, `{"status":"success","data":{"magnets":[{"id":%d,"hash":%q,"ready":%t}]}}`, id, hash, a.ready)
	case "/v4/magnet/files":
		fmt.Fprintf(w, `{"status":"success","data":{"magnets":[{"id":%s,"files":[{"n":"Example.Movie.2021.mkv","s":100,"l":"https://files.example/video"}]}]}}`, r.Form.Get("id[]"))
	case "/v4/link/unlock":
		fmt.Fprint(w, `{"status":"success","data":{"link":"https://files.example/ready"}}`)
	case "/v4/magnet/delete":
		a.deletes.Add(1)
		if a.deleteFailures.Add(-1) >= 0 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return true
		}
		var id int64
		_, _ = fmt.Sscan(r.Form.Get("id"), &id)
		a.mu.Lock()
		delete(a.magnets, id)
		a.mu.Unlock()
		fmt.Fprint(w, `{"status":"success","data":{"message":"deleted"}}`)
	default:
		return false
	}
	a.calls.Add(1)
	return true
}

func serveTorBoxCache(w http.ResponseWriter, r *http.Request, cached bool) {
	data := map[string]any{}
	if cached {
		for hash := range strings.SplitSeq(r.URL.Query().Get("hash"), ",") {
			data[hash] = map[string]any{"hash": hash, "name": "Example", "size": 100, "files": []any{map[string]any{"id": 0, "name": "Example.Movie.2021.mkv", "size": 100}}}
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": data})
}

func configureDebrid(t *testing.T, ctx context.Context, s *Service, services ...string) model.AIOConfig {
	t.Helper()
	c, err := s.DB.AIOConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Vault.Put(ctx, "debrid", "synthetic-key"); err != nil {
		t.Fatal(err)
	}
	for _, service := range services {
		setTestDebridSecret(&c, service, "debrid")
	}
	c.ResponseSeconds, c.CacheMinutes = 5, 1440
	// Most of these checks concern hashes that no source publishes.
	c.UncachedMode = model.UncachedFixed
	c.Trackers["source"] = model.AIOTracker{}
	if err := s.DB.SetAIOConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	c, err = s.DB.AIOConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func checkMovies(t *testing.T, ctx context.Context, s *Service, c model.AIOConfig, hashes []string, visitor *PublicInstallation, target int) (map[string]map[string]model.AIOAvailability, map[string]string, error) {
	t.Helper()
	plan, err := s.Debrid.planAvailability(ctx, c, hashes, visitor)
	if err != nil {
		t.Fatal(err)
	}
	return s.Debrid.limitedAvailabilityWithErrors(ctx, c, "movie:example", hashes, plan, target, release.Resource{Type: "movie"}, nil)
}

func syntheticHashes(count int) []string {
	hashes := []string{}
	for i := range count {
		hashes = append(hashes, fmt.Sprintf("%040x", i+1))
	}
	return hashes
}

func TestAllDebridChecksRemoveTheirMagnetAfterEveryCallerLeft(t *testing.T) {
	hash := strings.Repeat("a", 40)
	for _, test := range []struct {
		name  string
		check func(t *testing.T, ctx context.Context, s *Service, account *allDebridAccount) error
	}{
		{"another service answers first", func(t *testing.T, ctx context.Context, s *Service, _ *allDebridAccount) error {
			c := configureDebrid(t, ctx, s, "alldebrid", "torbox")
			states, _, err := checkMovies(t, ctx, s, c, []string{hash}, nil, 1)
			if !states["torbox"][hash].Cached {
				t.Error("the first answer was lost")
			}
			return err
		}},
		{"a visitor closes the page", func(t *testing.T, ctx context.Context, s *Service, account *allDebridAccount) error {
			request, cancel := context.WithCancel(ctx)
			go func() { <-account.received; cancel() }()
			_, err := s.Debrid.checkPublicService(request, "alldebrid", "synthetic-key", "movie:example", []string{hash}, "public")
			if !errors.Is(err, context.Canceled) {
				t.Error("the departure was not reported", err)
			}
			return nil
		}},
		{"a player stops waiting", func(t *testing.T, ctx context.Context, s *Service, account *allDebridAccount) error {
			configureDebrid(t, ctx, s, "alldebrid")
			request, cancel := context.WithCancel(ctx)
			go func() { <-account.received; cancel() }()
			if _, err := s.Player.PlaybackWithPreferences(request, "alldebrid", "source", "one", "movie", "tt1234567", model.StreamPreferences{Mode: "all", CachedOnly: true}); err == nil {
				t.Error("a cancelled playback returned a link")
			}
			return nil
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, s, conn := testService(t)
			seedMovie(t, ctx, s, conn, "source", "one", hash)
			account := newAllDebridAccount()
			account.uploadDelay = 300 * time.Millisecond
			s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) {
				if !account.serve(w, r) {
					<-time.After(100 * time.Millisecond)
					serveTorBoxCache(w, r, true)
				}
			})
			if err := test.check(t, ctx, s, account); err != nil {
				t.Fatal(err)
			}
			eventually(t, "the temporary magnet is removed", func() bool { return account.deletes.Load() == 1 && account.left() == 0 })
			eventually(t, "the cleanup is settled", func() bool {
				jobs, err := s.DB.Availability.AIOCleanup(ctx, fingerprint("synthetic-key"))
				return err == nil && len(jobs) == 0
			})
			if account.uploads.Load() != 1 {
				t.Fatal("the check added more than one magnet", account.uploads.Load())
			}
		})
	}
}

func TestSharedAllDebridCheckSurvivesTheDepartureOfItsFirstCaller(t *testing.T) {
	ctx, s, _ := testService(t)
	hash := strings.Repeat("a", 40)
	account := newAllDebridAccount()
	account.ready, account.uploadDelay = true, 400*time.Millisecond
	s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) { account.serve(w, r) })
	first, cancel := context.WithCancel(ctx)
	left := make(chan error, 1)
	go func() {
		_, err := s.Debrid.adCheck(first, "synthetic-key", hash)
		left <- err
	}()
	<-account.received
	time.AfterFunc(100*time.Millisecond, cancel)
	result, err := s.Debrid.adCheck(ctx, "synthetic-key", hash)
	if err != nil || !result.Cached || len(result.Files) != 1 {
		t.Fatal("a departure cancelled the check of another caller", result, err)
	}
	if err := <-left; !errors.Is(err, context.Canceled) {
		t.Fatal("the departed caller kept waiting", err)
	}
	eventually(t, "the shared magnet is removed", func() bool { return account.left() == 0 })
	if account.uploads.Load() != 1 {
		t.Fatal("the shared check was repeated", account.uploads.Load())
	}
}

func TestAdministratorChecksAreSharedAndSurviveADeparture(t *testing.T) {
	t.Run("identical requests", func(t *testing.T) {
		ctx, s, _ := testService(t)
		hashes := syntheticHashes(14)
		c := configureDebrid(t, ctx, s, "torbox")
		var calls atomic.Int32
		s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			time.Sleep(300 * time.Millisecond)
			serveTorBoxCache(w, r, true)
		})
		var wg sync.WaitGroup
		for i := range 2 {
			wg.Go(func() {
				time.Sleep(time.Duration(i) * 100 * time.Millisecond)
				states, codes, err := checkMovies(t, ctx, s, c, hashes, nil, 10)
				if err != nil || len(codes) != 0 || len(states["torbox"]) != 10 {
					t.Errorf("request %d: %d results, codes %v, %v", i+1, len(states["torbox"]), codes, err)
				}
			})
		}
		wg.Wait()
		if calls.Load() != 1 {
			t.Fatal("identical requests repeated the same check", calls.Load())
		}
	})
	t.Run("a departure keeps the result", func(t *testing.T) {
		ctx, s, _ := testService(t)
		hashes := syntheticHashes(2)
		c := configureDebrid(t, ctx, s, "torbox")
		var calls atomic.Int32
		s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			time.Sleep(300 * time.Millisecond)
			serveTorBoxCache(w, r, true)
		})
		request, cancel := context.WithCancel(ctx)
		time.AfterFunc(100*time.Millisecond, cancel)
		_, _, _ = checkMovies(t, request, s, c, hashes, nil, 2)
		waitForAllFlights(t, s)
		states, codes, err := checkMovies(t, ctx, s, c, hashes, nil, 2)
		if err != nil || len(codes) != 0 || !states["torbox"][hashes[0]].Cached || !states["torbox"][hashes[1]].Cached {
			t.Fatal("a departure delayed the next answer", states, codes, err)
		}
		if calls.Load() != 1 {
			t.Fatal("the interrupted request was repeated", calls.Load())
		}
	})
}

func TestVisitorAllDebridMissesAreRememberedForThatAccountOnly(t *testing.T) {
	ctx, s, conn := testService(t)
	hashes := syntheticHashes(3)
	c := configureDebrid(t, ctx, s)
	account := newAllDebridAccount()
	s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) { account.serve(w, r) })
	check := func(key string) int32 {
		t.Helper()
		before := account.calls.Load()
		states, codes, err := checkMovies(t, ctx, s, c, hashes, &PublicInstallation{Services: map[string]string{"alldebrid": key}}, 3)
		if err != nil || len(codes) != 0 || len(states["alldebrid"]) != 3 {
			t.Fatal("the answers are incomplete", states, codes, err)
		}
		for _, item := range states["alldebrid"] {
			if item.Cached || item.CheckedAt.IsZero() {
				t.Fatal("a miss was not reported as checked", item)
			}
		}
		return account.calls.Load() - before
	}
	if first, second := check("visitor-one"), check("visitor-one"); first == 0 || second != 0 {
		t.Fatal("displaying the same page repeated its checks", first, second)
	}
	if other := check("visitor-two"); other == 0 {
		t.Fatal("a visitor received the answers of another account")
	}
	if err := s.DB.Availability.ResetAIOCache(ctx); err != nil {
		t.Fatal(err)
	}
	if after := check("visitor-one"); after == 0 {
		t.Fatal("clearing the cache kept earlier answers")
	}
	s.mu.Lock()
	for identity, item := range s.Debrid.recentVisitorMisses {
		item.CheckedAt = time.Now().Add(-time.Hour)
		s.Debrid.recentVisitorMisses[identity] = item
	}
	s.mu.Unlock()
	if later := check("visitor-one"); later == 0 {
		t.Fatal("an old answer hid a release that may be cached now")
	}
	var saved int
	if err := conn.QueryRow(ctx, `SELECT (SELECT count(*) FROM aiosources.aio_availability)+(SELECT count(*) FROM aiosources.aio_shared_availability)`).Scan(&saved); err != nil || saved != 0 {
		t.Fatal("visitor answers were saved", saved, err)
	}
	if account.left() != 0 {
		t.Fatal("checks left magnets in the account", account.left())
	}
}

func TestNegativeAnswersAreRetriedForEveryServiceAndAudience(t *testing.T) {
	ctx, s, conn := testService(t)
	hash := strings.Repeat("a", 40)
	c := configureDebrid(t, ctx, s, "torbox")
	var cached atomic.Bool
	s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) { serveTorBoxCache(w, r, cached.Load()) })
	if states, _, err := checkMovies(t, ctx, s, c, []string{hash}, nil, 1); err != nil || states["torbox"][hash].Cached {
		t.Fatal("unexpected first answer", states, err)
	}
	cached.Store(true)
	for _, statement := range []string{
		`UPDATE aiosources.aio_availability SET checked_at=checked_at-interval '16 minutes'`,
		`UPDATE aiosources.aio_shared_availability SET checked_at=checked_at-interval '16 minutes'`,
		`UPDATE aiosources.aio_resources SET checked_at=checked_at-interval '16 minutes',last_attempt=last_attempt-interval '16 minutes'`,
	} {
		if _, err := conn.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	states, _, err := checkMovies(t, ctx, s, c, []string{hash}, nil, 1)
	if err != nil || !states["torbox"][hash].Cached {
		t.Fatal("the administrator kept a negative answer that a visitor would retry", states, err)
	}
}

func TestReleaseThatLeftTheCacheIsReportedTheSameWayByEveryService(t *testing.T) {
	hash := strings.Repeat("e", 40)
	for _, service := range []string{"alldebrid", "torbox"} {
		t.Run(service, func(t *testing.T) {
			ctx, s, conn := testService(t)
			seedMovie(t, ctx, s, conn, "source", "one", hash)
			c := configureDebrid(t, ctx, s, service)
			generation, _ := s.DB.Availability.AIOCacheGeneration(ctx)
			evidence := model.AIOAvailability{Hash: hash, Cached: true, Shareable: true, Generation: generation, CheckedAt: time.Now().Add(-2 * time.Hour), Files: []model.AIOFile{{Path: "Example.Movie.2021.mkv", Size: 100}}}
			if err := s.DB.Availability.SaveAIOAvailability(ctx, service, fingerprint("synthetic-key"), evidence); err != nil {
				t.Fatal(err)
			}
			account := newAllDebridAccount()
			s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) {
				if !account.serve(w, r) {
					fmt.Fprint(w, `{"success":false,"error":"DOWNLOAD_NOT_CACHED","detail":"No longer cached"}`)
				}
			})
			page, err := s.Catalog.CatalogSearch(ctx, model.ListOptions{Query: "Example Movie"}, model.CatalogSearchFilters{})
			if err != nil || page.Total != 1 {
				t.Fatal("the movie is missing", err)
			}
			rows, err := s.DB.Catalog.CatalogRecords(ctx, page.Items[0].ID)
			if err != nil || len(rows) != 1 {
				t.Fatal("the release is missing", err)
			}
			input := model.CatalogDownloadInput{Fingerprint: rows[0].Fingerprint, OccurrenceID: rows[0].OccurrenceID, Service: service}
			for attempt := range 2 {
				result, err := s.Catalog.CatalogDownload(ctx, page.Items[0].ID, input)
				if debrid.FailureCode(err) != "not_cached" || result.PreparationID != "" {
					t.Fatalf("attempt %d: %q, preparation %q, %v", attempt+1, debrid.FailureCode(err), result.PreparationID, err)
				}
			}
			history, err := s.DB.Operations.ListOperations(ctx, model.OperationFilter{Kind: "download"})
			if err != nil || len(history.Items) != 2 {
				t.Fatal("the attempts are missing from history", err)
			}
			for _, run := range history.Items {
				if run.Status != "failed" {
					t.Fatal("the refusal is shown as a success", run.Status, run.Phase)
				}
			}
			plan, err := s.Debrid.planAvailability(ctx, c, []string{hash}, nil)
			if state, known := plan.states[service][hash]; err != nil || !known || state.Cached {
				t.Fatal("the release is still presented as cached", state, known, err)
			}
			if account.left() != 0 {
				t.Fatal("the attempt left a magnet", account.left())
			}
		})
	}
}

func TestTemporaryCleanupFailureIsRetriedWithoutTheAdministrator(t *testing.T) {
	ctx, s, conn := testService(t)
	hash := strings.Repeat("a", 40)
	seedMovie(t, ctx, s, conn, "source", "one", hash)
	c := configureDebrid(t, ctx, s, "alldebrid")
	account := newAllDebridAccount()
	account.ready = true
	account.deleteFailures.Store(1)
	s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) { account.serve(w, r) })
	if _, err := s.Debrid.adCheck(ctx, "synthetic-key", hash); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.DB.Availability.AIOCleanup(ctx, fingerprint("synthetic-key"))
	if err != nil || len(jobs) != 1 || jobs[0].Failed {
		t.Fatal("a brief outage requested manual attention", jobs, err)
	}
	s.maintainDebrid(ctx, c)
	eventually(t, "maintenance removes the magnet", func() bool { return account.left() == 0 })
	eventually(t, "the cleanup is settled", func() bool {
		jobs, err := s.DB.Availability.AIOCleanup(ctx, fingerprint("synthetic-key"))
		return err == nil && len(jobs) == 0
	})
	if link, err := s.Player.PlaybackWithPreferences(ctx, "alldebrid", "source", "one", "movie", "tt1234567", model.StreamPreferences{Mode: "all"}); err != nil || link == "" {
		t.Fatal("playback stayed blocked after the outage", err)
	}
}

func TestTransferWithoutFilesIsAnAnswerNotAFailedCheck(t *testing.T) {
	states := []string{"downloading", "error", "dead", "magnet_error", "virus"}
	for _, service := range []string{"deepbrid", "realdebrid"} {
		t.Run(service, func(t *testing.T) {
			ctx, s, conn := testService(t)
			c := configureDebrid(t, ctx, s, service)
			hashes, torrents, account := []string{}, map[string]string{}, []string{}
			for i, state := range states {
				id, hash := fmt.Sprint(i+1), fmt.Sprintf("%040x", i+1)
				if err := s.DB.Availability.SaveAIOPreparation(ctx, service, fingerprint("synthetic-key"), hash, id); err != nil {
					t.Fatal(err)
				}
				hashes = append(hashes, hash)
				torrents[id] = fmt.Sprintf(`{"id":%q,"hash":%q,"status":%q,"filename":"Example.mkv","links":[]}`, id, hash, state)
				account = append(account, torrents[id])
			}
			s.Providers = extendedProviderTest(t, func(w http.ResponseWriter, r *http.Request) {
				if service == "deepbrid" {
					fmt.Fprint(w, torrents[r.URL.Query().Get("id")])
					return
				}
				fmt.Fprintf(w, `[%s]`, strings.Join(account, ","))
			})
			if err := s.Debrid.checkResourceTriggered(ctx, service, "synthetic-key", "movie:example", hashes, c, "playback"); err != nil {
				t.Fatal("a transfer without files failed its check", err)
			}
			var incidents, failed int
			if err := conn.QueryRow(ctx, `SELECT (SELECT count(*) FROM aiosources.aio_incidents),(SELECT count(*) FROM aiosources.operation_runs WHERE status='failed')`).Scan(&incidents, &failed); err != nil || incidents != 0 || failed != 0 {
				t.Fatal("a transfer without files was reported as an outage", incidents, failed, err)
			}
		})
	}
}

func TestUnusableAnswerAboutOneTorrentIsNotAnOutage(t *testing.T) {
	const refused = `{"status":"success","data":{"magnets":[{"error":{"code":"SYNTHETIC_UNKNOWN"}}]}}`
	for _, tc := range []struct {
		name, upload, files string
	}{
		{"unknown refusal", refused, ""},
		{"unusable file list", "", `{"status":"success","data":{"magnets":[{"id":1,"files":[{"n":"files","s":{"example.xml":10},"l":"https://files.example/one"}]}]}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, s, conn := testService(t)
			hash := strings.Repeat("a", 40)
			c := configureDebrid(t, ctx, s, "alldebrid")
			var unusableAccount atomic.Bool
			s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v4.1/magnet/status":
					if unusableAccount.Load() {
						fmt.Fprint(w, refused)
						return
					}
					fmt.Fprint(w, `{"status":"success","data":{"magnets":[]}}`)
				case "/v4/magnet/upload":
					if tc.upload != "" {
						fmt.Fprint(w, tc.upload)
						return
					}
					fmt.Fprintf(w, `{"status":"success","data":{"magnets":[{"id":1,"hash":%q,"ready":true}]}}`, hash)
				case "/v4/magnet/files":
					fmt.Fprint(w, tc.files)
				case "/v4/magnet/delete":
					fmt.Fprint(w, `{"status":"success","data":{"message":"deleted"}}`)
				default:
					t.Errorf("unexpected endpoint %s", r.URL.Path)
				}
			})
			check := func(resource string) (incidents, failed int) {
				t.Helper()
				if err := s.Debrid.checkResourceTriggered(ctx, "alldebrid", "synthetic-key", resource, []string{hash}, c, "playback"); err == nil {
					t.Fatal("an unusable answer became a successful check")
				}
				if err := conn.QueryRow(ctx, `SELECT (SELECT count(*) FROM aiosources.aio_incidents WHERE service='alldebrid' AND active),(SELECT count(*) FROM aiosources.operation_runs WHERE status='failed')`).Scan(&incidents, &failed); err != nil {
					t.Fatal(err)
				}
				return incidents, failed
			}
			if incidents, failed := check("movie:one"); incidents != 0 || failed != 1 {
				t.Fatal("one torrent marked the whole service unavailable, or its failed check left no trace", incidents, failed)
			}
			eventually(t, "the cleanup is settled", func() bool {
				jobs, err := s.DB.Availability.AIOCleanup(ctx, fingerprint("synthetic-key"))
				return err == nil && len(jobs) == 0
			})
			unusableAccount.Store(true)
			if incidents, failed := check("movie:two"); incidents != 1 || failed != 2 {
				t.Fatal("an unusable account answer raised no incident", incidents, failed)
			}
		})
	}
}

func TestAllDebridRefusalAnswersThatTheTorrentIsNotCached(t *testing.T) {
	refusals := []string{"MAGNET_PROCESSING_COOLDOWN", "MAGNET_INVALID_URI", "MAGNET_TOO_LARGE"}
	ctx, s, conn := testService(t)
	hashes, codes := []string{}, map[string]string{}
	for i, code := range refusals {
		hashes = append(hashes, fmt.Sprintf("%040x", i+1))
		codes[hashes[i]] = code
	}
	c := configureDebrid(t, ctx, s, "alldebrid")
	s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v4.1/magnet/status":
			fmt.Fprint(w, `{"status":"success","data":{"magnets":[]}}`)
		case "/v4/magnet/upload":
			_ = r.ParseForm()
			fmt.Fprintf(w, `{"status":"success","data":{"magnets":[{"error":{"code":%q}}]}}`, codes[r.Form.Get("magnets[]")])
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
		}
	})
	if err := s.Debrid.checkResourceTriggered(ctx, "alldebrid", "synthetic-key", "movie:example", hashes, c, "playback"); err != nil {
		t.Fatal("a refused torrent failed its check", err)
	}
	saved, err := s.DB.Availability.AIOAvailability(ctx, "alldebrid", fingerprint("synthetic-key"), hashes, model.AvailabilityWindow{After: time.Now().Add(-time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	visitor, err := s.Debrid.checkPublicAD(ctx, "visitor-key", hashes)
	if err != nil {
		t.Fatal(err)
	}
	cached := func(item model.AIOAvailability) bool { return item.Cached }
	if len(saved) != len(hashes) || len(visitor) != len(hashes) || slices.ContainsFunc(append(saved, visitor...), cached) {
		t.Fatal("a refused torrent is not presented as uncached", saved, visitor)
	}
	var incidents, failed int
	if err := conn.QueryRow(ctx, `SELECT (SELECT count(*) FROM aiosources.aio_incidents),(SELECT count(*) FROM aiosources.operation_runs WHERE status='failed')`).Scan(&incidents, &failed); err != nil || incidents != 0 || failed != 0 {
		t.Fatal("a refused torrent was reported as a failure", incidents, failed, err)
	}
}

func TestMaintenanceStartsDueChecksWithoutHoldingEverySlot(t *testing.T) {
	ctx, s, _ := testService(t)
	c := configureDebrid(t, ctx, s, "torbox")
	generation, _ := s.DB.Availability.AIOCacheGeneration(ctx)
	save := func(i, retry int, checked, attempted time.Duration) {
		t.Helper()
		if err := s.DB.Availability.SaveAIOResource(ctx, model.AIOResource{Generation: generation, Service: "torbox", Account: fingerprint("synthetic-key"), Key: fmt.Sprintf("movie:%d", i), Hashes: []string{fmt.Sprintf("%040x", i+1)}, CheckedAt: time.Now().Add(-checked), LastAttempt: time.Now().Add(-attempted), Retry: retry}); err != nil {
			t.Fatal(err)
		}
	}
	// These older rows wait for hours: they must not hide the one that is due.
	for i := range 80 {
		save(i, 6, 9*time.Hour, 90*time.Minute)
	}
	save(80, 1, 40*time.Minute, 40*time.Minute)
	var mu sync.Mutex
	checked := []string{}
	s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		checked = append(checked, r.URL.Query().Get("hash"))
		mu.Unlock()
		serveTorBoxCache(w, r, true)
	})
	s.maintainDebrid(ctx, c)
	waitForAllFlights(t, s)
	mu.Lock()
	if !slices.Equal(checked, []string{fmt.Sprintf("%040x", 81)}) {
		t.Fatal("maintenance did not check exactly the due release", checked)
	}
	mu.Unlock()

	for i := range 80 {
		save(i, 1, time.Hour, time.Hour)
	}
	var calls atomic.Int32
	resume := make(chan struct{})
	s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		<-resume
		serveTorBoxCache(w, r, true)
	})
	jobs, err := s.DB.Runtime.RuntimeValue(ctx, "debrid", "cache_jobs")
	if err != nil {
		t.Fatal(err)
	}
	s.maintainDebrid(ctx, c)
	s.maintainDebrid(ctx, c)
	if active := s.Debrid.automaticFlights(); active != jobs {
		t.Fatalf("%d automatic checks hold %d slots", active, jobs)
	}
	close(resume)
	interactive := strings.Repeat("f", 40)
	states, _, err := checkMovies(t, ctx, s, c, []string{interactive}, nil, 1)
	if err != nil || !states["torbox"][interactive].Cached || int(calls.Load()) > jobs+1 {
		t.Fatal("a request waited behind every overdue check", calls.Load(), err)
	}
}

func TestDebridLinkChecksLeaveTheAccountAsTheyFoundIt(t *testing.T) {
	hashes := []string{strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)}
	for _, public := range []bool{false, true} {
		t.Run(fmt.Sprintf("public=%t", public), func(t *testing.T) {
			ctx, s, _ := testService(t)
			c := configureDebrid(t, ctx, s, "debridlink")
			prepared := fmt.Sprintf("item-%s", hashes[1][:1])
			if public {
				generation, _ := s.DB.Availability.AIOCacheGeneration(ctx)
				s.Debrid.rememberVisitorPreparation("debridlink", "synthetic-key", hashes[1], prepared, nil, generation)
			} else if err := s.DB.Availability.SaveAIOPreparation(ctx, "debridlink", fingerprint("synthetic-key"), hashes[1], prepared); err != nil {
				t.Fatal(err)
			}
			var mu sync.Mutex
			added, removed, inventories := []string{}, []string{}, 0
			s.Providers = extendedProviderTest(t, func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch {
				case r.URL.Path == "/seedbox/list":
					inventories++
					fmt.Fprint(w, `{"success":true,"value":[{"id":"item-a"}]}`)
				case r.URL.Path == "/seedbox/add":
					var input map[string]any
					_ = json.NewDecoder(r.Body).Decode(&input)
					hash := fmt.Sprint(input["url"])
					added = append(added, hash)
					fmt.Fprintf(w, `{"success":true,"value":{"id":"item-%s","name":"Example","hashString":%q,"downloadPercent":100,"files":[{"name":"Example.mkv","size":100,"downloadPercent":100,"downloadUrl":"https://files.example/video"}]}}`, hash[:1], hash)
				case strings.HasSuffix(r.URL.Path, "/remove"):
					id := strings.Split(r.URL.Path, "/")[2]
					removed = append(removed, id)
					fmt.Fprintf(w, `{"success":true,"value":[%q]}`, id)
				default:
					t.Error("unexpected provider request", r.URL.Path)
				}
			})
			var err error
			if public {
				_, err = s.Debrid.checkPublicService(ctx, "debridlink", "synthetic-key", "movie:example", hashes, "public")
			} else {
				err = s.Debrid.checkResourceTriggered(ctx, "debridlink", "synthetic-key", "movie:example", hashes, c, "playback")
			}
			if err != nil {
				t.Fatal(err)
			}
			shared, err := s.DB.Availability.SharedAvailability(ctx, "debridlink", hashes, model.AvailabilityWindow{After: time.Now().Add(-time.Minute)})
			if err != nil || len(shared) != 3 {
				t.Fatal("verified answers were lost", len(shared), err)
			}
			// The first item was already in the seedbox and the second is being
			// prepared for playback: only the third belongs to this check.
			if len(added) != 3 || !slices.Equal(removed, []string{"item-c"}) || inventories != 1 {
				t.Fatal("the seedbox changed", added, removed, inventories)
			}
		})
	}
}

func TestDebridLinkBatchStopsOnServiceFailuresOnly(t *testing.T) {
	hashes := []string{strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)}
	for _, test := range []struct {
		name, body, code string
		status           int
	}{
		{"rate limit", `{"success":false,"error":"floodDetected"}`, "rate_limit", 429},
		{"authentication", `{"success":false,"error":"badToken"}`, "authentication", 401},
		{"account limit", `{"success":false,"error":"maxTorrent"}`, "account_limit", 200},
		{"subscription", `{"success":false,"error":"access_denied"}`, "subscription", 200},
		{"unavailable", `{"success":false,"error":"internalError"}`, "provider_unavailable", 503},
		{"removed item", `{"success":false,"error":"badId"}`, "", 404},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, s, _ := testService(t)
			var adds atomic.Int32
			s.Providers = extendedProviderTest(t, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/seedbox/list" && r.URL.Query().Get("ids") == "":
					fmt.Fprint(w, `{"success":true,"value":[]}`)
				case r.URL.Path == "/seedbox/list":
					w.Header().Set("Retry-After", "17")
					w.WriteHeader(test.status)
					fmt.Fprint(w, test.body)
				case r.URL.Path == "/seedbox/add":
					index := int(adds.Add(1)) - 1
					if index == 1 {
						fmt.Fprint(w, `{"success":true,"value":{"id":"pending"}}`)
						return
					}
					fmt.Fprintf(w, `{"success":true,"value":{"id":"item%d","hashString":%q,"downloadPercent":100,"files":[{"name":"Example.mkv","size":100,"downloadUrl":"https://files.example/video","downloadPercent":100}]}}`, index, hashes[index])
				default:
					fmt.Fprintf(w, `{"success":true,"value":[%q]}`, strings.Split(r.URL.Path, "/")[2])
				}
			})
			items, err := s.Debrid.checkProviderAvailability(ctx, "debridlink", "synthetic-key", hashes, true)
			if len(items) == 0 || items[0].Hash != hashes[0] || !items[0].Cached {
				t.Fatal("an earlier answer was discarded", items)
			}
			if test.code == "" {
				if err != nil || len(items) != 2 || items[1].Hash != hashes[2] {
					t.Fatal("one removed item stopped the other checks", len(items), err)
				}
				return
			}
			if debrid.FailureCode(err) != test.code || adds.Load() != 2 || len(items) != 1 {
				t.Fatal("a service failure did not stop the batch", debrid.FailureCode(err), adds.Load(), len(items))
			}
			var failure *debrid.Error
			if test.code == "rate_limit" && (!errors.As(err, &failure) || failure.RetryAfter != 17) {
				t.Fatal("the retry delay requested by the service was lost", err)
			}
		})
	}
}

func TestAutomaticRecheckSettingAlsoControlsBackgroundRefresh(t *testing.T) {
	hash := strings.Repeat("a", 40)
	for _, public := range []bool{false, true} {
		for _, automatic := range []bool{true, false} {
			t.Run(fmt.Sprintf("public=%t automatic=%t", public, automatic), func(t *testing.T) {
				ctx, s, _ := testService(t)
				c := configureDebrid(t, ctx, s, "torbox")
				c.AutoCache = automatic
				if err := s.DB.SetAIOConfig(ctx, c); err != nil {
					t.Fatal(err)
				}
				generation, _ := s.DB.Availability.AIOCacheGeneration(ctx)
				if err := s.DB.Availability.SaveSharedAvailability(ctx, "torbox", model.AIOAvailability{Hash: hash, Cached: true, Shareable: true, Generation: generation, CheckedAt: time.Now().Add(-13 * time.Hour), Files: []model.AIOFile{{Path: "Example.mkv", Size: 100}}}); err != nil {
					t.Fatal(err)
				}
				var calls atomic.Int32
				s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					serveTorBoxCache(w, r, true)
				})
				var visitor *PublicInstallation
				if public {
					visitor = &PublicInstallation{Services: map[string]string{"torbox": "synthetic-key"}}
				}
				if states, _, err := checkMovies(t, ctx, s, c, []string{hash}, visitor, 1); err != nil || !states["torbox"][hash].Cached {
					t.Fatal("the saved answer was not used", err)
				}
				waitForAllFlights(t, s)
				if want := map[bool]int32{true: 1, false: 0}[automatic]; calls.Load() != want {
					t.Fatal("unexpected background checks", calls.Load(), want)
				}
			})
		}
	}
}

func TestCachedOnlyAlertsCheckAvailabilityWithoutAutomaticRechecks(t *testing.T) {
	ctx, s, _ := testService(t)
	hash := strings.Repeat("a", 40)
	c := configureDebrid(t, ctx, s, "torbox")
	c.AutoCache = false
	if err := s.DB.SetAIOConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) { serveTorBoxCache(w, r, true) })
	states, err := s.Debrid.availability(ctx, c, "alert:example", []string{hash}, "automatic")
	if err != nil || !states["torbox"][hash].Cached {
		t.Fatal("an alert missed a cached release", states, err)
	}
}

func TestManualCleanupRetryUsesTheSameAccountAsTheChecks(t *testing.T) {
	ctx, s, _ := testService(t)
	configureDebrid(t, ctx, s, "alldebrid")
	if err := s.Vault.Put(ctx, "debrid", "synthetic-key\n"); err != nil {
		t.Fatal(err)
	}
	hash := strings.Repeat("a", 40)
	account := newAllDebridAccount()
	account.magnets[77] = hash
	s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) { account.serve(w, r) })
	if err := s.DB.Availability.AddAIOCleanup(ctx, model.AIOCleanup{Account: fingerprint("synthetic-key"), Hash: hash, ID: 77}); err != nil {
		t.Fatal(err)
	}
	if err := s.Debrid.RetryCleanup(ctx); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.DB.Availability.AIOCleanup(ctx, fingerprint("synthetic-key"))
	if err != nil || len(jobs) != 0 || account.left() != 0 {
		t.Fatal("the retry reported a success without removing anything", jobs, account.left(), err)
	}
}
