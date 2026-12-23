package aiosources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/providers"
	"github.com/theo-bnts/aiosources/internal/vault"
)

func visitorSourceRegistry(t *testing.T, s *Service) string {
	t.Helper()
	directory := t.TempDir()
	registry, err := providers.New(directory, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	s.sources = registry
	c, err := s.DB.AIOConfig(s.ctx)
	if err != nil {
		t.Fatal(err)
	}
	c.Trackers = map[string]model.AIOTracker{}
	for id, name := range map[string]string{"private-one": "Example Library", "private-two": "Another Library", "public-one": "Public Library", "unspecified": "Unspecified Library"} {
		raw, _ := json.Marshal(map[string]any{"version": 1, "id": id, "name": name, "adapter": "http_json", "url": "https://source.example.invalid/administrator-source-endpoint", "enabled": false, "auth": map[string]string{"type": "bearer", "secret_ref": "administrator_source_secret"}})
		if doc, err := registry.Save(id, string(raw), ""); err != nil {
			t.Fatal(err, doc.Issues)
		}
		if id != "unspecified" {
			c.Trackers[id] = model.AIOTracker{Private: id != "public-one", AnnounceSecret: "admin_announce"}
		}
	}
	// An invalid rotated admin value would make any accidental vault resolution
	// fail. Public setup and playback must not attempt to read it at all.
	if err := s.Vault.Put(s.ctx, "admin_announce", "administrator-announce-never-resolve"); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.SetAIOConfig(s.ctx, c); err != nil {
		t.Fatal(err)
	}
	return directory
}

func TestInvalidSourceDefinitionCannotAuthorizeVisitorDownloads(t *testing.T) {
	ctx, s, conn := testService(t)
	directory := visitorSourceRegistry(t, s)
	hash := strings.Repeat("f", 40)
	seedMovie(t, ctx, s, conn, "private-one", "one", hash)
	access, _ := s.DB.PublicAccess(ctx)
	access.Enabled = true
	if err := s.DB.SetPublicAccess(ctx, access); err != nil {
		t.Fatal(err)
	}
	access, _ = s.DB.PublicAccess(ctx)
	visitor := &PublicInstallation{Generation: access.Generation, Services: map[string]string{"alldebrid": "visitor-invalid-definition-key"},
		Announces: map[string]string{"private-one": "https://announce.example.invalid/visitor-invalid-definition-passkey/announce"}}
	invalid := `{"version":1,"id":"private-one","name":"Example Library","adapter":"unsupported","url":"https://source.example.invalid/api"}`
	if err := os.WriteFile(filepath.Join(directory, "private-one.json"), []byte(invalid), 0600); err != nil {
		t.Fatal(err)
	}
	if sources, err := s.Access.PublicPrivateSources(ctx); err != nil || len(sources) != 2 || sources[0].ID != "private-two" || sources[1].ID != "unspecified" {
		t.Fatal("invalid definition still offered a visitor announce field", err)
	}
	var validations atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v4/user":
			validations.Add(1)
			fmt.Fprint(w, `{"status":"success","data":{"user":{"isPremium":true}}}`)
		case "/v4.1/magnet/status":
			fmt.Fprint(w, `{"status":"success","data":{"magnets":[]}}`)
		case "/v4/magnet/upload":
			fmt.Fprintf(w, `{"status":"success","data":{"magnets":[{"id":1,"hash":%q,"ready":false}]}}`, hash)
		case "/v4/magnet/delete":
			fmt.Fprint(w, `{"status":"success","data":{"message":"Deleted"}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()
	s.Providers.ADBase = upstream.URL
	if _, err := s.Access.CreatePublicInstallation(ctx, "https://public.example", visitor.Services, visitor.Announces); !errors.Is(err, model.ErrInvalid) || validations.Load() != 0 {
		t.Fatal("invalid definition authorized a new visitor announce or contacted its service", err)
	}
	generation, _ := s.DB.Availability.AIOCacheGeneration(ctx)
	if err := s.DB.Availability.SaveSharedAvailability(ctx, "alldebrid", model.AIOAvailability{Generation: generation, Hash: hash, Cached: true,
		CheckedAt: time.Now(), Files: []model.AIOFile{{Path: "Example.Movie.2021.mp4", Size: 100}}}); err != nil {
		t.Fatal(err)
	}
	if streams, err := s.Player.PublicStreams(ctx, "https://public.example", "encrypted", "movie", "tt1234567", visitor); err != nil || len(streams) != 1 {
		t.Fatal("invalid definition unnecessarily prevented cached playback", err)
	}
	if err := s.DB.Availability.ForgetSharedAvailability(ctx, "alldebrid", hash, time.Now()); err != nil {
		t.Fatal(err)
	}
	if streams, err := s.Player.PublicStreams(ctx, "https://public.example", "encrypted", "movie", "tt1234567", visitor); err != nil || len(streams) != 0 {
		t.Fatal("previously supplied announce bypassed the now invalid definition", err)
	}
}

func assertNoVisitorData(t *testing.T, ctx context.Context, conn *pgx.Conn, private ...string) {
	t.Helper()
	for _, table := range []string{"settings", "secrets", "aio_public_access", "stremio_requests", "operation_runs", "operation_events", "operation_downloads", "aio_availability", "aio_shared_availability", "aio_resources", "aio_cleanup", "activity_logs"} {
		rows, err := conn.Query(ctx, `SELECT row_to_json(t)::text FROM aiosources.`+table+` t`)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var row string
			if err := rows.Scan(&row); err != nil {
				t.Fatal(err)
			}
			for _, value := range private {
				if strings.Contains(row, value) {
					t.Fatalf("visitor data persisted in %s", table)
				}
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		rows.Close()
	}
}

func TestVisitorAnnouncesAreOptInScopedEncryptedAndNeverStored(t *testing.T) {
	ctx, s, conn := testService(t)
	visitorSourceRegistry(t, s)
	const key = "visitor-announce-service-key"
	const announce = "https://announce.example.invalid/visitor-passkey/announce?token=own&mode=private"
	access, _ := s.DB.PublicAccess(ctx)
	access.Enabled = true
	if err := s.DB.SetPublicAccess(ctx, access); err != nil {
		t.Fatal(err)
	}
	if list, err := s.Access.PublicPrivateSources(ctx); err != nil || len(list) != 3 {
		t.Fatal("private source names are unavailable", err)
	}
	var calls atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, `{"success":true,"data":{"id":42}}`)
	}))
	defer upstream.Close()
	s.Providers.TBBase = upstream.URL
	keys := map[string]string{"torbox": key}
	access, _ = s.DB.PublicAccess(ctx)
	if err := s.DB.SetPublicAccess(ctx, access); err != nil {
		t.Fatal(err)
	}
	list, err := s.Access.PublicPrivateSources(ctx)
	if err != nil || len(list) != 3 || list[0].Name != "Another Library" || list[1].Name != "Example Library" || list[2].ID != "unspecified" {
		t.Fatal("source consent list lost names, ordering or privacy classification", list, err)
	}
	encoded, _ := json.Marshal(list)
	if strings.Contains(string(encoded), "admin") || strings.Contains(string(encoded), "https") || strings.Contains(string(encoded), "secret") {
		t.Fatal("public source list contains definition or credential data")
	}
	for _, input := range []map[string]string{{"unknown": announce}, {"public-one": announce}, {"private-one": ""}, {"private-one": "https://user:secret@example.invalid/announce"}, {"private-one": "https://example.invalid/announce#private"}, {"private-one": "file:///private"}, {"private-one": "https://example.invalid/bad\nvalue"}} {
		if _, err := s.Access.CreatePublicInstallation(ctx, "https://public.example", keys, input); !errors.Is(err, model.ErrInvalid) || calls.Load() != 0 || strings.Contains(err.Error(), "private-passkey") {
			t.Fatal("invalid or unauthorized announcement accepted or contacted a provider", err)
		}
	}
	configuration, err := s.Access.CreatePublicInstallation(ctx, "https://public.example", keys, map[string]string{"private-one": announce})
	if err != nil || strings.Contains(configuration, "visitor") || strings.Contains(configuration, announce) {
		t.Fatal("installation failed or exposed visitor credentials", err)
	}
	visitor, err := s.Access.OpenPublicInstallation(ctx, "https://public.example", configuration)
	if err != nil || visitor.Announces["private-one"] != announce {
		t.Fatal("encrypted announcement did not round-trip", err)
	}
	restartedVault, err := vault.New(ctx, s.DB, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	restarted := &installations{serviceRuntime: &serviceRuntime{DB: s.DB, Vault: restartedVault}}
	if _, err := restarted.OpenPublicInstallation(ctx, "https://public.example", configuration); err != nil {
		t.Fatal("restart discarded stateless visitor configuration", err)
	}
	if _, err := s.Access.OpenPublicInstallation(ctx, "https://other.example", configuration); !errors.Is(err, outbound.ErrAuth) {
		t.Fatal("announcement link accepted on a different origin")
	}
	longAnnounce := "https://announce.example.invalid/announce?key=" + strings.Repeat("p", 2450)
	longLink, err := s.Access.CreatePublicInstallation(ctx, "https://public.example", map[string]string{"torbox": strings.Repeat("k", 512)}, map[string]string{"private-one": longAnnounce})
	if err != nil || len(longLink) <= 4096 || len(longLink) > MaxPublicInstallationSize {
		t.Fatal("bounded multi-credential links still hit the old key-only size limit", err)
	}
	if decoded, err := s.Access.OpenPublicInstallation(ctx, "https://public.example", longLink); err != nil || decoded.Announces["private-one"] != longAnnounce {
		t.Fatal("valid larger encrypted link cannot be used", err)
	}
	if _, err := s.Access.OpenPublicInstallation(ctx, "https://public.example", strings.Repeat("a", MaxPublicInstallationSize+1)); !errors.Is(err, outbound.ErrAuth) {
		t.Fatal("oversized encrypted configuration was accepted")
	}
	assertNoVisitorData(t, ctx, conn, key, announce, "visitor-passkey", configuration)
}

func TestVisitorUncachedPlaybackUsesOnlyOwnAnnounceAndLivePermission(t *testing.T) {
	for _, service := range []string{"alldebrid", "torbox"} {
		t.Run(service, func(t *testing.T) {
			ctx, s, conn := testService(t)
			visitorSourceRegistry(t, s)
			hash, otherHash := strings.Repeat("a", 40), strings.Repeat("b", 40)
			seedMovie(t, ctx, s, conn, "private-one", "1", hash)
			seedMovie(t, ctx, s, conn, "private-two", "2", otherHash)
			const key = "visitor-service-secret"
			const own = "https://announce.example.invalid/visitor-own-passkey/announce?token=own&mode=private"
			var ready, expectAnnounce atomic.Bool
			expectAnnounce.Store(true)
			var adds, deletes atomic.Int64
			var probes, probeDeletes atomic.Int64
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer "+key {
					t.Error("administrator service credential used for visitor")
					w.WriteHeader(401)
					return
				}
				checkMagnet := func(value string) {
					q, err := url.ParseQuery(strings.TrimPrefix(value, "magnet:?"))
					want := ""
					if expectAnnounce.Load() {
						want = own
					}
					if err != nil || q.Get("xt") != "urn:btih:"+hash || q.Get("tr") != want || strings.Contains(value, "administrator") {
						t.Error("wrong announce or hash sent to visitor account")
					}
				}
				switch r.URL.Path {
				case "/user/me":
					fmt.Fprint(w, `{"success":true,"data":{"id":42}}`)
				case "/v4/user":
					fmt.Fprint(w, `{"status":"success","data":{"user":{"isPremium":true}}}`)
				case "/v4.1/magnet/status":
					fmt.Fprint(w, `{"status":"success","data":{"magnets":[]}}`)
				case "/v4/magnet/upload":
					_ = r.ParseForm()
					if value := r.Form.Get("magnets[]"); value == hash || value == otherHash {
						probes.Add(1)
						fmt.Fprintf(w, `{"status":"success","data":{"magnets":[{"id":88,"hash":"%s","ready":false}]}}`, value)
						return
					}
					checkMagnet(r.Form.Get("magnets[]"))
					adds.Add(1)
					fmt.Fprintf(w, `{"status":"success","data":{"magnets":[{"id":77,"hash":"%s","ready":%t}]}}`, hash, ready.Load())
				case "/v4/magnet/files":
					fmt.Fprint(w, `{"status":"success","data":{"magnets":[{"id":77,"files":[{"n":"Example.Movie.2021.mp4","s":100,"l":"https://provider.example/visitor-file"}]}]}}`)
				case "/v4/link/unlock":
					fmt.Fprint(w, `{"status":"success","data":{"link":"https://video.example/visitor-download"}}`)
				case "/v4/magnet/delete":
					_ = r.ParseForm()
					if r.Form.Get("id") == "88" {
						probeDeletes.Add(1)
					} else {
						deletes.Add(1)
					}
					fmt.Fprint(w, `{"status":"success","data":{"message":"deleted"}}`)
				case "/torrents/createtorrent":
					_ = r.ParseMultipartForm(1 << 20)
					checkMagnet(r.FormValue("magnet"))
					if (r.FormValue("add_only_if_cached") == "true") == expectAnnounce.Load() {
						t.Error("TorBox cached-only policy does not match the selected path")
					}
					adds.Add(1)
					fmt.Fprintf(w, `{"success":true,"data":{"torrent_id":7,"hash":"%s"}}`, hash)
				case "/torrents/mylist":
					fmt.Fprintf(w, `{"success":true,"data":{"hash":"%s","download_finished":%t,"download_present":%t,"files":[{"id":3,"name":"Example.Movie.2021.mp4","size":100}]}}`, hash, ready.Load(), ready.Load())
				case "/torrents/requestdl":
					fmt.Fprint(w, `{"success":true,"data":"https://video.example/visitor-download"}`)
				case "/torrents/checkcached":
					if ready.Load() {
						fmt.Fprintf(w, `{"success":true,"data":{"%s":{"hash":"%s","name":"Example Movie","size":100,"files":[{"id":93,"name":"Example.Movie.2021.mp4","size":100}]}}}`, hash, hash)
					} else {
						fmt.Fprint(w, `{"success":true,"data":{}}`)
					}
				default:
					t.Errorf("unexpected provider operation: %s", r.URL.Path)
				}
			}))
			defer upstream.Close()
			s.Providers.ADBase, s.Providers.TBBase = upstream.URL, upstream.URL
			access, _ := s.DB.PublicAccess(ctx)
			access.Enabled = true
			if err := s.DB.SetPublicAccess(ctx, access); err != nil {
				t.Fatal(err)
			}
			configuration, err := s.Access.CreatePublicInstallation(ctx, "https://public.example", map[string]string{service: key}, map[string]string{"private-one": own})
			if err != nil {
				t.Fatal(err)
			}
			visitor, err := s.Access.OpenPublicInstallation(ctx, "https://public.example", configuration)
			if err != nil {
				t.Fatal(err)
			}
			streams, err := s.Player.PublicStreams(ctx, "https://public.example", configuration, "movie", "tt1234567", visitor)
			if err != nil || len(streams) != 1 || streams[0].Hints.Indexer != "Example Library" || streams[0].InfoHash != "" || len(streams[0].Sources) != 0 || (streams[0].Hints.Cached != nil && *streams[0].Hints.Cached) {
				t.Fatal("own announce did not unlock only its uncached source safely", streams, err)
			}
			if service == "alldebrid" && (probes.Load() != 2 || probeDeletes.Load() != 2) {
				t.Fatal("listing did not clean its bare-hash probes separately from requested downloads", probes.Load(), probeDeletes.Load())
			}
			encoded, _ := json.Marshal(streams)
			if strings.Contains(string(encoded), own) || strings.Contains(string(encoded), "visitor-own-passkey") || strings.Contains(string(encoded), "administrator") {
				t.Fatal("stream response exposed private announcement data")
			}
			locator := strings.Split(strings.TrimPrefix(streams[0].URL, "https://public.example"), "/")[6]
			play := func() (string, error) {
				return s.Player.TracePlayback(ctx, "public", service, "movie", "tt1234567", func(ctx context.Context) (string, error) {
					return s.Player.PublicPlaybackSource(ctx, locator, service, "movie", "tt1234567", visitor)
				})
			}
			if _, err := play(); !errors.Is(err, debrid.ErrPending) || adds.Load() != 1 || deletes.Load() != 0 {
				t.Fatal("intentional visitor download was not started or was deleted", err)
			}
			visitor.Preferences.CachedOnly = false
			ready.Store(true)
			if link, err := play(); err != nil || link != "https://video.example/visitor-download" {
				t.Fatal("visitor download did not become playable", err)
			}
			cache, err := s.DB.Availability.SharedAvailability(ctx, service, []string{hash}, time.Now().Add(-time.Hour))
			if err != nil || len(cache) != 1 || !cache[0].Cached || len(cache[0].Files) != 1 || cache[0].Files[0].ID != 0 || cache[0].Files[0].Link != "" {
				t.Fatal("verified playback failed to populate the safe shared cache", cache, err)
			}
			access, _ = s.DB.PublicAccess(ctx)
			if err := s.DB.SetPublicAccess(ctx, access); err != nil {
				t.Fatal(err)
			}
			visitor.Preferences.CachedOnly = true
			expectAnnounce.Store(false)
			if _, err := play(); err != nil {
				t.Fatal("cached playback required or sent the visitor announce", err)
			}
			assertNoVisitorData(t, ctx, conn, key, own, "visitor-own-passkey", configuration, "visitor-download", "visitor-file")
		})
	}
}

func TestVisitorInstallationRejectsPermissionWithdrawnDuringValidation(t *testing.T) {
	ctx, s, _ := testService(t)
	visitorSourceRegistry(t, s)
	access, _ := s.DB.PublicAccess(ctx)
	access.Enabled = true
	if err := s.DB.SetPublicAccess(ctx, access); err != nil {
		t.Fatal(err)
	}
	entered, resume := make(chan struct{}), make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-resume
		fmt.Fprint(w, `{"success":true,"data":{"id":42}}`)
	}))
	defer upstream.Close()
	s.Providers.TBBase = upstream.URL
	result := make(chan error, 1)
	go func() {
		_, err := s.Access.CreatePublicInstallation(ctx, "https://public.example", map[string]string{"torbox": "visitor-validation-key"}, map[string]string{"private-one": "https://announce.example.invalid/visitor/announce"})
		result <- err
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("provider validation did not start")
	}
	access, _ = s.DB.PublicAccess(ctx)
	access.StremioEnabled = false
	err := s.DB.SetPublicAccess(ctx, access)
	close(resume)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-result; !errors.Is(err, model.ErrNotFound) {
		t.Fatal("late installation bypassed withdrawn permission", err)
	}
}

func TestVisitorAnnounceSeasonPacksNeverInventCachedEpisodeAvailability(t *testing.T) {
	ctx, s, conn := testService(t)
	visitorSourceRegistry(t, s)
	hash := strings.Repeat("e", 40)
	work := model.AIOWork{Type: "tv", TMDB: "101", IMDb: "tt1234567", Titles: []string{"Example Serial"}, Years: []int{2020}, SeasonYears: map[int]int{2: 2020}}
	if err := s.DB.Metadata.Videos.SaveAIOWork(ctx, work, []string{"example serial"}); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('private-one','pack',jsonb_build_object('title','Example.Serial.S02.COMPLETE.2020','imdb_id','tt1234567','info_hash',$1::text,'season',2))`, hash); err != nil {
		t.Fatal(err)
	}
	if err := s.Identification.Match(ctx); err != nil {
		t.Fatal(err)
	}
	access, _ := s.DB.PublicAccess(ctx)
	access.Enabled = true
	if err := s.DB.SetPublicAccess(ctx, access); err != nil {
		t.Fatal(err)
	}
	access, _ = s.DB.PublicAccess(ctx)
	s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected live provider request: %s", r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	})
	visitor := &PublicInstallation{
		Generation:  access.Generation,
		Preferences: model.StreamPreferences{SkipCacheCheck: true},
		Services:    map[string]string{"alldebrid": "visitor-service-key"},
		Announces:   map[string]string{"private-one": "udp://announce.example.invalid:6969/visitor/announce"},
	}
	streams, err := s.Player.PublicStreams(ctx, "https://public.example", "encrypted", "series", "tt1234567:2:4", visitor)
	if err != nil || len(streams) != 1 || streams[0].Hints.Cached != nil || streams[0].InfoHash != "" {
		t.Fatal("uncached season pack was lost or presented as verified cached", err)
	}
	generation, _ := s.DB.Availability.AIOCacheGeneration(ctx)
	a := model.AIOAvailability{Hash: hash, Cached: true, CheckedAt: time.Now(), Generation: generation, Files: []model.AIOFile{{Path: "Example.Serial.S02E04.mp4", Size: 200}}}
	if err := s.DB.Availability.SaveSharedAvailability(ctx, "alldebrid", a); err != nil {
		t.Fatal(err)
	}
	streams, err = s.Player.PublicStreams(ctx, "https://public.example", "encrypted", "series", "tt1234567:2:5", visitor)
	if err != nil || len(streams) != 0 {
		t.Fatal("own announce bypassed an explicit missing-episode file list", err)
	}
	if _, err := s.Player.PublicPlayback(ctx, "alldebrid", "private-one", "pack", "series", "tt1234567:2:5", visitor); !errors.Is(err, debrid.ErrNoMatchingFile) {
		t.Fatal("old playback link bypassed the current missing-episode file list", err)
	}
	streams, err = s.Player.PublicStreams(ctx, "https://public.example", "encrypted", "series", "tt1234567:2:4", visitor)
	if err != nil || len(streams) != 1 || streams[0].Hints.Filename != a.Files[0].Path || streams[0].Hints.Cached == nil || !*streams[0].Hints.Cached {
		t.Fatal("known episode lost cache or filename hints", err)
	}
	a.Files, a.CheckedAt = nil, time.Now()
	if err := s.DB.Availability.SaveSharedAvailability(ctx, "alldebrid", a); err != nil {
		t.Fatal(err)
	}
	streams, err = s.Player.PublicStreams(ctx, "https://public.example", "encrypted", "series", "tt1234567:2:4", visitor)
	if err != nil || len(streams) != 1 || streams[0].Hints.Cached != nil {
		t.Fatal("missing file evidence was advertised as verified cached", err)
	}
	a.Files, a.CheckedAt = []model.AIOFile{{Path: "Example.Serial.S02E04.mp4", Size: 200}}, time.Now()
	if err := s.DB.Availability.SaveSharedAvailability(ctx, "alldebrid", a); err != nil {
		t.Fatal(err)
	}
	if err := s.sources.Close(); err != nil {
		t.Fatal(err)
	}
	if sources, err := s.Access.PublicPrivateSources(ctx); err != nil || len(sources) != 0 {
		t.Fatal("unreadable optional source list prevented the cached-only public homepage", err)
	}
	var validations atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		validations.Add(1)
		fmt.Fprint(w, `{"success":true,"data":{"id":42}}`)
	}))
	defer upstream.Close()
	s.Providers.TBBase = upstream.URL
	keys := map[string]string{"torbox": "visitor-cached-only-key"}
	if _, err := s.Access.CreatePublicInstallation(ctx, "https://public.example", keys, nil); err != nil || validations.Load() != 1 {
		t.Fatal("unreadable optional source list prevented cached-only installation", err)
	}
	if _, err := s.Access.CreatePublicInstallation(ctx, "https://public.example", keys, visitor.Announces); err == nil || validations.Load() != 1 {
		t.Fatal("unreadable source list allowed a supplied announce or contacted the provider")
	}
	streams, err = s.Player.PublicStreams(ctx, "https://public.example", "encrypted", "series", "tt1234567:2:4", visitor)
	if err != nil || len(streams) != 1 {
		t.Fatal("unreadable optional source list prevented cached playback", err)
	}
	if err := s.DB.Availability.ForgetSharedAvailability(ctx, "alldebrid", hash, time.Now()); err != nil {
		t.Fatal(err)
	}
	streams, err = s.Player.PublicStreams(ctx, "https://public.example", "encrypted", "series", "tt1234567:2:4", visitor)
	if err != nil || len(streams) != 0 {
		t.Fatal("unreadable source definition authorized uncached playback", err)
	}
}

