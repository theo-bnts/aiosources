package aiosources

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/outbound"
)

func TestTMDBProviderCooldownSurvivesRestartAndManualRetry(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		for _, seconds := range []int{120, 3600} {
			t.Run(strconv.Itoa(status)+"-"+strconv.Itoa(seconds), func(t *testing.T) {
				ctx, s, conn := testService(t)
				if err := s.Vault.Put(ctx, "tmdb", "synthetic-token"); err != nil {
					t.Fatal(err)
				}
				c, _ := s.DB.AIOConfig(ctx)
				c.TMDBSecret = "tmdb"
				var calls atomic.Int32
				var blocked atomic.Bool
				blocked.Store(true)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					calls.Add(1)
					if blocked.Load() {
						w.Header().Set("Retry-After", strconv.Itoa(seconds))
						w.WriteHeader(status)
					} else {
						w.WriteHeader(http.StatusUnauthorized)
					}
				}))
				defer server.Close()
				s.Videos.TMDBBase, s.Videos.MetadataHTTP = server.URL, server.Client()
				bounded, cancel := context.WithTimeout(ctx, 3*time.Second)
				defer cancel()
				err := s.Videos.Sync(bounded, c)
				var remote *metadataError
				if !errors.As(err, &remote) || remote.status != status || calls.Load() != 1 {
					t.Fatal("a long provider wait blocked the worker or issued extra requests", err, calls.Load())
				}
				before, err := s.DB.Metadata.Automation.AIOAutomationStatus(ctx)
				if err != nil || before.ProviderRetryAt == nil || time.Until(*before.ProviderRetryAt) < time.Duration(seconds-10)*time.Second || before.SyncRetryAt == nil || !before.SyncRetryAt.Equal(*before.ProviderRetryAt) {
					t.Fatal("provider cooldown was replaced by the ordinary retry delay", before, err)
				}
				if err := s.Close(ctx); err != nil {
					t.Fatal(err)
				}
				restarted, err := newRunningService(ctx, s.DB, s.Vault, s.sources)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = restarted.Close(ctx) })
				restarted.Videos.TMDBBase, restarted.Videos.MetadataHTTP = server.URL, server.Client()
				for range 3 {
					err = restarted.Videos.Sync(ctx, c)
					if !errors.As(err, &remote) || remote.code != "cooldown" || calls.Load() != 1 {
						t.Fatal("restart or a manual retry bypassed the saved cooldown", err, calls.Load())
					}
				}
				after, err := s.DB.Metadata.Automation.AIOAutomationStatus(ctx)
				c.AutoSync = true
				plan := AutomationPlan(c, after, false, false, time.Now())
				if err != nil || after.SyncFailures != before.SyncFailures || plan.Updates != "retry" || plan.NextUpdate == nil || !plan.NextUpdate.Equal(*before.ProviderRetryAt) {
					t.Fatal("the displayed automatic schedule ignored the provider deadline", plan, err)
				}
				if _, err := conn.Exec(ctx, `UPDATE aiosources.tmdb_state SET provider_retry_at=now()-interval '1 minute',retry_at=now()-interval '1 minute'`); err != nil {
					t.Fatal(err)
				}
				blocked.Store(false)
				if err := restarted.Videos.Sync(ctx, c); !errors.Is(err, outbound.ErrAuth) || calls.Load() != 2 {
					t.Fatal("the expired cooldown did not release requests", err, calls.Load())
				}
			})
		}
	}
}

// Identification keeps the shared metadata row locked for a whole batch.
func TestTMDBFailureKeepsItsRetryWhileTorrentsAreIdentified(t *testing.T) {
	ctx, s, conn := testService(t)
	if err := s.Vault.Put(ctx, "tmdb", "synthetic-token"); err != nil {
		t.Fatal(err)
	}
	c, _ := s.DB.AIOConfig(ctx)
	c.TMDBSecret = "tmdb"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))
	defer server.Close()
	s.Videos.TMDBBase, s.Videos.MetadataHTTP = server.URL, server.Client()
	matching, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = matching.Rollback(ctx) }()
	if _, err = matching.Exec(ctx, `SELECT metadata_generation FROM aiosources.aio_state FOR SHARE`); err != nil {
		t.Fatal(err)
	}
	bounded, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var remote *metadataError
	if err = s.Videos.Sync(bounded, c); !errors.As(err, &remote) || remote.status != http.StatusTeapot {
		t.Fatal("identification blocked the information update", err)
	}
	status, err := s.DB.Metadata.Automation.AIOAutomationStatus(ctx)
	if err != nil || status.SyncError == "" || status.SyncRetryAt == nil || !status.SyncRetryAt.After(time.Now()) {
		t.Fatal("the failed update lost its retry clock", status, err)
	}
}
