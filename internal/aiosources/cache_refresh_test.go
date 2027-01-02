package aiosources

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/release"
)

func waitForAllFlights(t *testing.T, s *Service) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		n := len(s.Debrid.flights)
		s.mu.Unlock()
		if n == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("background cache refresh flight did not finish before deadline")
}

func TestObservationNeedsRefreshBoundaries(t *testing.T) {
	now := time.Now().UTC()
	cases := []struct {
		name    string
		percent int
		obs     model.AIOAvailability
		want    bool
	}{
		{name: "fresh under half ttl", percent: 50, obs: model.AIOAvailability{Cached: true, CheckedAt: now.Add(-29 * time.Minute)}, want: false},
		{name: "exactly half ttl", percent: 50, obs: model.AIOAvailability{Cached: true, CheckedAt: now.Add(-30 * time.Minute)}, want: true},
		{name: "past half ttl", percent: 50, obs: model.AIOAvailability{Cached: true, CheckedAt: now.Add(-45 * time.Minute)}, want: true},
		{name: "expired at ttl", percent: 50, obs: model.AIOAvailability{Cached: true, CheckedAt: now.Add(-60 * time.Minute)}, want: false},
		{name: "negative observation", percent: 50, obs: model.AIOAvailability{Cached: false, CheckedAt: now.Add(-45 * time.Minute)}, want: false},
		{name: "zero timestamp", percent: 50, obs: model.AIOAvailability{Cached: true}, want: false},
		{name: "future timestamp", percent: 50, obs: model.AIOAvailability{Cached: true, CheckedAt: now.Add(time.Minute)}, want: false},
		{name: "under a later share", percent: 80, obs: model.AIOAvailability{Cached: true, CheckedAt: now.Add(-47 * time.Minute)}, want: false},
		{name: "past a later share", percent: 80, obs: model.AIOAvailability{Cached: true, CheckedAt: now.Add(-48 * time.Minute)}, want: true},
		{name: "never before it expires", percent: 100, obs: model.AIOAvailability{Cached: true, CheckedAt: now.Add(-60*time.Minute + time.Second)}, want: false},
	}
	for _, tc := range cases {
		if got := observationNeedsRefresh(model.AIOConfig{CacheMinutes: 60, RefreshPercent: tc.percent}, tc.obs, now); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestProactiveHalfTTLRefreshServesImmediatelyAndUpdatesInBackground(t *testing.T) {
	for _, public := range []bool{false, true} {
		t.Run(map[bool]string{false: "admin", true: "visitor"}[public], func(t *testing.T) {
			ctx, s, _ := testService(t)
			hash := strings.Repeat("a", 40)
			if err := s.Vault.Put(ctx, "tb", "admin-tb-key"); err != nil {
				t.Fatal(err)
			}
			c, err := s.DB.AIOConfig(ctx)
			if err != nil {
				t.Fatal(err)
			}
			c.TorBoxSecret = "tb"
			c.CacheMinutes = 60
			c.ResponseSeconds = 5
			if err := s.SaveConfig(ctx, c); err != nil {
				t.Fatal(err)
			}
			generation, err := s.DB.Availability.AIOCacheGeneration(ctx)
			if err != nil {
				t.Fatal(err)
			}
			agingAt := time.Now().UTC().Truncate(time.Microsecond).Add(-40 * time.Minute)
			seeded := model.AIOAvailability{
				Hash:       hash,
				Cached:     true,
				CheckedAt:  agingAt,
				Shareable:  true,
				Generation: generation,
				Files:      []model.AIOFile{{Path: "Example.Movie.mkv", Size: 100}},
			}
			if public {
				if err := s.DB.Availability.SaveSharedAvailability(ctx, "torbox", seeded); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := s.DB.Availability.SaveAIOAvailability(ctx, "torbox", fingerprint("admin-tb-key"), seeded); err != nil {
					t.Fatal(err)
				}
				if err := s.DB.Availability.SaveAIOResource(ctx, model.AIOResource{
					Generation:  generation,
					Service:     "torbox",
					Account:     fingerprint("admin-tb-key"),
					Key:         "movie:aging",
					Hashes:      []string{hash},
					CheckedAt:   agingAt,
					LastAttempt: agingAt,
					Retry:       1,
				}); err != nil {
					t.Fatal(err)
				}
			}

			entered := make(chan struct{}, 4)
			release := make(chan struct{})
			var calls atomic.Int32
			expectedAuth := "Bearer admin-tb-key"
			if public {
				expectedAuth = "Bearer visitor-tb-key"
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != expectedAuth {
					t.Errorf("unexpected authorization header: got %q want %q", r.Header.Get("Authorization"), expectedAuth)
				}
				calls.Add(1)
				select {
				case entered <- struct{}{}:
				default:
				}
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"success": true,
					"data": map[string]any{
						hash: map[string]any{
							"hash":  hash,
							"name":  "Example",
							"size":  100,
							"files": []any{map[string]any{"id": 0, "name": "Example.Movie.mkv", "size": 100}},
						},
					},
				})
			}))
			defer server.Close()
			s.Providers.TBBase, s.Providers.Client = server.URL, server.Client()

			start := time.Now()
			var states map[string]map[string]model.AIOAvailability
			if public {
				visitor := &PublicInstallation{Services: map[string]string{"torbox": "visitor-tb-key"}}
				states, err = s.Debrid.publicAvailability(ctx, c, "movie:aging", []string{hash}, visitor)
				clear(visitor.Services)
			} else {
				states, err = s.Debrid.availability(ctx, c, "movie:aging", []string{hash}, "playback")
			}
			elapsed := time.Since(start)
			if err != nil {
				t.Fatal(err)
			}
			if elapsed > time.Second {
				t.Fatalf("expected immediate cached response before upstream released, took %s", elapsed)
			}
			if !states["torbox"][hash].Cached || !states["torbox"][hash].CheckedAt.Equal(agingAt) {
				t.Fatalf("expected initial cached observation at %s, got %+v", agingAt, states["torbox"][hash])
			}

			// Wait for the background refresh to hit upstream.
			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("background refresh did not start")
			}

			// A concurrent caller hitting the same aging hash must deduplicate (no second upstream call).
			if public {
				visitor := &PublicInstallation{Services: map[string]string{"torbox": "visitor-tb-key"}}
				_, err = s.Debrid.publicAvailability(ctx, c, "movie:aging", []string{hash}, visitor)
				clear(visitor.Services)
			} else {
				_, err = s.Debrid.availability(ctx, c, "movie:aging", []string{hash}, "playback")
			}
			if err != nil {
				t.Fatal(err)
			}
			close(release)
			waitForAllFlights(t, s)

			if got := calls.Load(); got != 1 {
				t.Fatalf("expected 1 deduplicated refresh call, got %d", got)
			}
			refreshed, err := s.DB.Availability.SharedAvailability(ctx, "torbox", []string{hash}, model.AvailabilityWindow{After: time.Now().Add(-5 * time.Minute)})
			if err != nil || len(refreshed) != 1 || !refreshed[0].Cached || !refreshed[0].CheckedAt.After(agingAt) {
				t.Fatalf("expected refreshed shared cache entry, got %+v err=%v", refreshed, err)
			}
			if !public {
				res, found, err := s.DB.Availability.AIOResource(ctx, "torbox", fingerprint("admin-tb-key"), "movie:aging")
				if err != nil || !found || !res.CheckedAt.After(agingAt) {
					t.Fatalf("expected admin AIOResource.CheckedAt bumped, got found=%v res=%+v err=%v", found, res, err)
				}
			}

			// Subsequent request sees the fresh (<50% TTL) entry and makes zero provider calls.
			if public {
				_, err = s.Debrid.publicAvailability(ctx, c, "movie:aging", []string{hash}, &PublicInstallation{Services: map[string]string{"torbox": "visitor-tb-key"}})
			} else {
				_, err = s.Debrid.availability(ctx, c, "movie:aging", []string{hash}, "playback")
			}
			if err != nil {
				t.Fatal(err)
			}
			waitForAllFlights(t, s)
			if got := calls.Load(); got != 1 {
				t.Fatalf("expected no refresh on fresh entry, got %d calls", got)
			}
		})
	}
}

