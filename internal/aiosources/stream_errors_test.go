package aiosources

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/release"
	"github.com/theo-bnts/aiosources/internal/stremio"
)

func splitErrorAndPlayableStreams(base string, streams []stremio.Stream) (errorsList, playable []stremio.Stream) {
	prefix := strings.TrimRight(base, "/") + "/stremio/errors/"
	for _, stream := range streams {
		if strings.HasPrefix(stream.URL, prefix) {
			errorsList = append(errorsList, stream)
		} else {
			playable = append(playable, stream)
		}
	}
	return errorsList, playable
}

func TestPublicAllDebridBudgetCutoffAfterProgressEmitsNoTimeoutNotice(t *testing.T) {
	for _, firstCached := range []bool{true, false} {
		name := "first_uncached"
		if firstCached {
			name = "first_cached"
		}
		t.Run(name, func(t *testing.T) {
			ctx, s, conn := testService(t)
			h1 := strings.Repeat("1", 40)
			h2 := strings.Repeat("2", 40)
			seedMovie(t, ctx, s, conn, "source", "one", h1)
			seedMovie(t, ctx, s, conn, "source", "two", h2)
			c, _ := s.DB.AIOConfig(ctx)
			c.ResponseSeconds = 2
			c.Trackers["source"] = model.AIOTracker{Private: false}
			if err := s.SaveConfig(ctx, c); err != nil {
				t.Fatal(err)
			}
			var uploads atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v4.1/magnet/status":
					fmt.Fprint(w, `{"status":"success","data":{"magnets":[]}}`)
				case "/v4/magnet/upload":
					_ = r.ParseForm()
					hash := r.Form.Get("magnets[]")
					n := uploads.Add(1)
					if n == 1 {
						fmt.Fprintf(w, `{"status":"success","data":{"magnets":[{"id":11,"hash":%q,"ready":%t}]}}`, hash, firstCached)
						return
					}
					<-r.Context().Done()
				case "/v4/magnet/files":
					fmt.Fprint(w, `{"status":"success","data":{"magnets":[{"id":11,"files":[{"n":"Example.Movie.2021.mkv","s":100,"l":"https://cdn.example/one"}]}]}}`)
				case "/v4/magnet/delete":
					fmt.Fprint(w, `{"status":"success","data":{"message":"deleted"}}`)
				default:
					t.Errorf("unexpected endpoint %s", r.URL.Path)
					w.WriteHeader(500)
				}
			}))
			defer upstream.Close()
			s.Providers.ADBase, s.Providers.Client = upstream.URL, upstream.Client()

			reqCtx, cancel := context.WithTimeout(ctx, 1100*time.Millisecond)
			defer cancel()
			visitor := &PublicInstallation{Services: map[string]string{"alldebrid": "visitor-key-budget"}}
			streams, err := s.Player.PublicStreams(reqCtx, "https://public.example", "cfg", "movie", "tt1234567", visitor)
			if err != nil {
				t.Fatal(err)
			}
			errorCards, playable := splitErrorAndPlayableStreams("https://public.example", streams)
			if len(errorCards) != 0 {
				t.Fatalf("expected no false timeout card after progress, got %+v", errorCards)
			}
			if len(playable) != 2 {
				t.Fatalf("expected 2 playable streams, got %d", len(playable))
			}
		})
	}
}