func TestCompactImportsAndSourceResetPreservePublicPermissionAndSharedPlayback(t *testing.T) {
	ctx, s, conn := testService(t)
	visitorSourceRegistry(t, s)
	hash := strings.Repeat("c", 40)
	const key = "visitor-reset-service-key"
	const own = "https://announce.example.invalid/visitor-reset-passkey/announce"
	work := model.AIOWork{Type: "movie", TMDB: "101", IMDb: "tt1234567", Titles: []string{"Example Movie"}, Years: []int{2021}}
	if err := s.DB.Metadata.Videos.SaveAIOWork(ctx, work, []string{"example movie"}); err != nil {
		t.Fatal(err)
	}
	importRecord := func() {
		t.Helper()
		provider := model.Provider{ID: "private-one", Name: "Example Library", Adapter: "http_json"}
		run, err := s.DB.Runs.EnqueueRun(ctx, model.Run{ProviderID: provider.ID, Config: provider, Mode: model.ModeIncremental})
		if err != nil || run.Mode != model.ModeFull || !run.InitialFull || run.StorageMode != model.StorageCompact {
			t.Fatal("fresh compact import did not start from a new full baseline", err)
		}
		claimed, err := s.DB.ClaimNext(ctx)
		if err != nil || claimed == nil || claimed.ID != run.ID {
			t.Fatal("compact import could not be claimed", err)
		}
		fields := map[string]any{"title": "Example.Movie.2021.1080p.WEB-DL", "imdb_id": "tt1234567", "info_hash": hash,
			"description": "unused source detail", "attributes": map[string]any{"language": []string{"fra", "eng"}}}
		if _, err := s.DB.SavePage(ctx, *claimed, model.Page{Done: true, Items: []model.Record{{SourceID: "one", Fields: fields}}}, "completed"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.DB.FinishRun(ctx, run.ID, model.StatusSucceeded, "", ""); err != nil {
			t.Fatal(err)
		}
		if err := s.Identification.Match(ctx); err != nil {
			t.Fatal(err)
		}
	}
	importRecord()
	var adds atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			t.Error("public playback used another account after source reset")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/user/me":
			fmt.Fprint(w, `{"success":true,"data":{"id":42}}`)
		case "/torrents/createtorrent":
			_ = r.ParseMultipartForm(1 << 20)
			if r.FormValue("add_only_if_cached") != "true" || r.FormValue("magnet") != "magnet:?xt=urn:btih:"+hash {
				t.Error("retained public installation sent an announce for cached playback")
			}
			adds.Add(1)
			fmt.Fprintf(w, `{"success":true,"data":{"torrent_id":7,"hash":"%s"}}`, hash)
		case "/torrents/mylist":
			fmt.Fprintf(w, `{"success":true,"data":{"hash":"%s","download_finished":true,"download_present":true,"files":[{"id":3,"name":"Example.Movie.2021.mp4","size":100}]}}`, hash)
		case "/torrents/requestdl":
			fmt.Fprint(w, `{"success":true,"data":"https://video.example/reset-playback"}`)
		case "/torrents/checkcached":
			fmt.Fprintf(w, `{"success":true,"data":{"%s":{"hash":"%s","name":"Example Movie","size":100,"files":[{"id":99,"name":"Example.Movie.2021.mp4","size":100}]}}}`, hash, hash)
		default:
			t.Error("unexpected public provider operation")
		}
	}))
	defer upstream.Close()
	s.Providers.TBBase = upstream.URL
	access, _ := s.DB.PublicAccess(ctx)
	access.Enabled = true
	if err := s.DB.SetPublicAccess(ctx, access); err != nil {
		t.Fatal(err)
	}
	configuration, err := s.Access.CreatePublicInstallation(ctx, "https://public.example", map[string]string{"torbox": key}, map[string]string{"private-one": own})
	if err != nil {
		t.Fatal(err)
	}
	visitor, err := s.Access.OpenPublicInstallation(ctx, "https://public.example", configuration)
	if err != nil {
		t.Fatal(err)
	}
	streams, err := s.Player.PublicStreams(ctx, "https://public.example", configuration, "movie", "tt1234567", visitor)
	if err != nil || len(streams) != 1 || streams[0].InfoHash != "" || streams[0].Hints.Cached == nil || !*streams[0].Hints.Cached {
		t.Fatal("compact import lost matching or public cached playback", err)
	}
	settings, _ := s.DB.StorageOverview(ctx)
	if err := s.DB.ResetSourceData(ctx, settings.Settings.Revision); err != nil {
		t.Fatal(err)
	}
	visitor, err = s.Access.OpenPublicInstallation(ctx, "https://public.example", configuration)
	if err != nil || visitor.Announces["private-one"] != own {
		t.Fatal("source reset unexpectedly revoked public configuration", err)
	}
	if _, err := s.Player.PublicPlayback(ctx, "torbox", "private-one", "one", "movie", "tt1234567", visitor); !errors.Is(err, model.ErrNotFound) || adds.Load() != 0 {
		t.Fatal("old public playback could start a download after source reset", err)
	}
	importRecord()
	streams, err = s.Player.PublicStreams(ctx, "https://public.example", configuration, "movie", "tt1234567", visitor)
	if err != nil || len(streams) != 1 || streams[0].Hints.Cached == nil || !*streams[0].Hints.Cached {
		t.Fatal("reimport did not recover matching and retained shared availability", err)
	}
	if link, err := s.Player.PublicPlayback(ctx, "torbox", "private-one", "one", "movie", "tt1234567", visitor); err != nil || link != "https://video.example/reset-playback" || adds.Load() != 1 {
		t.Fatal("reimported compact record cannot resolve public cached playback", err)
	}
	assertNoVisitorData(t, ctx, conn, key, own, "visitor-reset-passkey", configuration)
}