type actorRecorder struct {
	http.RoundTripper
	seen chan model.NetworkActor
}

func (r actorRecorder) RoundTrip(request *http.Request) (*http.Response, error) {
	r.seen <- outbound.ActorFrom(request.Context())
	return r.RoundTripper.RoundTrip(request)
}

func TestBackgroundRefreshKeepsTheRouteOfItsCaller(t *testing.T) {
	ctx, s, _ := testService(t)
	if err := s.Vault.Put(ctx, "tb", "admin-tb-key"); err != nil {
		t.Fatal(err)
	}
	c, err := s.DB.AIOConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c.TorBoxSecret, c.CacheMinutes = "tb", 60
	if err := s.SaveConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	generation, err := s.DB.Availability.AIOCacheGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"data":{}}`))
	}))
	defer server.Close()
	seen := make(chan model.NetworkActor, 8)
	s.Providers.TBBase = server.URL
	s.Providers.Client = &http.Client{Transport: actorRecorder{server.Client().Transport, seen}}

	for i, tc := range []struct {
		name    string
		actor   model.NetworkActor
		visitor bool
	}{
		{"administrator", model.NetworkActor{Role: model.NetworkAudienceAdmin}, false},
		{"trusted user", model.NetworkActor{Role: model.NetworkAudienceTrusted, UserID: "trusted-user"}, true},
		{"visitor", model.NetworkActor{Role: model.NetworkAudiencePublic}, true},
		{"scheduled work", model.NetworkActor{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hash := strings.Repeat(string(rune('a'+i)), 40)
			if err := s.DB.Availability.SaveSharedAvailability(ctx, "torbox", model.AIOAvailability{
				Hash: hash, Cached: true, CheckedAt: time.Now().Add(-40 * time.Minute), Shareable: true, Generation: generation,
				Files: []model.AIOFile{{Path: "Example.Movie.mkv", Size: 100}},
			}); err != nil {
				t.Fatal(err)
			}
			request, leave := context.WithCancel(outbound.WithActor(ctx, tc.actor))
			if tc.visitor {
				_, err = s.Debrid.publicAvailability(request, c, "movie:route", []string{hash}, &PublicInstallation{Services: map[string]string{"torbox": "visitor-tb-key"}})
			} else {
				_, err = s.Debrid.availability(request, c, "movie:route", []string{hash}, "playback")
			}
			leave()
			if err != nil {
				t.Fatal(err)
			}
			waitForAllFlights(t, s)
			select {
			case actor := <-seen:
				if actor != tc.actor {
					t.Fatalf("refreshed for %+v, want %+v", actor, tc.actor)
				}
			default:
				t.Fatal("the refresh stopped with its caller")
			}
		})
	}
}

func TestProactiveHalfTTLRefreshPreservesCacheOnErrorAndAppliesCooldown(t *testing.T) {
	ctx, s, _ := testService(t)
	hash := strings.Repeat("b", 40)
	c, _ := s.DB.AIOConfig(ctx)
	c.CacheMinutes = 60
	if err := s.SaveConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	generation, _ := s.DB.Availability.AIOCacheGeneration(ctx)
	agingAt := time.Now().UTC().Truncate(time.Microsecond).Add(-45 * time.Minute)
	if err := s.DB.Availability.SaveSharedAvailability(ctx, "torbox", model.AIOAvailability{
		Hash:       hash,
		Cached:     true,
		CheckedAt:  agingAt,
		Shareable:  true,
		Generation: generation,
		Files:      []model.AIOFile{{Path: "Keep.Me.mkv", Size: 200}},
	}); err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	s.Providers.TBBase, s.Providers.Client = server.URL, server.Client()

	visitor := &PublicInstallation{Services: map[string]string{"torbox": "visitor-key"}}
	states, err := s.Debrid.publicAvailability(ctx, c, "movie:err", []string{hash}, visitor)
	if err != nil || !states["torbox"][hash].Cached {
		t.Fatalf("expected cached response, got %+v err=%v", states, err)
	}
	waitForAllFlights(t, s)
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected 1 refresh attempt, got %d", got)
	}

	// Existing positive entry must survive the transient 503.
	still, err := s.DB.Availability.SharedAvailability(ctx, "torbox", []string{hash}, model.AvailabilityWindow{After: time.Now().Add(-60 * time.Minute)})
	if err != nil || len(still) != 1 || !still[0].Cached || !still[0].CheckedAt.Equal(agingAt) {
		t.Fatalf("expected aging positive entry preserved after error, got %+v err=%v", still, err)
	}

	// Second request within cooldown must NOT hammer upstream again.
	if _, err := s.Debrid.publicAvailability(ctx, c, "movie:err", []string{hash}, visitor); err != nil {
		t.Fatal(err)
	}
	waitForAllFlights(t, s)
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected cooldown to suppress immediate retry, got %d calls", got)
	}
}

func TestProactiveHalfTTLRefreshLimitedAvailabilityRespectsTarget(t *testing.T) {
	ctx, s, _ := testService(t)
	hashes := []string{strings.Repeat("1", 40), strings.Repeat("2", 40), strings.Repeat("3", 40)}
	c, _ := s.DB.AIOConfig(ctx)
	c.CacheMinutes = 60
	c.ResponseSeconds = 5
	if err := s.SaveConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	generation, _ := s.DB.Availability.AIOCacheGeneration(ctx)
	agingAt := time.Now().UTC().Truncate(time.Microsecond).Add(-40 * time.Minute)
	for _, h := range hashes {
		if err := s.DB.Availability.SaveSharedAvailability(ctx, "torbox", model.AIOAvailability{
			Hash:       h,
			Cached:     true,
			CheckedAt:  agingAt,
			Shareable:  true,
			Generation: generation,
			Files:      []model.AIOFile{{Path: "Item.mkv", Size: 100}},
		}); err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	var requested []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		values := strings.Split(r.URL.Query().Get("hash"), ",")
		mu.Lock()
		requested = append(requested, values...)
		mu.Unlock()
		// Report hashes[0] as now uncached and hashes[1] as still cached.
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": true,
			"data": map[string]any{
				hashes[1]: map[string]any{
					"hash":  hashes[1],
					"name":  "Item",
					"size":  100,
					"files": []any{map[string]any{"id": 0, "name": "Item.mkv", "size": 100}},
				},
			},
		})
	}))
	defer server.Close()
	s.Providers.TBBase, s.Providers.Client = server.URL, server.Client()

	visitor := &PublicInstallation{Services: map[string]string{"torbox": "visitor-key"}}
	plan, err := s.Debrid.planAvailability(ctx, c, hashes, visitor)
	if err != nil {
		t.Fatal(err)
	}
	states, serviceErrors, err := s.Debrid.limitedAvailabilityWithErrors(ctx, c, "movie:target", hashes, plan, 2, release.Resource{Type: "movie"}, nil)
	if err != nil || len(serviceErrors) != 0 || !states["torbox"][hashes[0]].Cached || !states["torbox"][hashes[1]].Cached {
		t.Fatalf("expected immediate cached hits, got %+v err=%v", states, err)
	}
	waitForAllFlights(t, s)

	mu.Lock()
	got := append([]string{}, requested...)
	mu.Unlock()
	if len(got) != 2 || got[0] != hashes[0] || got[1] != hashes[1] {
		t.Fatalf("expected only top 2 aging hashes refreshed, got %v", got)
	}
	rows, err := s.DB.Availability.SharedAvailability(context.Background(), "torbox", hashes, model.AvailabilityWindow{After: time.Now().Add(-5 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	byHash := map[string]model.AIOAvailability{}
	for _, row := range rows {
		byHash[row.Hash] = row
	}
	if obs, ok := byHash[hashes[0]]; !ok || obs.Cached {
		t.Fatalf("expected hashes[0] updated to confirmed uncached, got ok=%v obs=%+v", ok, obs)
	}
	if obs, ok := byHash[hashes[1]]; !ok || !obs.Cached {
		t.Fatalf("expected hashes[1] refreshed as cached, got ok=%v obs=%+v", ok, obs)
	}
}

func TestExtraChecksGiveTheirSlotToARequest(t *testing.T) {
	ctx, s, _ := testService(t)
	c := configureDebrid(t, ctx, s, "debridlink", "torbox")
	policy, err := s.DB.Runtime.RuntimeSection(ctx, "debrid")
	if err != nil {
		t.Fatal(err)
	}
	policy.Values["cache_jobs"] = 1
	if err := s.DB.Runtime.UpdateRuntimeSection(ctx, "debrid", policy); err != nil {
		t.Fatal(err)
	}
	hashes := syntheticHashes(4)
	entered, release := make(chan struct{}), make(chan struct{})
	s.Providers = extendedProviderTest(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/torrents/checkcached":
			serveTorBoxCache(w, r, true)
		case "/seedbox/list":
			_, _ = w.Write([]byte(`{"success":true,"value":[]}`))
		case "/seedbox/add":
			var input struct{ URL string }
			_ = json.NewDecoder(r.Body).Decode(&input)
			if input.URL == hashes[1] {
				close(entered)
				<-release
			}
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"success":false,"error":"notAddTorrent"}`))
		default:
			t.Error("unexpected provider request", r.URL.Path)
		}
	})
	defer close(release)
	background := func() {
		s.Debrid.launchBackgroundChecks(ctx, "debridlink", "synthetic-key", "movie:background", hashes[:3], c, false, "playback")
	}
	canStartAgain := func() {
		t.Helper()
		waitForAllFlights(t, s)
		if len(s.Debrid.refreshCooldown) != 0 {
			t.Fatal("checks that did not run cannot start again")
		}
	}

	if !s.Debrid.slots.try(1) {
		t.Fatal("the only slot was not free")
	}
	background()
	canStartAgain()
	s.Debrid.slots.release()

	background()
	<-entered
	request, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := s.Debrid.joinFlight(request, "torbox", "synthetic-key", "movie:request", hashes[3:], c, "playback"); err != nil {
		t.Fatal("a request waited for background checks", err)
	}
	canStartAgain()
	saved, err := s.DB.Availability.AIOAvailability(ctx, "debridlink", fingerprint("synthetic-key"), hashes, model.AvailabilityWindow{After: time.Now().Add(-time.Minute)})
	if err != nil || len(saved) != 1 || saved[0].Hash != hashes[0] {
		t.Fatal("the answers received before the interruption were lost", saved, err)
	}
}

