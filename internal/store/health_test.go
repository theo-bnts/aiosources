package store

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/statistics"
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
 AND `+statistics.SourceStorageRelations+` ORDER BY c.relname`)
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

func TestStorageMeasurementIgnoresOtherSchemasAndTheirLocks(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	if _, err := db.pool.Exec(ctx, `CREATE SCHEMA external_app; CREATE TABLE external_app.events(id int); INSERT INTO external_app.events VALUES (1)`); err != nil {
		t.Fatal(err)
	}
	blocker, err := pgx.ConnectConfig(ctx, db.pool.Config().ConnConfig.Copy())
	if err != nil {
		t.Fatal(err)
	}
	defer closeConnection(blocker)
	blockTx, err := blocker.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = blockTx.Rollback(context.Background()) }()
	if _, err := blockTx.Exec(ctx, `LOCK TABLE external_app.events IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	deadline, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	report, err := db.MeasureHealth(deadline, model.HealthDisk{})
	if err != nil || !report.Database.Available {
		t.Fatalf("external schema lock blocked storage measurement: %v", err)
	}
	for _, category := range report.Database.Categories {
		if category.Key != "other" {
			continue
		}
		for _, detail := range category.Details {
			if detail.Key == "source-history" {
				t.Fatalf("external_app.events polluted other category: %+v", category)
			}
		}
	}
}

func TestOptionalStorageEstimateTimeoutDoesNotFailSubsequentMeasurements(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	pool := db.workerPool()

	timedOutApplied := false
	started := time.Now()
	runOptionalStorageEstimate(ctx, pool, 100*time.Millisecond, func(estimateCtx context.Context, tx pgx.Tx) (func(), error) {
		var ignored any
		err := tx.QueryRow(estimateCtx, `SELECT pg_sleep(2)`).Scan(&ignored)
		return func() { timedOutApplied = true }, err
	})
	if timedOutApplied {
		t.Fatal("timed out optional estimate applied its result")
	}
	if elapsed := time.Since(started); elapsed >= time.Second {
		t.Fatalf("optional estimate did not respect timeout: %v", elapsed)
	}

	errorApplied := false
	runOptionalStorageEstimate(ctx, pool, time.Second, func(estimateCtx context.Context, tx pgx.Tx) (func(), error) {
		var ignored int
		err := tx.QueryRow(estimateCtx, `SELECT 1 / 0`).Scan(&ignored)
		return func() { errorApplied = true }, err
	})
	if errorApplied {
		t.Fatal("failed optional estimate applied its result")
	}

	recoveredApplied := false
	runOptionalStorageEstimate(ctx, pool, time.Second, func(estimateCtx context.Context, tx pgx.Tx) (func(), error) {
		var value int
		if err := tx.QueryRow(estimateCtx, `SELECT 1`).Scan(&value); err != nil {
			return nil, err
		}
		return func() { recoveredApplied = value == 1 }, nil
	})
	if !recoveredApplied {
		t.Fatal("subsequent optional estimate did not recover after timeout and SQL error")
	}
}

func TestBackgroundPoolHonorsExplicitMaxConns(t *testing.T) {
	ctx, databaseURL, initial := activityDatabase(t)
	initial.Close()

	withPoolMax := func(maxConns string) string {
		t.Helper()
		parsed, err := url.Parse(databaseURL)
		if err != nil {
			t.Fatal(err)
		}
		query := parsed.Query()
		if maxConns == "" {
			query.Del("pool_max_conns")
		} else {
			query.Set("pool_max_conns", maxConns)
		}
		parsed.RawQuery = query.Encode()
		return parsed.String()
	}

	tests := []struct {
		name           string
		poolMax        string
		wantPool       int32
		wantBackground int32
	}{
		{name: "default", poolMax: "", wantPool: 16, wantBackground: 16},
		{name: "explicit lower", poolMax: "6", wantPool: 6, wantBackground: 6},
		{name: "explicit higher", poolMax: "32", wantPool: 32, wantBackground: 16},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db, err := Open(ctx, withPoolMax(tc.poolMax))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if got := db.pool.Config().MaxConns; got != tc.wantPool {
				t.Fatalf("pool MaxConns = %d, want %d", got, tc.wantPool)
			}
			if got := db.backgroundPool.Config().MaxConns; got != tc.wantBackground {
				t.Fatalf("backgroundPool MaxConns = %d, want %d", got, tc.wantBackground)
			}
		})
	}
}
