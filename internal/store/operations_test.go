package store

import (
	"context"
	"errors"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/testutil"
)

func TestBookReconciliationProgressCanReachCompletedHistory(t *testing.T) {
	ctx, db := sharingDatabase(t)
	release, locked, err := db.AIOLock(ctx, "openlibrary")
	if err != nil || !locked {
		t.Fatal("book worker lock", err)
	}
	defer release()
	run, err := db.Operations.BeginOperation(ctx, model.OperationRun{Kind: "metadata", Service: "openlibrary", Trigger: "manual"}, "openlibrary")
	if err != nil {
		t.Fatal(err)
	}
	run.Processed, run.Phase, run.Results = 1000, "book_reconciliation", map[string]int64{"snapshot_checked": 700}
	if err := db.Operations.SaveOperation(ctx, run); err != nil {
		t.Fatal("reconciliation checkpoint rejected", err)
	}
	run.Status = "succeeded"
	if err := db.Operations.SaveOperation(ctx, run); err != nil {
		t.Fatal("completed book history rejected", err)
	}
	saved, err := db.Operations.Operation(ctx, run.ID)
	if err != nil || saved.Status != "succeeded" || saved.Processed != 1000 || saved.Results["snapshot_checked"] != 700 || saved.FinishedAt == nil {
		t.Fatal("book history lost completion or progress", saved, err)
	}
	for _, value := range []struct {
		key     string
		count   int64
		service string
	}{{"snapshot_checked", -1, "openlibrary"}, {"unknown_counter", 1, "openlibrary"}, {"snapshot_checked", 1, "tmdb"}, {"nvd_checked", 1, "tmdb"}, {"nvd_checked", -1, "software"}} {
		run.Results = map[string]int64{value.key: value.count}
		run.Service = value.service
		if err := db.Operations.SaveOperation(ctx, run); !errors.Is(err, model.ErrInvalid) {
			t.Fatal("invalid progress accepted", err)
		}
	}
	swRelease, swLocked, err := db.AIOLock(ctx, "software")
	if err != nil || !swLocked {
		t.Fatal("software worker lock", err)
	}
	defer swRelease()
	swRun, err := db.Operations.BeginOperation(ctx, model.OperationRun{Kind: "metadata", Service: "software", Trigger: "manual", Resource: "software"}, "software")
	if err != nil {
		t.Fatal(err)
	}
	swRun.Phase = "software_nvd_meta"
	swRun.Results = map[string]int64{"nvd_checked": 1, "sources_synced": 4, "full_import": 1}
	swRun.Status = "succeeded"
	if err := db.Operations.SaveOperation(ctx, swRun); err != nil {
		t.Fatalf("software operation checkpoint rejected: %v", err)
	}
}

func TestOperationHistoryRecoveryUsesActualWorkerLocks(t *testing.T) {
	ctx, dsn := testutil.NewDatabase(t)
	db, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	release, locked, err := db.AIOLock(ctx, "matcher")
	if err != nil || !locked {
		t.Fatal(err)
	}
	defer release()
	run, err := db.Operations.BeginOperation(ctx, model.OperationRun{Kind: "matching", Service: "local", Trigger: "automatic"}, "matcher")
	if err != nil {
		t.Fatal(err)
	}
	run.Phase = "identification"
	run.Processed = 7
	run.Results = map[string]int64{"matched": 5, "unmatched": 2, "correspondence_groups": 2, "correspondence_enriched": 3}
	if err = db.Operations.SaveOperation(ctx, run); err != nil {
		t.Fatal(err)
	}
	run.Phase = "correspondences"
	if err = db.Operations.SaveOperation(ctx, run); err != nil {
		t.Fatal(err)
	}
	wrongService := run
	wrongService.Kind, wrongService.Service = "metadata", "tmdb"
	if err = db.Operations.SaveOperation(ctx, wrongService); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("non-matching correspondence counters accepted: %v", err)
	}
	other, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err = other.Operations.RecoverOperations(ctx); err != nil {
		t.Fatal(err)
	}
	active, err := other.Operations.Operation(ctx, run.ID)
	if err != nil || active.Status != "running" || active.Processed != 7 {
		t.Fatalf("live worker changed: %+v %v", active, err)
	}
	release()
	if err = other.Operations.RecoverOperations(ctx); err != nil {
		t.Fatal(err)
	}
	interrupted, err := other.Operations.Operation(ctx, run.ID)
	if err != nil || interrupted.Status != "interrupted" || interrupted.Processed != 7 || interrupted.Results["matched"] != 5 || interrupted.FinishedAt == nil {
		t.Fatalf("lost checkpoint: %+v %v", interrupted, err)
	}
	if err = other.Operations.RecoverOperations(ctx); err != nil {
		t.Fatal(err)
	}
	events, err := other.Operations.OperationEvents(ctx, run.ID, model.ListOptions{Limit: 1})
	if err != nil || events.Total != 4 || len(events.Items) != 1 || events.Items[0].Phase != "interrupted" {
		t.Fatalf("recovery events %+v %v", events, err)
	}
	if err = db.Operations.SaveOperation(ctx, run); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("terminal checkpoint overwritten: %v", err)
	}
}