func TestExtraChecksFollowTheServiceAndNotTheRefreshSetting(t *testing.T) {
	for _, test := range []struct {
		name, service string
		status        int
		public        bool
		wantCalls     int32
	}{
		{"administrator", "torbox", http.StatusOK, false, 2},
		{"visitor", "torbox", http.StatusOK, true, 2},
		{"administrator rate limited", "torbox", http.StatusTooManyRequests, false, 1},
		{"visitor rate limited", "torbox", http.StatusTooManyRequests, true, 1},
		{"results nobody else can use", "realdebrid", http.StatusOK, false, 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, s, _ := testService(t)
			c := configureDebrid(t, ctx, s, test.service)
			c.RefreshPercent = 100
			var calls atomic.Int32
			s.Providers = extendedProviderTest(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.WriteHeader(test.status)
				if r.URL.Path == "/torrents/checkcached" {
					serveTorBoxCache(w, r, true)
				} else {
					_, _ = w.Write([]byte(`[]`))
				}
			})
			var visitor *PublicInstallation
			if test.public {
				visitor = &PublicInstallation{Services: map[string]string{test.service: "synthetic-key"}}
			}
			hashes := syntheticHashes(3)
			plan, err := s.Debrid.planAvailability(ctx, c, hashes, visitor)
			if err != nil {
				t.Fatal(err)
			}
			plan.extraChecks = 50
			if _, _, err := s.Debrid.limitedAvailabilityWithErrors(ctx, c, "movie:extra", hashes, plan, 1, release.Resource{Type: "movie"}, nil); err != nil {
				t.Fatal(err)
			}
			waitForAllFlights(t, s)
			if calls.Load() != test.wantCalls {
				t.Fatalf("made %d provider requests, want %d", calls.Load(), test.wantCalls)
			}
		})
	}
}

