package store

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
	"github.com/theo-bnts/aiosources/internal/store/internal/runs"
)

func activityDatabase(t *testing.T) (context.Context, string, *Store) {
	t.Helper()
	ctx, url := migratedDatabase(t)
	db, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return ctx, url, db
}

func TestActivityAtomicLogsAndFiltering(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	run, err := db.Runs.CreateRun(ctx, model.Run{ProviderID: "source", Config: model.Provider{ID: "source"}, Mode: model.ModePreview})
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now().Add(-time.Second)
	if _, err := db.Runs.AddEvent(ctx, run.ID, "page_saved", "https://private.example/?token=never-publish", map[string]any{"page": 2, "records": 3, "headers": map[string]any{"Authorization": "never-publish"}, "mode": "never-publish", "errors": "never-publish", "done": true}); err != nil {
		t.Fatal(err)
	}
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := runs.LifecycleEvent(ctx, tx, run.ID, "succeeded", "never-publish"); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM aiosources.activity_logs WHERE kind='run.succeeded' AND run_id=$1", run.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("log absent inside event transaction: %d %v", count, err)
	}
	postgres.Rollback(tx)
	if err := db.pool.QueryRow(ctx, "SELECT count(*) FROM aiosources.activity_logs WHERE kind='run.succeeded' AND run_id=$1", run.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("rolled back event leaked a log: %d %v", count, err)
	}
	if _, err := db.Runs.AddEvent(ctx, run.ID, "succeeded", "never-publish", map[string]any{"records": 3, "url": "never-publish"}); err != nil {
		t.Fatal(err)
	}
	debug, err := db.Activity.Logs(ctx, model.LogOptions{ListOptions: model.ListOptions{ProviderID: "source", RunID: run.ID, Limit: 1}, Levels: []string{"debug"}, From: &before})
	if err != nil || debug.Total != 1 || len(debug.Items) != 1 || debug.Items[0].Kind != "run.page_saved" {
		t.Fatalf("combined log filters: %+v %v", debug, err)
	}
	encoded, _ := json.Marshal(debug)
	if strings.Contains(string(encoded), "never-publish") || strings.Contains(string(encoded), "Authorization") {
		t.Fatalf("private event metadata escaped: %s", encoded)
	}
	if debug.Items[0].Data["records"] != json.Number("3") {
		t.Fatalf("safe numeric metadata lost: %+v", debug.Items[0].Data)
	}
	logs, err := db.Activity.Logs(ctx, model.LogOptions{ListOptions: model.ListOptions{RunID: run.ID, Query: "run.succeeded", Limit: 20}})
	if err != nil || logs.Total != 1 || logs.Items[0].Message == "" {
		t.Fatalf("terminal outcome missing from logs: %+v %v", logs, err)
	}
	for id, found := range map[string]bool{run.ID: true, run.ID[:8]: true, "00000000": false, run.ID + "0": false} {
		logs, err = db.Activity.Logs(ctx, model.LogOptions{ListOptions: model.ListOptions{RunID: id, Limit: 20}})
		if err != nil || (logs.Total > 0) != found {
			t.Errorf("run ID %q: %d logs, %v", id, logs.Total, err)
		}
	}
}

func TestScheduleFailureDedupAndRecovery(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	for range 2 {
		if err := db.Activity.RecordActivity(ctx, "error", "schedule.failed", "token=never-publish", "source", "", nil); err != nil {
			t.Fatal(err)
		}
	}
	first, err := db.Activity.Logs(ctx, model.LogOptions{ListOptions: model.ListOptions{Query: "schedule.failed", Limit: 20}})
	if err != nil || first.Total != 1 {
		t.Fatalf("repeated failure alert storm: %+v %v", first, err)
	}
	if err := db.Activity.RecordActivity(ctx, "info", "schedule.queued", "", "source", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := db.Activity.RecordActivity(ctx, "error", "schedule.failed", "", "source", "", nil); err != nil {
		t.Fatal(err)
	}
	after, err := db.Activity.Logs(ctx, model.LogOptions{ListOptions: model.ListOptions{Query: "schedule.failed", Limit: 20}})
	if err != nil || after.Total != 2 {
		t.Fatalf("new failure after recovery lost: %+v %v", after, err)
	}
}
