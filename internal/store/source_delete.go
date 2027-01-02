package store

import (
	"context"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/auditlog"
	"github.com/theo-bnts/aiosources/internal/store/internal/operations"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
	"github.com/theo-bnts/aiosources/internal/store/internal/runs"
)

// DeleteSourceData removes one definition's publication and recovery data while
// preserving independent secrets, metadata and account-wide debrid caches.
// The registry holds its admission lock and removes the definition immediately
// before commit; a callback failure rolls back every database change.
func (s *Store) DeleteSourceData(ctx context.Context, providerID string, remove func() error) error {
	if providerID == "" {
		return model.ErrInvalid
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return postgres.Wrap("begin source deletion", err)
	}
	defer postgres.Rollback(tx)
	if err = postgres.LockSourceDataExclusive(ctx, tx, "lock source deletion"); err != nil {
		return err
	}
	if err = runs.LockProviderQueue(ctx, tx, providerID); err != nil {
		return err
	}
	var active bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM aiosources.runs WHERE provider_id=$1 AND (status='running' OR (status='queued' AND mode<>'metadata')))`, providerID).Scan(&active); err != nil {
		return postgres.Wrap("check source deletion safety", err)
	}
	if active {
		return model.ErrBusy
	}

	const downloads = `SELECT d.run_id FROM aiosources.operation_downloads d JOIN aiosources.torrents t ON t.occurrence_id=d.input->>'occurrence_id' WHERE t.provider_id=$1`
	rows, err := tx.Query(ctx, `SELECT lock_key,status FROM aiosources.operation_runs WHERE id IN (`+downloads+`) ORDER BY lock_key,id`, providerID)
	if err != nil {
		return postgres.Wrap("read source download preparations", err)
	}
	var keys []int64
	for rows.Next() {
		var key int64
		var status string
		if err = rows.Scan(&key, &status); err != nil {
			rows.Close()
			return postgres.Wrap("read source download preparation", err)
		}
		if status == "running" {
			rows.Close()
			return model.ErrBusy
		}
		keys = append(keys, key)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return postgres.Wrap("read source download preparations", err)
	}
	if err = operations.TryLockKeys(ctx, tx, keys, "lock source download preparation"); err != nil {
		return err
	}

	// Match global lock order (locks.go):
	// catalogPublicationLockID (3) -> catalogPolicyLockID (9) -> recipient rows -> aio_state.
	if err = postgres.LockCatalogPolicy(ctx, tx, "lock source publication"); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `SELECT revision FROM aiosources.aio_public_access WHERE singleton FOR UPDATE;
 SELECT revision FROM aiosources.public_catalog_policy WHERE singleton FOR UPDATE;
 SELECT revision FROM aiosources.trusted_catalog_policy WHERE singleton FOR UPDATE;
 SELECT id FROM aiosources.shares ORDER BY id FOR UPDATE;
 SELECT id FROM aiosources.trusted_users ORDER BY id FOR UPDATE;
 SELECT set_config('aiosources.history_retention','on',TRUE);
 SELECT set_config('aiosources.storage_reset','on',TRUE);`); err != nil {
		return postgres.Wrap("lock source publication", err)
	}
	if err = postgres.LockMetadata(ctx, tx, "lock source publication"); err != nil {
		return err
	}

	// Removing the final explicit source revokes public catalog access before
	// clearing its selection. Empty must never become an unrestricted grant.
	tag, err := tx.Exec(ctx, `UPDATE aiosources.aio_public_access SET revision=revision+1,catalog_enabled=FALSE,catalog_generation=catalog_generation+1 WHERE singleton AND catalog_enabled AND EXISTS(SELECT 1 FROM aiosources.public_catalog_policy WHERE singleton AND source_ids=ARRAY[$1]::text[])`, providerID)
	if err != nil {
		return postgres.Wrap("revoke removed public catalog source", err)
	}
	if tag.RowsAffected() > 0 {
		if err = auditlog.RecordAccessTx(ctx, tx, "security.public_catalog_disabled", "public"); err != nil {
			return err
		}
	}
	trustedTag, err := tx.Exec(ctx, `UPDATE aiosources.trusted_users SET revision=revision+1,generation=generation+1,updated_at=now(),permissions=jsonb_set(permissions,'{catalog_enabled}','false'::jsonb) WHERE enabled AND permissions->>'catalog_enabled'='true' AND EXISTS(SELECT 1 FROM aiosources.trusted_catalog_policy WHERE singleton AND source_ids=ARRAY[$1]::text[])`, providerID)
	if err != nil {
		return postgres.Wrap("revoke removed trusted catalog source", err)
	}
	if trustedTag.RowsAffected() > 0 {
		if err = auditlog.RecordAccessTx(ctx, tx, "security.trusted_catalog_permissions_changed", "trusted"); err != nil {
			return err
		}
	}
	queries := []string{
		`UPDATE aiosources.public_catalog_policy SET source_ids=array_remove(source_ids,$1),revision=revision+1 WHERE singleton AND $1=ANY(source_ids)`,
		`UPDATE aiosources.trusted_catalog_policy SET source_ids=array_remove(source_ids,$1),revision=revision+1 WHERE singleton AND $1=ANY(source_ids)`,

		`DELETE FROM aiosources.activity_logs WHERE run_id IN (` + downloads + `)`,
		`DELETE FROM aiosources.operation_events WHERE run_id IN (` + downloads + `)`,
		`DELETE FROM aiosources.operation_runs WHERE id IN (` + downloads + `)`,
		// Never turn the last selected source into unrestricted access.
		`DELETE FROM aiosources.shares WHERE scope='selected' AND source_ids=ARRAY[$1]::text[]`,
		`UPDATE aiosources.shares SET source_ids=array_remove(source_ids,$1),revision=revision+1,updated_at=now() WHERE scope='selected' AND $1=ANY(source_ids)`,
		// A new sequence boundary forces existing receivers to restart with an
		// authoritative Full, without retaining this source's old payloads or
		// rebuilding any other source's journal. Sequence allocation is monotonic.
		`UPDATE aiosources.catalog_retention SET floor=GREATEST(floor,nextval(pg_get_serial_sequence('aiosources.catalog_journal','sequence'))) WHERE singleton AND (EXISTS(SELECT 1 FROM aiosources.catalog_journal WHERE provider_id=$1) OR EXISTS(SELECT 1 FROM aiosources.catalog_baselines WHERE provider_id=$1))`,
		// Queue and prune only correspondence groups touched by this source
		// before removing its child rows and torrents in bulk.
		`INSERT INTO aiosources.aio_release_correspondence_queue(scope,scope_key)
 SELECT DISTINCT g.scope,g.scope_key
 FROM aiosources.aio_release_group_members m
 JOIN aiosources.aio_release_groups g ON g.id=m.group_id
 WHERE m.provider_id=$1
 ORDER BY g.scope DESC,g.scope_key
 ON CONFLICT(scope,scope_key) DO UPDATE SET version=aiosources.aio_release_correspondence_queue.version+1`,
		`DELETE FROM aiosources.aio_release_groups g
 WHERE g.id IN (SELECT DISTINCT group_id FROM aiosources.aio_release_group_members WHERE provider_id=$1)
 AND (SELECT count(DISTINCT m.provider_id) FROM aiosources.aio_release_group_members m WHERE m.group_id=g.id AND m.provider_id<>$1)<2`,
		`DELETE FROM aiosources.metadata_queue WHERE provider_id=$1`,
		`DELETE FROM aiosources.torrent_episode_keys WHERE provider_id=$1`,
		`DELETE FROM aiosources.aio_matches WHERE provider_id=$1`,
		`DELETE FROM aiosources.aio_match_queue WHERE provider_id=$1`,
		`DELETE FROM aiosources.aio_match_reviews WHERE provider_id=$1`,
		`DELETE FROM aiosources.aio_release_correspondence_exclusions WHERE provider_id=$1`,
		`DELETE FROM aiosources.aio_release_group_members WHERE provider_id=$1`,
		`DELETE FROM aiosources.torrents WHERE provider_id=$1`,
		`DELETE FROM aiosources.source_torrent_counts WHERE provider_id=$1`,
		`DELETE FROM aiosources.aio_trending_snapshots WHERE $1<>''`,
		`DELETE FROM aiosources.aio_trending_state WHERE $1<>''`,
		`DELETE FROM aiosources.catalog_journal WHERE provider_id=$1`,
		`DELETE FROM aiosources.catalog_baselines WHERE provider_id=$1`,
		`DELETE FROM aiosources.torrent_history WHERE provider_id=$1 OR run_id IN (SELECT id FROM aiosources.runs WHERE provider_id=$1)`,
		`DELETE FROM aiosources.torrent_history_baselines WHERE provider_id=$1`,
		`DELETE FROM aiosources.stremio_requests WHERE results @> jsonb_build_array(jsonb_build_object('provider',$1::text))`,
		`DELETE FROM aiosources.activity_logs WHERE provider_id=$1 OR run_id IN (SELECT id FROM aiosources.runs WHERE provider_id=$1)`,
		`DELETE FROM aiosources.events WHERE run_id IN (SELECT id FROM aiosources.runs WHERE provider_id=$1)`,
		`DELETE FROM aiosources.staged_torrents WHERE run_id IN (SELECT id FROM aiosources.runs WHERE provider_id=$1)`,
		`DELETE FROM aiosources.raw_records WHERE provider_id=$1`,
		`DELETE FROM aiosources.pages WHERE run_id IN (SELECT id FROM aiosources.runs WHERE provider_id=$1)`,
	}
	for _, table := range []string{"run_catalog_entities", "run_scope_memberships", "run_scope_counts", "run_scope_refresh_candidates", "run_record_identities", "run_progress_identities"} {
		queries = append(queries, `DELETE FROM aiosources.`+table+` WHERE run_id IN (SELECT id FROM aiosources.runs WHERE provider_id=$1)`)
	}
	queries = append(queries,
		`UPDATE aiosources.network_settings SET overrides=overrides-('source:'||$1),revision=revision+1 WHERE singleton AND overrides ? ('source:'||$1)`,
		`DELETE FROM aiosources.runs WHERE provider_id=$1`,
		`DELETE FROM aiosources.schedule_clocks WHERE provider_id=$1`,
		`DELETE FROM aiosources.provider_requests WHERE provider_id=$1`,
		`DELETE FROM aiosources.collection_state WHERE provider_id=$1`,
		`DELETE FROM aiosources.remote_checkpoints WHERE provider_id=$1`,
		`UPDATE aiosources.settings SET value=jsonb_set(jsonb_set(value::jsonb,'{trackers}',(value::jsonb->'trackers')-$1),'{revision}',to_jsonb((value::jsonb->>'revision')::bigint+1))::text WHERE key='aiosources.config.v2' AND (value::jsonb->'trackers') ? $1`,
	)
	for _, query := range queries {
		if _, err = tx.Exec(ctx, query, providerID); err != nil {
			return postgres.Wrap("remove source data", err)
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE aiosources.aio_state SET metadata_generation=metadata_generation+1;
 SELECT set_config('aiosources.storage_reset','off',TRUE);`); err != nil {
		return postgres.Wrap("invalidate source identification", err)
	}
	if remove != nil {
		if err = remove(); err != nil {
			return err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return postgres.Wrap("commit source deletion", err)
	}
	s.invalidateConfigCaches()
	s.invalidateDecisionCounts()
	return nil
}