func TestVisitorSourceListsShareValidityAndReportReadFailures(t *testing.T) {
	ctx, s, _ := testService(t)
	directory := visitorSourceRegistry(t, s)
	access, _ := s.DB.PublicAccess(ctx)
	access.Enabled = true
	if err := s.DB.SetPublicAccess(ctx, access); err != nil {
		t.Fatal(err)
	}
	user, err := s.DB.SaveTrustedUser(ctx, model.TrustedUser{Email: "reader@example.invalid", Enabled: true, TrustedPermissions: model.TrustedPermissions{SearchEnabled: true}}, "synthetic-opaque-password-hash")
	if err != nil {
		t.Fatal(err)
	}
	grant := model.TrustedGrant{UserID: user.ID, Generation: user.Generation}
	if err := os.WriteFile(filepath.Join(directory, "private-two.json"), []byte(`{"version":1,"id":"private-two","name":"Another Library","adapter":"unsupported","url":"https://source.example.invalid/api"}`), 0600); err != nil {
		t.Fatal(err)
	}
	want := []PublicPrivateSource{{"private-one", "Example Library"}, {"public-one", "Public Library"}, {"unspecified", "Unspecified Library"}}
	public, err := s.Access.PublicSources(ctx)
	if err != nil || !slices.Equal(public, want) {
		t.Fatalf("public sources: %+v %v", public, err)
	}
	trusted, err := s.Access.TrustedSources(ctx, grant)
	if err != nil || !slices.Equal(trusted, want) {
		t.Fatalf("trusted sources: %+v %v", trusted, err)
	}
	if err := s.sources.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Access.PublicSources(ctx); err == nil {
		t.Error("unreadable public sources reported as an empty list")
	}
	if _, err := s.Access.TrustedSources(ctx, grant); err == nil {
		t.Error("unreadable trusted sources reported as an empty list")
	}
}
