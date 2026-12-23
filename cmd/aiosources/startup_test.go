package main

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store"
	"github.com/theo-bnts/aiosources/internal/testutil"
)

func TestServerExitWaitsForShutdownOnlyAfterCorruption(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, shutdown := context.WithCancel(t.Context())
		defer shutdown()
		service, stop := context.WithCancelCause(ctx)
		defer stop(nil)
		failure := errors.New("collection persistence is unavailable")
		if err := serverExit(ctx, service, failure); err != failure {
			t.Fatalf("ordinary startup failure was hidden: %v", err)
		}
		stop(&pgconn.PgError{Code: "XX001"})
		done := make(chan error, 1)
		go func() { done <- serverExit(ctx, service, failure) }()
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("exiting would trigger another Docker restart")
		default:
		}
		shutdown()
		if err := <-done; err != nil {
			t.Fatalf("operator shutdown failed: %v", err)
		}
	})
}

func TestCorruptionDuringCollectionRecoveryStopsService(t *testing.T) {
	ctx, endpoint := testutil.NewDatabase(t)
	t.Setenv("DATABASE_URL", endpoint)
	service, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	db, err := openMigratedStore(service, stop)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	conn, err := pgx.Connect(ctx, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	// Raise the same SQLSTATE as a damaged page without modifying database files.
	if _, err := conn.Exec(ctx, `
CREATE FUNCTION aiosources.simulate_corruption() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 RAISE EXCEPTION 'synthetic private data' USING ERRCODE = 'XX001';
END $$;
CREATE TRIGGER simulate_corruption BEFORE UPDATE ON aiosources.collection_settings
FOR EACH STATEMENT EXECUTE FUNCTION aiosources.simulate_corruption()`); err != nil {
		t.Fatal(err)
	}
	if err := db.Runs.InitializeCollectionSettings(service, 1); err == nil {
		t.Fatal("startup succeeded despite corruption")
	}
	cause, ok := context.Cause(service).(*store.DatabaseError)
	if !ok || cause.SQLState() != "XX001" {
		t.Fatalf("lost corruption report: %v", context.Cause(service))
	}
	// Shutdown has its own live context. Neither pool should admit new work.
	if err := db.Operations.RecoverOperations(ctx); !errors.Is(err, cause) {
		t.Fatalf("background work after corruption: %v", err)
	}
	if _, err := db.ClaimNext(ctx); !errors.Is(err, cause) {
		t.Fatalf("collection work after corruption: %v", err)
	}
	// Dedicated connections are opened outside the pools.
	if _, _, err := db.AIOLock(ctx, "openlibrary"); !errors.Is(err, cause) {
		t.Fatalf("catalog work after corruption: %v", err)
	}
	if _, _, err := db.SubscribeChanges(ctx); !errors.Is(err, cause) {
		t.Fatalf("live updates after corruption: %v", err)
	}
}

func TestStartupMigrationCanOutlastConnectionTimeout(t *testing.T) {
	ctx, endpoint := testutil.NewDatabase(t)
	t.Setenv("DATABASE_URL", endpoint)
	conn, err := pgx.Connect(ctx, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })
	gate, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = gate.Rollback(ctx) }()
	// An earlier upgrade or a large index build can hold this shared migration
	// lock longer than the connection budget. Exercise the real command path.
	if _, err := gate.Exec(ctx, "SELECT pg_advisory_xact_lock(1768843109,1)"); err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() { finished <- command(ctx, []string{"pause", "--run", "missing-run"}) }()
	select {
	case err := <-finished:
		t.Fatalf("startup stopped before the schema upgrade could finish: %v", err)
	case <-time.After(31 * time.Second):
	}
	if err := gate.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-finished:
		if !errors.Is(err, model.ErrNotFound) {
			t.Fatalf("command did not reach the missing-run check after migration: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("startup did not finish after the migration lock was released")
	}
	var version int
	if err := conn.QueryRow(ctx, "SELECT max(version) FROM aiosources.schema_migrations").Scan(&version); err != nil || version != store.LatestSchemaVersion() {
		t.Fatalf("startup did not complete the schema upgrade: %d %v", version, err)
	}
}