func TestVisitorExtraChecksRememberAllDebridMisses(t *testing.T) {
	ctx, s, _ := testService(t)
	c := configureDebrid(t, ctx, s)
	hashes := syntheticHashes(3)
	generation, err := s.DB.Availability.AIOCacheGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DB.Availability.SaveSharedAvailability(ctx, "alldebrid", model.AIOAvailability{
		Hash: hashes[0], Cached: true, CheckedAt: time.Now().Add(-time.Minute), Shareable: true, Generation: generation,
		Files: []model.AIOFile{{Path: "Example.Movie.2021.mkv", Size: 100}},
	}); err != nil {
		t.Fatal(err)
	}
	account := newAllDebridAccount()
	s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) { account.serve(w, r) })
	for range 2 {
		visitor := &PublicInstallation{Services: map[string]string{"alldebrid": "synthetic-key"}}
		plan, err := s.Debrid.planAvailability(ctx, c, hashes, visitor)
		if err != nil {
			t.Fatal(err)
		}
		plan.extraChecks = 50
		if _, _, err := s.Debrid.limitedAvailabilityWithErrors(ctx, c, "movie:misses", hashes, plan, 1, release.Resource{Type: "movie"}, nil); err != nil {
			t.Fatal(err)
		}
		waitForAllFlights(t, s)
		if account.uploads.Load() != 2 || account.left() != 0 {
			t.Fatal("the same misses were checked again, or left in the account", account.uploads.Load(), account.left())
		}
		clear(s.Debrid.refreshCooldown)
	}
}