func TestGenuineProviderTimeoutWithZeroProgressEmitsTimeoutNotice(t *testing.T) {
	for _, public := range []bool{false, true} {
		mode := "private"
		if public {
			mode = "public"
		}
		t.Run(mode, func(t *testing.T) {
			ctx, s, conn := testService(t)
			hash := strings.Repeat("a", 40)
			seedMovie(t, ctx, s, conn, "source", "one", hash)
			c, _ := s.DB.AIOConfig(ctx)
			c.ResponseSeconds = 2
			c.Trackers["source"] = model.AIOTracker{Private: true}
			if !public {
				if err := s.Vault.Put(ctx, "ad", "admin-key-timeout"); err != nil {
					t.Fatal(err)
				}
				c.AllDebridSecret = "ad"
			}
			if err := s.SaveConfig(ctx, c); err != nil {
				t.Fatal(err)
			}
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				<-r.Context().Done()
			}))
			defer upstream.Close()
			s.Providers.ADBase, s.Providers.Client = upstream.URL, upstream.Client()

			reqCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
			defer cancel()
			var streams []stremio.Stream
			var err error
			if public {
				visitor := &PublicInstallation{Services: map[string]string{"alldebrid": "visitor-key-timeout"}}
				streams, err = s.Player.PublicStreams(reqCtx, "https://public.example", "cfg", "movie", "tt1234567", visitor)
			} else {
				token := testPrivateToken(t, ctx, s)
				streams, err = s.Player.Streams(reqCtx, "https://public.example", token, "movie", "tt1234567")
			}
			if err != nil {
				t.Fatal(err)
			}
			errorCards, playable := splitErrorAndPlayableStreams("https://public.example", streams)
			if len(playable) != 0 || len(errorCards) != 1 {
				t.Fatalf("expected 1 timeout error card and 0 playable streams, got errors=%+v playable=%d", errorCards, len(playable))
			}
			if !strings.Contains(errorCards[0].Title, "AllDebrid timed out") || errorCards[0].URL != "https://public.example/stremio/errors/provider_unavailable.mp4" {
				t.Fatalf("unexpected timeout card: %+v", errorCards[0])
			}
		})
	}
}

