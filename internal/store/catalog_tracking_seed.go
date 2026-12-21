package store

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/store/internal/catalog"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

const (
	defaultCatalogBaselineSeedBatch = 5000
	defaultCatalogEntitySeedBatch   = 2000
)

// CatalogTrackingPending reports whether an enabled catalog export still has
// background baseline or metadata entity seeding work remaining.
func (s *Store) CatalogTrackingPending(ctx context.Context) (bool, error) {
	var pending bool
	err := s.workerPool().QueryRow(ctx, `SELECT (enabled AND NOT initialized) OR entity_seed_pending FROM aiosources.catalog_tracking WHERE singleton`).Scan(&pending)
	return pending, postgres.Wrap("check catalog tracking readiness", err)
}

// SeedCatalogTrackingBatch advances asynchronous catalog baseline or metadata
// entity seeding by one bounded chunk without blocking live imports or API
// requests. It returns true when more chunks remain to be processed.
func (s *Store) SeedCatalogTrackingBatch(ctx context.Context, limit int) (bool, error) {
	if limit <= 0 {
		limit = defaultCatalogBaselineSeedBatch
	}
	var enabled, initialized, entityPending bool
	if err := s.workerPool().QueryRow(ctx, `SELECT enabled, initialized, entity_seed_pending FROM aiosources.catalog_tracking WHERE singleton`).Scan(&enabled, &initialized, &entityPending); err != nil {
		return false, postgres.Wrap("read catalog tracking state", err)
	}
	if enabled && !initialized {
		return s.seedCatalogBaselineChunk(ctx, limit)
	}
	if entityPending {
		return s.seedCatalogEntityChunk(ctx, min(limit, defaultCatalogEntitySeedBatch))
	}
	return false, nil
}

