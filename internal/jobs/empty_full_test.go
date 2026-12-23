package jobs

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/connectors"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/providers"
	"github.com/theo-bnts/aiosources/internal/store"
)

func retryingSource(t *testing.T, db *store.Store, endpoint string, configure func(*model.Provider)) (*Manager, model.Provider) {
	t.Helper()
	registry, err := providers.New(t.TempDir(), connectors.Validate)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	provider := schedulerProvider("retrying-source", endpoint)
	provider.Schedule.RetryFailed = true
	if configure != nil {
		configure(&provider)
	}
	saveScheduledProvider(t, registry, provider, "")
	return New(db, registry, nil, 1), provider
}

func scheduledAttempt(t *testing.T, ctx context.Context, manager *Manager, db *store.Store, provider string, at time.Time, want model.RunStatus) model.Run {
	t.Helper()
	if _, err := manager.scheduleDue(ctx, at); err != nil {
		t.Fatal(err)
	}
	latest, err := db.Runs.LatestRuns(ctx, []string{provider})
	if err != nil {
		t.Fatal(err)
	}
	return collectScheduledAttempt(t, ctx, manager, db, latest[provider].ID, want)
}

// An outage can answer with a valid but empty listing. It must neither replace
// the published catalog nor trap the scheduled retries in the refused collection.
func TestEmptyFullKeepsThePublishedCatalog(t *testing.T) {
	torznab := func(p *model.Provider) {
		p.Adapter, p.HTTP, p.Mapping, p.Pagination = "torznab", model.HTTPConfig{Method: http.MethodGet}, model.Mapping{}, model.Pagination{}
	}
	for _, tc := range []struct {
		name, empty string
		configure   func(*model.Provider)
	}{
		{"json/confirmed", `{"items":[],"total":0}`, nil},
		{"json/unconfirmed", `{"items":[]}`, func(p *model.Provider) { p.Pagination.TotalPath = "" }},
		{"torznab", `<rss><channel></channel></rss>`, torznab},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, _, db := schedulerDatabase(t)
			var empty atomic.Bool
			empty.Store(true)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("t") == "caps" {
					_, _ = fmt.Fprint(w, `<caps><limits default="1" max="1"/><searching><search available="yes" supportedParams="q"/></searching></caps>`)
					return
				}
				first := r.URL.Query().Get("offset") == "0"
				switch {
				case empty.Load():
					_, _ = fmt.Fprint(w, tc.empty)
				case tc.name == "torznab" && first:
					_, _ = fmt.Fprint(w, `<rss><channel><item><guid>1</guid><title>Record 1</title></item></channel></rss>`)
				case tc.name == "torznab":
					_, _ = fmt.Fprint(w, `<rss><channel></channel></rss>`)
				case first:
					_, _ = fmt.Fprint(w, `{"items":[{"id":"1","title":"Record 1"}],"total":1}`)
				default:
					_, _ = fmt.Fprint(w, `{"items":[],"total":1}`)
				}
			}))
			t.Cleanup(server.Close)
			manager, provider := retryingSource(t, db, server.URL, func(p *model.Provider) {
				p.Schedule.MaxPages = 5
				if tc.configure != nil {
					tc.configure(p)
				}
			})
			start := time.Now()
			attempt := func(minute int, want model.RunStatus) model.Run {
				return scheduledAttempt(t, ctx, manager, db, provider.ID, start.Add(time.Duration(minute)*time.Minute), want)
			}
			if _, err := manager.scheduleDue(ctx, start); err != nil {
				t.Fatal(err)
			}
			attempt(1, model.StatusSucceeded)
			empty.Store(false)
			attempt(2, model.StatusSucceeded)
			assertResilienceIDs(t, ctx, db, provider.ID, []string{"1"})

			empty.Store(true)
			refused := attempt(3, model.StatusFailed)
			if !strings.Contains(refused.Error, "the published catalog was kept") {
				t.Fatalf("empty Full was not explained: %q", refused.Error)
			}
			assertResilienceIDs(t, ctx, db, provider.ID, []string{"1"})
			if again := attempt(4, model.StatusFailed); again.ID == refused.ID {
				t.Fatal("scheduled retry continued a finished empty traversal")
			}
			incremental, err := manager.Enqueue(ctx, model.StartRun{ProviderID: provider.ID, Mode: model.ModeIncremental})
			if err != nil {
				t.Fatal(err)
			}
			collectScheduledAttempt(t, ctx, manager, db, incremental.ID, model.StatusSucceeded)
			empty.Store(false)
			attempt(5, model.StatusSucceeded)
			assertResilienceIDs(t, ctx, db, provider.ID, []string{"1"})
		})
	}
}

func TestScheduledRetryStartsOverWhenTheTotalDrops(t *testing.T) {
	ctx, _, db := schedulerDatabase(t)
	var total, unavailable atomic.Int32
	total.Store(3)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if unavailable.Load() == 1 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		_, _ = fmt.Fprintf(w, `{"items":[{"id":"%d","title":"Record %d"}],"total":%d}`, offset, offset, total.Load())
	}))
	t.Cleanup(server.Close)
	manager, provider := retryingSource(t, db, server.URL, nil)
	start := time.Now()
	if _, err := manager.scheduleDue(ctx, start); err != nil {
		t.Fatal(err)
	}
	attempt := func(minute int, want model.RunStatus) model.Run {
		return scheduledAttempt(t, ctx, manager, db, provider.ID, start.Add(time.Duration(minute)*time.Minute), want)
	}
	first := attempt(1, model.StatusPaused)
	unavailable.Store(1)
	if failed := attempt(2, model.StatusFailed); failed.ID != first.ID {
		t.Fatal("scheduled continuation started another collection")
	}
	unavailable.Store(0)
	if resumed := attempt(3, model.StatusPaused); resumed.ID != first.ID || resumed.Pages != 2 {
		t.Fatalf("temporary failure lost its checkpoint: %+v", resumed)
	}
	total.Store(2)
	if refused := attempt(4, model.StatusFailed); refused.ID != first.ID {
		t.Fatal("scheduled continuation started another collection")
	}
	next := attempt(5, model.StatusPaused)
	if next.ID == first.ID {
		t.Fatal("scheduled retry kept an obsolete total")
	}
	if done := attempt(6, model.StatusSucceeded); done.ID != next.ID {
		t.Fatal("new collection was not continued")
	}
	assertResilienceIDs(t, ctx, db, provider.ID, []string{"0", "1"})
}
