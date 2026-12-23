package aiosources

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/trackers"
	"github.com/theo-bnts/aiosources/internal/trackers/trackertest"
)

func configureLoopbackTrackerClient(s *Service) {
	allowAll := func(netip.Addr) bool { return true }
	s.Trackers.trackerAllowIP = allowAll
	s.Trackers.TrackerHTTP = trackers.NewHTTPClient(s.Network, allowAll)
}

func TestCatalogSeedersDeferStreamCacheAndDistinguishZeroFromUnknown(t *testing.T) {
	ctx, s, conn := testService(t)
	configureLoopbackTrackerClient(s)

	w := model.AIOWork{Type: "movie", TMDB: "201", IMDb: "tt2010001", Titles: []string{"Seeder Movie"}, Years: []int{2026}}
	if err := s.DB.Metadata.Videos.SaveAIOWork(ctx, w, []string{"seeder movie"}); err != nil {
		t.Fatal(err)
	}
	hashMany := strings.Repeat("1", 40)
	hashZero := strings.Repeat("2", 40)
	hashOmitted := strings.Repeat("3", 40)
	hashPrivateNoAnnounce := strings.Repeat("4", 40)

	for _, row := range []struct {
		provider, id, title, hash string
		size                      int64
	}{
		{"pub", "many", "Seeder.Movie.2026.2160p", hashMany, 400},
		{"pub", "zero", "Seeder.Movie.2026.1080p", hashZero, 300},
		{"pub", "omitted", "Seeder.Movie.2026.720p", hashOmitted, 200},
		{"priv", "locked", "Seeder.Movie.2026.480p", hashPrivateNoAnnounce, 100},
	} {
		if _, err := conn.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES($1,$2,jsonb_build_object('title',$3::text,'info_hash',$4::text,'size',$5::bigint,'imdb_id','tt2010001'))`,
			row.provider, row.id, row.title, row.hash, row.size); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Identification.Match(ctx); err != nil {
		t.Fatal(err)
	}
	c, _ := s.DB.AIOConfig(ctx)
	c.Trackers["pub"] = model.AIOTracker{Private: false}
	c.Trackers["priv"] = model.AIOTracker{Private: true}
	if err := s.SaveConfig(ctx, c); err != nil {
		t.Fatal(err)
	}

	var scrapeCalls atomic.Int32
	trackerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scrapeCalls.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(trackertest.ScrapeResponse(map[string]trackertest.HTTPCounts{
			hashMany: {Complete: 37, Incomplete: 4, Downloaded: 120},
			hashZero: {Complete: 0, Incomplete: 1, Downloaded: 5},
			// hashOmitted intentionally omitted -> must resolve to unknown, not 0.
		}))
	}))
	defer trackerSrv.Close()
	s.Trackers.PublicTrackers = []string{trackerSrv.URL + "/announce"}

	titles, err := s.Catalog.CatalogSearch(ctx, model.ListOptions{Query: "Seeder Movie"}, model.CatalogSearchFilters{})
	if err != nil || titles.Total != 1 {
		t.Fatalf("search failed: %+v %v", titles, err)
	}
	workID := titles.Items[0].ID

	// Either the client or the server can disable checks. Both the initial
	// search and the separate availability streams must honor that decision.
	setAutomatic := func(enabled bool) {
		t.Helper()
		config, err := s.DB.AIOConfig(ctx)
		if err != nil {
			t.Fatal(err)
		}
		config.AutoSeeders = enabled
		if err := s.SaveConfig(ctx, config); err != nil {
			t.Fatal(err)
		}
	}
	assertNoChecks := func(skip, deferred bool) {
		t.Helper()
		filters := model.CatalogReleaseFilters{SkipSeeders: skip, DeferCache: deferred}
		page, err := s.Catalog.CatalogReleases(ctx, workID, model.CatalogSelection{}, model.ListOptions{}, filters)
		if err != nil || len(page.Items) != 4 {
			t.Fatalf("disabled seeders: %+v %v", page, err)
		}
		input := model.CatalogAvailabilityInput{SkipSeeders: skip}
		for _, item := range page.Items {
			if item.Seeders != nil {
				t.Fatalf("disabled seeders returned %+v", item.Seeders)
			}
			input.Items = append(input.Items, model.CatalogAvailabilityItem{OccurrenceID: item.OccurrenceID})
		}
		for _, id := range []int64{workID, 0} {
			stream, err := s.Catalog.PrepareCatalogAvailability(ctx, id, input, nil)
			if err != nil {
				t.Fatal(err)
			}
			err = stream.Run(ctx, func(update model.CatalogAvailabilityUpdate) error {
				if len(update.SeederUpdates) != 0 {
					return fmt.Errorf("unexpected seeders: %+v", update)
				}
				return nil
			})
			stream.Close()
			if err != nil || scrapeCalls.Load() != 0 {
				t.Fatalf("disabled seeders: calls=%d err=%v", scrapeCalls.Load(), err)
			}
		}
	}
	for _, deferred := range []bool{false, true} {
		assertNoChecks(true, deferred)
	}
	setAutomatic(false)
	for _, deferred := range []bool{false, true} {
		assertNoChecks(false, deferred)
	}
	setAutomatic(true)

	// 1. Deferred load returns immediately without scraping trackers:
	//    public uncached rows are "checking", private without announce is "unknown".
	deferred, err := s.Catalog.CatalogReleases(ctx, workID, model.CatalogSelection{}, model.ListOptions{}, model.CatalogReleaseFilters{DeferCache: true})
	if err != nil || len(deferred.Items) != 4 {
		t.Fatalf("deferred load: %+v %v", deferred, err)
	}
	if scrapeCalls.Load() != 0 {
		t.Fatalf("deferred load scraped trackers %d times", scrapeCalls.Load())
	}
	byTitle := map[string]model.CatalogRelease{}
	for _, item := range deferred.Items {
		byTitle[item.Title] = item
	}
	for _, title := range []string{"Seeder.Movie.2026.2160p", "Seeder.Movie.2026.1080p", "Seeder.Movie.2026.720p"} {
		if byTitle[title].Seeders == nil || byTitle[title].Seeders.State != "checking" {
			t.Fatalf("expected checking seeders for %s, got %+v", title, byTitle[title].Seeders)
		}
	}
	if byTitle["Seeder.Movie.2026.480p"].Seeders == nil || byTitle["Seeder.Movie.2026.480p"].Seeders.State != "unknown" {
		t.Fatalf("expected unknown seeders for private source without announce, got %+v", byTitle["Seeder.Movie.2026.480p"].Seeders)
	}

	// 2. Stream seeder checks via PrepareCatalogAvailability (with SkipAvailability=true).
	stream, err := s.Catalog.PrepareCatalogAvailability(ctx, workID, model.CatalogAvailabilityInput{
		Items: []model.CatalogAvailabilityItem{
			{OccurrenceID: byTitle["Seeder.Movie.2026.2160p"].OccurrenceID, SkipAvailability: true},
			{OccurrenceID: byTitle["Seeder.Movie.2026.1080p"].OccurrenceID, SkipAvailability: true},
			{OccurrenceID: byTitle["Seeder.Movie.2026.720p"].OccurrenceID, SkipAvailability: true},
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()

	var mu sync.Mutex
	streamed := map[string]model.CatalogSeeders{}
	var sawDone bool
	if err := stream.Run(ctx, func(u model.CatalogAvailabilityUpdate) error {
		mu.Lock()
		for _, item := range u.SeederUpdates {
			streamed[item.OccurrenceID] = item.Seeders
		}
		if u.Done {
			sawDone = true
		}
		mu.Unlock()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !sawDone {
		t.Fatal("stream did not finish with done marker")
	}
	if got := streamed[byTitle["Seeder.Movie.2026.2160p"].OccurrenceID]; got.State != "known" || got.Seeders == nil || *got.Seeders != 37 || got.Leechers == nil || *got.Leechers != 4 {
		t.Fatalf("unexpected many seeders: %+v", got)
	}
	if got := streamed[byTitle["Seeder.Movie.2026.1080p"].OccurrenceID]; got.State != "known" || got.Seeders == nil || *got.Seeders != 0 {
		t.Fatalf("expected known 0 seeders, got %+v", got)
	}
	if got := streamed[byTitle["Seeder.Movie.2026.720p"].OccurrenceID]; got.State != "unknown" || got.Seeders != nil {
		t.Fatalf("expected omitted hash to settle as unknown, got %+v", got)
	}

	// 3. Reopening with DeferCache=true reads everything from DB cache with zero extra tracker calls.
	callsBefore := scrapeCalls.Load()
	reopened, err := s.Catalog.CatalogReleases(ctx, workID, model.CatalogSelection{}, model.ListOptions{}, model.CatalogReleaseFilters{DeferCache: true})
	if err != nil {
		t.Fatal(err)
	}
	if scrapeCalls.Load() != callsBefore {
		t.Fatalf("reopened page triggered extra tracker calls: %d -> %d", callsBefore, scrapeCalls.Load())
	}
	for _, item := range reopened.Items {
		if item.Seeders == nil || item.Seeders.State == "checking" {
			t.Fatalf("cached release still marked checking: %+v", item)
		}
	}

	// 4. ResetAIOCache clears aio_tracker_seeders.
	if err := s.DB.Availability.ResetAIOCache(ctx); err != nil {
		t.Fatal(err)
	}
	var remaining int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM aiosources.aio_tracker_seeders`).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("ResetAIOCache did not clear aio_tracker_seeders: count=%d err=%v", remaining, err)
	}
}

