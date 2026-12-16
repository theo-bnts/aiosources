package aiosource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestStremioErrorVideosEmbeddedAndAllowlisted(t *testing.T) {
	expectedSlugs := []string{
		"authentication",
		"subscription",
		"pending",
		"not_cached",
		"account_limit",
		"rate_limit",
		"no_matching_file",
		"file_too_large",
		"release_unavailable",
		"provider_unavailable",
	}
	for _, slug := range expectedSlugs {
		data, ok := StremioErrorVideo(slug)
		if !ok || len(data) < 1024 || string(data[4:8]) != "ftyp" {
			t.Fatalf("expected valid embedded MP4 for %q, ok=%v len=%d", slug, ok, len(data))
		}
	}
	for _, bad := range []string{"", "unknown", "../authentication", "authentication.mp4", "..\\pending"} {
		if data, ok := StremioErrorVideo(bad); ok || data != nil {
			t.Fatalf("expected allowlist rejection for %q", bad)
		}
	}
}

func TestStremioPlaybackErrorInfoMapping(t *testing.T) {
	cases := []struct {
		name      string
		err       error
		wantCode  string
		wantSlug  string
		wantRetry int
		wantOK    bool
	}{
		{name: "nil", err: nil, wantOK: false},
		{name: "pending", err: ErrPending, wantCode: "pending", wantSlug: "pending", wantRetry: 10, wantOK: true},
		{name: "authentication", err: newProviderError("authentication", ""), wantCode: "authentication", wantSlug: "authentication", wantOK: true},
		{name: "subscription", err: newProviderError("subscription", ""), wantCode: "subscription", wantSlug: "subscription", wantOK: true},
		{name: "not_cached", err: newProviderError("not_cached", ""), wantCode: "not_cached", wantSlug: "not_cached", wantOK: true},
		{name: "account_limit", err: newProviderError("account_limit", ""), wantCode: "account_limit", wantSlug: "account_limit", wantOK: true},
		{name: "rate_limit", err: newProviderError("rate_limit", "45"), wantCode: "rate_limit", wantSlug: "rate_limit", wantRetry: 45, wantOK: true},
		{name: "file_too_large", err: newProviderError("file_too_large", ""), wantCode: "file_too_large", wantSlug: "file_too_large", wantOK: true},
		{name: "invalid_torrent", err: newProviderError("invalid_torrent", ""), wantCode: "invalid_torrent", wantSlug: "release_unavailable", wantOK: true},
		{name: "transfer_failed", err: newProviderError("transfer_failed", ""), wantCode: "transfer_failed", wantSlug: "release_unavailable", wantOK: true},
		{name: "not_found", err: newProviderError("not_found", ""), wantCode: "not_found", wantSlug: "release_unavailable", wantOK: true},
		{name: "provider_unavailable", err: newProviderError("provider_unavailable", "15"), wantCode: "provider_unavailable", wantSlug: "provider_unavailable", wantRetry: 15, wantOK: true},
		{name: "timeout_provider", err: newProviderError("timeout", ""), wantCode: "timeout", wantSlug: "provider_unavailable", wantRetry: 60, wantOK: true},
		{name: "invalid_response_provider", err: newProviderError("invalid_response", ""), wantCode: "invalid_response", wantSlug: "provider_unavailable", wantOK: true},
		{name: "no_matching_file", err: ErrNoMatchingFile, wantCode: "no_matching_file", wantSlug: "no_matching_file", wantOK: true},
		{name: "invalid_response", err: ErrInvalidResponse, wantCode: "invalid_response", wantSlug: "provider_unavailable", wantOK: true},
		{name: "deadline_exceeded", err: context.DeadlineExceeded, wantCode: "timeout", wantSlug: "provider_unavailable", wantOK: true},
		{name: "auth", err: ErrAuth, wantOK: false},
		{name: "invalid", err: model.ErrInvalid, wantOK: false},
		{name: "model_not_found", err: model.ErrNotFound, wantOK: false},
		{name: "canceled", err: context.Canceled, wantOK: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, slug, retryAfter, ok := StremioPlaybackErrorInfo(tc.err)
			if ok != tc.wantOK || code != tc.wantCode || slug != tc.wantSlug || retryAfter != tc.wantRetry {
				t.Fatalf("got (%q, %q, %d, %v), want (%q, %q, %d, %v)", code, slug, retryAfter, ok, tc.wantCode, tc.wantSlug, tc.wantRetry, tc.wantOK)
			}
		})
	}
}