func (s *Store) seedCatalogBaselineChunk(ctx context.Context, limit int) (bool, error) {
	tx, err := s.workerPool().Begin(ctx)
	if err != nil {
		return false, postgres.Wrap("begin catalog baseline seed", err)
	}
	defer postgres.Rollback(tx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock_shared($1, $2)`, postgres.MigrationLockNamespace, postgres.CatalogPublicationLockID); err != nil {
		return false, postgres.Wrap("lock catalog baseline seed", err)
	}
	var enabled, initialized, entityPending bool
	var nextSeq, floorSeq int64
	var lastProvider, lastSource string
	if err = tx.QueryRow(ctx, `SELECT enabled, initialized, seed_next_seq, seed_floor, seed_provider, seed_source, entity_seed_pending
FROM aiosources.catalog_tracking WHERE singleton FOR UPDATE`).Scan(&enabled, &initialized, &nextSeq, &floorSeq, &lastProvider, &lastSource, &entityPending); err != nil {
		return false, postgres.Wrap("lock catalog tracking row", err)
	}
	if !enabled || initialized {
		return enabled && entityPending, postgres.Wrap("finish catalog baseline seed", tx.Commit(ctx))
	}
	// Guard against sequence space exhaustion if tens of millions of rows were
	// inserted while seeding was in progress: reserve a fresh wider window.
	if nextSeq+int64(limit) >= floorSeq {
		if err = tx.Rollback(ctx); err != nil {
			return false, postgres.Wrap("rollback exhausted catalog baseline seed", err)
		}
		return true, s.restartCatalogBaselineSeed(ctx)
	}

	var inserted int64
	var nextProvider, nextSource string
	err = tx.QueryRow(ctx, `WITH chunk AS MATERIALIZED (
 SELECT provider_id, source_id, origin, fields, last_seen_at,
        row_number() OVER (ORDER BY provider_id, source_id) AS rn
 FROM aiosources.torrents
 WHERE ($1 = '' AND $2 = '') OR (provider_id, source_id) > ($1, $2)
 ORDER BY provider_id, source_id
 LIMIT $3
), inserted AS (
 INSERT INTO aiosources.catalog_baselines(provider_id, source_id, origin, fields, deleted, sequence, recorded_at)
 SELECT provider_id, source_id,
        aiosources.catalog_origin(origin, provider_id, source_id),
        aiosources.catalog_fields(fields),
        FALSE,
        $4 + rn - 1,
        COALESCE(last_seen_at, now())
 FROM chunk
 ON CONFLICT (provider_id, source_id, origin) DO NOTHING
)
SELECT count(*)::bigint,
       COALESCE((SELECT provider_id FROM chunk ORDER BY rn DESC LIMIT 1), $1),
       COALESCE((SELECT source_id FROM chunk ORDER BY rn DESC LIMIT 1), $2)
FROM chunk`, lastProvider, lastSource, limit, nextSeq).Scan(&inserted, &nextProvider, &nextSource)
	if err != nil {
		return false, postgres.Wrap("seed catalog baseline chunk", err)
	}

	done := inserted < int64(limit)
	if done {
		_, err = tx.Exec(ctx, `UPDATE aiosources.catalog_tracking
SET initialized = TRUE, seed_next_seq = $1, seed_provider = '', seed_source = ''
WHERE singleton`, nextSeq+inserted)
	} else {
		_, err = tx.Exec(ctx, `UPDATE aiosources.catalog_tracking
SET seed_next_seq = $1, seed_provider = $2, seed_source = $3
WHERE singleton`, nextSeq+inserted, nextProvider, nextSource)
	}
	if err != nil {
		return false, postgres.Wrap("advance catalog baseline seed", err)
	}
	if err = tx.Commit(ctx); err != nil {
		return false, postgres.Wrap("commit catalog baseline seed", err)
	}
	return !done || entityPending, nil
}

func (s *Store) restartCatalogBaselineSeed(ctx context.Context) error {
	tx, err := s.workerPool().Begin(ctx)
	if err != nil {
		return postgres.Wrap("begin catalog baseline resize", err)
	}
	defer postgres.Rollback(tx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1, $2)`, postgres.MigrationLockNamespace, postgres.CatalogPublicationLockID); err != nil {
		return postgres.Wrap("lock catalog baseline resize", err)
	}
	if _, err = tx.Exec(ctx, `DO $$
DECLARE
 enabled_now BOOLEAN;
 init_now BOOLEAN;
 start_seq BIGINT;
 floor_seq BIGINT;
 total_rows BIGINT;
BEGIN
 SELECT enabled, initialized INTO enabled_now, init_now FROM aiosources.catalog_tracking WHERE singleton FOR UPDATE;
 IF NOT enabled_now OR init_now THEN RETURN; END IF;
 PERFORM aiosources.clear_catalog_tracking();
 SELECT count(*) INTO total_rows FROM aiosources.torrents;
 start_seq := nextval(pg_get_serial_sequence('aiosources.catalog_journal', 'sequence'));
 floor_seq := start_seq + GREATEST(100000000::bigint, total_rows * 4 + 10000000::bigint);
 PERFORM setval(pg_get_serial_sequence('aiosources.catalog_journal', 'sequence'), floor_seq, true);
 UPDATE aiosources.catalog_retention SET floor = GREATEST(floor, floor_seq) WHERE singleton;
 UPDATE aiosources.catalog_tracking
 SET enabled = TRUE, initialized = FALSE, seed_generation = seed_generation + 1,
     seed_next_seq = start_seq, seed_floor = floor_seq, seed_provider = '', seed_source = ''
 WHERE singleton;
END;
$$`); err != nil {
		return postgres.Wrap("resize catalog baseline window", err)
	}
	return postgres.Wrap("commit catalog baseline resize", tx.Commit(ctx))
}