func TestPublicCheckPreemptsBackgroundRefreshAndQueueWaitEmitsNoTimeoutNotice(t *testing.T) {
	ctx, s, conn := testService(t)
	refreshHash := strings.Repeat("1", 40)
	liveHash := strings.Repeat("2", 40)
	seedMovie(t, ctx, s, conn, "source", "live", liveHash)
	c, _ := s.DB.AIOConfig(ctx)
	c.CacheMinutes = 60
	c.ResponseSeconds = 2
	c.Trackers["source"] = model.AIOTracker{Private: false}
	if err := s.SaveConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	generation, err := s.DB.Availability.AIOCacheGeneration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	agingAt := time.Now().UTC().Truncate(time.Microsecond).Add(-45 * time.Minute)
	if err := s.DB.Availability.SaveSharedAvailability(ctx, "alldebrid", model.AIOAvailability{
		Hash:       refreshHash,
		Cached:     true,
		CheckedAt:  agingAt,
		Shareable:  true,
		Generation: generation,
		Files:      []model.AIOFile{{Path: "Aging.mkv", Size: 100}},
	}); err != nil {
		t.Fatal(err)
	}

	refreshEntered := make(chan struct{})
	refreshCanceled := make(chan struct{})
	liveEntered := make(chan struct{})
	liveRelease := make(chan struct{})
	var liveOnce sync.Once
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if auth == "Bearer refresh-visitor-key" {
			select {
			case refreshEntered <- struct{}{}:
			default:
			}
			<-r.Context().Done()
			select {
			case refreshCanceled <- struct{}{}:
			default:
			}
			return
		}
		if auth == "Bearer live-visitor-1" {
			liveOnce.Do(func() { close(liveEntered) })
			switch r.URL.Path {
			case "/v4.1/magnet/status":
				select {
				case <-liveRelease:
				case <-r.Context().Done():
					return
				}
				fmt.Fprintf(w, `{"status":"success","data":{"magnets":[{"id":9,"hash":%q,"statusCode":4}]}}`, liveHash)
			case "/v4/magnet/files":
				fmt.Fprint(w, `{"status":"success","data":{"magnets":[{"id":9,"files":[{"n":"Example.Movie.2021.mkv","s":100,"l":"https://cdn.example/live"}]}]}}`)
			default:
				t.Errorf("unexpected endpoint %s", r.URL.Path)
				w.WriteHeader(500)
			}
			return
		}
		t.Errorf("unexpected caller key %q", auth)
		w.WriteHeader(401)
	}))
	defer upstream.Close()
	s.Providers.ADBase, s.Providers.Client = upstream.URL, upstream.Client()

	// Start background aging refresh holding public_checks=1.
	s.Debrid.launchBackgroundChecks(ctx, "alldebrid", "refresh-visitor-key", "movie:aging", []string{refreshHash}, c, true, "public")
	select {
	case <-refreshEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("background aging refresh did not start")
	}

	// Live visitor 1 must preempt the background refresh and acquire public_checks=1.
	live1Done := make(chan []stremio.Stream, 1)
	go func() {
		visitor := &PublicInstallation{Services: map[string]string{"alldebrid": "live-visitor-1"}}
		streams, err := s.Player.PublicStreams(ctx, "https://public.example", "cfg1", "movie", "tt1234567", visitor)
		if err != nil {
			t.Errorf("live visitor 1 failed: %v", err)
		}
		live1Done <- streams
	}()

	select {
	case <-refreshCanceled:
	case <-time.After(3 * time.Second):
		t.Fatal("live visitor did not preempt background public aging refresh")
	}
	select {
	case <-liveEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("live visitor 1 did not proceed after preemption")
	}

	// Live visitor 2 waits on public_checks=1 until its short budget expires:
	// it must NOT receive a fake "AllDebrid timed out" card.
	waitCtx, cancelWait := context.WithTimeout(ctx, 350*time.Millisecond)
	defer cancelWait()
	visitor2 := &PublicInstallation{Services: map[string]string{"alldebrid": "live-visitor-2"}}
	streams2, err := s.Player.PublicStreams(waitCtx, "https://public.example", "cfg2", "movie", "tt1234567", visitor2)
	if err != nil {
		t.Fatal(err)
	}
	errorCards2, _ := splitErrorAndPlayableStreams("https://public.example", streams2)
	if len(errorCards2) != 0 {
		t.Fatalf("expected no false timeout card when waiting on local public_checks queue, got %+v", errorCards2)
	}

	close(liveRelease)
	streams1 := <-live1Done
	errorCards1, playable1 := splitErrorAndPlayableStreams("https://public.example", streams1)
	if len(errorCards1) != 0 || len(playable1) != 1 || playable1[0].Hints.Cached == nil || !*playable1[0].Hints.Cached {
		t.Fatalf("expected live visitor 1 to succeed with cached stream, got errors=%+v playable=%+v", errorCards1, playable1)
	}
	waitForAllFlights(t, s)
}

func TestStreamSuppressesTransientErrorOverCachedStreamButKeepsAccountError(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    int
		body      string
		wantError string
	}{
		{name: "transient_503_suppressed", status: http.StatusServiceUnavailable, body: "", wantError: ""},
		{name: "auth_error_kept", status: http.StatusUnauthorized, body: `{"status":"error","error":{"code":"AUTH_BAD_APIKEY"}}`, wantError: "authentication.mp4"},
		{name: "subscription_error_kept", status: http.StatusForbidden, body: `{"status":"error","error":{"code":"MUST_BE_PREMIUM"}}`, wantError: "subscription.mp4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, s, conn := testService(t)
			cachedHash := strings.Repeat("a", 40)
			missingHash := strings.Repeat("b", 40)
			seedMovie(t, ctx, s, conn, "source", "cached", cachedHash)
			seedMovie(t, ctx, s, conn, "source", "missing", missingHash)
			c, _ := s.DB.AIOConfig(ctx)
			c.ResponseSeconds = 2
			c.Trackers["source"] = model.AIOTracker{Private: true}
			if err := s.SaveConfig(ctx, c); err != nil {
				t.Fatal(err)
			}
			generation, _ := s.DB.Availability.AIOCacheGeneration(ctx)
			if err := s.DB.Availability.SaveSharedAvailability(ctx, "alldebrid", model.AIOAvailability{
				Hash:       cachedHash,
				Cached:     true,
				CheckedAt:  time.Now(),
				Shareable:  true,
				Generation: generation,
				Files:      []model.AIOFile{{Path: "Example.Movie.2021.mkv", Size: 100}},
			}); err != nil {
				t.Fatal(err)
			}
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				if tc.body != "" {
					fmt.Fprint(w, tc.body)
				}
			}))
			defer upstream.Close()
			s.Providers.ADBase, s.Providers.Client = upstream.URL, upstream.Client()

			visitor := &PublicInstallation{Services: map[string]string{"alldebrid": "visitor-key-" + tc.name}}
			streams, err := s.Player.PublicStreams(ctx, "https://public.example", "cfg", "movie", "tt1234567", visitor)
			if err != nil {
				t.Fatal(err)
			}
			errorCards, playable := splitErrorAndPlayableStreams("https://public.example", streams)
			if len(playable) != 1 {
				t.Fatalf("expected 1 cached stream, got %d", len(playable))
			}
			if tc.wantError == "" {
				if len(errorCards) != 0 {
					t.Fatalf("expected transient error suppressed over cached stream, got %+v", errorCards)
				}
			} else {
				if len(errorCards) != 1 || !strings.HasSuffix(errorCards[0].URL, "/"+tc.wantError) {
					t.Fatalf("expected account error card %q, got %+v", tc.wantError, errorCards)
				}
			}
		})
	}
}

