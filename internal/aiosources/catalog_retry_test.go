package aiosources

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
)

// catalogFixture serves small game, software and music catalogs. A test can make
// any address fail and count the complete downloads.
type catalogFixture struct {
	mu         sync.Mutex
	failures   map[string]int
	retryAfter string
	downloads  map[string]int
	files      map[string][]byte
	onRequest  func()
	requests   int
}

func (f *catalogFixture) fail(path string, status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failures[path] = status
}

func (f *catalogFixture) count(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.downloads[path]
}

func newCatalogFixture(t *testing.T, ctx context.Context, s *Service) *catalogFixture {
	t.Helper()
	f := &catalogFixture{failures: map[string]int{}, downloads: map[string]int{}}
	nvd, sum := buildSoftwareTarGz(t, map[string]string{
		"nvdcpe-2.0-chunks/nvdcpe-2.0-chunk-00001.json": `{"resultsPerPage":1,"startIndex":0,"totalResults":1,"products":[{"cpe":{"deprecated":false,"cpeName":"cpe:2.3:a:example:pixelweave:26.0:*:*:*:*:windows:*:*","lastModified":"2026-11-19T10:00:00.000","titles":[{"title":"Example Pixelweave 26.0","lang":"en"}]}}]}`,
	})
	winget, _ := buildSoftwareTarGz(t, map[string]string{
		"winget-pkgs-master/manifests/e/Example/Notes/1.0/Example.Notes.locale.en-US.yaml": "PackageIdentifier: Example.Notes\nPackageVersion: 1.0\nPackageLocale: en-US\nPublisher: Example\nPackageName: Synthetic Notes\nManifestType: defaultLocale\n",
	})
	icons := buildSoftwareWinGetMSIX(t, []testWinGetIndexEntry{{id: "Example.Notes", version: "1.0", path: "manifests/e/Example/Notes/1.0/16cd", hash: "notes-1.0"}})
	changed := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	f.files = map[string][]byte{
		"/nvd/dump":          nvd,
		"/winget":            winget,
		"/brew":              []byte(`[{"token":"synthetic-paint","name":["Synthetic Paint"],"version":"2.0","disabled":false}]`),
		"/caskflow":          []byte(`{"version":1,"hashes":{"synthetic-paint":"` + strings.Repeat("a", 40) + `"}}`),
		"/cache/source.msix": icons,
	}
	for path, body := range syntheticWikidata {
		f.files[path] = []byte(body)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.requests++
		if f.onRequest != nil {
			f.onRequest()
		}
		if status := f.failures[r.URL.Path]; status != 0 {
			if f.retryAfter != "" {
				w.Header().Set("Retry-After", f.retryAfter)
			}
			w.WriteHeader(status)
			return
		}
		if body, ok := f.files[r.URL.Path]; ok {
			etag := `"` + r.URL.Path + `"`
			if r.Header.Get("If-None-Match") == etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			f.downloads[r.URL.Path]++
			w.Header().Set("ETag", etag)
			_, _ = w.Write(body)
			return
		}
		switch r.URL.Path {
		case "/nvd/meta":
			fmt.Fprintf(w, "lastModifiedDate:%s\nsize:%d\nsha256:%s\n", changed, len(nvd), sum)
		case "/nvd/api":
			fmt.Fprint(w, `{"resultsPerPage":0,"startIndex":0,"totalResults":0,"products":[]}`)
		case "/cache/manifests/e/Example/Notes/1.0/16cd":
			fmt.Fprintf(w, "PackageIdentifier: Example.Notes\nIcons:\n- IconFileType: ico\n  IconUrl: https://cdn.winget.microsoft.com/icons/%s.ico\n", strings.Repeat("cc", 32))
		case "/games/count":
			fmt.Fprint(w, `{"count":0}`)
		case "/games":
			fmt.Fprint(w, `[]`)
		case "/token":
			fmt.Fprint(w, `{"access_token":"synthetic-bearer","token_type":"bearer","expires_in":3600}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	s.Software.SoftwareNVDMetaURL = server.URL + "/nvd/meta"
	s.Software.SoftwareNVDDumpURL = server.URL + "/nvd/dump"
	s.Software.SoftwareNVDAPIBase = server.URL + "/nvd/api"
	s.Software.SoftwareWinGetURL = server.URL + "/winget"
	s.Software.SoftwareWinGetIndexURL = server.URL + "/cache/source.msix"
	s.Software.SoftwareWinGetCacheBase = server.URL + "/cache"
	s.Software.SoftwareHomebrewURL = server.URL + "/brew"
	s.Software.SoftwareCaskFlowIconsURL = server.URL + "/caskflow"
	useSyntheticWikidata(s, server.URL)
	s.Software.SoftwareHTTP = server.Client()
	s.Music.MusicExportBase, s.Music.MusicHTTP = server.URL+"/fullexport", server.Client()
	s.Games.IGDBBase, s.Games.IGDBTokenURL, s.Games.GameHTTP = server.URL, server.URL+"/token", server.Client()
	for _, name := range []string{"igdb_client_fixture", "igdb_fixture"} {
		if err := s.Vault.Put(ctx, name, "synthetic-"+strings.ReplaceAll(name, "_", "-")); err != nil {
			t.Fatal(err)
		}
	}
	c, err := s.DB.AIOConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c.IGDBClientIDSecret, c.IGDBSecret = "igdb_client_fixture", "igdb_fixture"
	if err = s.SaveConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	setRetryPolicy(t, ctx, s, map[string]int{"request_attempts": 1})
	return f
}

func setRetryPolicy(t *testing.T, ctx context.Context, s *Service, values map[string]int) {
	t.Helper()
	policy, err := s.DB.Runtime.RuntimeSection(ctx, "metadata_retries")
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range values {
		policy.Values[key] = value
	}
	if err = s.DB.Runtime.UpdateRuntimeSection(ctx, "metadata_retries", policy); err != nil {
		t.Fatal(err)
	}
}

func softwareActivity(t *testing.T, ctx context.Context, conn *pgx.Conn) string {
	t.Helper()
	var kind string
	if err := conn.QueryRow(ctx, `SELECT kind FROM aiosources.activity_logs WHERE kind LIKE 'software.%' ORDER BY id DESC LIMIT 1`).Scan(&kind); err != nil {
		t.Fatal(err)
	}
	return kind
}

func TestUnavailableIconIndexesDoNotBlockSoftware(t *testing.T) {
	for _, failing := range []struct {
		path   string
		status int
		icons  int64
	}{
		{"/caskflow", http.StatusNotFound, 2}, {"/cache/source.msix", http.StatusServiceUnavailable, 2},
		{"/wikidata/query", http.StatusTooManyRequests, 2}, {"/commons/api", http.StatusServiceUnavailable, 2}, {"/wikidata/api", http.StatusForbidden, 2},
	} {
		t.Run(failing.path, func(t *testing.T) {
			ctx, s, conn := testService(t)
			f := newCatalogFixture(t, ctx, s)
			f.fail(failing.path, failing.status)
			if err := s.Software.SyncSoftware(ctx, "manual"); err != nil {
				t.Fatal("an icon index blocked the software catalog", err)
			}
			status, err := s.DB.Metadata.Software.SoftwareStatus(ctx)
			if err != nil || !status.Complete || status.NeedsFullImport || status.Works != 3 || status.Icons != failing.icons || status.Error != "" {
				t.Fatalf("software was not published without its icons: %+v %v", status, err)
			}
			if kind := softwareActivity(t, ctx, conn); kind != "software.icons_unavailable" {
				t.Fatal("the missing icon index was not reported", kind)
			}
			f.fail(failing.path, 0)
			if err := s.Software.SyncSoftware(ctx, "manual"); err != nil {
				t.Fatal(err)
			}
			status, err = s.DB.Metadata.Software.SoftwareStatus(ctx)
			if err != nil || status.Icons != 3 || f.count(failing.path) != 1 || f.count("/nvd/dump") != 1 || f.count("/winget") != 1 || f.count("/brew") != 1 {
				t.Fatalf("the returning index was not read alone: %+v %v %v", status, f.downloads, err)
			}
			if kind := softwareActivity(t, ctx, conn); kind != "software.sync_completed" {
				t.Fatal("the recovered index is still reported", kind)
			}
		})
	}
}

func TestWikidataIconsFollowTheirItems(t *testing.T) {
	ctx, s, conn := testService(t)
	f := newCatalogFixture(t, ctx, s)
	serve := func(items, images string) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.files["/wikidata/query"] = []byte(`{"results":{"bindings":[` + items + `]}}`)
		f.files["/commons/api"] = []byte(`{"query":{"pages":[` + images + `]}}`)
	}
	item := func(id, rank, file string) string {
		return fmt.Sprintf(`{"item":{"value":"http://www.wikidata.org/entity/%s"},"rank":{"value":"%s"},"file":{"value":"http://commons.wikimedia.org/wiki/Special:FilePath/%s"}}`, id, rank, file)
	}
	check := func(poster string, indexed int64, requests int, kind string) {
		t.Helper()
		if _, err := conn.Exec(ctx, `UPDATE aiosources.sw_sync_state SET wikidata_icons_synced_at=wikidata_icons_synced_at-interval '25 hours' WHERE singleton`); err != nil {
			t.Fatal(err)
		}
		if err := s.Software.SyncSoftware(ctx, "manual"); err != nil {
			t.Fatal(err)
		}
		var got string
		if err := conn.QueryRow(ctx, `SELECT poster_path FROM aiosources.aio_works WHERE software_key='cpe:a:example:pixelweave'`).Scan(&got); err != nil || got != poster {
			t.Fatalf("poster = %q, want %q (%v)", got, poster, err)
		}
		status, err := s.DB.Metadata.Software.SoftwareStatus(ctx)
		if err != nil || status.WikidataIconsIndexed != indexed || f.count("/commons/api") != requests {
			t.Fatalf("unexpected icons after %d image requests: %+v %v", f.count("/commons/api"), status, err)
		}
		if got := softwareActivity(t, ctx, conn); got != kind {
			t.Fatal("unexpected activity", got)
		}
	}

	// The logo is preferred only when the icon cannot be used.
	banner, icon := syntheticCommonsImage("Banner.svg", 400, 100, "false"), syntheticCommonsImage("Pixelweave icon.svg", 48, 48, "false")
	both := item("Q1", "2", "Banner.svg") + "," + item("Q1", "3", "Pixelweave%20icon.svg") + "," + item("Q2", "3", "Credited.svg")
	serve(both, banner+","+icon+","+syntheticCommonsImage("Credited.svg", 48, 48, "true"))
	check(syntheticWikidataIcon, 1, 1, "software.sync_completed")
	check(syntheticWikidataIcon, 1, 1, "software.sync_completed")

	// A refused answer has a success status too. The known icon is kept.
	serve(item("Q1", "3", "Pixelweave%20icon.svg"), icon)
	f.mu.Lock()
	names := f.files["/wikidata/api"]
	f.files["/wikidata/api"] = []byte(`{"error":{"code":"readonly"}}`)
	f.mu.Unlock()
	check(syntheticWikidataIcon, 1, 2, "software.icons_unavailable")
	f.mu.Lock()
	f.files["/wikidata/api"] = names
	f.mu.Unlock()
	check(syntheticWikidataIcon, 1, 3, "software.sync_completed")

	// The new image of the item asks for a credit, then the item disappears.
	serve(item("Q1", "2", "Credited.svg"), syntheticCommonsImage("Credited.svg", 48, 48, "true"))
	check("", 0, 4, "software.sync_completed")
	serve(item("Q1", "2", "Pixelweave%20icon.svg"), icon)
	check(syntheticWikidataIcon, 1, 5, "software.sync_completed")
	serve(item("Q3", "2", "Banner.svg"), banner)
	check("", 0, 6, "software.sync_completed")
}

func TestSoftwareFailureOnlyRepeatsTheMissingSource(t *testing.T) {
	ctx, s, _ := testService(t)
	f := newCatalogFixture(t, ctx, s)
	f.fail("/brew", http.StatusBadGateway)
	for range 3 {
		if err := s.Software.SyncSoftware(ctx, "manual"); err == nil {
			t.Fatal("the unavailable source was ignored")
		}
	}
	status, err := s.DB.Metadata.Software.SoftwareStatus(ctx)
	if err != nil || status.Complete || !status.NeedsFullImport || status.Works != 0 {
		t.Fatalf("an incomplete catalog was published: %+v %v", status, err)
	}
	f.fail("/brew", 0)
	if err := s.Software.SyncSoftware(ctx, "manual"); err != nil {
		t.Fatal(err)
	}
	status, err = s.DB.Metadata.Software.SoftwareStatus(ctx)
	if err != nil || !status.Complete || status.NeedsFullImport || status.Works != 3 {
		t.Fatalf("the finished sources were lost: %+v %v", status, err)
	}
	for _, path := range []string{"/nvd/dump", "/winget", "/brew"} {
		if f.count(path) != 1 {
			t.Fatalf("%s was downloaded %d times", path, f.count(path))
		}
	}
}

func TestCatalogRequestsFollowTheRetrySettings(t *testing.T) {
	ctx, s, _ := testService(t)
	f := newCatalogFixture(t, ctx, s)
	setRetryPolicy(t, ctx, s, map[string]int{"request_attempts": 2, "request_retry_seconds": 1})
	f.fail("/fullexport/LATEST", http.StatusBadGateway)
	if err := s.Music.SyncMusic(ctx, "manual"); err == nil {
		t.Fatal("the unavailable export was ignored")
	}
	if f.requests != 2 {
		t.Fatal("the export was not requested as often as the settings allow", f.requests)
	}
}

func TestSilentArchivesFollowTheRetrySettings(t *testing.T) {
	ctx, s, _ := testService(t)
	f := newCatalogFixture(t, ctx, s)
	setRetryPolicy(t, ctx, s, map[string]int{"request_attempts": 2, "request_retry_seconds": 1})
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts++; attempts == 1 {
			<-r.Context().Done()
			return
		}
		_, _ = w.Write(f.files["/brew"])
	}))
	defer server.Close()
	s.Software.SoftwareHTTP = &http.Client{Timeout: 200 * time.Millisecond}
	request := s.Software.softwareRequest("software_homebrew", "Homebrew Cask", server.URL)
	request.archive = true
	res, err := s.Software.openCatalog(ctx, nil, request)
	if err != nil {
		t.Fatal("a server that stayed silent once was not asked again", err)
	}
	defer res.close()
	if body, err := io.ReadAll(res.body); err != nil || !bytes.Equal(body, f.files["/brew"]) {
		t.Fatal("the second answer was cut", len(body), err)
	}
}

func TestCatalogFailuresUseTheSharedRetrySettings(t *testing.T) {
	ctx, s, conn := testService(t)
	f := newCatalogFixture(t, ctx, s)
	setRetryPolicy(t, ctx, s, map[string]int{"sync_retry_seconds": 120, "sync_retry_max_seconds": 300})
	c, err := s.DB.AIOConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, catalog := range []struct {
		name, table, path string
		sync              func(context.Context, string) error
		next              func() (time.Time, error)
	}{
		{"games", "igdb_state", "/games/count", s.Games.SyncGames, func() (time.Time, error) {
			state, err := s.DB.Metadata.Games.GameStatus(ctx)
			return NextGameUpdate(state, c.IGDBMinutes, time.Now()), err
		}},
		{"software", "sw_sync_state", "/nvd/meta", s.Software.SyncSoftware, func() (time.Time, error) {
			return s.DB.Metadata.Software.NextSoftwareUpdate(ctx, c.SoftwareMinutes)
		}},
		{"music", "mb_state", "/fullexport/LATEST", s.Music.SyncMusic, func() (time.Time, error) {
			return s.DB.Metadata.Music.NextMusicUpdate(ctx, c.MusicBrainzMinutes, false)
		}},
	} {
		t.Run(catalog.name, func(t *testing.T) {
			// A published catalog retries on the same clock as a first import.
			if _, err := conn.Exec(ctx, `UPDATE aiosources.`+catalog.table+` SET complete=TRUE,last_sync=now()`); err != nil {
				t.Fatal(err)
			}
			f.fail(catalog.path, http.StatusBadGateway)
			for attempt := 1; attempt <= 2; attempt++ {
				if err := catalog.sync(ctx, "manual"); err == nil {
					t.Fatal("the provider failure was ignored")
				}
				next, err := catalog.next()
				if wait := time.Until(next); err != nil || wait < time.Duration(attempt*120-10)*time.Second || wait > time.Duration(attempt*120+1)*time.Second {
					t.Fatal("the update ignored the common retry policy", attempt, wait, err)
				}
			}
			f.mu.Lock()
			f.failures[catalog.path], f.retryAfter = http.StatusTooManyRequests, "3600"
			f.mu.Unlock()
			if err := catalog.sync(ctx, "manual"); err == nil {
				t.Fatal("the provider wait was ignored")
			}
			f.mu.Lock()
			before := f.requests
			f.mu.Unlock()
			if err := catalog.sync(ctx, "manual"); err == nil || !strings.Contains(err.Error(), "requested a waiting period") {
				t.Fatal("a manual update bypassed the provider wait", err)
			}
			if f.requests != before {
				t.Fatal("a refused update still called the provider")
			}
			var failures int
			next, nextErr := catalog.next()
			if err := conn.QueryRow(ctx, `SELECT sync_failures FROM aiosources.`+catalog.table).Scan(&failures); err != nil || nextErr != nil || failures != 3 || time.Until(next) < 59*time.Minute {
				t.Fatal("the provider wait was lost or a refused update was counted", failures, next, err, nextErr)
			}
			f.mu.Lock()
			f.retryAfter = ""
			f.mu.Unlock()
		})
	}
}

func TestAnUnknownNVDKeyIsReportedAndTheArchiveIsUsed(t *testing.T) {
	ctx, s, conn := testService(t)
	f := newCatalogFixture(t, ctx, s)
	if err := s.Software.SyncSoftware(ctx, "manual"); err != nil {
		t.Fatal(err)
	}
	f.fail("/nvd/api", http.StatusNotFound)
	for _, step := range []struct {
		secret, activity string
		downloads        int
	}{{"", "software.sync_completed", 2}, {"igdb_fixture", "software.nvd_key_unrecognized", 3}} {
		c, err := s.DB.AIOConfig(ctx)
		if err != nil {
			t.Fatal(err)
		}
		c.SoftwareNVDSecret = step.secret
		if err = s.SaveConfig(ctx, c); err != nil {
			t.Fatal(err)
		}
		if _, err = conn.Exec(ctx, `UPDATE aiosources.sw_sync_state SET nvd_changes_through=now()-interval '1 day'`); err != nil {
			t.Fatal(err)
		}
		if err = s.Software.SyncSoftware(ctx, "manual"); err != nil {
			t.Fatal("a missing change list blocked the software catalog", err)
		}
		if kind := softwareActivity(t, ctx, conn); kind != step.activity || f.count("/nvd/dump") != step.downloads {
			t.Fatal("unexpected report or number of archive downloads", step, kind, f.count("/nvd/dump"))
		}
	}
}

func TestSkippedRecordsAreReportedOnce(t *testing.T) {
	ctx, s, conn := testService(t)
	f := newCatalogFixture(t, ctx, s)
	f.mu.Lock()
	f.files["/caskflow"] = []byte(`{"version":1,"hashes":{"synthetic-paint":"` + strings.Repeat("a", 40) + `","../unusable":"` + strings.Repeat("a", 40) + `"}}`)
	f.mu.Unlock()
	for _, want := range []string{"software.records_skipped", "software.sync_completed", "software.sync_completed"} {
		if err := s.Software.SyncSoftware(ctx, "manual"); err != nil {
			t.Fatal(err)
		}
		if kind := softwareActivity(t, ctx, conn); kind != want {
			t.Fatalf("got %s, want %s", kind, want)
		}
	}
}

func TestUnreadableSoftwareRecordsAreCounted(t *testing.T) {
	ctx, s, _ := testService(t)
	f := newCatalogFixture(t, ctx, s)
	winget, _ := buildSoftwareTarGz(t, map[string]string{
		"winget-pkgs-master/manifests/e/Example/Notes/1.0/Example.Notes.locale.en-US.yaml": "PackageIdentifier: Example.Notes\nPackageVersion: 1.0\nPackageLocale: en-US\nPublisher: Example\nPackageName: Synthetic Notes\nManifestType: defaultLocale\n",
		"winget-pkgs-master/manifests/e/Example/Broken/1.0/Example.Broken.yaml":            "PackageIdentifier: [unreadable\n",
	})
	f.mu.Lock()
	f.files["/winget"] = winget
	f.files["/brew"] = []byte(`[{"token":"synthetic-paint","name":["Synthetic Paint"],"version":"2.0"},{"token":"not a token","name":["Unusable"]},{"token":"retired","disabled":true}]`)
	f.mu.Unlock()
	if err := s.Software.SyncSoftware(ctx, "manual"); err != nil {
		t.Fatal(err)
	}
	if status, err := s.DB.Metadata.Software.SoftwareStatus(ctx); err != nil || status.Skipped != 2 {
		t.Fatalf("got %d skipped records, want 2: %v", status.Skipped, err)
	}
}

func TestGameUpdatesAppearInTheActivityLog(t *testing.T) {
	ctx, s, conn := testService(t)
	f := newCatalogFixture(t, ctx, s)
	last := func() (level, kind, message string) {
		t.Helper()
		if err := conn.QueryRow(ctx, `SELECT level,kind,message FROM aiosources.activity_logs WHERE service='igdb' ORDER BY id DESC LIMIT 1`).Scan(&level, &kind, &message); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(message, "synthetic") {
			t.Fatal("a credential entered the activity log", message)
		}
		return level, kind, message
	}
	if err := s.Games.SyncGames(ctx, "manual"); err != nil {
		t.Fatal(err)
	}
	if level, kind, message := last(); level != "info" || kind != "igdb.sync_completed" {
		t.Fatal("the completed update was not recorded", level, kind, message)
	}
	s.Games.gameToken = igdbToken{}
	f.fail("/token", http.StatusBadRequest)
	if err := s.Games.SyncGames(ctx, "manual"); err == nil {
		t.Fatal("rejected credentials were ignored")
	}
	if level, kind, message := last(); level != "error" || kind != "igdb.sync_failed" || !strings.Contains(message, "Check the Twitch client ID") {
		t.Fatal("rejected credentials were not reported", level, kind, message)
	}
	cancelled, cancel := context.WithCancel(ctx)
	f.mu.Lock()
	f.failures = map[string]int{}
	f.onRequest = cancel
	f.mu.Unlock()
	if err := s.Games.SyncGames(cancelled, "manual"); err == nil {
		t.Fatal("the stopped update continued")
	}
	if level, kind, message := last(); level != "warn" || kind != "igdb.sync_interrupted" {
		t.Fatal("the interruption was not recorded", level, kind, message)
	}
}

// Two installations can share a database while one of them imports for hours.
func TestAutomationWaitsWhileAnotherInstanceUpdates(t *testing.T) {
	ctx, s, _ := testService(t)
	for _, job := range []struct {
		kind jobKind
		lock string
		run  func(context.Context) error
	}{
		{jobBooks, "openlibrary", func(ctx context.Context) error { return s.Books.SyncBooks(ctx, "manual") }},
		{jobGames, "igdb", func(ctx context.Context) error { return s.Games.SyncGames(ctx, "manual") }},
		{jobSoftware, "software", func(ctx context.Context) error { return s.Software.SyncSoftware(ctx, "manual") }},
		{jobMusic, "musicbrainz", func(ctx context.Context) error { return s.Music.SyncMusic(ctx, "manual") }},
	} {
		release, locked, err := s.DB.AIOLock(ctx, job.lock)
		if err != nil || !locked {
			t.Fatal("the update lock is unavailable", err)
		}
		result := make(chan error, 1)
		if err = s.startJob(job.kind, func(ctx context.Context) error {
			err := job.run(ctx)
			result <- err
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if err = <-result; !errors.Is(err, model.ErrBusy) {
			t.Fatal("the update ran beside another one", err)
		}
		for s.jobRunning(job.kind) {
			time.Sleep(time.Millisecond)
		}
		select {
		case <-s.automationWake:
			t.Fatal("a refused update started the automation again at once", job.lock)
		default:
		}
		release()
	}
}