func TestOperationHistoryFiltersPaginationAndPreservesPreviousAttempt(t *testing.T) {
	ctx, dsn := testutil.NewDatabase(t)
	db, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	release, locked, err := db.AIOLock(ctx, "metadata")
	if err != nil || !locked {
		t.Fatal(err)
	}
	defer release()
	first, err := db.Operations.BeginOperation(ctx, model.OperationRun{Kind: "metadata", Service: "tmdb", Trigger: "manual"}, "metadata")
	if err != nil {
		t.Fatal(err)
	}
	first.Processed = 20
	first.Errors = 2
	first.Results = map[string]int64{}
	if err = db.Operations.SaveOperation(ctx, first); err != nil {
		t.Fatal(err)
	}
	second, err := db.Operations.BeginOperation(ctx, model.OperationRun{Kind: "metadata", Service: "tmdb", Trigger: "automatic"}, "metadata")
	if err != nil {
		t.Fatal(err)
	}
	second.Status = "succeeded"
	second.Processed = 10
	if err = db.Operations.SaveOperation(ctx, second); err != nil {
		t.Fatal(err)
	}
	previous, err := db.Operations.Operation(ctx, first.ID)
	if err != nil || previous.Status != "interrupted" || previous.Processed != 20 {
		t.Fatalf("previous attempt %+v %v", previous, err)
	}
	cache, err := db.Operations.BeginOperation(ctx, model.OperationRun{Kind: "cache", Service: "torbox", Trigger: "playback", Resource: "movie:tt1234567"}, "test-cache")
	if err != nil {
		t.Fatal(err)
	}
	cache.Status = "failed"
	cache.Errors = 1
	if err = db.Operations.SaveOperation(ctx, cache); err != nil {
		t.Fatal(err)
	}
	page, err := db.Operations.ListOperations(ctx, model.OperationFilter{Group: "metadata", ListOptions: model.ListOptions{Limit: 1}})
	if err != nil || page.Total != 2 || len(page.Items) != 1 {
		t.Fatalf("metadata page %+v %v", page, err)
	}
	next, err := db.Operations.ListOperations(ctx, model.OperationFilter{Group: "metadata", ListOptions: model.ListOptions{Limit: 1, Offset: 1}})
	if err != nil || next.Total != 2 || len(next.Items) != 1 || next.Items[0].ID == page.Items[0].ID {
		t.Fatalf("next page %+v %v", next, err)
	}
	debrid, err := db.Operations.ListOperations(ctx, model.OperationFilter{Group: "debrid", Service: "torbox", ListOptions: model.ListOptions{Status: "failed"}})
	if err != nil || debrid.Total != 1 || debrid.Items[0].ID != cache.ID {
		t.Fatalf("debrid filter %+v %v", debrid, err)
	}
	empty, err := db.Operations.ListOperations(ctx, model.OperationFilter{Group: "metadata", Service: "torbox"})
	if err != nil || empty.Total != 0 || empty.Items == nil {
		t.Fatalf("empty filter %+v %v", empty, err)
	}
	_, err = db.Operations.OperationEvents(context.Background(), "missing", model.ListOptions{})
	if !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("unknown run %v", err)
	}
}