func TestVisitorExtraChecksContinueAfterTheTimeAllowed(t *testing.T) {
	ctx, s, _ := testService(t)
	c := configureDebrid(t, ctx, s)
	c.ResponseSeconds = 1
	hashes := syntheticHashes(4)
	account := newAllDebridAccount()
	account.ready = true
	answered := make(chan struct{})
	s.Providers = providerTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v4/magnet/upload" && account.uploads.Load() == 1 {
			<-answered
		}
		account.serve(w, r)
	})
	visitor := &PublicInstallation{Services: map[string]string{"alldebrid": "synthetic-key"}}
	states, serviceErrors, err := s.Debrid.publicAvailabilityWithErrors(ctx, c, "movie:late", hashes, visitor, 2)
	close(answered)
	if err != nil || len(serviceErrors) != 0 || len(states["alldebrid"]) != 1 {
		t.Fatal("the response did not keep its only answer", states, serviceErrors, err)
	}
	waitForAllFlights(t, s)
	known, err := s.DB.Availability.SharedAvailability(ctx, "alldebrid", hashes, model.AvailabilityWindow{After: time.Now().Add(-time.Minute)})
	if err != nil || len(known) != 3 {
		t.Fatal("the extra checks did not continue where the response stopped", len(known), err)
	}
}
