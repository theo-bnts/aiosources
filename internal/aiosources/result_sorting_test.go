package aiosources

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
	"github.com/theo-bnts/aiosources/internal/stremio"
)

func TestResultSortingDirectionsMissingDatesAndLanguage(t *testing.T) {
	old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	newer := old.Add(time.Hour)
	a := resultRank{size: 10, name: "alpha", source: "zulu", published: &old, cached: 2, language: 3}
	b := resultRank{size: 20, name: "beta", source: "alpha", published: &newer, cached: 1, language: 0}
	for _, tc := range []struct {
		field     string
		ascending int
	}{{"size", -1}, {"name", -1}, {"source", 1}, {"published", -1}, {"age", 1}, {"cached", 1}, {"language", 1}} {
		if got := compareResults(a, b, []model.ResultSort{{Field: tc.field, Direction: "asc"}}); got != tc.ascending {
			t.Fatalf("%s asc: %d", tc.field, got)
		}
		if got := compareResults(a, b, []model.ResultSort{{Field: tc.field, Direction: "desc"}}); got != -tc.ascending {
			t.Fatalf("%s desc: %d", tc.field, got)
		}
	}
	missing := a
	missing.published = nil
	for _, field := range []string{"age", "published"} {
		for _, direction := range []string{"asc", "desc"} {
			if compareResults(missing, a, []model.ResultSort{{Field: field, Direction: direction}}) != 1 {
				t.Fatal("missing date sorted first")
			}
		}
	}
	zero := 0
	ten := 10
	lowSeed := resultRank{identity: "a", seeders: &zero}
	highSeed := resultRank{identity: "b", seeders: &ten}
	unknownSeed := resultRank{identity: "c", seeders: nil}
	if compareResults(lowSeed, highSeed, []model.ResultSort{{Field: "seeders", Direction: "asc"}}) != -1 {
		t.Fatal("seeders asc failed")
	}
	if compareResults(lowSeed, highSeed, []model.ResultSort{{Field: "seeders", Direction: "desc"}}) != 1 {
		t.Fatal("seeders desc failed")
	}
	for _, direction := range []string{"asc", "desc"} {
		if compareResults(unknownSeed, lowSeed, []model.ResultSort{{Field: "seeders", Direction: direction}}) != 1 {
			t.Fatalf("unknown seeders sorted before 0 in %s", direction)
		}
		if compareResults(lowSeed, unknownSeed, []model.ResultSort{{Field: "seeders", Direction: direction}}) != -1 {
			t.Fatalf("0 seeders sorted after unknown in %s", direction)
		}
	}
	for _, tc := range []struct {
		codes []string
		rank  int
	}{{[]string{"fr"}, 3}, {[]string{"multi"}, 2}, {nil, 1}, {[]string{"en"}, 0}} {
		if rank := recordRank(model.AIORecord{Title: "Example.2024", Languages: tc.codes}, "", "fr"); rank.language != tc.rank {
			t.Fatal(tc, rank)
		}
	}
}

func TestStreamPriorityAndLimitKeepHistoryInExactResponseOrder(t *testing.T) {
	ranks := []resultRank{{cached: 1, language: 3, size: 100}, {cached: 2, language: 0, size: 200}, {cached: 2, language: 3, size: 50}, {cached: 2, language: 3, size: 150}}
	streams := []stremio.Stream{}
	history := []model.StremioResult{}
	for i := range ranks {
		name := fmt.Sprint(i)
		streams = append(streams, stremio.Stream{Name: name})
		history = append(history, model.StremioResult{Name: name})
	}
	p := model.StreamPreferences{ResultPreferences: model.ResultPreferences{Sorting: []model.ResultSort{{Field: "cached", Direction: "desc"}, {Field: "language", Direction: "desc"}, {Field: "size", Direction: "desc"}}, MaxResults: 3}}
	out, details := sortStreamResults(streams, history, ranks, p)
	want := []string{"3", "2", "1"}
	for i, name := range want {
		if out[i].Name != name || details[i].Name != name {
			t.Fatal(out, details)
		}
	}
	p.CachedOnly = true
	p.MaxResults = 2
	p.MaxCached = 1
	out, details = sortStreamResults(streams, history, ranks, p)
	if len(out) != 2 || len(details) != 2 || out[0].Name != "3" || out[1].Name != "2" {
		t.Fatal("cached-only did not keep the result limit", out, details)
	}
}

