package store

import (
	"context"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestStorageMeasurementDoesNotTakeCollectionLeases(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	run := mirrorClaim(t, ctx, db, metadataSource("system-health"), model.ModeFull)
	defer func() { _, _ = db.FinishRun(ctx, run.ID, model.StatusCancelled, "", "") }()
	deadline, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	report, err := db.MeasureHealth(deadline, model.HealthDisk{Available: true, AvailableBytes: 123})
	if err != nil || !report.Database.Available || report.Database.TotalBytes <= 0 || report.Disk.AvailableBytes != 123 || len(report.Database.Categories) != 8 {
		t.Fatalf("storage measurement traversed collection data or lost its scope: %v", err)
	}
}

func TestSourceStorageRelationsExcludeRuntimeSettings(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	var matched []string
	rows, err := db.pool.Query(ctx, `SELECT c.relname FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
 WHERE n.nspname='aiosources' AND c.relkind='r' AND c.relname IN ('runtime_settings','run_progress_identities','run_scope_memberships')
 AND `+sourceStorageRelations+` ORDER BY c.relname`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		matched = append(matched, name)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(matched) != 2 || matched[0] != "run_progress_identities" || matched[1] != "run_scope_memberships" {
		t.Fatalf("unexpected source storage relation match: %v", matched)
	}
}
