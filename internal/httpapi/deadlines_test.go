package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store"
)

func TestDeliveryDeadlineKeepsTimeForErrors(t *testing.T) {
	outer := time.Now().Add(15 * time.Second)
	parent, stop := context.WithDeadline(t.Context(), outer)
	defer stop()
	w := &publicDeadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	ctx, cancel, err := withDeliveryDeadline(parent, http.NewResponseController(w), time.Now().Add(25*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	work, _ := ctx.Deadline()
	if !w.deadline.Equal(outer) || w.deadline.Sub(work) != time.Second {
		t.Fatal("delivery exceeded parent deadline or lost its reserve", w.deadline, work)
	}
	stop()
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatal("client cancellation did not stop work")
	}
}

func TestStreamWritesAllowIdleGapsOverHTTP2(t *testing.T) {
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const timeout = 100 * time.Millisecond
		if err := writeStreamChunk(w, nil, timeout); err != nil {
			t.Error(err)
			return
		}
		for _, chunk := range []string{"first\n", "second\n"} {
			time.Sleep(2 * timeout)
			if err := writeStreamChunk(w, []byte(chunk), timeout); err != nil {
				t.Error(err)
				return
			}
		}
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()
	res, err := server.Client().Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil || res.ProtoMajor != 2 || string(body) != "first\nsecond\n" {
		t.Fatal("idle stream was interrupted", res.Proto, string(body), err)
	}
}

func TestSlowFeedsReturnHTTPErrorBeforeWriteDeadline(t *testing.T) {
	f, _, conn := addonAPI(t)
	policy, err := f.db.Runtime.RuntimeSection(f.ctx, "connections")
	if err != nil {
		t.Fatal(err)
	}
	policy.Values["catalog_seconds"] = 1
	policy.Values["stremio_seconds"] = 1
	if err := f.db.Runtime.UpdateRuntimeSection(f.ctx, "connections", policy); err != nil {
		t.Fatal(err)
	}
	catalog, err := f.db.Sharing.CreateShare(f.ctx, model.ShareInput{Name: "Catalog", Enabled: true, Scope: "all", Fields: []string{"title"}})
	if err != nil {
		t.Fatal(err)
	}
	prefs := model.TorznabPreferences{ResultPreferences: model.ResultPreferences{ResponseSeconds: 1}}
	feed, err := f.db.Sharing.CreateShare(f.ctx, model.ShareInput{Name: "Torznab", Format: "torznab", Enabled: true, Scope: "all", Fields: store.CatalogFields(), TorznabPreferences: &prefs})
	if err != nil {
		t.Fatal(err)
	}
	tx, err := conn.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(f.ctx)
	if _, err := tx.Exec(f.ctx, "LOCK TABLE aiosources.catalog_retention, aiosources.torrents, aiosources.aio_public_access IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	// A recorder cannot detect an expired socket or a truncated error body.
	server := httptest.NewServer(f.handler)
	defer server.Close()
	client := server.Client()
	client.Timeout = 4 * time.Second
	for _, tc := range []struct{ name, path, password, want string }{
		{"catalog", "/api/catalogs/" + catalog.Share.ID, catalog.Password, "timed out"},
		{"torznab", "/torznab/" + feed.Share.ID + "/api?t=search&apikey=" + feed.Password, "", `code="910"`},
		{"stremio", "/public/stremio/" + strings.Repeat("a", 48) + "/manifest.json", "", "timed out"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := http.NewRequestWithContext(f.ctx, http.MethodGet, server.URL+tc.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			if tc.password != "" {
				r.Header.Set("Authorization", "Bearer "+tc.password)
			}
			res, err := client.Do(r)
			if err != nil {
				t.Fatalf("no HTTP response after timeout (%T)", err)
			}
			defer res.Body.Close()
			body, err := io.ReadAll(res.Body)
			if err != nil || res.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(body), tc.want) {
				t.Fatalf("expected a retryable timeout response, got HTTP %d, read error %v", res.StatusCode, err)
			}
		})
	}
	var logged bool
	if err := tx.QueryRow(f.ctx, `SELECT EXISTS(SELECT 1 FROM aiosources.activity_logs
 WHERE kind='torznab.failed' AND data->>'status_code'='503' AND data ? 'duration_ms')`).Scan(&logged); err != nil || !logged {
		t.Fatal("Torznab timeout was lost from activity history", err)
	}
}

func TestWithStatisticsDeadlineSetsWriteDeadlineAndReturns503OnExpiry(t *testing.T) {
	rec := &publicDeadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	req := httptest.NewRequest(http.MethodGet, "/api/source-torrent-stats", nil)
	ctx, cancel, ok := withStatisticsDeadline(rec, req)
	if !ok {
		t.Fatal("expected withStatisticsDeadline to succeed for active request")
	}
	defer cancel()
	if rec.deadline.IsZero() {
		t.Fatal("expected withStatisticsDeadline to set a write deadline")
	}
	work, hasDeadline := ctx.Deadline()
	if !hasDeadline || !work.Before(rec.deadline) {
		t.Fatalf("expected work deadline before write deadline: work=%v write=%v", work, rec.deadline)
	}

	expiredRec := &publicDeadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	expiredCtx, stop := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer stop()
	expiredReq := httptest.NewRequest(http.MethodGet, "/api/source-torrent-stats", nil).WithContext(expiredCtx)
	if _, _, ok := withStatisticsDeadline(expiredRec, expiredReq); ok {
		t.Fatal("expected expired request context to fail withStatisticsDeadline")
	}
	if expiredRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected HTTP 503 for expired statistics deadline, got %d", expiredRec.Code)
	}
}