func TestCatalogReleasesAndDirectTorrentsSortGloballyBySeedersBeyondPageLimit(t *testing.T) {
	ctx, s, conn := testService(t)
	configureLoopbackTrackerClient(s)

	w := model.AIOWork{Type: "movie", TMDB: "202", IMDb: "tt2020002", Titles: []string{"Sorted Seeder Film"}, Years: []int{2026}}
	if err := s.DB.Metadata.Videos.SaveAIOWork(ctx, w, []string{"sorted seeder film"}); err != nil {
		t.Fatal(err)
	}
	// Sizes are deliberately inverse of seeders so page 1 by size would miss the top-seeded items!
	rows := []struct {
		id, title, hash string
		size            int64
		seeders         int // -1 means omitted (unknown)
	}{
		{"a", "Sorted.Seeder.Film.2026.A", strings.Repeat("a", 40), 500, -1},
		{"b", "Sorted.Seeder.Film.2026.B", strings.Repeat("b", 40), 400, 0},
		{"c", "Sorted.Seeder.Film.2026.C", strings.Repeat("c", 40), 300, 12},
		{"d", "Sorted.Seeder.Film.2026.D", strings.Repeat("d", 40), 200, 85},
		{"e", "Sorted.Seeder.Film.2026.E", strings.Repeat("e", 40), 100, 150},
	}
	scrapeMap := map[string]trackertest.HTTPCounts{}
	for _, r := range rows {
		if _, err := conn.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('pub',$1,jsonb_build_object('title',$2::text,'info_hash',$3::text,'size',$4::bigint,'imdb_id','tt2020002'))`,
			r.id, r.title, r.hash, r.size); err != nil {
			t.Fatal(err)
		}
		if r.seeders >= 0 {
			scrapeMap[r.hash] = trackertest.HTTPCounts{Complete: r.seeders, Incomplete: 1, Downloaded: 10}
		}
	}
	if err := s.Identification.Match(ctx); err != nil {
		t.Fatal(err)
	}
	c, _ := s.DB.AIOConfig(ctx)
	c.Trackers["pub"] = model.AIOTracker{Private: false}
	if err := s.SaveConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	trackerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(trackertest.ScrapeResponse(scrapeMap))
	}))
	defer trackerSrv.Close()
	s.Trackers.PublicTrackers = []string{trackerSrv.URL + "/announce"}

	titles, err := s.Catalog.CatalogSearch(ctx, model.ListOptions{Query: "Sorted Seeder Film"}, model.CatalogSearchFilters{})
	if err != nil || titles.Total != 1 {
		t.Fatalf("search failed: %+v %v", titles, err)
	}
	workID := titles.Items[0].ID

	// Title search: Limit=2, sorted by seeders DESC with DeferCache=true must scrape ALL 5 first!
	descPage, err := s.Catalog.CatalogReleases(ctx, workID, model.CatalogSelection{}, model.ListOptions{Limit: 2, Offset: 0}, model.CatalogReleaseFilters{
		DeferCache: true,
		StreamPreferences: model.StreamPreferences{
			ResultPreferences: model.ResultPreferences{
				Sorting: []model.ResultSort{{Field: "seeders", Direction: "desc"}},
			},
		},
	})
	if err != nil || descPage.Total != 5 || len(descPage.Items) != 2 {
		t.Fatalf("desc page failed: %+v %v", descPage, err)
	}
	if descPage.Items[0].Title != "Sorted.Seeder.Film.2026.E" || descPage.Items[1].Title != "Sorted.Seeder.Film.2026.D" {
		t.Fatalf("expected top 2 seeded releases E(150), D(85); got %s, %s", descPage.Items[0].Title, descPage.Items[1].Title)
	}

	// Title search: seeders ASC must put 0 first and unknown LAST!
	ascAll, err := s.Catalog.CatalogReleases(ctx, workID, model.CatalogSelection{}, model.ListOptions{Limit: 10, Offset: 0}, model.CatalogReleaseFilters{
		DeferCache: true,
		StreamPreferences: model.StreamPreferences{
			ResultPreferences: model.ResultPreferences{
				Sorting: []model.ResultSort{{Field: "seeders", Direction: "asc"}},
			},
		},
	})
	if err != nil || len(ascAll.Items) != 5 {
		t.Fatalf("asc page failed: %+v %v", ascAll, err)
	}
	wantAsc := []string{
		"Sorted.Seeder.Film.2026.B", // 0
		"Sorted.Seeder.Film.2026.C", // 12
		"Sorted.Seeder.Film.2026.D", // 85
		"Sorted.Seeder.Film.2026.E", // 150
		"Sorted.Seeder.Film.2026.A", // unknown -> always last
	}
	for i, want := range wantAsc {
		if ascAll.Items[i].Title != want {
			t.Fatalf("asc[%d] = %s, want %s", i, ascAll.Items[i].Title, want)
		}
	}

	// Direct torrent search (CatalogTorrents): clear cache first, then sort by seeders DESC with Limit=2.
	if err := s.DB.Availability.ResetAIOCache(ctx); err != nil {
		t.Fatal(err)
	}
	directDesc, err := s.Catalog.CatalogTorrents(ctx, model.ListOptions{Query: "Sorted Seeder Film", Limit: 2, Offset: 0}, model.CatalogReleaseFilters{
		DeferCache: true,
		StreamPreferences: model.StreamPreferences{
			ResultPreferences: model.ResultPreferences{
				Sorting: []model.ResultSort{{Field: "seeders", Direction: "desc"}},
			},
		},
	}, nil)
	if err != nil || directDesc.Total != 5 || len(directDesc.Items) != 2 {
		t.Fatalf("direct torrents desc failed: %+v %v", directDesc, err)
	}
	if directDesc.Items[0].Title != "Sorted.Seeder.Film.2026.E" || directDesc.Items[1].Title != "Sorted.Seeder.Film.2026.D" {
		t.Fatalf("direct torrents did not sort globally by live seeders: got %s, %s", directDesc.Items[0].Title, directDesc.Items[1].Title)
	}
}

func TestPrivateTrackerSeederPasskeyIsolation(t *testing.T) {
	ctx, s, conn := testService(t)
	configureLoopbackTrackerClient(s)
	visitorSourceRegistry(t, s)

	hashPrivate := strings.Repeat("a", 40)
	hashPublic := strings.Repeat("b", 40)
	w := model.AIOWork{Type: "movie", TMDB: "203", IMDb: "tt2030003", Titles: []string{"Isolation Movie"}, Years: []int{2026}}
	if err := s.DB.Metadata.Videos.SaveAIOWork(ctx, w, []string{"isolation movie"}); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES
		('private-one','p1',jsonb_build_object('title','Isolation.Movie.2026.Private','info_hash',$1::text,'size',200,'imdb_id','tt2030003')),
		('public-one','u1',jsonb_build_object('title','Isolation.Movie.2026.Public','info_hash',$2::text,'size',100,'imdb_id','tt2030003'))`,
		hashPrivate, hashPublic); err != nil {
		t.Fatal(err)
	}
	if err := s.Identification.Match(ctx); err != nil {
		t.Fatal(err)
	}

	var adminScrapes, visitorScrapes atomic.Int32
	privateTracker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/admin-passkey-secret/scrape":
			adminScrapes.Add(1)
			_, _ = w.Write(trackertest.ScrapeResponse(map[string]trackertest.HTTPCounts{
				hashPrivate: {Complete: 99, Incomplete: 2, Downloaded: 500},
			}))
		case "/visitor-own-passkey/scrape":
			visitorScrapes.Add(1)
			_, _ = w.Write(trackertest.ScrapeResponse(map[string]trackertest.HTTPCounts{
				hashPrivate: {Complete: 44, Incomplete: 1, Downloaded: 200},
			}))
		default:
			http.NotFound(w, r)
		}
	}))
	defer privateTracker.Close()

	publicTracker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(trackertest.ScrapeResponse(map[string]trackertest.HTTPCounts{
			hashPublic: {Complete: 15, Incomplete: 3, Downloaded: 80},
		}))
	}))
	defer publicTracker.Close()
	s.Trackers.PublicTrackers = []string{publicTracker.URL + "/announce"}

	adminAnnounce := privateTracker.URL + "/admin-passkey-secret/announce"
	visitorAnnounce := privateTracker.URL + "/visitor-own-passkey/announce"
	if err := s.Vault.Put(ctx, "admin_announce", adminAnnounce); err != nil {
		t.Fatal(err)
	}

	// Mark both hashes cached in shared availability so public visitors can see both rows.
	generation, _ := s.DB.Availability.AIOCacheGeneration(ctx)
	for _, hash := range []string{hashPrivate, hashPublic} {
		if err := s.DB.Availability.SaveSharedAvailability(ctx, "torbox", model.AIOAvailability{
			Generation: generation,
			Hash:       hash,
			Cached:     true,
			CheckedAt:  time.Now(),
			Files:      []model.AIOFile{{Path: "Isolation.Movie.2026.mkv", Size: 200}},
		}); err != nil {
			t.Fatal(err)
		}
	}

	access, _ := s.DB.PublicAccess(ctx)
	access.Enabled = true
	access.SearchEnabled = true
	access.SeedersEnabled = true
	access.UseInstanceAnnounces = false
	if err := s.DB.SetPublicAccess(ctx, access); err != nil {
		t.Fatal(err)
	}
	access, _ = s.DB.PublicAccess(ctx)

	titles, err := s.Catalog.CatalogSearch(ctx, model.ListOptions{Query: "Isolation Movie"}, model.CatalogSearchFilters{})
	if err != nil || titles.Total != 1 {
		t.Fatalf("search failed: %+v %v", titles, err)
	}
	workID := titles.Items[0].ID

	// 1. Admin scrapes both private-one (99) and public-one (15), persisting them in aio_tracker_seeders.
	adminRes, err := s.Catalog.CatalogReleases(ctx, workID, model.CatalogSelection{}, model.ListOptions{}, model.CatalogReleaseFilters{})
	if err != nil || len(adminRes.Items) != 2 {
		t.Fatalf("admin releases: %+v %v", adminRes, err)
	}
	if adminScrapes.Load() != 1 {
		t.Fatalf("expected 1 admin private scrape, got %d", adminScrapes.Load())
	}
	findItem := func(items []model.CatalogRelease, provider string) model.CatalogRelease {
		for _, item := range items {
			if item.Provider == provider {
				return item
			}
		}
		t.Fatalf("missing provider %s in %+v", provider, items)
		return model.CatalogRelease{}
	}
	if got := findItem(adminRes.Items, "private-one").Seeders; got == nil || got.State != "known" || *got.Seeders != 99 {
		t.Fatalf("admin private seeders mismatch: %+v", got)
	}
	if got := findItem(adminRes.Items, "public-one").Seeders; got == nil || got.State != "known" || *got.Seeders != 15 {
		t.Fatalf("admin public seeders mismatch: %+v", got)
	}

	// 2. Public visitor with UseInstanceAnnounces=false and NO personal announce:
	//    MUST NOT see admin's cached 99 seeders on private-one (must be "unknown"),
	//    MUST NOT trigger admin scrape, and STILL sees public-one (15)!
	visitorNoAnnounce := &PublicInstallation{
		Generation: access.Generation,
		Services:   map[string]string{"torbox": "visitor-torbox-key"},
	}
	pubRes, err := s.Catalog.PublicCatalogReleases(ctx, visitorNoAnnounce, workID, model.CatalogSelection{}, model.ListOptions{}, model.CatalogReleaseFilters{})
	if err != nil || len(pubRes.Items) != 2 {
		t.Fatalf("public visitor releases: %+v %v", pubRes, err)
	}
	if got := findItem(pubRes.Items, "private-one").Seeders; got == nil || got.State != "unknown" || got.Seeders != nil {
		t.Fatalf("public visitor leaked admin private seeders without UseInstanceAnnounces: %+v", got)
	}
	if got := findItem(pubRes.Items, "public-one").Seeders; got == nil || got.State != "known" || *got.Seeders != 15 {
		t.Fatalf("public visitor should still see public seeders: %+v", got)
	}
	if adminScrapes.Load() != 1 {
		t.Fatalf("public visitor unexpectedly invoked admin announce: %d", adminScrapes.Load())
	}

	// 3. Public visitor with UseInstanceAnnounces=false and THEIR OWN personal announce:
	//    scrapes with THEIR passkey (44), NEVER sees admin's 99, caches in memory,
	//    and NEVER stores personal announce or its fingerprint in aio_tracker_seeders!
	visitorOwnAnnounce := &PublicInstallation{
		Generation: access.Generation,
		Services:   map[string]string{"torbox": "visitor-torbox-key"},
		Announces:  map[string]string{"private-one": visitorAnnounce},
	}
	ownRes, err := s.Catalog.PublicCatalogReleases(ctx, visitorOwnAnnounce, workID, model.CatalogSelection{}, model.ListOptions{}, model.CatalogReleaseFilters{})
	if err != nil || len(ownRes.Items) != 2 {
		t.Fatalf("visitor own announce releases: %+v %v", ownRes, err)
	}
	if got := findItem(ownRes.Items, "private-one").Seeders; got == nil || got.State != "known" || *got.Seeders != 44 {
		t.Fatalf("visitor own announce should see 44 seeders, got %+v", got)
	}
	if visitorScrapes.Load() != 1 || adminScrapes.Load() != 1 {
		t.Fatalf("unexpected scrape counts visitor=%d admin=%d", visitorScrapes.Load(), adminScrapes.Load())
	}
	// Second call hits in-memory visitor cache with zero extra tracker requests.
	if _, err := s.Catalog.PublicCatalogReleases(ctx, visitorOwnAnnounce, workID, model.CatalogSelection{}, model.ListOptions{}, model.CatalogReleaseFilters{}); err != nil {
		t.Fatal(err)
	}
	if visitorScrapes.Load() != 1 {
		t.Fatalf("visitor personal seeder cache missed: %d scrapes", visitorScrapes.Load())
	}
	// Verify ZERO rows in aio_tracker_seeders mention visitor's announce or fingerprint.
	visitorScope := privateSeederScope("private-one", visitorAnnounce)
	var leaked int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM aiosources.aio_tracker_seeders WHERE scope=$1 OR scope LIKE '%visitor%'`, visitorScope).Scan(&leaked); err != nil || leaked != 0 {
		t.Fatalf("visitor personal seeder scope persisted in DB: count=%d err=%v", leaked, err)
	}
	assertNoVisitorData(t, ctx, conn, "visitor-own-passkey", visitorAnnounce, "visitor-torbox-key")

	// Revocation must also block formerly cached observations and the separate stream.
	access.SeedersEnabled = false
	if err := s.DB.SetPublicAccess(ctx, access); err != nil {
		t.Fatal(err)
	}
	access, _ = s.DB.PublicAccess(ctx)
	user, err := s.DB.SaveTrustedUser(ctx, model.TrustedUser{Email: "reader@example.invalid", Enabled: true, TrustedPermissions: model.TrustedPermissions{SearchEnabled: true}}, "opaque-hash")
	if err != nil {
		t.Fatal(err)
	}
	trusted := &PublicInstallation{Trusted: &model.TrustedGrant{UserID: user.ID, Generation: user.Generation}, Services: visitorNoAnnounce.Services}
	confirmed := model.CatalogReleaseFilters{ConfirmSeeders: true}
	confirmed.StreamPreferences.Sorting = []model.ResultSort{{Field: "seeders", Direction: "desc"}}
	for _, denied := range []*PublicInstallation{visitorOwnAnnounce, trusted} {
		page, err := s.Catalog.PublicCatalogReleases(ctx, denied, workID, model.CatalogSelection{}, model.ListOptions{}, model.CatalogReleaseFilters{DeferCache: true})
		if err != nil || len(page.Items) != 2 {
			t.Fatalf("ordinary search with checks denied: %+v %v", page, err)
		}
		for _, item := range page.Items {
			if item.Seeders != nil {
				t.Fatalf("cached seeders exposed: %+v", item.Seeders)
			}
		}
		if _, err := s.Catalog.CatalogTorrents(ctx, model.ListOptions{Query: "Isolation"}, confirmed, denied); err != model.ErrInvalid {
			t.Fatalf("direct sort bypassed permission: %v", err)
		}
		if _, err := s.Catalog.PublicCatalogReleases(ctx, denied, workID, model.CatalogSelection{}, model.ListOptions{}, confirmed); err != model.ErrInvalid {
			t.Fatalf("title sort bypassed permission: %v", err)
		}
		item := page.Items[0]
		stream, err := s.Catalog.PrepareCatalogAvailability(ctx, workID, model.CatalogAvailabilityInput{Items: []model.CatalogAvailabilityItem{{OccurrenceID: item.OccurrenceID, DownloadToken: item.DownloadToken, SkipAvailability: true}}}, denied)
		if err != nil {
			t.Fatal(err)
		}
		if stream.seederAccess != nil || len(stream.rows) != 1 {
			t.Fatal("stream did not enforce seeder permission")
		}
		stream.Close()
	}
	access.SeedersEnabled = true

	// 4. Enable UseInstanceAnnounces=true: public visitor is now authorized to share admin's cached 99 seeders!
	access.UseInstanceAnnounces = true
	if err := s.DB.SetPublicAccess(ctx, access); err != nil {
		t.Fatal(err)
	}
	access, _ = s.DB.PublicAccess(ctx)
	visitorShared := &PublicInstallation{
		Generation: access.Generation,
		Services:   map[string]string{"torbox": "visitor-torbox-key"},
	}
	sharedRes, err := s.Catalog.PublicCatalogReleases(ctx, visitorShared, workID, model.CatalogSelection{}, model.ListOptions{}, model.CatalogReleaseFilters{})
	if err != nil {
		t.Fatal(err)
	}
	if got := findItem(sharedRes.Items, "private-one").Seeders; got == nil || got.State != "known" || *got.Seeders != 99 {
		t.Fatalf("authorized visitor with UseInstanceAnnounces=true did not receive instance seeders: %+v", got)
	}
	if adminScrapes.Load() != 1 {
		t.Fatalf("authorized visitor did not reuse cached DB seeders: scrapes=%d", adminScrapes.Load())
	}
	// Direct SQL seeder sort must NEVER expose admin's private scope when UseInstanceAnnounces=false.
	access.UseInstanceAnnounces = false
	if err := s.DB.SetPublicAccess(ctx, access); err != nil {
		t.Fatal(err)
	}
	access, _ = s.DB.PublicAccess(ctx)
	revokedVisitor := &PublicInstallation{
		Generation: access.Generation,
		Services:   map[string]string{"torbox": "visitor-torbox-key"},
	}
	revokedDirect, err := s.Catalog.CatalogTorrents(ctx, model.ListOptions{Query: "Isolation Movie"}, model.CatalogReleaseFilters{
		StreamPreferences: model.StreamPreferences{
			ResultPreferences: model.ResultPreferences{
				Sorting: []model.ResultSort{{Field: "seeders", Direction: "desc"}},
			},
		},
	}, revokedVisitor)
	if err != nil {
		t.Fatal(err)
	}
	if got := findItem(revokedDirect.Items, "private-one").Seeders; got == nil || got.State != "unknown" || got.Seeders != nil {
		t.Fatalf("revoked UseInstanceAnnounces still exposed admin private seeders in direct search: %+v", got)
	}
	if revokedDirect.Items[0].Provider != "public-one" {
		t.Fatalf("expected known public-one(15) before unknown private-one, got %s first", revokedDirect.Items[0].Provider)
	}
}

func TestUDPSeedersIntegrationWithCatalogReleases(t *testing.T) {
	ctx, s, conn := testService(t)
	configureLoopbackTrackerClient(s)

	hashA := strings.Repeat("5", 40)
	hashB := strings.Repeat("6", 40)
	w := model.AIOWork{Type: "movie", TMDB: "204", IMDb: "tt2040004", Titles: []string{"UDP Movie"}, Years: []int{2026}}
	if err := s.DB.Metadata.Videos.SaveAIOWork(ctx, w, []string{"udp movie"}); err != nil {
		t.Fatal(err)
	}
	for i, h := range []string{hashA, hashB} {
		if _, err := conn.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('pub',$1,jsonb_build_object('title',$2::text,'info_hash',$3::text,'size',100,'imdb_id','tt2040004'))`,
			fmt.Sprintf("u%d", i), fmt.Sprintf("UDP.Movie.2026.%d", i), h); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Identification.Match(ctx); err != nil {
		t.Fatal(err)
	}
	c, _ := s.DB.AIOConfig(ctx)
	c.Trackers["pub"] = model.AIOTracker{Private: false}
	if err := s.SaveConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	udpAnnounce := trackertest.StartUDP(t, map[string]trackertest.UDPCounts{
		hashA: {Seeders: 5, Completed: 50, Leechers: 1},
		hashB: {Seeders: 120, Completed: 900, Leechers: 18},
	})
	s.Trackers.PublicTrackers = []string{udpAnnounce}

	titles, err := s.Catalog.CatalogSearch(ctx, model.ListOptions{Query: "UDP Movie"}, model.CatalogSearchFilters{})
	if err != nil || titles.Total != 1 {
		t.Fatalf("search failed: %+v %v", titles, err)
	}
	res, err := s.Catalog.CatalogReleases(ctx, titles.Items[0].ID, model.CatalogSelection{}, model.ListOptions{}, model.CatalogReleaseFilters{
		StreamPreferences: model.StreamPreferences{
			ResultPreferences: model.ResultPreferences{
				Sorting: []model.ResultSort{{Field: "seeders", Direction: "desc"}},
			},
		},
	})
	if err != nil || len(res.Items) != 2 {
		t.Fatalf("UDP catalog releases failed: %+v %v", res, err)
	}
	if res.Items[0].Title != "UDP.Movie.2026.1" || res.Items[0].Seeders == nil || *res.Items[0].Seeders.Seeders != 120 {
		t.Fatalf("expected UDP.Movie.2026.1 (120 seeders) first, got %+v", res.Items[0])
	}
	if res.Items[1].Title != "UDP.Movie.2026.0" || res.Items[1].Seeders == nil || *res.Items[1].Seeders.Seeders != 5 {
		t.Fatalf("expected UDP.Movie.2026.0 (5 seeders) second, got %+v", res.Items[1])
	}
}

