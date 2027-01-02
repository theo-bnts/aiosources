package aiosources

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/stremio"
)

func TestServiceNoticesRecordExpireClearAndBound(t *testing.T) {
	s := &debridCache{serviceRuntime: &serviceRuntime{}}
	const key = "synthetic-service-notice-key"

	// Transient and per-item failures never enter the 5-minute stream notice cache.
	for _, ignored := range []error{debrid.ErrPending, model.ErrInvalid, debrid.NewError("not_found", ""), debrid.NewError("rate_limit", ""), context.Canceled} {
		s.updateServiceNotice("alldebrid", key, ignored)
		if got := s.serviceNotice("alldebrid", key); got != "" {
			t.Fatalf("expected %v to be ignored, got notice %q", ignored, got)
		}
	}

	s.updateServiceNotice("alldebrid", key, debrid.NewError("authentication", ""))
	if got := s.serviceNotice("alldebrid", key); got != "authentication" {
		t.Fatalf("expected authentication notice, got %q", got)
	}

	// Clearing via err == nil removes the notice immediately.
	s.updateServiceNotice("alldebrid", key, nil)
	if got := s.serviceNotice("alldebrid", key); got != "" {
		t.Fatalf("expected cleared notice, got %q", got)
	}

	// ErrAuth maps to authentication notice; expired entries purge on read.
	s.updateServiceNotice("torbox", key, outbound.ErrAuth)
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
	defaultManifest := stremio.InstallationManifest(model.StreamPreferences{Mode: "all"})
	hiddenManifest := stremio.InstallationManifest(model.StreamPreferences{Mode: "all", HideErrors: true})
	if defaultManifest["id"] == hiddenManifest["id"] {
		t.Fatal("expected distinct manifest id when HideErrors=true")
	}
}

func TestStoppingAtTheResponseSurvivesTheLink(t *testing.T) {
	none := 0
	stopped := model.StreamPreferences{Mode: "all", ExtraChecks: &none}
	encoded, err := WithInstallationPreferences("tok", stopped)
	if err != nil {
		t.Fatal(err)
	}
	_, prefs, err := InstallationPreferences(encoded)
	if err != nil || prefs.ExtraChecks == nil || *prefs.ExtraChecks != 0 {
		t.Fatalf("a link without extra checks follows the instance: %q %+v %v", encoded, prefs, err)
	}
	if stremio.InstallationManifest(model.StreamPreferences{Mode: "all"})["id"] == stremio.InstallationManifest(stopped)["id"] {
		t.Fatal("expected a distinct manifest id")
	}
}

func TestObserveIgnoresPerItemAndCancelledErrors(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &serviceRuntime{ctx: ctx}
	for _, err := range []error{
		context.Canceled,
		context.DeadlineExceeded,
		debrid.ErrNoMatchingFile,
		model.ErrInvalid,
		model.ErrConflict,
		debrid.NewError("not_found", ""),
		debrid.NewError("not_cached", ""),
		debrid.NewError("invalid_torrent", ""),
		debrid.NewError("file_too_large", ""),
		debrid.NewError("transfer_failed", ""),
	} {
		// DB is nil: any incident write attempt would panic immediately.
		s.observe("alldebrid", err)
	}
}
