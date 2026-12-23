package sharing

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

// restoredSequenceGap exceeds what an instance can publish between a backup and
// its restore on another server, where the lost positions are unknown.
const restoredSequenceGap = 1_000_000_000

// RealignRestoredCatalog makes subscribers of a restored database start again
// from a full snapshot. A dump rewinds the journal sequence and keeps the
// transaction numbers of the server it came from, so earlier checkpoints could
// otherwise skip changes, and metadata dated in the future would never be sent.
// A database restored outside the application is recognized by those dates.
func RealignRestoredCatalog(ctx context.Context, tx pgx.Tx, restored bool) error {
	if !restored {
		if err := tx.QueryRow(ctx, `SELECT COALESCE((SELECT max(changed_tx) FROM aiosources.catalog_entity_changes)>=pg_snapshot_xmax(pg_current_snapshot())::text::bigint,FALSE)`).Scan(&restored); err != nil || !restored {
			return postgres.Wrap("inspect restored catalog positions", err)
		}
	}
	_, err := tx.Exec(ctx, `WITH journal AS (
 SELECT pg_get_serial_sequence('aiosources.catalog_journal','sequence')::regclass AS name
), boundary AS (
 SELECT setval(name,GREATEST(floor,pg_sequence_last_value(name),
  pg_sequence_last_value(to_regclass('aiosources_restore_prev.catalog_journal_sequence_seq')))+$1) AS floor
 FROM journal,aiosources.catalog_retention WHERE singleton
), retained AS (
 UPDATE aiosources.catalog_retention r SET floor=boundary.floor FROM boundary WHERE r.singleton
)
UPDATE aiosources.catalog_entity_changes SET changed_tx=pg_current_xact_id()::text::bigint`, int64(restoredSequenceGap))
	return postgres.Wrap("realign restored catalog positions", err)
}