func TestPublicPreferenceRoundTripIncludesResultControls(t *testing.T) {
	p := model.StreamPreferences{Language: "fr", Mode: "all", MaxCached: 20, ResultPreferences: model.ResultPreferences{MaxResults: 80, ResponseSeconds: 12, Sorting: []model.ResultSort{{Field: "cached", Direction: "desc"}, {Field: "language", Direction: "desc"}, {Field: "size", Direction: "asc"}}}}
	token, err := WithInstallationPreferences("example", p)
	if err != nil {
		t.Fatal(err)
	}
	base, got, err := InstallationPreferences(token)
	if err != nil || base != "example" || !reflect.DeepEqual(got, p) {
		t.Fatal(base, got, err)
	}
	tz := model.PublicTorznabOptions{ResultPreferences: model.ResultPreferences{Sorting: []model.ResultSort{{Field: "name", Direction: "asc"}}, MaxResults: 99, ResponseSeconds: 42}}
	encoded, err := WithPublicTorznabOptions("example", tz)
	if err != nil {
		t.Fatal(err)
	}
	_, decoded, err := PublicTorznabOptions(encoded)
	if err != nil || !reflect.DeepEqual(decoded, tz) {
		t.Fatal(decoded, err)
	}
}

func TestInstalledTorznabLinksKeepTheirFormerCachedLimit(t *testing.T) {
	for options, want := range map[string]int{
		`{"max_results":80,"max_cached":20,"cached_only":true}`: 20,
		`{"max_cached":20,"cached_only":true}`:                  20,
		`{"max_results":80,"cached_only":true}`:                 80,
		`{"max_results":80,"max_cached":20}`:                    80,
	} {
		base, got, err := PublicTorznabOptions("example~v1~" + base64.RawURLEncoding.EncodeToString([]byte(options)))
		if err != nil || base != "example" || got.MaxResults != want {
			t.Errorf("%s: %+v %v", options, got, err)
		}
	}
	for _, options := range []string{`{"max_cached":10001,"cached_only":true}`, `{"max_other":1}`} {
		if _, _, err := PublicTorznabOptions("example~v1~" + base64.RawURLEncoding.EncodeToString([]byte(options))); err == nil {
			t.Error("accepted invalid options", options)
		}
	}
}

