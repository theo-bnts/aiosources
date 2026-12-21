package store

import (
	"context"
	"fmt"
	"net/url"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestDefaultCollectionConcurrencyPreservesAnExistingSetting(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	initial, err := db.Runs.CollectionSettings(ctx)
	if err != nil || initial.Workers != 5 {
		t.Fatalf("unset concurrency should default to five: %+v %v", initial, err)
	}
	if err := db.Runs.InitializeCollectionSettings(ctx, model.DefaultCollectionWorkers); err != nil {
		t.Fatal(err)
	}
	initial.Workers = 3
	if err := db.Runs.UpdateCollectionSettings(ctx, initial); err != nil {
		t.Fatal(err)
	}
	if err := db.Runs.InitializeCollectionSettings(ctx, model.DefaultCollectionWorkers); err != nil {
		t.Fatal(err)
	}
	saved, err := db.Runs.CollectionSettings(ctx)
	if err != nil || saved.Workers != 3 {
		t.Fatalf("restart overwrote saved concurrency: %+v %v", saved, err)
	}
}

func TestFullCollectionRangeDoesNotConsumeAdministrationConnections(t *testing.T) {
	ctx, databaseURL, initial := activityDatabase(t)
	initial.Close()
	parsed, err := url.Parse(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	query.Set("pool_max_conns", "4")
	parsed.RawQuery = query.Encode()
	db, err := Open(ctx, parsed.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Runs.InitializeCollectionSettings(ctx, model.MaxCollectionWorkers); err != nil {
		t.Fatal(err)
	}
	for index := range model.MaxCollectionWorkers + 1 {
		id := fmt.Sprintf("concurrency-%02d", index)
		if _, err := db.Runs.CreateRun(ctx, model.Run{ProviderID: id, Config: model.Provider{ID: id}, Mode: model.ModePreview}); err != nil {
			t.Fatal(err)
		}
	}
	var active []*model.Run
	for range model.MaxCollectionWorkers {
		run, err := db.ClaimNext(ctx)
		if err != nil || run == nil {
			t.Fatalf("saved limit 32 only admitted %d imports with a four-connection administration pool: %v", len(active), err)
		}
		active = append(active, run)
	}
	bounded, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if run, err := db.ClaimNext(bounded); err != nil || run != nil {
		t.Fatalf("maximum capacity admitted a 33rd import or blocked: %+v %v", run, err)
	}
	overview, err := db.CollectionOverview(bounded)
	if err != nil || overview.Capacity != 32 || overview.Running != 32 || overview.Queued != 1 {
		t.Fatalf("administration could not read the fully occupied collection queue: %+v %v", overview, err)
	}
	if db.pool.Config().MaxConns != 4 || db.pool.Stat().AcquiredConns() != 0 {
		t.Fatal("active imports resized or occupied the administration pool")
	}
	overview.Settings.Workers = 1
	if err := db.Runs.UpdateCollectionSettings(bounded, overview.Settings); err != nil {
		t.Fatal("administration could not lower the active import limit", err)
	}
	for index, run := range active {
		current, err := db.Runs.GetRun(ctx, run.ID)
		if err != nil || current.Status != model.StatusRunning || current.PauseRequested || current.CancelRequested {
			t.Fatalf("decreasing capacity interrupted a live import: %+v %v", current, err)
		}
		if queued, err := db.ClaimNext(ctx); err != nil || queued != nil {
			t.Fatalf("lower limit admitted queued work before %d active imports drained: %+v %v", len(active)-index, queued, err)
		}
		if _, err := db.FinishRun(ctx, run.ID, model.StatusPaused, "", model.PauseBudget); err != nil {
			t.Fatal(err)
		}
	}
	run, err := db.ClaimNext(ctx)
	if err != nil || run == nil {
		t.Fatalf("remaining queued import did not start after draining to the new limit: %+v %v", run, err)
	}
	if _, err := db.FinishRun(ctx, run.ID, model.StatusPaused, "", model.PauseBudget); err != nil {
		t.Fatal(err)
	}
	db.Close()
	reopened, err := Open(ctx, parsed.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reopened.Close)
	if err := reopened.Runs.InitializeCollectionSettings(ctx, model.DefaultCollectionWorkers); err != nil {
		t.Fatal(err)
	}
	overview, err = reopened.CollectionOverview(ctx)
	if err != nil || overview.Settings.Workers != 1 || overview.Capacity != 32 || overview.Running != 0 {
		t.Fatalf("restart changed the saved concurrency or available range: %+v %v", overview, err)
	}
}

func TestCollectionCapacityIsSharedAndDecreasesDrainActiveRuns(t *testing.T) {
	ctx, databaseURL, first := activityDatabase(t)
	if err := first.Runs.InitializeCollectionSettings(ctx, 1); err != nil {
		t.Fatal(err)
	}
	second, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(second.Close)
	for index := range 3 {
		id := fmt.Sprintf("capacity-%d", index)
		if _, err := first.Runs.CreateRun(ctx, model.Run{ProviderID: id, Config: model.Provider{ID: id}, Mode: model.ModePreview}); err != nil {
			t.Fatal(err)
		}
	}
	type claim struct {
		owner *Store
		run   *model.Run
		err   error
	}
	start, results := make(chan struct{}), make(chan claim, 2)
	for _, owner := range []*Store{first, second} {
		go func() {
			<-start
			run, err := owner.ClaimNext(ctx)
			results <- claim{owner, run, err}
		}()
	}
	close(start)
	var active []claim
	for range 2 {
		result := <-results
		if result.err != nil {
			t.Fatal(result.err)
		}
		if result.run != nil {
			active = append(active, result)
		}
	}
	if len(active) != 1 {
		t.Fatalf("shared limit admitted %d simultaneous collections, want 1", len(active))
	}
	update := func(workers int) {
		t.Helper()
		current, err := second.CollectionOverview(ctx)
		if err != nil {
			t.Fatal(err)
		}
		current.Settings.Workers = workers
		if err := second.Runs.UpdateCollectionSettings(ctx, current.Settings); err != nil {
			t.Fatal(err)
		}
	}
	update(2)
	run, err := second.ClaimNext(ctx)
	if err != nil || run == nil {
		t.Fatalf("increased capacity did not admit queued work: %+v %v", run, err)
	}
	active = append(active, claim{owner: second, run: run})
	update(1)
	for _, held := range active {
		current, err := first.Runs.GetRun(ctx, held.run.ID)
		if err != nil || current.Status != model.StatusRunning || current.PauseRequested || current.CancelRequested {
			t.Fatalf("decrease interrupted an active collection: %+v %v", current, err)
		}
	}
	for _, held := range active {
		if run, err := first.ClaimNext(ctx); err != nil || run != nil {
			t.Fatalf("decrease admitted work before active runs drained: %+v %v", run, err)
		}
		if _, err := held.owner.FinishRun(ctx, held.run.ID, model.StatusPaused, "", model.PauseBudget); err != nil {
			t.Fatal(err)
		}
	}
	// A subsequent process's bootstrap value must not overwrite the saved limit.
	if err := second.Runs.InitializeCollectionSettings(ctx, 32); err != nil {
		t.Fatal(err)
	}
	current, err := second.CollectionOverview(ctx)
	if err != nil || current.Settings.Workers != 1 || current.Running != 0 || current.Queued != 1 {
		t.Fatalf("saved limit or queue state did not survive another initialization: %+v %v", current, err)
	}
	run, err = first.ClaimNext(ctx)
	if err != nil || run == nil {
		t.Fatalf("drained capacity did not admit remaining work: %+v %v", run, err)
	}
	if _, err := first.FinishRun(ctx, run.ID, model.StatusPaused, "", model.PauseBudget); err != nil {
		t.Fatal(err)
	}
}