func TestStremioErrorStreamAudienceAndFormat(t *testing.T) {
	stream := stremioErrorStream("https://addon.example/", "alldebrid", "authentication", "admin")
	if stream.URL != "https://addon.example/stremio/errors/authentication.mp4" {
		t.Fatalf("unexpected stream URL: %q", stream.URL)
	}
	if stream.InfoHash != "" || stream.Hints.BingeGroup != "" || stream.Hints.Filename != "" || stream.Hints.NotWebReady {
		t.Fatalf("error stream set unexpected playback/binge hints: %+v", stream)
	}
	if !strings.Contains(stream.Title, "Administration → Security → Secrets") {
		t.Fatalf("expected admin guidance, got %q", stream.Title)
	}

	raw, err := json.Marshal(stream)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{`"bingeGroup"`, `"filename"`, `"infoHash"`, `"externalUrl"`} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("error stream JSON unexpectedly contained %s: %s", forbidden, raw)
		}
	}

	httpStream := stremioErrorStream("http://localhost:8080", "torbox", "subscription", "instance")
	if !httpStream.Hints.NotWebReady {
		t.Fatal("expected NotWebReady=true for http:// origin")
	}
	if !strings.Contains(httpStream.Title, "Contact the instance administrator") {
		t.Fatalf("expected instance guidance, got %q", httpStream.Title)
	}

	personal := stremioErrorStream("https://addon.example", "realdebrid", "subscription", "personal")
	if !strings.Contains(personal.Title, "update your key in AIOSources") {
		t.Fatalf("expected personal guidance, got %q", personal.Title)
	}
}

func TestServiceNoticesRecordExpireClearAndBound(t *testing.T) {
	s := &Service{}
	const key = "synthetic-service-notice-key"

	// Transient and per-item failures never enter the 5-minute stream notice cache.
	for _, ignored := range []error{ErrPending, model.ErrInvalid, newProviderError("not_found", ""), newProviderError("rate_limit", ""), context.Canceled} {
		s.updateServiceNotice("alldebrid", key, ignored)
		if got := s.serviceNotice("alldebrid", key); got != "" {
			t.Fatalf("expected %v to be ignored, got notice %q", ignored, got)
		}
	}

	s.updateServiceNotice("alldebrid", key, newProviderError("authentication", ""))
	if got := s.serviceNotice("alldebrid", key); got != "authentication" {
		t.Fatalf("expected authentication notice, got %q", got)
	}

	// Clearing via err == nil removes the notice immediately.
	s.updateServiceNotice("alldebrid", key, nil)
	if got := s.serviceNotice("alldebrid", key); got != "" {
		t.Fatalf("expected cleared notice, got %q", got)
	}

	// ErrAuth maps to authentication notice; expired entries purge on read.
	s.updateServiceNotice("torbox", key, ErrAuth)
	if got := s.serviceNotice("torbox", key); got != "authentication" {
		t.Fatalf("expected authentication notice from ErrAuth, got %q", got)
	}
	cacheKey := "torbox:" + fingerprint(key)
	s.mu.Lock()
	entry := s.serviceNotices[cacheKey]
	entry.expires = time.Now().Add(-time.Second)
	s.serviceNotices[cacheKey] = entry
	s.mu.Unlock()
	if got := s.serviceNotice("torbox", key); got != "" {
		t.Fatalf("expected expired notice to clear, got %q", got)
	}

	// Bounded cache evicts oldest when full.
	for i := range maxServiceNoticeEntries + 25 {
		s.recordServiceNotice("alldebrid", "key-"+strconv.Itoa(i), "subscription")
	}
	s.mu.Lock()
	count := len(s.serviceNotices)
	s.mu.Unlock()
	if count != maxServiceNoticeEntries {
		t.Fatalf("expected cache bounded to %d entries, got %d", maxServiceNoticeEntries, count)
	}
}

func TestHideErrorsPreferenceRoundTrip(t *testing.T) {
	compact, err := WithInstallationPreferences("tok", model.StreamPreferences{Language: "fr", Mode: "all"})
	if err != nil || compact != "tok~fr~all" {
		t.Fatalf("expected compact token when HideErrors=false, got %q err=%v", compact, err)
	}
	encoded, err := WithInstallationPreferences("tok", model.StreamPreferences{Language: "fr", Mode: "all", HideErrors: true})
	if err != nil || !strings.HasPrefix(encoded, "tok~v1~") {
		t.Fatalf("expected versioned token when HideErrors=true, got %q err=%v", encoded, err)
	}
	token, prefs, err := InstallationPreferences(encoded)
	if err != nil || token != "tok" || !prefs.HideErrors || prefs.Language != "fr" {
		t.Fatalf("unexpected decoded preferences: token=%q prefs=%+v err=%v", token, prefs, err)
	}
	defaultManifest := InstallationManifest(model.StreamPreferences{Mode: "all"})
	hiddenManifest := InstallationManifest(model.StreamPreferences{Mode: "all", HideErrors: true})
	if defaultManifest["id"] == hiddenManifest["id"] {
		t.Fatal("expected distinct manifest id when HideErrors=true")
	}
}