func TestLimitedAvailabilityReusesLocalCacheAndStopsBeforeRemainingHashes(t *testing.T) {
	for _, public := range []bool{false, true} {
		t.Run(fmt.Sprint("public=", public), func(t *testing.T) {
			ctx, s, _ := testService(t)
			hashes := []string{strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40), strings.Repeat("d", 40)}
			if err := s.Vault.Put(ctx, "tb", "synthetic-test-key"); err != nil {
				t.Fatal(err)
			}
			c, _ := s.DB.AIOConfig(ctx)
			c.TorBoxSecret = "tb"
			c.ResponseSeconds = 5
			if err := s.DB.SetAIOConfig(ctx, c); err != nil {
				t.Fatal(err)
			}
			generation, err := s.DB.Availability.AIOCacheGeneration(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.DB.Availability.SaveSharedAvailability(ctx, "torbox", model.AIOAvailability{Hash: hashes[0], Cached: true, CheckedAt: time.Now(), Shareable: true, Generation: generation, Files: []model.AIOFile{{Path: "Example.mkv", Size: 100}}}); err != nil {
				t.Fatal(err)
			}
			var mu sync.Mutex
			requested := []string{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/torrents/checkcached" {
					t.Errorf("unexpected request: %s", r.URL.Path)
					w.WriteHeader(400)
					return
				}
				values := strings.Split(r.URL.Query().Get("hash"), ",")
				mu.Lock()
				requested = append(requested, values...)
				mu.Unlock()
				data := map[string]any{}
				for _, hash := range values {
					data[hash] = map[string]any{"hash": hash, "name": "Example", "size": 100, "files": []any{map[string]any{"id": 0, "name": "Example.mkv", "size": 100}}}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": data})
			}))
			defer server.Close()
			s.Providers.TBBase, s.Providers.Client = server.URL, server.Client()
			var visitor *PublicInstallation
			if public {
				visitor = &PublicInstallation{Services: map[string]string{"torbox": "synthetic-visitor-key"}}
			}
			plan, err := s.Debrid.planAvailability(ctx, c, hashes, visitor)
			if err != nil {
				t.Fatal(err)
			}
			states, serviceErrors, err := s.Debrid.limitedAvailabilityWithErrors(ctx, c, "movie:limited", hashes, plan, 2, release.Resource{Type: "movie"}, nil)
			if err != nil || len(serviceErrors) != 0 || !states["torbox"][hashes[0]].Cached || !states["torbox"][hashes[1]].Cached {
				t.Fatal(states, serviceErrors, err)
			}
			mu.Lock()
			defer mu.Unlock()
			if !reflect.DeepEqual(requested, []string{hashes[1]}) {
				t.Fatalf("budget checked unexpected hashes: %v", requested)
			}
			if _, known := states["torbox"][hashes[2]]; known {
				t.Fatal("unchecked hash fabricated an observation")
			}
		})
	}
}

func TestCachedOnlyStreamLimitReusesAllKnownEvidenceWithoutLosingOtherLanguages(t *testing.T) {
	ctx, s, conn := testService(t)
	hashes := []string{strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)}
	for i, hash := range hashes {
		seedMovie(t, ctx, s, conn, "source", fmt.Sprint(i), hash)
	}
	if err := s.Vault.Put(ctx, "tb", "synthetic-test-key"); err != nil {
		t.Fatal(err)
	}
	c, _ := s.DB.AIOConfig(ctx)
	c.TorBoxSecret = "tb"
	c.Trackers["source"] = model.AIOTracker{Private: true}
	if err := s.DB.SetAIOConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	generation, _ := s.DB.Availability.AIOCacheGeneration(ctx)
	for i, hash := range hashes {
		if err := s.DB.Availability.SaveSharedAvailability(ctx, "torbox", model.AIOAvailability{Hash: hash, Cached: true, CheckedAt: time.Now(), Shareable: true, Generation: generation, Files: []model.AIOFile{{Path: fmt.Sprintf("Example.%d.mkv", i), Size: int64((i + 1) * 100)}}}); err != nil {
			t.Fatal(err)
		}
	}
	s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("known local cache started a provider request")
		w.WriteHeader(500)
	})
	p := model.StreamPreferences{Mode: "all", CachedOnly: true, MaxCached: 1, ResultPreferences: model.ResultPreferences{MaxResults: 2, Sorting: []model.ResultSort{{Field: "size", Direction: "desc"}}}}
	token := testPrivateToken(t, ctx, s)
	setTestInstallationPreferences(t, ctx, s, token, p)
	streams, err := s.Player.Streams(ctx, "http://local", token, "movie", "tt1234567")
	if err != nil || len(streams) != 2 || streams[0].Hints.Size != 300 || streams[1].Hints.Size != 200 {
		t.Fatal("cached-only did not apply the result limit", streams, err)
	}
	visitor := &PublicInstallation{Services: map[string]string{"torbox": "synthetic-visitor-key"}, Preferences: p}
	streams, err = s.Player.PublicStreams(ctx, "http://local", "synthetic-capability", "movie", "tt1234567", visitor)
	if err != nil || len(streams) != 2 {
		t.Fatal(streams, err)
	}
	for _, stream := range streams {
		if stream.InfoHash != "" || len(stream.Sources) > 0 || strings.Contains(stream.URL, "announce") {
			t.Fatal("public private-source response leaked download information")
		}
	}
}

