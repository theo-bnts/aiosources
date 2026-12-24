package jobs

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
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

// detailSource serves a growing listing, newest torrent first, and one detail
// page per torrent. Every request is announced, and details wait for a permit.
type detailSource struct {
	*httptest.Server
	count    atomic.Int32
	rejected atomic.Value
	limited  atomic.Bool
	requests chan string
	permits  chan struct{}
}

func newDetailSource(t *testing.T, count int32) *detailSource {
	t.Helper()
	source := &detailSource{requests: make(chan string, 100), permits: make(chan struct{}, 100)}
	source.count.Store(count)
	source.reject()
	source.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		item := func(id int, extra string) string {
			return fmt.Sprintf(`{"id":%d,"title":"Release %d","infoHash":"%040x","category":1,"added":"2026-01-01T00:00:%02dZ"%s}`, id, id, id, id, extra)
		}
		if r.URL.Path == "/list" {
			source.requests <- "list"
			var items []string
			for id := int(source.count.Load()); id > 0; id-- {
				items = append(items, item(id, ""))
			}
			_, _ = fmt.Fprintf(w, `{"items":[%s],"total":%d}`, strings.Join(items, ","), len(items))
			return
		}
		id, err := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/detail/"), 16, 64)
		if err != nil {
			t.Errorf("unexpected request: %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		source.requests <- strconv.FormatInt(id, 10)
		select {
		case <-source.permits:
		case <-r.Context().Done():
			return
		}
		if source.limited.Load() {
			w.Header().Set("Retry-After", "0")
			http.Error(w, "{}", http.StatusTooManyRequests)
			return
		}
		if slices.Contains(source.rejected.Load().([]int64), id) {
			http.Error(w, "{}", http.StatusBadRequest)
			return
		}
		_, _ = fmt.Fprint(w, item(int(id), `,"metadata":{"complete":true}`))
	}))
	t.Cleanup(source.Close)
	return source
}

func (s *detailSource) provider(id string) model.Provider {
	provider := schedulerProvider(id, s.URL+"/list")
	provider.Schedule = model.Schedule{}
	provider.PageSize = 100
	provider.Pagination = model.Pagination{Type: "page", In: "query", PageParam: "page", SizeParam: "limit", Start: 1}
	fields := map[string]string{"title": "/title", "info_hash": "/infoHash", "category_id": "/category", "published_at": "/added"}
	provider.Mapping.Fields = fields
	provider.Traversal = &model.JSONTraversal{
		WindowPages: 100, TotalMode: "at_least", TotalPaths: []string{"/total"},
		Scopes:       []model.JSONScope{{ID: "selected", Match: map[string]any{"category_id": 1}}},
		EnrichFields: []string{"metadata"}, MetadataAfterIncremental: true,
		IDRecovery: &model.JSONIDRecovery{
			First: 1, DiscoveryQuery: map[string]any{"sort": "desc"},
			ResolveURL: "/resolve/{id}", ResolvePattern: "^[a-f0-9]{40}$", DetailURL: "/detail/{value}",
			Mapping: model.Mapping{ID: "/id", Fields: map[string]string{
				"title": "/title", "info_hash": "/infoHash", "category_id": "/category", "metadata": "/metadata",
			}},
		},
	}
	return provider
}