func TestPremiumizeHTTP200MessageClassification(t *testing.T) {
	const rawSecret = "secret-internal-token"
	cases := []struct {
		message  string
		wantCode string
	}{
		{"Not logged in (" + rawSecret + ")", "authentication"},
		{"Customer is not premium", "subscription"},
		{"Too many requests, slow down", "rate_limit"},
		{"Fair use limit exceeded", "account_limit"},
		{"Torrent is too large", "file_too_large"},
		{"File not found or deleted", "not_found"},
		{"Server under maintenance temporarily", "provider_unavailable"},
		{"Invalid magnet URI", "invalid_torrent"},
		{"Unexpected failure " + rawSecret, "provider_error"},
	}
	for _, tc := range cases {
		body, _ := json.Marshal(map[string]any{
			"status":  "error",
			"message": tc.message,
		})
		pe := decodeProviderError("premiumize", body)
		if pe == nil || pe.Code != tc.wantCode {
			t.Fatalf("message %q: got %+v, want code %q", tc.message, pe, tc.wantCode)
		}
		if strings.Contains(pe.Error(), rawSecret) {
			t.Fatalf("provider error leaked raw upstream text: %q", pe.Error())
		}
	}
}

func TestTorBoxDownloadStateAndAllDebridValidateKey(t *testing.T) {
	const hash = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	t.Run("torbox_download_states", func(t *testing.T) {
		for _, tc := range []struct {
			state    string
			wantCode string
			wantPend bool
		}{
			{"error", "transfer_failed", false},
			{"failed", "transfer_failed", false},
			{"dead", "transfer_failed", false},
			{"downloading", "", true},
		} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/torrents/createtorrent":
					fmt.Fprintf(w, `{"success":true,"data":{"torrent_id":42,"hash":%q}}`, hash)
				case "/torrents/mylist":
					fmt.Fprintf(w, `{"success":true,"data":{"hash":%q,"download_state":%q,"download_finished":false,"download_present":false,"files":[]}}`, hash, tc.state)
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			p := NewProviderHTTP()
			p.TBBase, p.Client = srv.URL, srv.Client()
			_, _, _, err := p.tbPrepare(context.Background(), "tb-key", hash, "magnet:?xt=urn:btih:"+hash, Resource{Type: "movie"}, false, "")
			srv.Close()
			if tc.wantPend {
				if !errors.Is(err, ErrPending) {
					t.Fatalf("state %q: expected ErrPending unwrap, got %v", tc.state, err)
				}
			} else if got := providerFailureCode(err); got != tc.wantCode {
				t.Fatalf("state %q: got code %q, want %q (err=%v)", tc.state, got, tc.wantCode, err)
			}
		}
	})

	t.Run("alldebrid_validate_key", func(t *testing.T) {
		var body string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, body)
		}))
		defer srv.Close()
		p := NewProviderHTTP()
		p.ADBase, p.Client = srv.URL, srv.Client()

		body = `{"status":"success","data":{"user":{"isPremium":false}}}`
		if err := p.ValidateKey(context.Background(), "alldebrid", "valid-key"); providerFailureCode(err) != "subscription" {
			t.Fatalf("expected subscription for non-premium user, got %v", err)
		}

		body = `{"status":"success","demo":true,"data":{"user":{"isPremium":true}}}`
		if err := p.ValidateKey(context.Background(), "alldebrid", "valid-key"); providerFailureCode(err) != "authentication" {
			t.Fatalf("expected authentication for demo flag, got %v", err)
		}
	})
}

func TestObserveIgnoresPerItemAndCancelledErrors(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &Service{ctx: ctx}
	for _, err := range []error{
		context.Canceled,
		context.DeadlineExceeded,
		ErrNoMatchingFile,
		model.ErrInvalid,
		model.ErrConflict,
		newProviderError("not_found", ""),
		newProviderError("not_cached", ""),
		newProviderError("invalid_torrent", ""),
		newProviderError("file_too_large", ""),
		newProviderError("transfer_failed", ""),
	} {
		// DB is nil: any incident write attempt would panic immediately.
		s.observe("alldebrid", err)
	}
}