func TestLimitedAvailabilityTimeoutAndQuotaKeepKnownResultsAndLeaveOthersUnknown(t *testing.T) {
	for _, public := range []bool{false, true} {
		for _, failure := range []string{"timeout", "quota"} {
			t.Run(fmt.Sprint(public, "/", failure), func(t *testing.T) {
				ctx, s, _ := testService(t)
				if err := s.Vault.Put(ctx, "tb", "synthetic-test-key"); err != nil {
					t.Fatal(err)
				}
				c, _ := s.DB.AIOConfig(ctx)
				c.TorBoxSecret = "tb"
				c.ResponseSeconds = 5
				if err := s.DB.SetAIOConfig(ctx, c); err != nil {
					t.Fatal(err)
				}
				hashes := []string{strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)}
				generation, _ := s.DB.Availability.AIOCacheGeneration(ctx)
				if err := s.DB.Availability.SaveSharedAvailability(ctx, "torbox", model.AIOAvailability{Hash: hashes[0], Cached: true, Shareable: true, Generation: generation, CheckedAt: time.Now(), Files: []model.AIOFile{{Path: "Example.mkv", Size: 100}}}); err != nil {
					t.Fatal(err)
				}
				var calls atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					if failure == "quota" {
						w.Header().Set("Retry-After", "60")
						w.WriteHeader(429)
						return
					}
					select {
					case <-r.Context().Done():
					case <-time.After(3 * time.Second):
					}
				}))
				defer server.Close()
				s.Providers.TBBase, s.Providers.Client = server.URL, server.Client()
				var visitor *PublicInstallation
				if public {
					visitor = &PublicInstallation{Services: map[string]string{"torbox": "synthetic-visitor-key"}}
				}
				plan, err := s.Debrid.planAvailability(ctx, c, hashes, visitor)
				if err != nil {
					t.Fatal(err)
				}
				request, cancel := context.WithTimeout(ctx, 2*time.Second)
				defer cancel()
				states, serviceErrors, err := s.Debrid.limitedAvailabilityWithErrors(request, c, "movie:bounded-error", hashes, plan, 2, release.Resource{Type: "movie"}, nil)
				if err != nil || serviceErrors["torbox"] != map[string]string{"timeout": "timeout", "quota": "rate_limit"}[failure] || request.Err() != nil || calls.Load() != 1 || len(states["torbox"]) != 1 || !states["torbox"][hashes[0]].Cached {
					t.Fatal("failed check erased known data, fabricated a miss or ignored its budget", err, serviceErrors, calls.Load(), states)
				}
			})
		}
	}
}