func TestLimitedAvailabilityChecksServicesConcurrentlyAndCancelsSlowService(t *testing.T) {
	ctx, s, conn := testService(t)
	hash := strings.Repeat("a", 40)
	seedMovie(t, ctx, s, conn, "source", "one", hash)
	c, _ := s.DB.AIOConfig(ctx)
	c.ResponseSeconds = 5
	c.Trackers["source"] = model.AIOTracker{Private: false}
	if err := s.SaveConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	adStarted := make(chan struct{})
	adCanceled := make(chan struct{})
	var adOnce sync.Once
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v4.1/magnet/status":
			adOnce.Do(func() { close(adStarted) })
			<-r.Context().Done()
			close(adCanceled)
		case "/torrents/checkcached":
			select {
			case <-adStarted:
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
						"files": []any{map[string]any{"id": 1, "name": "Example.Movie.2021.mkv", "size": 100}},
					},
				},
			})
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
			w.WriteHeader(500)
		}
	}))
	defer upstream.Close()
	s.Providers.ADBase, s.Providers.TBBase, s.Providers.Client = upstream.URL, upstream.URL, upstream.Client()

	visitor := &PublicInstallation{
		Preferences: model.StreamPreferences{Mode: "all", ResultPreferences: model.ResultPreferences{MaxCached: 1}},
		Services:    map[string]string{"alldebrid": "visitor-ad", "torbox": "visitor-tb"},
	}
	start := time.Now()
	streams, err := s.Player.PublicStreams(ctx, "https://public.example", "cfg", "movie", "tt1234567", visitor)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("slow AllDebrid starved fast TorBox (took %s)", elapsed)
	}
	select {
	case <-adCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("slow AllDebrid was not canceled when TorBox satisfied max_cached")
	}
	errorCards, playable := splitErrorAndPlayableStreams("https://public.example", streams)
	if len(errorCards) != 0 {
		t.Fatalf("expected no false timeout card on canceled slow service, got %+v", errorCards)
	}
	foundTBCached := false
	for _, stream := range playable {
		if strings.Contains(stream.Name, "TB+") && stream.Hints.Cached != nil && *stream.Hints.Cached {
			foundTBCached = true
		}
	}
	if !foundTBCached {
		t.Fatalf("expected cached TorBox stream, got %+v", playable)
	}
}

