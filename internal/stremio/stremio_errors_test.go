package stremio

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
)

func TestErrorVideoManifestMatchesMP4Files(t *testing.T) {
	raw, err := os.ReadFile("../../tools/stremio-error-videos.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest []struct {
		Slug, Tone, Badge, Subtitle string
		Headline, Steps             []string
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	validSlug := regexp.MustCompile(`^[a-z0-9_]+$`)
	expected := make(map[string]bool)
	for _, entry := range manifest {
		if !validSlug.MatchString(entry.Slug) || expected[entry.Slug+".mp4"] {
			t.Fatalf("invalid or duplicate slug %q", entry.Slug)
		}
		if entry.Tone != "danger" && entry.Tone != "warning" && entry.Tone != "info" {
			t.Errorf("invalid tone for %q", entry.Slug)
		}
		if entry.Badge == "" || entry.Subtitle == "" || len(entry.Headline) != 2 || len(entry.Steps) != 3 {
			t.Errorf("incomplete copy for %q", entry.Slug)
		}
		// One video serves every audience, including visitors who play with the
		// instance's account and cannot act on it.
		text := strings.ToLower(strings.Join(append(append(entry.Steps, entry.Headline...), entry.Subtitle), " "))
		if strings.Contains(strings.ReplaceAll(text, "not your", ""), "your") {
			t.Errorf("a visitor is told the instance's account is theirs in %q", entry.Slug)
		}
		switch entry.Slug {
		case "authentication", "address_blocked", "subscription", "account_limit":
			if !strings.Contains(text, "contact the instance administrator") {
				t.Errorf("a visitor is not told who can act on %q", entry.Slug)
			}
		}
		expected[entry.Slug+".mp4"] = true
		data, ok := ErrorVideo(entry.Slug)
		if !ok || len(data) < 4*1024 || len(data) > 200*1024 || string(data[4:8]) != "ftyp" {
			t.Errorf("invalid embedded MP4 for %q (%d bytes)", entry.Slug, len(data))
		}
	}
	files, err := os.ReadDir("errorvideos")
	if err != nil {
		t.Fatal(err)
	}
	if len(expected) == 0 || len(files) != len(expected) || len(stremioErrorVideoSlugs) != len(expected) {
		t.Fatal("manifest, files and allowed video slugs must match one-to-one")
	}
	for _, file := range files {
		if !expected[file.Name()] || !file.Type().IsRegular() {
			t.Errorf("unexpected video asset %q", file.Name())
		}
	}
}

func TestStremioErrorVideosRejectUnknownNames(t *testing.T) {
	for _, bad := range []string{"", "unknown", "../authentication", "authentication.mp4", "..\\pending"} {
		if data, ok := ErrorVideo(bad); ok || data != nil {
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
		{name: "pending", err: debrid.ErrPending, wantCode: "pending", wantSlug: "pending", wantRetry: 10, wantOK: true},
		{name: "authentication", err: debrid.NewError("authentication", ""), wantCode: "authentication", wantSlug: "authentication", wantOK: true},
		{name: "address_blocked", err: debrid.NewError("address_blocked", ""), wantCode: "address_blocked", wantSlug: "address_blocked", wantOK: true},
		{name: "subscription", err: debrid.NewError("subscription", ""), wantCode: "subscription", wantSlug: "subscription", wantOK: true},
		{name: "not_cached", err: debrid.NewError("not_cached", ""), wantCode: "not_cached", wantSlug: "not_cached", wantOK: true},
		{name: "account_limit", err: debrid.NewError("account_limit", ""), wantCode: "account_limit", wantSlug: "account_limit", wantOK: true},
		{name: "rate_limit", err: debrid.NewError("rate_limit", "45"), wantCode: "rate_limit", wantSlug: "rate_limit", wantRetry: 45, wantOK: true},
		{name: "file_too_large", err: debrid.NewError("file_too_large", ""), wantCode: "file_too_large", wantSlug: "file_too_large", wantOK: true},
		{name: "invalid_torrent", err: debrid.NewError("invalid_torrent", ""), wantCode: "invalid_torrent", wantSlug: "release_unavailable", wantOK: true},
		{name: "transfer_failed", err: debrid.NewError("transfer_failed", ""), wantCode: "transfer_failed", wantSlug: "release_unavailable", wantOK: true},
		{name: "not_found", err: debrid.NewError("not_found", ""), wantCode: "not_found", wantSlug: "release_unavailable", wantOK: true},
		{name: "provider_unavailable", err: debrid.NewError("provider_unavailable", "15"), wantCode: "provider_unavailable", wantSlug: "provider_unavailable", wantRetry: 15, wantOK: true},
		{name: "timeout_provider", err: debrid.NewError("timeout", ""), wantCode: "timeout", wantSlug: "provider_unavailable", wantRetry: 60, wantOK: true},
		{name: "invalid_response_provider", err: debrid.NewError("invalid_response", ""), wantCode: "invalid_response", wantSlug: "provider_unavailable", wantOK: true},
		{name: "no_matching_file", err: debrid.ErrNoMatchingFile, wantCode: "no_matching_file", wantSlug: "no_matching_file", wantOK: true},
		{name: "invalid_response", err: outbound.ErrInvalidResponse, wantCode: "invalid_response", wantSlug: "provider_unavailable", wantOK: true},
		{name: "deadline_exceeded", err: context.DeadlineExceeded, wantCode: "timeout", wantSlug: "provider_unavailable", wantOK: true},
		{name: "auth", err: outbound.ErrAuth, wantOK: false},
		{name: "excluded_by_filters", err: model.ErrInvalid, wantCode: "release_unavailable", wantSlug: "release_unavailable", wantOK: true},
		{name: "removed_release", err: model.ErrNotFound, wantCode: "release_unavailable", wantSlug: "release_unavailable", wantOK: true},
		{name: "busy", err: model.ErrBusy, wantOK: false},
		{name: "canceled", err: context.Canceled, wantOK: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, slug, retryAfter, ok := PlaybackErrorInfo(tc.err)
			if ok != tc.wantOK || code != tc.wantCode || slug != tc.wantSlug || retryAfter != tc.wantRetry {
				t.Fatalf("got (%q, %q, %d, %v), want (%q, %q, %d, %v)", code, slug, retryAfter, ok, tc.wantCode, tc.wantSlug, tc.wantRetry, tc.wantOK)
			}
			if _, found := ErrorVideo(slug); found != ok {
				t.Fatalf("error video %q available: %v, want %v", slug, found, ok)
			}
		})
	}
}

func TestStremioErrorStreamAudienceAndFormat(t *testing.T) {
	stream := ErrorStream("https://addon.example/", "alldebrid", "authentication", "admin")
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

	httpStream := ErrorStream("http://localhost:8080", "torbox", "subscription", "instance")
	if !httpStream.Hints.NotWebReady {
		t.Fatal("expected NotWebReady=true for http:// origin")
	}
	if !strings.Contains(httpStream.Title, "Contact the instance administrator") {
		t.Fatalf("expected instance guidance, got %q", httpStream.Title)
	}

	for _, code := range []string{"account_limit", "address_blocked"} {
		instance := ErrorStream("https://addon.example", "realdebrid", code, "instance")
		if !strings.Contains(instance.Title, "ontact the instance administrator") || strings.Contains(instance.Title, "your") {
			t.Fatalf("a visitor was asked to act on the instance's account: %q", instance.Title)
		}
	}
	blocked := ErrorStream("https://addon.example", "alldebrid", "address_blocked", "admin")
	if !strings.Contains(blocked.Title, "Network → Outgoing") || !strings.HasSuffix(blocked.URL, "/address_blocked.mp4") {
		t.Fatalf("expected routing guidance, got %q %q", blocked.Title, blocked.URL)
	}

	personal := ErrorStream("https://addon.example", "realdebrid", "subscription", "personal")
	if !strings.Contains(personal.Title, "update your key in AIOSources") {
		t.Fatalf("expected personal guidance, got %q", personal.Title)
	}
}

func TestServiceErrorCodeClassification(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{name: "nil", err: nil, want: ""},
		{name: "provider_timeout", err: debrid.NewError("timeout", ""), want: "timeout"},
		{name: "bare_deadline_exceeded", err: context.DeadlineExceeded, want: ""},
		{name: "canceled", err: context.Canceled, want: ""},
		{name: "busy", err: model.ErrBusy, want: ""},
		{name: "pending", err: debrid.ErrPending, want: ""},
		{name: "invalid_torrent", err: debrid.NewError("invalid_torrent", ""), want: ""},
		{name: "file_too_large", err: debrid.NewError("file_too_large", ""), want: ""},
		{name: "not_found", err: debrid.NewError("not_found", ""), want: ""},
		{name: "cleanup_unavailable", err: &debrid.CleanupError{Cause: debrid.NewError("provider_unavailable", "")}, want: ""},
		{name: "cleanup_timeout", err: &debrid.CleanupError{Cause: debrid.NewError("timeout", "")}, want: ""},
		{name: "cleanup_authentication", err: &debrid.CleanupError{Cause: debrid.NewError("authentication", "")}, want: "authentication"},
		{name: "cleanup_subscription", err: &debrid.CleanupError{Cause: debrid.NewError("subscription", "")}, want: "subscription"},
		{name: "address_blocked", err: debrid.NewError("address_blocked", ""), want: "address_blocked"},
		{name: "packed_archive", err: debrid.NewError("packed_archive", ""), want: ""},
		{name: "cleanup_nil", err: &debrid.CleanupError{}, want: ""},
		{name: "auth_sentinel", err: outbound.ErrAuth, want: "authentication"},
		{name: "invalid_response_sentinel", err: outbound.ErrInvalidResponse, want: "invalid_response"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ServiceErrorCode(tc.err); got != tc.want {
				t.Fatalf("ServiceErrorCode(%v) = %q, want %q", tc.err, got, tc.want)
			}
		})
	}
	for _, code := range []string{"authentication", "address_blocked", "subscription"} {
		if !IsAccountServiceError(code) {
			t.Fatalf("expected %q to be an account service error", code)
		}
	}
	for _, code := range []string{"", "timeout", "rate_limit", "account_limit", "provider_unavailable", "invalid_response"} {
		if IsAccountServiceError(code) {
			t.Fatalf("expected %q not to be an account service error", code)
		}
	}
}