func TestLimitedAllDebridRetainsNegativeRetryClockAndNeverDeletesExistingItems(t *testing.T) {
	ctx, s, _ := testService(t)
	if err := s.Vault.Put(ctx, "ad", "synthetic-test-key"); err != nil {
		t.Fatal(err)
	}
	c, _ := s.DB.AIOConfig(ctx)
	c.AllDebridSecret = "ad"
	c.CacheMinutes = 1440
	c.ResponseSeconds = 5
	if err := s.DB.SetAIOConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	hash := strings.Repeat("a", 40)
	freshHash := strings.Repeat("b", 40)
	generation, _ := s.DB.Availability.AIOCacheGeneration(ctx)
	// One percent of a day is about 14 minutes.
	for _, accepted := range []string{hash, freshHash} {
		if err := s.DB.Availability.AcceptRelease(ctx, "alldebrid", accepted, time.Now().Add(-24*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	miss := model.AIOAvailability{Hash: hash, Cached: false, CheckedAt: time.Now().Add(-16 * time.Minute), Generation: generation}
	if err := s.DB.Availability.SaveAIOAvailability(ctx, "alldebrid", fingerprint("synthetic-test-key"), miss); err != nil {
		t.Fatal(err)
	}
	freshMiss := miss
	freshMiss.Hash = freshHash
	freshMiss.CheckedAt = time.Now()
	if err := s.DB.Availability.SaveAIOAvailability(ctx, "alldebrid", fingerprint("synthetic-test-key"), freshMiss); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case "/v4.1/magnet/status":
			fmt.Fprintf(w, `{"status":"success","data":{"magnets":[{"id":7,"hash":%q,"statusCode":4}]}}`, hash)
		case "/v4/magnet/files":
			fmt.Fprint(w, `{"status":"success","data":{"magnets":[{"id":7,"files":[{"n":"Example.mkv","s":100,"l":"https://files.example/video"}]}]}}`)
		default:
			t.Error("existing administrator item was submitted or deleted")
			w.WriteHeader(400)
		}
	}))
	defer server.Close()
	s.Providers.ADBase, s.Providers.Client = server.URL, server.Client()
	for attempt := range 2 {
		plan, err := s.Debrid.planAvailability(ctx, c, []string{freshHash, hash}, nil)
		if err != nil {
			t.Fatal(err)
		}
		states, serviceErrors, err := s.Debrid.limitedAvailabilityWithErrors(ctx, c, "movie:retry-clock", []string{freshHash, hash}, plan, 1, release.Resource{Type: "movie"}, nil)
		if err != nil || len(serviceErrors) != 0 || !states["alldebrid"][hash].Cached || len(states["alldebrid"][hash].Files) != 1 || calls.Load() != 2 {
			t.Fatal("negative retry stopped updating, or fresh positive was queried again", attempt, states, calls.Load(), err)
		}
	}
}

