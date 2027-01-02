package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
)

// Keep the advisory lock namespace and object IDs stable across releases.
// Global transaction lock order:
//
//	SourceDataLockID (5) -> HistoryCleanupLockID (4) -> CatalogPublicationLockID (3)
//	-> catalogJournalOrderLockID (7) / CatalogPolicyLockID (9)
//	-> recipient rows (aio_public_access, public_catalog_policy, trusted_catalog_policy, shares, trusted_users)
//	-> aio_state -> aio_cache_state -> CatalogEntityIndexLockID (8).
const (
	MigrationLockNamespace    int32 = 1768843109
	MigrationLockID           int32 = 1
	CatalogPublicationLockID  int32 = 3
	HistoryCleanupLockID      int32 = 4
	SourceDataLockID          int32 = 5
	catalogJournalOrderLockID int32 = 7
	CatalogEntityIndexLockID  int32 = 8
	CatalogPolicyLockID       int32 = 9
	TrendingSnapshotLockID    int32 = 10
	DatabaseRestoreLockID     int32 = 11
)

// Admission and control changes share this lock. A data reset owns it
// exclusively, so no scheduled import or Resume can race the reset boundary.
func LockSourceData(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock_shared($1,$2)`, MigrationLockNamespace, SourceDataLockID)
	return Wrap("lock source data admission", err)
}

func LockSourceDataExclusive(ctx context.Context, tx pgx.Tx, operation string) error {
	var locked bool
	if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock($1,$2)`, MigrationLockNamespace, SourceDataLockID).Scan(&locked); err != nil {
		return Wrap(operation, err)
	}
	if !locked {
		return model.ErrBusy
	}
	// Retention locks diagnostic tables before publication. Wait for it before
	// taking that lock or attempting TRUNCATE, using the same transaction order.
	return LockHistoryCleanup(ctx, tx, "wait for source history cleanup")
}

func LockHistoryCleanup(ctx context.Context, tx pgx.Tx, operation string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1,$2)`, MigrationLockNamespace, HistoryCleanupLockID)
	return Wrap(operation, err)
}

func LockCatalogPublication(ctx context.Context, tx pgx.Tx, operation string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1,$2)`, MigrationLockNamespace, CatalogPublicationLockID)
	return Wrap(operation, err)
}

// JoinCatalogPolicy holds off catalog export policy changes. Writers that later
// call LockCatalogEntityWrites take it before aio_state: a source removal owns
// the policy lock while it waits for aio_state.
func JoinCatalogPolicy(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock_shared($1,$2)`, MigrationLockNamespace, CatalogPolicyLockID)
	return Wrap("lock catalog export policy", err)
}

// LockMetadata serializes catalog updates, before the works, queue rows and
// torrents they change. Saving an identification or a manual choice waits for it.
func LockMetadata(ctx context.Context, tx pgx.Tx, operation string) error {
	_, err := tx.Exec(ctx, `SELECT metadata_generation FROM aiosources.aio_state FOR UPDATE`)
	return Wrap(operation, err)
}

// JoinMetadata holds off catalog updates while tx relies on what they published,
// and returns the generation it relies on. Several transactions can share it.
func JoinMetadata(ctx context.Context, tx pgx.Tx, operation string) (generation int64, err error) {
	err = tx.QueryRow(ctx, `SELECT metadata_generation FROM aiosources.aio_state FOR SHARE`).Scan(&generation)
	return generation, Wrap(operation, err)
}

func LockCatalogEntityWrites(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT aiosources.lock_catalog_entity_writes()`)
	return Wrap("lock shared data publication", err)
}

// LockCatalogPolicy serializes catalog export policy changes after native
// publication (3) and before recipient rows or metadata entity writes (9).
func LockCatalogPolicy(ctx context.Context, tx pgx.Tx, operation string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1,$2), pg_advisory_xact_lock($1,$3)`,
		MigrationLockNamespace, CatalogPublicationLockID, CatalogPolicyLockID)
	return Wrap(operation, err)
}