func TestUnlimitedAvailabilityDetachedFlightEmitsNoFalseTimeoutNotice(t *testing.T) {
	ctx, s, conn := testService(t)
	hash := strings.Repeat("a", 40)
	seedMovie(t, ctx, s, conn, "source", "one", hash)
	if err := s.Vault.Put(ctx, "tb", "admin-tb-key"); err != nil {
		t.Fatal(err)
	}
	c, _ := s.DB.AIOConfig(ctx)
	c.TorBoxSecret = "tb"
	c.ResponseSeconds = 2
	c.Trackers["source"] = model.AIOTracker{Private: false}
	if err := s.SaveConfig(ctx, c); err != nil {
		t.Fatal(err)
	}
	releaseUpstream := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-releaseUpstream:
		case <-r.Context().Done():
			return
		}
		fmt.Fprintf(w, `{"success":true,"data":{%q:{"hash":%q,"name":"Example","size":100,"files":[{"id":1,"name":"Example.Movie.2021.mkv","size":100}]}}}`, hash, hash)
	}))
	defer upstream.Close()
	defer close(releaseUpstream)
	s.Providers.TBBase, s.Providers.Client = upstream.URL, upstream.Client()

	// Use availabilityWithErrors directly with a short request deadline while the
	// detached background flight keeps running without error.
	reqCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	_, serviceErrors, err := s.Debrid.availabilityWithErrors(reqCtx, c, "movie:imdb:1234567", []string{hash}, "playback")
	if err != nil {
		t.Fatal(err)
	}
	if len(serviceErrors) != 0 {
		t.Fatalf("expected no false timeout notice for healthy running flight, got %+v", serviceErrors)
	}
}