// wantNext is what the next request returns once the extra checks are done.
func TestStremioStreamsApplyInstanceDefaultsAndAllowOverrides(t *testing.T) {
	none, two := 0, 2
	for _, tc := range []struct {
		name            string
		instanceDefault int
		instanceExtra   int
		override        int
		extra           *int
		cachedOnly      bool
		maxResults      int
		public          bool
		wantChecked     int
		wantReturned    int
		wantLater       int
		wantNext        int
	}{
		{name: "admin inherits defaults", instanceDefault: 10, instanceExtra: 50, wantChecked: 10, wantReturned: 14, wantLater: 14, wantNext: 14},
		{name: "visitor inherits defaults", instanceDefault: 10, instanceExtra: 50, public: true, wantChecked: 10, wantReturned: 14, wantLater: 14, wantNext: 14},
		{name: "cached-only inherits defaults", instanceDefault: 10, instanceExtra: 50, cachedOnly: true, wantChecked: 10, wantReturned: 10, wantLater: 14, wantNext: 14},
		{name: "cached-only target never limits the list", instanceDefault: 10, instanceExtra: 50, override: 3, cachedOnly: true, wantChecked: 3, wantReturned: 3, wantLater: 14, wantNext: 14},
		{name: "cached-only keeps the result limit", instanceDefault: 10, instanceExtra: 50, cachedOnly: true, maxResults: 4, wantChecked: 4, wantReturned: 4, wantLater: 14, wantNext: 4},
		{name: "instance without extra checks", instanceDefault: 10, wantChecked: 10, wantReturned: 14, wantLater: 10, wantNext: 14},
		{name: "override below default", instanceDefault: 10, instanceExtra: 50, override: 3, extra: &none, wantChecked: 3, wantReturned: 14, wantLater: 3, wantNext: 14},
		{name: "override above default", instanceDefault: 10, override: 12, extra: &two, wantChecked: 12, wantReturned: 14, wantLater: 14, wantNext: 14},
		{name: "visitor overrides extra checks", instanceDefault: 10, instanceExtra: 50, extra: &two, public: true, wantChecked: 10, wantReturned: 14, wantLater: 12, wantNext: 14},
		{name: "instance default 0 disables limit", instanceDefault: 0, instanceExtra: 50, wantChecked: 14, wantReturned: 14, wantLater: 14, wantNext: 14},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, s, conn := testService(t)
			for i := range 14 {
				hash := fmt.Sprintf("%040x", i+1)
				seedMovie(t, ctx, s, conn, "source", fmt.Sprint(i+1), hash)
			}
			if err := s.Vault.Put(ctx, "tb", "synthetic-test-key"); err != nil {
				t.Fatal(err)
			}
			c, _ := s.DB.AIOConfig(ctx)
			c.TorBoxSecret = "tb"
			c.ResponseSeconds = 5
			c.Trackers["source"] = model.AIOTracker{Private: false}
			if err := s.DB.SetAIOConfig(ctx, c); err != nil {
				t.Fatal(err)
			}
			policy, err := s.DB.Runtime.RuntimeSection(ctx, "stremio")
			if err != nil {
				t.Fatal(err)
			}
			if policy.Values["max_cached"] != 10 || policy.Values["extra_checks"] != 50 {
				t.Fatalf("unexpected initial stremio defaults: %v", policy.Values)
			}
			policy.Values["max_cached"], policy.Values["extra_checks"] = tc.instanceDefault, tc.instanceExtra
			if err := s.DB.Runtime.UpdateRuntimeSection(ctx, "stremio", policy); err != nil {
				t.Fatal(err)
			}
			key := "synthetic-test-key"
			if tc.public {
				key = "synthetic-visitor-key"
			}
			var mu sync.Mutex
			checked := map[string]bool{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/torrents/checkcached" {
					t.Errorf("unexpected request: %s", r.URL.Path)
					w.WriteHeader(400)
					return
				}
				if r.Header.Get("Authorization") != "Bearer "+key {
					t.Error("a check used the key of someone else")
				}
				values := strings.Split(r.URL.Query().Get("hash"), ",")
				data := map[string]any{}
				mu.Lock()
				for _, hash := range values {
					if hash == "" {
						continue
					}
					checked[hash] = true
					data[hash] = map[string]any{"hash": hash, "name": "Example", "size": 100, "files": []any{map[string]any{"id": 0, "name": "Example.mkv", "size": 100}}}
				}
				mu.Unlock()
				_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": data})
			}))
			defer server.Close()
			s.Providers.TBBase, s.Providers.Client = server.URL, server.Client()
			prefs := model.StreamPreferences{
				Mode:              "all",
				CachedOnly:        tc.cachedOnly,
				MaxCached:         tc.override,
				ResultPreferences: model.ResultPreferences{MaxResults: tc.maxResults},
				ExtraChecks:       tc.extra,
			}
			token := ""
			if !tc.public {
				token = testPrivateToken(t, ctx, s)
				setTestInstallationPreferences(t, ctx, s, token, prefs)
			}
			request := func() []stremio.Stream {
				t.Helper()
				var streams []stremio.Stream
				if tc.public {
					visitor := &PublicInstallation{Services: map[string]string{"torbox": key}, Preferences: prefs}
					streams, err = s.Player.PublicStreams(ctx, "http://local", "synthetic-capability", "movie", "tt1234567", visitor)
				} else {
					streams, err = s.Player.Streams(ctx, "http://local", token, "movie", "tt1234567")
				}
				if err != nil {
					t.Fatal(err)
				}
				return streams
			}
			streams, known := request(), 0
			for _, stream := range streams {
				if stream.Hints.Cached != nil && *stream.Hints.Cached {
					known++
				}
			}
			waitForAllFlights(t, s)
			mu.Lock()
			later := len(checked)
			mu.Unlock()
			if known != tc.wantChecked || len(streams) != tc.wantReturned || later != tc.wantLater {
				t.Fatalf("got checked=%d returned=%d later=%d, want checked=%d returned=%d later=%d", known, len(streams), later, tc.wantChecked, tc.wantReturned, tc.wantLater)
			}
			if next := len(request()); next != tc.wantNext {
				t.Fatalf("the next request returned %d results, want %d", next, tc.wantNext)
			}
		})
	}
}