func (s *Store) seedCatalogEntityChunk(ctx context.Context, limit int) (bool, error) {
	tx, err := s.workerPool().BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return false, postgres.Wrap("begin catalog entity seed", err)
	}
	defer postgres.Rollback(tx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock_shared($1, $2), pg_advisory_xact_lock_shared($1, $3), pg_advisory_xact_lock($1, $4)`,
		postgres.MigrationLockNamespace, postgres.CatalogPublicationLockID, postgres.CatalogPolicyLockID, postgres.CatalogEntityIndexLockID); err != nil {
		return false, postgres.Wrap("lock catalog entity seed", err)
	}
	var pending bool
	var lastWorkID int64
	if err = tx.QueryRow(ctx, `SELECT entity_seed_pending, entity_seed_work_id
FROM aiosources.catalog_tracking WHERE singleton FOR UPDATE`).Scan(&pending, &lastWorkID); err != nil {
		return false, postgres.Wrap("lock catalog entity tracking row", err)
	}
	if !pending {
		return false, postgres.Wrap("finish catalog entity seed", tx.Commit(ctx))
	}
	var active bool
	if err = tx.QueryRow(ctx, `SELECT aiosources.catalog_export_active('metadata')`).Scan(&active); err != nil {
		return false, postgres.Wrap("check metadata catalog export activity", err)
	}
	if !active {
		if _, err = tx.Exec(ctx, `UPDATE aiosources.catalog_tracking SET entity_seed_pending = FALSE, entity_seed_work_id = 0 WHERE singleton`); err != nil {
			return false, postgres.Wrap("clear inactive catalog entity seed", err)
		}
		return false, postgres.Wrap("commit inactive catalog entity seed", tx.Commit(ctx))
	}

	var scanned int64
	var nextWorkID int64
	err = tx.QueryRow(ctx, `WITH work_chunk AS MATERIALIZED (
 SELECT DISTINCT m.work_id AS id
 FROM aiosources.aio_matches m
 WHERE m.status = 'matched' AND m.work_id IS NOT NULL AND m.work_id > $1
 ORDER BY m.work_id
 LIMIT $2
), allowed_public AS (
 SELECT p.source_ids
 FROM aiosources.public_catalog_policy p
 WHERE p.singleton AND p.catalog_entities->>'metadata' = 'true'
   AND EXISTS(SELECT 1 FROM aiosources.aio_public_access a WHERE a.singleton AND a.enabled AND a.catalog_enabled)
), allowed_trusted AS (
 SELECT p.source_ids
 FROM aiosources.trusted_catalog_policy p
 WHERE p.singleton AND p.catalog_entities->>'metadata' = 'true'
   AND EXISTS(SELECT 1 FROM aiosources.trusted_users u WHERE u.enabled AND u.permissions->>'catalog_enabled' = 'true')
), allowed_shares AS (
 SELECT s.scope, s.source_ids
 FROM aiosources.shares s
 WHERE s.format = 'catalog' AND s.enabled AND (s.expires_at IS NULL OR s.expires_at > now())
   AND s.catalog_entities->>'metadata' = 'true'
), inserted AS (
 INSERT INTO aiosources.catalog_entity_changes(kind, identity, changed_tx)
 SELECT 'metadata', w.media_type||':'||w.tmdb_id, pg_current_xact_id()::text::bigint
 FROM work_chunk wc
 JOIN aiosources.aio_works w ON w.id = wc.id
 WHERE w.catalog_import_source = '' AND w.media_type IN ('movie', 'tv') AND NOT w.adult
   AND EXISTS(
    SELECT 1 FROM aiosources.aio_matches m
    JOIN aiosources.torrents t USING(provider_id, source_id)
    WHERE m.work_id = w.id AND `+catalog.PublishedMatch+`
      AND (
       EXISTS(SELECT 1 FROM allowed_public p WHERE cardinality(p.source_ids) = 0 OR t.provider_id = ANY(p.source_ids))
       OR EXISTS(SELECT 1 FROM allowed_trusted p WHERE cardinality(p.source_ids) = 0 OR t.provider_id = ANY(p.source_ids))
       OR EXISTS(SELECT 1 FROM allowed_shares s WHERE s.scope = 'all' OR t.provider_id = ANY(s.source_ids))
      )
   )
 ON CONFLICT DO NOTHING
)
SELECT count(*)::bigint, COALESCE(max(id), $1) FROM work_chunk`, lastWorkID, limit).Scan(&scanned, &nextWorkID)
	if err != nil {
		return false, postgres.Wrap("seed catalog entity chunk", err)
	}
	done := scanned < int64(limit)
	if done {
		_, err = tx.Exec(ctx, `UPDATE aiosources.catalog_tracking SET entity_seed_pending = FALSE, entity_seed_work_id = 0 WHERE singleton`)
	} else {
		_, err = tx.Exec(ctx, `UPDATE aiosources.catalog_tracking SET entity_seed_work_id = $1 WHERE singleton`, nextWorkID)
	}
	if err != nil {
		return false, postgres.Wrap("advance catalog entity seed", err)
	}
	if err = tx.Commit(ctx); err != nil {
		return false, postgres.Wrap("commit catalog entity seed", err)
	}
	return !done, nil
}