func TestPerItemAndCleanupErrorsDoNotEmitServiceWideNotices(t *testing.T) {
	for name, bad := range map[string]struct{ upload, files string }{
		"refused":            {upload: `{"error":{"code":"MAGNET_INVALID_URI"}}`},
		"unknown_refusal":    {upload: `{"error":{"code":"SYNTHETIC_UNKNOWN"}}`},
		"unusable_file_list": {files: `[{"n":"files","s":{"example.xml":10},"l":"https://cdn.example/bad"}]`},
	} {
		t.Run("public_alldebrid_skips_per_item_error_"+name, func(t *testing.T) {
			ctx, s, conn := testService(t)
			badHash := strings.Repeat("1", 40)
			goodHash := strings.Repeat("2", 40)
			seedMovie(t, ctx, s, conn, "source", "bad", badHash)
			seedMovie(t, ctx, s, conn, "source", "good", goodHash)
			c, _ := s.DB.AIOConfig(ctx)
			c.ResponseSeconds = 5
			c.Trackers["source"] = model.AIOTracker{Private: false}
			if err := s.SaveConfig(ctx, c); err != nil {
				t.Fatal(err)
			}
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v4.1/magnet/status":
					fmt.Fprint(w, `{"status":"success","data":{"magnets":[]}}`)
				case "/v4/magnet/upload":
					_ = r.ParseForm()
					hash := r.Form.Get("magnets[]")
					id := 22
					if hash == badHash {
						if bad.upload != "" {
							fmt.Fprintf(w, `{"status":"success","data":{"magnets":[%s]}}`, bad.upload)
							return
						}
						id = 11
					}
					fmt.Fprintf(w, `{"status":"success","data":{"magnets":[{"id":%d,"hash":%q,"ready":true}]}}`, id, hash)
				case "/v4/magnet/files":
					_ = r.ParseForm()
					if r.Form.Get("id[]") == "11" {
						fmt.Fprintf(w, `{"status":"success","data":{"magnets":[{"id":11,"files":%s}]}}`, bad.files)
						return
					}
					fmt.Fprint(w, `{"status":"success","data":{"magnets":[{"id":22,"files":[{"n":"Example.Movie.2021.mkv","s":100,"l":"https://cdn.example/good"}]}]}}`)
				case "/v4/magnet/delete":
					fmt.Fprint(w, `{"status":"success","data":{"message":"deleted"}}`)
				default:
					t.Errorf("unexpected endpoint %s", r.URL.Path)
					w.WriteHeader(500)
				}
			}))
			defer upstream.Close()
			s.Providers.ADBase, s.Providers.Client = upstream.URL, upstream.Client()

			visitor := &PublicInstallation{
				Preferences: model.StreamPreferences{Mode: "all", ResultPreferences: model.ResultPreferences{MaxCached: 1}},
				Services:    map[string]string{"alldebrid": "visitor-ad-per-item"},
			}
			streams, err := s.Player.PublicStreams(ctx, "https://public.example", "cfg", "movie", "tt1234567", visitor)
			if err != nil {
				t.Fatal(err)
			}
			errorCards, playable := splitErrorAndPlayableStreams("https://public.example", streams)
			if len(errorCards) != 0 {
				t.Fatalf("expected no service-wide error card on single invalid hash, got %+v", errorCards)
			}
			cachedCount := 0
			for _, stream := range playable {
				if stream.Hints.Cached != nil && *stream.Hints.Cached {
					cachedCount++
				}
			}
			if cachedCount != 1 {
				t.Fatalf("expected good hash to be checked and cached, got %+v", playable)
			}
		})
	}

	t.Run("public_debridlink_skips_per_item_error", func(t *testing.T) {
		ctx, s, _ := testService(t)
		badHash := strings.Repeat("1", 40)
		goodHash := strings.Repeat("2", 40)
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/seedbox/list":
				fmt.Fprint(w, `{"success":true,"value":[]}`)
			case "/seedbox/add":
				var body struct {
					URL string `json:"url"`
				}
				_ = json.NewDecoder(r.Body).Decode(&body)
				if body.URL == badHash {
					fmt.Fprint(w, `{"success":true,"value":{"id":"bad"}}`)
					return
				}
				fmt.Fprintf(w, `{"success":true,"value":{"id":"good","hashString":%q,"downloadPercent":100,"files":[{"name":"Example.mkv","size":100,"downloadPercent":100,"downloadUrl":"https://cdn.example/good"}]}}`, goodHash)
			case "/seedbox/good/remove":
				fmt.Fprint(w, `{"success":true,"value":["good"]}`)
			default:
				t.Errorf("unexpected endpoint %s", r.URL.Path)
				w.WriteHeader(500)
			}
		}))
		defer upstream.Close()
		s.Providers.DLBase, s.Providers.Client = upstream.URL, upstream.Client()

		items, err := s.Debrid.checkProviderAvailability(ctx, "debridlink", "visitor-dl-key", []string{badHash, goodHash}, true)
		if err != nil || len(items) != 1 || items[0].Hash != goodHash || !items[0].Cached {
			t.Fatalf("expected Debrid-Link to skip malformed item and return good hash, got items=%+v err=%v", items, err)
		}
	})

	t.Run("private_checkADResource_ignores_single_item_error", func(t *testing.T) {
		ctx, s, _ := testService(t)
		badHash := strings.Repeat("1", 40)
		goodHash := strings.Repeat("2", 40)
		c, _ := s.DB.AIOConfig(ctx)
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v4.1/magnet/status":
				fmt.Fprint(w, `{"status":"success","data":{"magnets":[]}}`)
			case "/v4/magnet/upload":
				_ = r.ParseForm()
				hash := r.Form.Get("magnets[]")
				if hash == badHash {
					fmt.Fprint(w, `{"status":"success","data":{"magnets":[{"id":1,"hash":"bad"}]}}`)
					return
				}
				fmt.Fprintf(w, `{"status":"success","data":{"magnets":[{"id":2,"hash":%q,"ready":true}]}}`, hash)
			case "/v4/magnet/files":
				fmt.Fprint(w, `{"status":"success","data":{"magnets":[{"id":2,"files":[{"n":"Example.mkv","s":100,"l":"https://cdn.example/good"}]}]}}`)
			case "/v4/magnet/delete":
				fmt.Fprint(w, `{"status":"success","data":{"message":"deleted"}}`)
			default:
				t.Errorf("unexpected endpoint %s", r.URL.Path)
				w.WriteHeader(500)
			}
		}))
		defer upstream.Close()
		s.Providers.ADBase, s.Providers.Client = upstream.URL, upstream.Client()

		if err := s.Debrid.checkResourceTriggered(ctx, "alldebrid", "admin-ad-key", "movie:per-item", []string{badHash, goodHash}, c, "playback"); err != nil {
			t.Fatalf("expected checkResource to succeed when one item failed with invalid response, got %v", err)
		}
		items, err := s.DB.Availability.AIOAvailability(ctx, "alldebrid", fingerprint("admin-ad-key"), []string{goodHash}, time.Now().Add(-time.Hour))
		if err != nil || len(items) != 1 || !items[0].Cached {
			t.Fatalf("expected good item saved, got %+v err=%v", items, err)
		}
	})

	t.Run("public_alldebrid_cleanup_503_stops_batch_without_error_card", func(t *testing.T) {
		ctx, s, conn := testService(t)
		h1 := strings.Repeat("1", 40)
		h2 := strings.Repeat("2", 40)
		seedMovie(t, ctx, s, conn, "source", "one", h1)
		seedMovie(t, ctx, s, conn, "source", "two", h2)
		c, _ := s.DB.AIOConfig(ctx)
		c.ResponseSeconds = 5
		c.Trackers["source"] = model.AIOTracker{Private: true}
		if err := s.SaveConfig(ctx, c); err != nil {
			t.Fatal(err)
		}
		var uploads atomic.Int32
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v4.1/magnet/status":
				fmt.Fprint(w, `{"status":"success","data":{"magnets":[]}}`)
			case "/v4/magnet/upload":
				_ = r.ParseForm()
				uploads.Add(1)
				fmt.Fprintf(w, `{"status":"success","data":{"magnets":[{"id":33,"hash":%q,"ready":true}]}}`, r.Form.Get("magnets[]"))
			case "/v4/magnet/files":
				fmt.Fprint(w, `{"status":"success","data":{"magnets":[{"id":33,"files":[{"n":"Example.Movie.2021.mkv","s":100,"l":"https://cdn.example/one"}]}]}}`)
			case "/v4/magnet/delete":
				w.WriteHeader(http.StatusServiceUnavailable)
			default:
				t.Errorf("unexpected endpoint %s", r.URL.Path)
				w.WriteHeader(500)
			}
		}))
		defer upstream.Close()
		s.Providers.ADBase, s.Providers.Client = upstream.URL, upstream.Client()

		visitor := &PublicInstallation{Services: map[string]string{"alldebrid": "visitor-ad-cleanup"}}
		plan, err := s.Debrid.planAvailability(ctx, c, []string{h1, h2}, visitor)
		if err != nil {
			t.Fatal(err)
		}
		_, serviceErrors, err := s.Debrid.limitedAvailabilityWithErrors(ctx, c, "movie:cleanup", []string{h1, h2}, plan, 2, release.Resource{Type: "movie"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if uploads.Load() != 1 {
			t.Fatalf("expected cleanup failure to stop further probes, got %d uploads", uploads.Load())
		}
		if len(serviceErrors) != 0 {
			t.Fatalf("expected no service-wide notice on cleanup 503, got %+v", serviceErrors)
		}
		streams, err := s.Player.PublicStreams(ctx, "https://public.example", "cfg", "movie", "tt1234567", visitor)
		if err != nil {
			t.Fatal(err)
		}
		errorCards, playable := splitErrorAndPlayableStreams("https://public.example", streams)
		if len(errorCards) != 0 || len(playable) != 2 || !*playable[0].Hints.Cached || !*playable[1].Hints.Cached {
			t.Fatalf("expected cached streams without error card after cleanup 503, got errors=%+v playable=%+v", errorCards, playable)
		}
		// Ensure cleanup error still satisfies StopChecks.
		if !debrid.StopChecks(&debrid.CleanupError{Cause: debrid.NewError("provider_unavailable", "")}) {
			t.Fatal("CleanupError must satisfy StopChecks")
		}
	})
}