func (s *detailSource) await(t *testing.T, ctx context.Context, want ...string) {
	t.Helper()
	for _, expected := range want {
		select {
		case got := <-s.requests:
			if got != expected {
				t.Fatalf("source received %s, want %s of %v", got, expected, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("source never received %s of %v", expected, want)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}

func (s *detailSource) reject(ids ...int64) { s.rejected.Store(ids) }

func (s *detailSource) permit(count int) {
	for range count {
		s.permits <- struct{}{}
	}
}

func detailManager(t *testing.T, source *detailSource) (context.Context, *store.Store, *Manager, model.Provider) {
	t.Helper()
	ctx, _, db := schedulerDatabase(t)
	registry, err := providers.New(t.TempDir(), connectors.Validate)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	provider := source.provider("details")
	saveScheduledProvider(t, registry, provider, "")
	return ctx, db, New(db, registry, nil, 1), provider
}

func startManager(t *testing.T, ctx context.Context, manager *Manager) {
	t.Helper()
	if err := manager.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := manager.Close(cleanup); err != nil {
			t.Error(err)
		}
	})
}

func enqueueImport(t *testing.T, ctx context.Context, manager *Manager, provider model.Provider) model.Run {
	t.Helper()
	run, err := manager.Enqueue(ctx, model.StartRun{ProviderID: provider.ID, Mode: model.ModeFull})
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func awaitRuns(t *testing.T, ctx context.Context, db *store.Store, provider string, want ...model.RunStatus) []model.Run {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		runs, err := db.Runs.ListRuns(ctx, model.ListOptions{ProviderID: provider, Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		var got []model.RunStatus
		for _, run := range runs.Items {
			got = append(got, run.Status)
		}
		if reflect.DeepEqual(got, want) {
			return runs.Items
		}
		if time.Now().After(deadline) {
			t.Fatalf("runs ended as %v, want %v: %+v", got, want, runs.Items)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDetailsFinishTheirRequestThenGiveWayToImports(t *testing.T) {
	source := newDetailSource(t, 3)
	ctx, db, manager, provider := detailManager(t, source)
	startManager(t, ctx, manager)
	enqueueImport(t, ctx, manager, provider)
	source.await(t, ctx, "list", "3")
	// The import waits for the response in flight, then runs before other details.
	source.count.Store(4)
	enqueueImport(t, ctx, manager, provider)
	select {
	case request := <-source.requests:
		t.Fatalf("import interrupted the request in flight: %s", request)
	case <-time.After(200 * time.Millisecond):
	}
	source.permit(1)
	source.await(t, ctx, "list", "4")
	source.permit(3)
	source.await(t, ctx, "2", "1")
	runs := awaitRuns(t, ctx, db, provider.ID, model.StatusSucceeded, model.StatusSucceeded, model.StatusSucceeded, model.StatusSucceeded)
	if runs[0].Mode != model.ModeMetadata || runs[0].Pages < 3 || runs[2].Mode != model.ModeMetadata || runs[2].Pages != 1 {
		t.Fatalf("history does not show one details run per import: %+v", runs)
	}
	published, err := db.Catalog.ListTorrents(ctx, model.ListOptions{ProviderID: provider.ID})
	if err != nil || published.Total != 4 {
		t.Fatalf("published torrents: %+v %v", published, err)
	}
	for _, record := range published.Items {
		if record.Fields["metadata"] == nil {
			t.Fatalf("details of %s were skipped", record.SourceID)
		}
	}
}

func TestMaintenanceHoldsDetailsButNeverAnImport(t *testing.T) {
	source := newDetailSource(t, 2)
	ctx, db, manager, provider := detailManager(t, source)
	startManager(t, ctx, manager)
	enqueueImport(t, ctx, manager, provider)
	source.await(t, ctx, "list", "2")
	release, err := manager.HoldMetadata(ctx)
	if err != nil {
		t.Fatal(err)
	}
	awaitRuns(t, ctx, db, provider.ID, model.StatusQueued, model.StatusSucceeded)
	enqueueImport(t, ctx, manager, provider)
	source.await(t, ctx, "list")
	awaitRuns(t, ctx, db, provider.ID, model.StatusQueued, model.StatusSucceeded, model.StatusSucceeded, model.StatusSucceeded)
	select {
	case request := <-source.requests:
		t.Fatalf("held details reached the source: %s", request)
	case <-time.After(200 * time.Millisecond):
	}
	release()
	source.await(t, ctx, "2")
	resume, err := manager.PauseForDatabaseMaintenance(ctx)
	if err != nil {
		t.Fatalf("details refused a database restore: %v", err)
	}
	if _, err := manager.PauseForDatabaseMaintenance(ctx); !errors.Is(err, model.ErrBusy) {
		t.Fatalf("two restores ran at once: %v", err)
	}
	resume(ctx, false)
	source.await(t, ctx, "2")
	source.permit(2)
	source.await(t, ctx, "1")
	awaitRuns(t, ctx, db, provider.ID, model.StatusSucceeded, model.StatusSucceeded, model.StatusSucceeded, model.StatusSucceeded)
}

// collectDetails runs the queued details, which must ask for these torrents only.
func collectDetails(t *testing.T, ctx context.Context, db *store.Store, manager *Manager, source *detailSource, status model.RunStatus, requests ...string) model.Run {
	t.Helper()
	source.permit(len(requests))
	details, err := db.ClaimNext(ctx)
	if err != nil || details == nil || details.Mode != model.ModeMetadata {
		t.Fatalf("claim details: %+v %v", details, err)
	}
	result, message, reason := manager.collect(ctx, *details)
	finished, err := db.FinishRun(ctx, details.ID, result, message, reason)
	if err != nil || finished.Status != status {
		t.Fatalf("details ended as %s, want %s: %s %v", finished.Status, status, message, err)
	}
	source.await(t, ctx, requests...)
	select {
	case request := <-source.requests:
		t.Fatalf("unexpected request after %v: %s", requests, request)
	default:
	}
	return finished
}

func collectImport(t *testing.T, ctx context.Context, db *store.Store, manager *Manager, source *detailSource, provider model.Provider) {
	t.Helper()
	collectScheduledAttempt(t, ctx, manager, db, enqueueImport(t, ctx, manager, provider).ID, model.StatusSucceeded)
	source.await(t, ctx, "list")
}

// enqueueDetails asks for every missing detail at once.
func enqueueDetails(t *testing.T, ctx context.Context, manager *Manager, provider model.Provider) {
	t.Helper()
	if _, err := manager.Enqueue(ctx, model.StartRun{ProviderID: provider.ID, Mode: model.ModeMetadata}); err != nil {
		t.Fatal(err)
	}
}

func TestFailingDetailWaitsWithoutStoppingTheOthers(t *testing.T) {
	source := newDetailSource(t, 3)
	ctx, db, manager, provider := detailManager(t, source)
	source.reject(3)
	collectImport(t, ctx, db, manager, source, provider)
	details := collectDetails(t, ctx, db, manager, source, model.StatusSucceeded, "3", "2", "1")
	if details.Pages != 2 || details.Errors != 1 {
		t.Fatalf("one failing detail stopped the others: %+v", details)
	}
	// Its delay is not over: the next imports only fetch other details.
	collectImport(t, ctx, db, manager, source, provider)
	if run, err := db.ClaimNext(ctx); err != nil || run != nil {
		t.Fatalf("a detail that must wait started a run: %+v %v", run, err)
	}
	source.count.Store(4)
	collectImport(t, ctx, db, manager, source, provider)
	collectDetails(t, ctx, db, manager, source, model.StatusSucceeded, "4")
	// It stays in the list, whatever the number of failures.
	for range 5 {
		enqueueDetails(t, ctx, manager, provider)
		if failed := collectDetails(t, ctx, db, manager, source, model.StatusFailed, "3"); failed.Error == "" {
			t.Fatal("details that saved nothing did not explain their failure")
		}
	}
	source.reject()
	enqueueDetails(t, ctx, manager, provider)
	collectDetails(t, ctx, db, manager, source, model.StatusSucceeded, "3")
	if pending, err := db.Runs.PendingMetadata(ctx, []string{provider.ID}); err != nil || len(pending) != 0 {
		t.Fatalf("details still wait: %v %v", pending, err)
	}
}

func TestDetailsStopDuringAnOutageAndLoseNothing(t *testing.T) {
	source := newDetailSource(t, 5)
	ctx, db, manager, provider := detailManager(t, source)
	source.reject(1, 2, 3, 4, 5)
	collectImport(t, ctx, db, manager, source, provider)
	collectDetails(t, ctx, db, manager, source, model.StatusFailed, "5", "4", "3")
	collectImport(t, ctx, db, manager, source, provider)
	collectDetails(t, ctx, db, manager, source, model.StatusFailed, "2", "1")
	source.reject()
	enqueueDetails(t, ctx, manager, provider)
	collectDetails(t, ctx, db, manager, source, model.StatusSucceeded, "5", "4", "3", "2", "1")
}

func TestRateLimitIsNotTheFailureOfADetail(t *testing.T) {
	source := newDetailSource(t, 2)
	ctx, db, manager, provider := detailManager(t, source)
	settings, err := db.Runs.CollectionSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	settings.MaxQuotaRetries = 0
	if err := db.Runs.UpdateCollectionSettings(ctx, settings); err != nil {
		t.Fatal(err)
	}
	source.limited.Store(true)
	collectImport(t, ctx, db, manager, source, provider)
	collectDetails(t, ctx, db, manager, source, model.StatusFailed, "2")
	source.limited.Store(false)
	collectImport(t, ctx, db, manager, source, provider)
	collectDetails(t, ctx, db, manager, source, model.StatusSucceeded, "2", "1")
}

func TestDetailsStopWhenTheirSourceNoLongerFetchesThem(t *testing.T) {
	for name, change := range map[string]func(*model.Provider){
		"source disabled": func(p *model.Provider) { p.Enabled = false },
		"option disabled": func(p *model.Provider) { p.Traversal.MetadataAfterIncremental = false },
		"no details left": func(p *model.Provider) { p.Traversal.EnrichFields, p.Traversal.MetadataAfterIncremental = nil, false },
	} {
		t.Run(name, func(t *testing.T) {
			source := newDetailSource(t, 3)
			ctx, db, manager, provider := detailManager(t, source)
			startManager(t, ctx, manager)
			enqueueImport(t, ctx, manager, provider)
			source.await(t, ctx, "list", "3")
			document, err := manager.registry.Get(provider.ID)
			if err != nil {
				t.Fatal(err)
			}
			change(&provider)
			saveScheduledProvider(t, manager.registry, provider, document.Revision)
			source.permit(3)
			awaitRuns(t, ctx, db, provider.ID, model.StatusSucceeded, model.StatusSucceeded)
			select {
			case request := <-source.requests:
				t.Fatalf("details continued after the edit: %s", request)
			default:
			}
			// The list waits for the next import that fetches details.
			if pending, err := db.Runs.PendingMetadata(ctx, []string{provider.ID}); err != nil || pending[provider.ID] != 2 {
				t.Fatalf("edit lost the waiting details: %v %v", pending, err)
			}
		})
	}
}
