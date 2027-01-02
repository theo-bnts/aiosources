package aiosources

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
	"github.com/theo-bnts/aiosources/internal/store"
)

func TestCatalogReleasesDeferCacheAndStreamProgressively(t *testing.T) {
	ctx, s, conn := testService(t)
	w := model.AIOWork{Type: "movie", TMDB: "101", IMDb: "tt1234567", Titles: []string{"Example Movie"}, Years: []int{2026}}
	if err := s.DB.Metadata.Videos.SaveAIOWork(ctx, w, []string{"example movie"}); err != nil {
		t.Fatal(err)
	}
	hashReady := strings.Repeat("a", 40)
	hashOne := strings.Repeat("b", 40)
	hashTwo := strings.Repeat("c", 40)
	for _, row := range []struct {
		id, title, hash string
		size            int64
	}{
		{"ready", "Example.Movie.2026.2160p", hashReady, 300},
		{"one", "Example.Movie.2026.1080p", hashOne, 200},
		{"two", "Example.Movie.2026.720p", hashTwo, 100},
	} {
		if _, err := conn.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields,first_seen_at) VALUES('source',$1,jsonb_build_object('title',$2::text,'info_hash',$3::text,'size',$4::bigint,'imdb_id','tt1234567'),now()-interval '1 year')`, row.id, row.title, row.hash, row.size); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Identification.Match(ctx); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"tb", "ad", "db"} {
		if err := s.Vault.Put(ctx, name, "synthetic-"+name+"-key"); err != nil {
			t.Fatal(err)
		}
	}
	c, _ := s.DB.AIOConfig(ctx)
	c.TorBoxSecret = "tb"
	c.AllDebridSecret = "ad"
	c.DeepbridSecret = "db"
	c.Trackers["source"] = model.AIOTracker{Private: false}
	if err := s.SaveConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	generation, _ := s.DB.Availability.AIOCacheGeneration(ctx)
	for _, service := range []string{"torbox", "alldebrid"} {
		if err := s.DB.Availability.SaveSharedAvailability(ctx, service, model.AIOAvailability{
			Generation: generation,
			Hash:       hashReady,
			Cached:     true,
			CheckedAt:  time.Now(),
			Files:      []model.AIOFile{{Path: "Example.Movie.2026.mkv", Size: 300}},
		}); err != nil {
			t.Fatal(err)
		}
	}

	var providerCalls atomic.Int32
	adGate := make(chan struct{})
	s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) {
		// Temporary items are removed in the background, possibly after the
		// stream has completed. Only availability checks are counted.
		if r.URL.Path != "/v4/magnet/delete" {
			providerCalls.Add(1)
		}
		switch r.URL.Path {
		case "/torrents/checkcached":
			fmt.Fprintf(w, `{"success":true,"data":{%q:{"hash":%q,"name":"Example","size":200,"files":[{"id":1,"name":"Example.Movie.2026.1080p.mkv","size":200}]}}}`, hashOne, hashOne)
		case "/v4.1/magnet/status":
			select {
			case <-adGate:
			case <-r.Context().Done():
				return
			}
			fmt.Fprint(w, `{"status":"success","data":{"magnets":[]}}`)
		case "/v4/magnet/upload":
			_ = r.ParseForm()
			hash := strings.TrimSpace(r.Form.Get("magnets[]"))
			ready := hash == hashTwo
			id := 11
			if ready {
				id = 12
			}
			fmt.Fprintf(w, `{"status":"success","data":{"magnets":[{"id":%d,"hash":%q,"ready":%t}]}}`, id, hash, ready)
		case "/v4/magnet/files":
			fmt.Fprint(w, `{"status":"success","data":{"magnets":[{"id":12,"files":[{"n":"Example.Movie.2026.720p.mkv","s":100,"l":"https://files.example/720p"}]}]}}`)
		case "/v4/magnet/delete":
			fmt.Fprint(w, `{"status":"success","data":{"message":"Deleted"}}`)
		default:
			t.Errorf("unexpected provider call %s", r.URL.Path)
			w.WriteHeader(500)
		}
	})
	t.Cleanup(func() {
		if err := s.Close(ctx); err != nil {
			t.Error(err)
		}
	})

	titles, err := s.Catalog.CatalogSearch(ctx, model.ListOptions{Query: "Example Movie"}, model.CatalogSearchFilters{})
	if err != nil || titles.Total != 1 {
		t.Fatalf("search: %+v %v", titles, err)
	}
	workID := titles.Items[0].ID

	// 1. Deferred load must return immediately without contacting any upstream provider.
	deferred, err := s.Catalog.CatalogReleases(ctx, workID, model.CatalogSelection{}, model.ListOptions{}, model.CatalogReleaseFilters{DeferCache: true})
	if err != nil || deferred.Total != 3 || len(deferred.Items) != 3 {
		t.Fatalf("deferred releases: %+v %v", deferred, err)
	}
	if providerCalls.Load() != 0 {
		t.Fatalf("deferred load contacted upstream providers %d times", providerCalls.Load())
	}
	stateOf := func(rel model.CatalogRelease, service string) string {
		for _, item := range rel.Services {
			if item.Service == service {
				return item.State
			}
		}
		return ""
	}
	if stateOf(deferred.Items[0], "torbox") != "cached" || stateOf(deferred.Items[0], "alldebrid") != "cached" || stateOf(deferred.Items[0], "deepbrid") != "unknown" {
		t.Fatalf("ready item states mismatch: %+v", deferred.Items[0].Services)
	}
	for _, idx := range []int{1, 2} {
		if stateOf(deferred.Items[idx], "torbox") != "checking" || stateOf(deferred.Items[idx], "alldebrid") != "checking" || stateOf(deferred.Items[idx], "deepbrid") != "unknown" {
			t.Fatalf("pending item %d states mismatch: %+v", idx, deferred.Items[idx].Services)
		}
	}

	// 2. Stream availability: TorBox must flush BEFORE AllDebrid unblocks.
	stream, err := s.Catalog.PrepareCatalogAvailability(ctx, workID, model.CatalogAvailabilityInput{
		Items: []model.CatalogAvailabilityItem{
			{OccurrenceID: deferred.Items[1].OccurrenceID},
			{OccurrenceID: deferred.Items[2].OccurrenceID},
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()

	var mu sync.Mutex
	observed := map[string]map[string]model.CatalogAvailability{}
	torboxReady := make(chan struct{})
	var torboxOnce sync.Once
	var sawDone atomic.Bool
	runDone := make(chan error, 1)
	go func() {
		runDone <- stream.Run(ctx, func(update model.CatalogAvailabilityUpdate) error {
			mu.Lock()
			for _, u := range update.Updates {
				if observed[u.OccurrenceID] == nil {
					observed[u.OccurrenceID] = map[string]model.CatalogAvailability{}
				}
				observed[u.OccurrenceID][u.Service.Service] = u.Service
			}
			tbCount := 0
			for _, perSvc := range observed {
				if _, ok := perSvc["torbox"]; ok {
					tbCount++
				}
			}
			mu.Unlock()
			if tbCount == 2 {
				torboxOnce.Do(func() { close(torboxReady) })
			}
			if update.Done {
				sawDone.Store(true)
			}
			return nil
		})
	}()

	select {
	case <-torboxReady:
	case <-time.After(5 * time.Second):
		close(adGate)
		t.Fatal("timed out waiting for TorBox updates while AllDebrid was gated")
	}
	mu.Lock()
	if observed[deferred.Items[1].OccurrenceID]["torbox"].State != "cached" ||
		observed[deferred.Items[2].OccurrenceID]["torbox"].State != "uncached" ||
		observed[deferred.Items[1].OccurrenceID]["alldebrid"].State != "" {
		mu.Unlock()
		close(adGate)
		t.Fatalf("expected TorBox updates before AllDebrid finished: %+v", observed)
	}
	mu.Unlock()

	close(adGate)
	if err := <-runDone; err != nil {
		t.Fatal(err)
	}
	if !sawDone.Load() {
		t.Fatal("stream did not emit done marker")
	}
	if observed[deferred.Items[1].OccurrenceID]["alldebrid"].State != "uncached" ||
		observed[deferred.Items[2].OccurrenceID]["alldebrid"].State != "cached" {
		t.Fatalf("unexpected AllDebrid streamed states: %+v", observed)
	}

	// 3. Reopening with DeferCache=true now reads everything from DB without checking.
	callsBefore := providerCalls.Load()
	reopened, err := s.Catalog.CatalogReleases(ctx, workID, model.CatalogSelection{}, model.ListOptions{}, model.CatalogReleaseFilters{DeferCache: true})
	if err != nil {
		t.Fatal(err)
	}
	if providerCalls.Load() != callsBefore {
		t.Fatal("reopened deferred load triggered extra provider calls")
	}
	for _, rel := range reopened.Items {
		for _, svc := range rel.Services {
			if svc.State == "checking" {
				t.Fatalf("already-verified release still marked checking: %+v", rel)
			}
		}
	}

	// 4. CachedOnly and cached-sorting ignore DeferCache and evaluate synchronously.
	cachedOnly, err := s.Catalog.CatalogReleases(ctx, workID, model.CatalogSelection{}, model.ListOptions{}, model.CatalogReleaseFilters{CachedOnly: true, DeferCache: true})
	if err != nil || cachedOnly.Total != 3 {
		t.Fatalf("cached_only with defer_cache: %+v %v", cachedOnly, err)
	}
	sorted, err := s.Catalog.CatalogReleases(ctx, workID, model.CatalogSelection{}, model.ListOptions{}, model.CatalogReleaseFilters{
		DeferCache: true,
		StreamPreferences: model.StreamPreferences{
			ResultPreferences: model.ResultPreferences{
				Sorting: []model.ResultSort{{Field: "cached", Direction: "desc"}},
			},
		},
	})
	if err != nil || sorted.Total != 3 {
		t.Fatalf("sorted by cached with defer_cache: %+v %v", sorted, err)
	}
}

func TestCatalogDeferredRealDebridRespectsRetryBackoff(t *testing.T) {
	ctx, s, conn := testService(t)
	hash := strings.Repeat("d", 40)
	seedMovie(t, ctx, s, conn, "source", "one", hash)
	if err := s.Vault.Put(ctx, "rd", "synthetic-key"); err != nil {
		t.Fatal(err)
	}
	c, _ := s.DB.AIOConfig(ctx)
	c.RealDebridSecret = "rd"
	c.Trackers["source"] = model.AIOTracker{Private: false}
	if err := s.SaveConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	var inventoryCalls atomic.Int32
	s.Providers = extendedProviderTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/torrents" {
			inventoryCalls.Add(1)
			fmt.Fprint(w, `[]`)
			return
		}
		t.Errorf("unexpected RD call %s", r.URL.Path)
		w.WriteHeader(500)
	})
	titles, err := s.Catalog.CatalogSearch(ctx, model.ListOptions{Query: "Example"}, model.CatalogSearchFilters{})
	if err != nil || titles.Total != 1 {
		t.Fatalf("search: %+v %v", titles, err)
	}
	workID := titles.Items[0].ID

	first, err := s.Catalog.CatalogReleases(ctx, workID, model.CatalogSelection{}, model.ListOptions{}, model.CatalogReleaseFilters{DeferCache: true})
	if err != nil || len(first.Items) != 1 || first.Items[0].Services[0].State != "checking" {
		t.Fatalf("expected checking state on first RD visit: %+v %v", first, err)
	}
	stream, err := s.Catalog.PrepareCatalogAvailability(ctx, workID, model.CatalogAvailabilityInput{
		Items: []model.CatalogAvailabilityItem{{OccurrenceID: first.Items[0].OccurrenceID}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	var finalState string
	if err := stream.Run(ctx, func(update model.CatalogAvailabilityUpdate) error {
		for _, u := range update.Updates {
			finalState = u.Service.State
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if finalState != "unknown" || inventoryCalls.Load() != 1 {
		t.Fatalf("expected RD miss to settle to unknown after 1 inventory call, got state=%q calls=%d", finalState, inventoryCalls.Load())
	}

	second, err := s.Catalog.CatalogReleases(ctx, workID, model.CatalogSelection{}, model.ListOptions{}, model.CatalogReleaseFilters{DeferCache: true})
	if err != nil || len(second.Items) != 1 || second.Items[0].Services[0].State != "unknown" {
		t.Fatalf("expected second RD visit inside retry backoff to stay unknown without rechecking: %+v %v", second, err)
	}
}

func TestDirectCatalogTorrentsDeferCacheAndStream(t *testing.T) {
	ctx, s, conn := testService(t)
	hash := strings.Repeat("e", 40)
	if _, err := conn.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('source','direct-one',jsonb_build_object('title','Direct.Stream.Example.EPUB','info_hash',$1::text,'size',100))`, hash); err != nil {
		t.Fatal(err)
	}
	if err := s.Vault.Put(ctx, "tb", "synthetic-tb-key"); err != nil {
		t.Fatal(err)
	}
	c, _ := s.DB.AIOConfig(ctx)
	c.TorBoxSecret = "tb"
	c.Trackers["source"] = model.AIOTracker{Private: false}
	if err := s.SaveConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprintf(w, `{"success":true,"data":{%q:{"hash":%q,"name":"Direct","size":100,"files":[{"id":1,"name":"Direct.Stream.Example.epub","size":100}]}}}`, hash, hash)
	})
	page, err := s.Catalog.CatalogTorrents(ctx, model.ListOptions{Query: "Direct Stream"}, model.CatalogReleaseFilters{DeferCache: true}, nil)
	if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].Services[0].State != "checking" || calls.Load() != 0 {
		t.Fatalf("expected deferred direct search without provider calls: %+v calls=%d err=%v", page, calls.Load(), err)
	}
	stream, err := s.Catalog.PrepareCatalogAvailability(ctx, 0, model.CatalogAvailabilityInput{
		Items: []model.CatalogAvailabilityItem{{OccurrenceID: page.Items[0].OccurrenceID}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	var got model.CatalogAvailability
	if err := stream.Run(ctx, func(update model.CatalogAvailabilityUpdate) error {
		for _, u := range update.Updates {
			got = u.Service
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got.State != "cached" || got.Filename != "Direct.Stream.Example.epub" || calls.Load() != 1 {
		t.Fatalf("unexpected streamed direct result: %+v calls=%d", got, calls.Load())
	}
}

func TestPublicCatalogDeferredAvailabilityEnforcesPrivacyAndSealedTokens(t *testing.T) {
	ctx, s, conn := testService(t)
	visitorSourceRegistry(t, s)
	privateHash := strings.Repeat("a", 40)
	publicHash := strings.Repeat("b", 40)
	seedMovie(t, ctx, s, conn, "private-one", "native-private", privateHash)
	var workID int64
	if err := conn.QueryRow(ctx, `SELECT id FROM aiosources.aio_works`).Scan(&workID); err != nil {
		t.Fatal(err)
	}
	access, _ := s.DB.PublicAccess(ctx)
	access.Enabled, access.SearchEnabled = true, true
	if err := s.DB.SetPublicAccess(ctx, access); err != nil {
		t.Fatal(err)
	}
	access, _ = s.DB.PublicAccess(ctx)
	s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/torrents/checkcached" {
			if strings.Contains(r.URL.RawQuery, publicHash) {
				fmt.Fprintf(w, `{"success":true,"data":{%q:{"hash":%q,"name":"Public","size":100,"files":[{"id":1,"name":"Example.Movie.2021.mkv","size":100}]}}}`, publicHash, publicHash)
				return
			}
			fmt.Fprint(w, `{"success":true,"data":{}}`)
			return
		}
		w.WriteHeader(500)
	})
	visitor := &PublicInstallation{
		Generation: access.Generation,
		Audience:   "https://addon.example",
		Services:   map[string]string{"torbox": "synthetic-visitor-key"},
	}

	// Private unannounced release must NOT defer (it must stay hidden synchronously).
	hidden, err := s.Catalog.PublicCatalogReleases(ctx, visitor, workID, model.CatalogSelection{}, model.ListOptions{}, model.CatalogReleaseFilters{DeferCache: true})
	if err != nil || hidden.Total != 0 {
		t.Fatalf("private uncached release leaked under DeferCache: %+v %v", hidden, err)
	}

	// Replace with a public source release: DeferCache must defer and stream cleanly.
	if _, err := conn.Exec(ctx, `DELETE FROM aiosources.aio_matches; DELETE FROM aiosources.torrents`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('public-one','native-public',jsonb_build_object('title','Example.Movie.2021.1080p','info_hash',$1::text,'imdb_id','tt1234567'))`, publicHash); err != nil {
		t.Fatal(err)
	}
	if err := s.Identification.Match(ctx); err != nil {
		t.Fatal(err)
	}
	deferred, err := s.Catalog.PublicCatalogReleases(ctx, visitor, workID, model.CatalogSelection{}, model.ListOptions{}, model.CatalogReleaseFilters{DeferCache: true})
	if err != nil || deferred.Total != 1 || len(deferred.Items) != 1 || deferred.Items[0].Services[0].State != "checking" || deferred.Items[0].DownloadToken == "" {
		t.Fatalf("expected deferred public release: %+v %v", deferred, err)
	}

	// Cross-work or invalid tokens must be rejected.
	if _, err := s.Catalog.PrepareCatalogAvailability(ctx, workID+1, model.CatalogAvailabilityInput{
		Items: []model.CatalogAvailabilityItem{{OccurrenceID: deferred.Items[0].OccurrenceID, DownloadToken: deferred.Items[0].DownloadToken}},
	}, visitor); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("cross-work download token accepted: %v", err)
	}
	if _, err := s.Catalog.PrepareCatalogAvailability(ctx, workID, model.CatalogAvailabilityInput{
		Items: []model.CatalogAvailabilityItem{{OccurrenceID: deferred.Items[0].OccurrenceID, DownloadToken: "tampered"}},
	}, visitor); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("tampered download token accepted: %v", err)
	}

	stream, err := s.Catalog.PrepareCatalogAvailability(ctx, workID, model.CatalogAvailabilityInput{
		Items: []model.CatalogAvailabilityItem{{OccurrenceID: deferred.Items[0].OccurrenceID, DownloadToken: deferred.Items[0].DownloadToken}},
	}, visitor)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	var got model.CatalogAvailability
	if err := stream.Run(ctx, func(update model.CatalogAvailabilityUpdate) error {
		for _, u := range update.Updates {
			got = u.Service
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got.State != "cached" || got.Filename != "Example.Movie.2021.mkv" {
		t.Fatalf("unexpected public streamed state: %+v", got)
	}
}

func directAvailabilityStream(s *Service, c model.AIOConfig, visitor *PublicInstallation) *CatalogAvailabilityStream {
	stream := &CatalogAvailabilityStream{
		service:  &s.Catalog,
		resource: release.Resource{Type: "movie", Kind: "imdb", ID: "tt1234567"},
		config:   c,
		visitor:  visitor,
		rows:     []store.CatalogRecord{{OccurrenceID: "example", AIORecord: model.AIORecord{Provider: "source", SourceID: "one", Title: "Example.Movie.2021", Hash: strings.Repeat("a", 40)}}},
	}
	if visitor != nil {
		stream.services = visitor.Services
	}
	return stream
}

func TestCatalogAvailabilityExplainsWhyAServiceStaysUnknown(t *testing.T) {
	for _, public := range []bool{false, true} {
		t.Run(fmt.Sprintf("public=%t", public), func(t *testing.T) {
			ctx, s, _ := testService(t)
			c := configureDebrid(t, ctx, s, "torbox", "alldebrid")
			account := newAllDebridAccount()
			account.ready = true
			s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) {
				if !account.serve(w, r) {
					w.WriteHeader(http.StatusUnauthorized)
					fmt.Fprint(w, `{"success":false,"error":"BAD_TOKEN","detail":"synthetic private detail"}`)
				}
			})
			var visitor *PublicInstallation
			if public {
				visitor = &PublicInstallation{Services: map[string]string{"torbox": "synthetic-key", "alldebrid": "synthetic-key"}}
			}
			states := map[string]string{}
			var final model.CatalogAvailabilityUpdate
			if err := directAvailabilityStream(s, c, visitor).Run(ctx, func(update model.CatalogAvailabilityUpdate) error {
				for _, item := range update.Updates {
					states[item.Service.Service] = item.Service.State
				}
				if update.Done {
					final = update
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if states["torbox"] != "unknown" || states["alldebrid"] != "cached" {
				t.Fatal("unexpected availability", states)
			}
			if len(final.ServiceErrors) != 1 || final.ServiceErrors["torbox"] != "authentication" {
				t.Fatal("the refused key was not reported", final.ServiceErrors)
			}
			eventually(t, "the temporary magnet is removed", func() bool {
				jobs, err := s.DB.Availability.AIOCleanup(ctx, fingerprint("synthetic-key"))
				return err == nil && len(jobs) == 0 && account.left() == 0
			})
		})
	}
}

func TestCatalogAvailabilityReturnsAfterItsLastUpdate(t *testing.T) {
	ctx, s, _ := testService(t)
	c := configureDebrid(t, ctx, s, "alldebrid")
	c.TorBoxSecret = "missing-secret"
	account := newAllDebridAccount()
	account.uploadDelay = 200 * time.Millisecond
	s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) { account.serve(w, r) })
	var returned atomic.Bool
	var late atomic.Int32
	err := directAvailabilityStream(s, c, nil).Run(ctx, func(model.CatalogAvailabilityUpdate) error {
		if returned.Load() {
			late.Add(1)
		}
		return nil
	})
	returned.Store(true)
	if err == nil || errors.Is(err, context.Canceled) {
		t.Fatal("the unreadable secret was not reported", err)
	}
	waitForAllFlights(t, s)
	time.Sleep(100 * time.Millisecond)
	if late.Load() != 0 {
		t.Fatal("an update was sent after the response ended", late.Load())
	}
}

func TestDirectSearchTextStaysOutOfRetryClockAndHistory(t *testing.T) {
	ctx, s, conn := testService(t)
	if _, err := conn.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('source','direct',jsonb_build_object('title','Confidential.Search.Example.EPUB','info_hash',$1::text,'size',100))`, strings.Repeat("e", 40)); err != nil {
		t.Fatal(err)
	}
	configureDebrid(t, ctx, s, "torbox")
	s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) { serveTorBoxCache(w, r, false) })
	if page, err := s.Catalog.CatalogTorrents(ctx, model.ListOptions{Query: "Confidential Search"}, model.CatalogReleaseFilters{}, nil); err != nil || page.Total != 1 {
		t.Fatal("the release is missing", page.Total, err)
	}
	var saved, exposed int
	if err := conn.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE resource ILIKE '%confidential%') FROM (SELECT resource FROM aiosources.aio_resources UNION ALL SELECT resource FROM aiosources.operation_runs WHERE kind='cache') lists`).Scan(&saved, &exposed); err != nil || saved != 2 || exposed != 0 {
		t.Fatal("the search text was kept", saved, exposed, err)
	}
}