func TestPrivateTrackerUnsupportedCooldownAndSingleHashFallback(t *testing.T) {
	ctx, s, conn := testService(t)
	configureLoopbackTrackerClient(s)

	h1 := strings.Repeat("1", 40)
	h2 := strings.Repeat("2", 40)
	h3 := strings.Repeat("3", 40)
	h4 := strings.Repeat("4", 40)
	h5 := strings.Repeat("5", 40)
	h6 := strings.Repeat("6", 40)

	w := model.AIOWork{Type: "movie", TMDB: "205", IMDb: "tt2050005", Titles: []string{"Compat Movie"}, Years: []int{2026}}
	if err := s.DB.Metadata.Videos.SaveAIOWork(ctx, w, []string{"compat movie"}); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		provider, id, title, hash string
	}{
		{"disabled_tr", "d1", "Compat.Movie.2026.Disabled1", h1},
		{"disabled_tr", "d2", "Compat.Movie.2026.Disabled2", h2},
		{"single_tr", "s1", "Compat.Movie.2026.Single1", h3},
		{"single_tr", "s2", "Compat.Movie.2026.Single2", h4},
		{"single_tr", "s3", "Compat.Movie.2026.Single3", h5},
		{"nonbep_tr", "n1", "Compat.Movie.2026.NonBEP", h6},
	} {
		if _, err := conn.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES($1,$2,jsonb_build_object('title',$3::text,'info_hash',$4::text,'size',100,'imdb_id','tt2050005'))`,
			row.provider, row.id, row.title, row.hash); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Identification.Match(ctx); err != nil {
		t.Fatal(err)
	}

	var disabledCalls, singleBatchCalls, singleOneCalls, nonBEPCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/disabled/scrape":
			disabledCalls.Add(1)
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("d14:failure reason34:Scrape disabled on private trackere"))
		case "/single/scrape":
			hashes := r.URL.Query()["info_hash"]
			if len(hashes) > 1 {
				singleBatchCalls.Add(1)
				// Simulate a PHP tracker that overwrites $_GET['info_hash'] with only the last hash.
				last := fmt.Sprintf("%x", []byte(hashes[len(hashes)-1]))
				_, _ = w.Write(trackertest.ScrapeResponse(map[string]trackertest.HTTPCounts{
					last: {Complete: 30, Incomplete: 1, Downloaded: 100},
				}))
				return
			}
			singleOneCalls.Add(1)
			got := fmt.Sprintf("%x", []byte(hashes[0]))
			counts := map[string]int{h3: 11, h4: 22, h5: 30}
			_, _ = w.Write(trackertest.ScrapeResponse(map[string]trackertest.HTTPCounts{
				got: {Complete: counts[got], Incomplete: 1, Downloaded: 10},
			}))
		default:
			nonBEPCalls.Add(1)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	for name, val := range map[string]string{
		"disabled_ann": srv.URL + "/disabled/announce",
		"single_ann":   srv.URL + "/single/announce",
		"nonbep_ann":   srv.URL + "/peer-only-endpoint",
	} {
		if err := s.Vault.Put(ctx, name, val); err != nil {
			t.Fatal(err)
		}
	}
	c, _ := s.DB.AIOConfig(ctx)
	c.Trackers["disabled_tr"] = model.AIOTracker{Private: true, AnnounceSecret: "disabled_ann"}
	c.Trackers["single_tr"] = model.AIOTracker{Private: true, AnnounceSecret: "single_ann"}
	c.Trackers["nonbep_tr"] = model.AIOTracker{Private: true, AnnounceSecret: "nonbep_ann"}
	if err := s.SaveConfig(ctx, c); err != nil {
		t.Fatal(err)
	}

	titles, err := s.Catalog.CatalogSearch(ctx, model.ListOptions{Query: "Compat Movie"}, model.CatalogSearchFilters{})
	if err != nil || titles.Total != 1 {
		t.Fatalf("search failed: %+v %v", titles, err)
	}
	workID := titles.Items[0].ID

	// 1. Deferred load: non-BEP48 tracker is immediately "unknown" (never "checking"),
	//    while protocol-supported trackers start as "checking".
	deferred, err := s.Catalog.CatalogReleases(ctx, workID, model.CatalogSelection{}, model.ListOptions{}, model.CatalogReleaseFilters{DeferCache: true})
	if err != nil || len(deferred.Items) != 6 {
		t.Fatalf("deferred load failed: %+v %v", deferred, err)
	}
	for _, item := range deferred.Items {
		if item.Provider == "nonbep_tr" && (item.Seeders == nil || item.Seeders.State != "unknown") {
			t.Fatalf("non-BEP48 tracker should never be checking: %+v", item.Seeders)
		}
	}

	// 2. Sync resolution:
	//    - disabled_tr fails once with 403 -> marked unsupported (1 call total)
	//    - single_tr auto-detects last-hash-only truncation and recovers all 3 counts (11, 22, 30)
	//    - nonbep_tr makes 0 network calls!
	res, err := s.Catalog.CatalogReleases(ctx, workID, model.CatalogSelection{}, model.ListOptions{}, model.CatalogReleaseFilters{})
	if err != nil || len(res.Items) != 6 {
		t.Fatalf("sync load failed: %+v %v", res, err)
	}
	if nonBEPCalls.Load() != 0 {
		t.Fatalf("non-BEP48 tracker was contacted %d times", nonBEPCalls.Load())
	}
	if disabledCalls.Load() != 1 {
		t.Fatalf("expected exactly 1 call to disabled tracker, got %d", disabledCalls.Load())
	}
	if singleBatchCalls.Load() != 1 || singleOneCalls.Load() != 2 {
		t.Fatalf("expected 1 batch + 2 single fallback calls (h3 probe + h4 remaining, h5 reused), got batch=%d single=%d", singleBatchCalls.Load(), singleOneCalls.Load())
	}
	byTitle := map[string]model.CatalogRelease{}
	for _, item := range res.Items {
		byTitle[item.Title] = item
	}
	for title, want := range map[string]int{
		"Compat.Movie.2026.Single1": 11,
		"Compat.Movie.2026.Single2": 22,
		"Compat.Movie.2026.Single3": 30,
	} {
		got := byTitle[title].Seeders
		if got == nil || got.State != "known" || got.Seeders == nil || *got.Seeders != want {
			t.Fatalf("%s expected %d seeders, got %+v", title, want, got)
		}
	}
	if got := byTitle["Compat.Movie.2026.Disabled1"].Seeders; got == nil || got.State != "unknown" {
		t.Fatalf("disabled tracker should be unknown, got %+v", got)
	}

	// 3. Subsequent deferred load for disabled_tr must immediately return "unknown" (NOT "checking")
	//    without contacting the disabled tracker again!
	deferred2, err := s.Catalog.CatalogReleases(ctx, workID, model.CatalogSelection{}, model.ListOptions{}, model.CatalogReleaseFilters{DeferCache: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range deferred2.Items {
		if item.Provider == "disabled_tr" && (item.Seeders == nil || item.Seeders.State != "unknown") {
			t.Fatalf("unsupported tracker in cooldown should immediately be unknown, got %+v", item.Seeders)
		}
	}
	if disabledCalls.Load() != 1 {
		t.Fatalf("disabled tracker was re-contacted during cooldown: %d", disabledCalls.Load())
	}

	// 4. Resetting cache clears unsupported cooldown so a newly re-enabled tracker can be probed again.
	s.Trackers.clearVisitorSeeders()
	deferred3, err := s.Catalog.CatalogReleases(ctx, workID, model.CatalogSelection{}, model.ListOptions{}, model.CatalogReleaseFilters{DeferCache: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range deferred3.Items {
		if item.Provider == "disabled_tr" && (item.Seeders == nil || item.Seeders.State != "checking") {
			t.Fatalf("expected checking after clearing capability cache, got %+v", item.Seeders)
		}
	}
}

func TestSharedSeederCheckSurvivesTheDepartureOfItsFirstCaller(t *testing.T) {
	ctx, s, _ := testService(t)
	hash := strings.Repeat("a", 40)
	received := make(chan struct{}, 2)
	tracker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received <- struct{}{}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(200 * time.Millisecond):
		}
		_, _ = w.Write(trackertest.ScrapeResponse(map[string]trackertest.HTTPCounts{hash: {Complete: 7}}))
	}))
	defer tracker.Close()
	configureLoopbackTrackerClient(s)
	s.Trackers.PublicTrackers = []string{tracker.URL + "/announce"}
	group := &seederScrapeGroup{scope: "public", public: true, hashes: []string{hash}}
	first, cancel := context.WithCancel(ctx)
	left := make(chan struct{})
	go func() {
		defer close(left)
		s.Trackers.scrapeSeederGroup(first, group, false, 0, time.Minute, func(map[string]model.CatalogSeeders) {})
	}()
	<-received
	time.AfterFunc(50*time.Millisecond, cancel)
	var mu sync.Mutex
	result := model.CatalogSeeders{}
	s.Trackers.scrapeSeederGroup(ctx, group, false, 0, time.Minute, func(batch map[string]model.CatalogSeeders) {
		mu.Lock()
		defer mu.Unlock()
		if item, ok := batch[hash]; ok {
			result = item
		}
	})
	<-left
	if result.State != "known" || result.Seeders == nil || *result.Seeders != 7 {
		t.Fatal("a departure hid the seeders from another caller", result)
	}
}

func TestSilentPublicTrackerDelaysOnlyTheFirstBatches(t *testing.T) {
	ctx, s, _ := testService(t)
	configureLoopbackTrackerClient(s)
	hashes := make([]string, 6*trackers.HTTPBatchSize)
	counts := make(map[string]trackertest.UDPCounts, len(hashes))
	for i := range hashes {
		hashes[i] = fmt.Sprintf("%040x", i+1)
		counts[hashes[i]] = trackertest.UDPCounts{Seeders: 3}
	}
	silent, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	silentURL := "udp://" + silent.LocalAddr().String() + "/announce"
	s.Trackers.PublicTrackers = []string{silentURL, trackertest.StartUDP(t, counts)}

	var mu sync.Mutex
	known := 0
	started := time.Now()
	s.Trackers.scrapePublicHashes(ctx, hashes, func(batch map[string]model.CatalogSeeders, _ bool) {
		mu.Lock()
		defer mu.Unlock()
		for _, item := range batch {
			if item.State == "known" {
				known++
			}
		}
	})
	if elapsed := time.Since(started); known != len(hashes) || elapsed >= 2*publicTrackerTimeout {
		t.Fatalf("a silent tracker delayed every batch: %d known in %s", known, elapsed)
	}

	// It is asked again once the delay is over, or when no other tracker is left.
	endpoints := s.Trackers.publicTrackers()
	if got := s.Trackers.answeringTrackers(endpoints, time.Now()); len(got) != 1 || got[0] == silentURL {
		t.Fatal("the silent tracker was kept", got)
	}
	if got := s.Trackers.answeringTrackers(endpoints, time.Now().Add(trackerSeederUnknownTTL)); len(got) != 2 {
		t.Fatal("the silent tracker was not asked again", got)
	}
	if got := s.Trackers.answeringTrackers([]string{silentURL}, time.Now()); len(got) != 1 {
		t.Fatal("no tracker left to ask", got)
	}
}
