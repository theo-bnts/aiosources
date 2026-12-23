package retention

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
	"github.com/theo-bnts/aiosources/internal/store/internal/runs"
)

type WorkTable struct {
	Name    string
	OrderBy string
}

var (
	preparedRunWorkTables = []WorkTable{
		{Name: "staged_torrents", OrderBy: "w.source_id"},
		{Name: "run_catalog_entities", OrderBy: "w.kind,w.identity"},
	}
	ephemeralRunWorkTables = []WorkTable{
		{Name: "run_progress_identities", OrderBy: "w.source_id"},
		{Name: "run_scope_memberships", OrderBy: "w.source_id"},
		{Name: "run_scope_counts", OrderBy: "w.scope_id"},
		{Name: "run_scope_refresh_candidates", OrderBy: "w.source_id"},
	}
	expiredRunWorkTables = []WorkTable{
		{Name: "run_record_identities", OrderBy: "w.source_id"},
		{Name: "run_scope_memberships", OrderBy: "w.source_id"},
		{Name: "run_scope_counts", OrderBy: "w.scope_id"},
		{Name: "run_scope_refresh_candidates", OrderBy: "w.source_id"},
		{Name: "run_progress_identities", OrderBy: "w.source_id"},
	}
)

// DistinctRunIDsCTE enumerates distinct run_id values via a loose index scan
// over a table whose primary key or index leads with run_id. This keeps probes
// proportional to the number of distinct runs even when n_distinct=1 on a large
// bloated heap, avoiding correlated Seq Scans under EXISTS/OR predicates.
func DistinctRunIDsCTE(alias, table string) string {
	return alias + `(run_id) AS (
 (SELECT run_id FROM aiosources.` + table + ` ORDER BY run_id LIMIT 1)
 UNION ALL
 SELECT next_run.run_id FROM ` + alias + ` prev
 CROSS JOIN LATERAL (
  SELECT t.run_id FROM aiosources.` + table + ` t
  WHERE t.run_id>prev.run_id ORDER BY t.run_id LIMIT 1
 ) next_run
)`
}

func DistinctPreparedRunIDsSQL() string {
	return `WITH RECURSIVE ` +
		DistinctRunIDsCTE("staged_runs", "staged_torrents") + `, ` +
		DistinctRunIDsCTE("entity_runs", "run_catalog_entities") + `
SELECT run_id FROM staged_runs
UNION
SELECT run_id FROM entity_runs`
}

func distinctPreparedRunIDs(ctx context.Context, tx pgx.Tx) ([]string, error) {
	rows, err := tx.Query(ctx, DistinctPreparedRunIDsSQL())
	if err != nil {
		return nil, postgres.Wrap("list prepared collections", err)
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, postgres.Wrap("read prepared collections", err)
		}
		ids = append(ids, id)
	}
	return ids, postgres.Wrap("read prepared collections", rows.Err())
}

func DeleteRunWorkBatchForIDsSQL(table WorkTable) string {
	return `DELETE FROM aiosources.` + table.Name + ` WHERE ctid=ANY(ARRAY(
 SELECT t.ctid FROM unnest($1::text[]) AS target(run_id)
 CROSS JOIN LATERAL (
  SELECT w.ctid FROM aiosources.` + table.Name + ` w
  WHERE w.run_id=target.run_id
  ORDER BY ` + table.OrderBy + `
  LIMIT $2
 ) t
 LIMIT $2))`
}

func DeleteLegacySucceededWorkBatchSQL(table WorkTable, extraRunPredicate string) string {
	return `WITH RECURSIVE ` + DistinctRunIDsCTE("work_runs", table.Name) + `
DELETE FROM aiosources.` + table.Name + ` WHERE ctid=ANY(ARRAY(
 SELECT t.ctid FROM (
  SELECT matched.id AS run_id FROM work_runs wr
  CROSS JOIN LATERAL (
   SELECT r.id FROM aiosources.runs r
   WHERE r.id=wr.run_id AND r.status='succeeded' AND r.mode<>'preview'` + extraRunPredicate + `
   LIMIT 1
  ) matched
  LIMIT 64
 ) target
 CROSS JOIN LATERAL (
  SELECT w.ctid FROM aiosources.` + table.Name + ` w
  WHERE w.run_id=target.run_id
  ORDER BY ` + table.OrderBy + `
  LIMIT $1
 ) t
 LIMIT $1))`
}

var supersededPreparedRunsSQL = `SELECT r.id FROM aiosources.runs r
 WHERE r.id=ANY($2::text[])
 AND r.finished_at<$1 AND r.status IN ('failed','cancelled')
 AND NOT ` + runs.RetryableScheduledFailureSQL("r") + `
 AND (
  EXISTS(SELECT 1 FROM aiosources.collection_state cs
   WHERE cs.provider_id=r.provider_id
   AND COALESCE(cs.last_full_succeeded_at,cs.initialized_at)>r.finished_at)
  OR EXISTS(SELECT 1 FROM aiosources.remote_checkpoints rc
   WHERE rc.provider_id=r.provider_id AND rc.endpoint=r.config->>'url'
   AND rc.last_synced_at>r.finished_at)
  OR EXISTS(SELECT 1 FROM aiosources.runs newer
   WHERE newer.provider_id=r.provider_id AND newer.mode=r.mode
   AND newer.created_at>r.created_at
   AND newer.status IN ('queued','running','paused','failed','succeeded'))
 )
 ORDER BY r.finished_at,r.id LIMIT 64 FOR UPDATE OF r SKIP LOCKED`

// PruneHistory expires diagnostic content under the saved retention policy.
// Diagnostic cleanup commits independently of the shared publication journal.
func (s *Cleanup) PruneHistory(ctx context.Context) (int64, error) {
	batchSize, err := s.runtime.RuntimeValue(ctx, "history", "batch_size")
	if err != nil {
		return 0, err
	}
	var softDeadline time.Time
	if deadline, ok := ctx.Deadline(); ok {
		if budget := time.Until(deadline); budget >= 2*time.Second {
			softDeadline = time.Now().Add(budget / 2)
		}
	}
	var removed int64
	var cutoffs map[string]time.Time
	var skipped bool
	var exceeded bool
	err = postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		removed = 0
		skipped = false
		exceeded = false
		tx, err := s.worker.Begin(ctx)
		if err != nil {
			return postgres.Wrap("begin history cleanup", err)
		}
		defer postgres.Rollback(tx)
		var locked bool
		if err = tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock($1,$2)`, postgres.MigrationLockNamespace, postgres.HistoryCleanupLockID).Scan(&locked); err != nil {
			return postgres.Wrap("lock history cleanup", err)
		}
		if !locked {
			skipped = true
			return nil
		}
		cutoffs, err = storageRetentionCutoffs(ctx, tx)
		if err != nil {
			return postgres.Wrap("read history cutoff", err)
		}
		cutoff := cutoffs["diagnostics"]
		if _, err = tx.Exec(ctx, `SELECT set_config('aiosources.history_retention','on',true)`); err != nil {
			return postgres.Wrap("authorize history cleanup", err)
		}
		preparedIDs, err := distinctPreparedRunIDs(ctx, tx)
		if err != nil {
			return err
		}
		// Paused work, opted-in scheduled retries and unsuccessful full imports
		// with staging are recoverable.
		// A metadata child retains its parent's identity membership until it expires.
		// Skip row locks held by workers or Resume, rather than blocking either.
		rows, err := tx.Query(ctx, `SELECT r.id FROM aiosources.runs r
 WHERE r.finished_at<$1 AND r.status IN ('succeeded','failed','cancelled')
 AND NOT `+runs.RetryableScheduledFailureSQL("r")+`
 AND NOT (r.id=ANY($2::text[]))
 AND NOT EXISTS(SELECT 1 FROM aiosources.runs child WHERE child.metadata_parent_run_id=r.id)
 ORDER BY r.finished_at,r.id LIMIT 64 FOR UPDATE OF r SKIP LOCKED`, cutoff, preparedIDs)
		if err != nil {
			return postgres.Wrap("select expired collections", err)
		}
		ids := []string{}
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				rows.Close()
				return postgres.Wrap("read expired collections", err)
			}
			ids = append(ids, id)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return postgres.Wrap("read expired collections", err)
		}
		// Expired failed/cancelled imports that have been superseded by a newer
		// successful Full/checkpoint or a newer Full attempt no longer need to keep
		// their staging rows forever. Drain them in bounded batches so the normal
		// run expiration pass can retire the obsolete run afterward.
		supersededIDs := []string{}
		if len(preparedIDs) > 0 {
			supersededRows, err := tx.Query(ctx, supersededPreparedRunsSQL, cutoff, preparedIDs)
			if err != nil {
				return postgres.Wrap("select superseded prepared collections", err)
			}
			for supersededRows.Next() {
				var id string
				if err = supersededRows.Scan(&id); err != nil {
					supersededRows.Close()
					return postgres.Wrap("read superseded prepared collections", err)
				}
				supersededIDs = append(supersededIDs, id)
			}
			err = supersededRows.Err()
			supersededRows.Close()
			if err != nil {
				return postgres.Wrap("read superseded prepared collections", err)
			}
		}
		budgetExceeded := func() bool {
			return removed > 0 && !softDeadline.IsZero() && !time.Now().Before(softDeadline)
		}
		exec := func(query string, args ...any) error {
			if budgetExceeded() {
				return nil
			}
			result, err := tx.Exec(ctx, query, args...)
			if err == nil {
				removed += result.RowsAffected()
			}
			return postgres.Wrap("expire history batch", err)
		}
		if len(supersededIDs) > 0 {
			for _, table := range preparedRunWorkTables {
				if err = exec(DeleteRunWorkBatchForIDsSQL(table), supersededIDs, batchSize); err != nil {
					return err
				}
			}
		}
		if err = exec(`DELETE FROM aiosources.aio_preparations WHERE (service,account,hash) IN (
 SELECT service,account,hash FROM aiosources.aio_preparations WHERE expires_at<now() ORDER BY expires_at LIMIT $1)`, batchSize); err != nil {
			return err
		}
		if err = exec(`DELETE FROM aiosources.aio_tracker_seeders WHERE (scope,hash) IN (
 SELECT scope,hash FROM aiosources.aio_tracker_seeders WHERE checked_at<now()-interval '24 hours' ORDER BY checked_at LIMIT $1)`, batchSize); err != nil {
			return err
		}
		// Availability is never read beyond the longest cache lifetime, 30 days.
		for _, table := range []string{"aio_shared_availability", "aio_availability", "aio_resources"} {
			if err = exec(`DELETE FROM aiosources.`+table+` WHERE ctid=ANY(ARRAY(
 SELECT ctid FROM aiosources.`+table+` WHERE checked_at<now()-interval '31 days' ORDER BY checked_at LIMIT $1 FOR UPDATE SKIP LOCKED))`, batchSize); err != nil {
				return err
			}
		}
		// Quotas look back one minute. Connections without a quota never clean up.
		if err = exec(`DELETE FROM aiosources.share_requests WHERE id IN (
 SELECT id FROM aiosources.share_requests WHERE requested_at<now()-interval '1 hour' AND (lease_until IS NULL OR lease_until<now()) LIMIT $1)`, batchSize); err != nil {
			return err
		}
		if err = exec(`DELETE FROM aiosources.virustotal_scan_cache WHERE sha256 IN (
 SELECT sha256 FROM aiosources.virustotal_scan_cache
 WHERE scanned_at<now()-make_interval(hours=>(SELECT cache_hours FROM aiosources.virustotal_settings WHERE cache_hours>0))
 ORDER BY scanned_at LIMIT $1)`, batchSize); err != nil {
			return err
		}
		// A reference never keeps an old original archive alive indefinitely. New
		// observations retain their processing identity, with no archived payload.
		for _, table := range []string{"raw_records", "pages"} {
			if budgetExceeded() {
				break
			}
			if result, e := tx.Exec(ctx, `UPDATE aiosources.`+table+` SET payload_id=NULL,payload_retained=FALSE
 WHERE id IN (SELECT r.id FROM aiosources.`+table+` r JOIN aiosources.`+table+` payload ON payload.id=r.payload_id
 WHERE payload.created_at<$1 ORDER BY r.id LIMIT $2)`, cutoff, batchSize); e != nil {
				return postgres.Wrap("expire archive references", e)
			} else {
				removed += result.RowsAffected()
			}
		}
		if err = exec(`DELETE FROM aiosources.raw_records WHERE id IN (
 SELECT r.id FROM aiosources.raw_records r WHERE r.created_at<$1
 AND NOT EXISTS(SELECT 1 FROM aiosources.raw_records reference WHERE reference.payload_id=r.id)
 ORDER BY r.created_at,r.id LIMIT $2)`, cutoff, batchSize); err != nil {
			return err
		}
		// Fingerprints, filter coverage and the latest retry observation still serve
		// an unfinished traversal. Their original response bytes are diagnostic only.
		if !budgetExceeded() {
			if result, e := tx.Exec(ctx, `UPDATE aiosources.pages SET body=''::bytea,payload_id=NULL,payload_retained=FALSE
 WHERE id IN (SELECT id FROM aiosources.pages WHERE created_at<$1
 AND (payload_retained OR octet_length(body)>0) ORDER BY created_at,id LIMIT $2)`, cutoff, batchSize); e != nil {
				return postgres.Wrap("expire response payloads", e)
			} else {
				removed += result.RowsAffected()
			}
		}
		if err = exec(`DELETE FROM aiosources.pages WHERE id IN (
 SELECT p.id FROM aiosources.pages p JOIN aiosources.runs r ON r.id=p.run_id WHERE p.created_at<$1
 AND (r.status='succeeded' OR r.id=ANY($2::text[])
  OR (p.fingerprint IS NULL AND COALESCE(p.metadata->>'traversal_phase','')<>'options_list'
   AND p.id<>(SELECT id FROM aiosources.pages latest WHERE latest.run_id=r.id ORDER BY id DESC LIMIT 1)))
 AND NOT EXISTS(SELECT 1 FROM aiosources.raw_records raw WHERE raw.page_id=p.id)
 AND NOT EXISTS(SELECT 1 FROM aiosources.pages reference WHERE reference.payload_id=p.id)
 ORDER BY p.created_at,p.id LIMIT $3)`, cutoff, ids, batchSize); err != nil {
			return err
		}
		for _, table := range []string{"activity_logs", "events", "operation_events", "stremio_requests"} {
			tableCutoff := cutoff
			switch table {
			case "activity_logs":
				tableCutoff = cutoffs["logs"]
			case "operation_events":
				tableCutoff = cutoffs["operations"]
			case "stremio_requests":
				tableCutoff = cutoffs["requests"]
			}
			if err = exec(`DELETE FROM aiosources.`+table+` WHERE id IN (
 SELECT id FROM aiosources.`+table+` WHERE created_at<$1 ORDER BY created_at,id LIMIT $2)`, tableCutoff, batchSize); err != nil {
				return err
			}
		}
		if err = exec(`DELETE FROM aiosources.stremio_requests WHERE id IN (SELECT id FROM aiosources.stremio_requests WHERE id<=COALESCE((SELECT id FROM aiosources.stremio_requests ORDER BY id DESC OFFSET (SELECT request_limit FROM aiosources.storage_retention_settings WHERE singleton) LIMIT 1),0) AND (SELECT request_limit>0 FROM aiosources.storage_retention_settings WHERE singleton) ORDER BY id LIMIT $1)`, batchSize); err != nil {
			return err
		}
		if err = exec(`DELETE FROM aiosources.operation_runs WHERE id IN (
 SELECT r.id FROM aiosources.operation_runs r WHERE finished_at<$1 AND status<>'running'
 AND NOT EXISTS(SELECT 1 FROM aiosources.operation_events e WHERE e.run_id=r.id)
 ORDER BY finished_at,id LIMIT $2 FOR UPDATE SKIP LOCKED)`, cutoffs["operations"], batchSize); err != nil {
			return err
		}
		if len(ids) > 0 {
			for _, table := range expiredRunWorkTables {
				if err = exec(DeleteRunWorkBatchForIDsSQL(table), ids, batchSize); err != nil {
					return err
				}
			}
		}
		before := removed
		if err = exec(`DELETE FROM aiosources.torrent_history WHERE id IN (
 SELECT id FROM aiosources.torrent_history WHERE occurred_at<$1 ORDER BY occurred_at,id LIMIT $2)`, cutoffs["changes"], batchSize); err != nil {
			return err
		}
		if err = exec(`DELETE FROM aiosources.torrent_history_baselines WHERE occurrence_id IN (
 SELECT occurrence_id FROM aiosources.torrent_history_baselines WHERE recorded_at<$1 ORDER BY recorded_at,occurrence_id LIMIT $2)`, cutoffs["changes"], batchSize); err != nil {
			return err
		}
		if removed > before {
			if _, err = tx.Exec(ctx, `UPDATE aiosources.torrent_history_metadata SET history_since=GREATEST(history_since,$1) WHERE singleton AND history_since<$1`, cutoffs["changes"]); err != nil {
				return postgres.Wrap("advance retained history boundary", err)
			}
		}
		if len(ids) > 0 {
			if err = exec(`DELETE FROM aiosources.runs r WHERE r.id=ANY($1::text[])
 AND NOT EXISTS(SELECT 1 FROM aiosources.pages p WHERE p.run_id=r.id)
 AND NOT EXISTS(SELECT 1 FROM aiosources.raw_records raw WHERE raw.run_id=r.id)
 AND NOT EXISTS(SELECT 1 FROM aiosources.events e WHERE e.run_id=r.id)
 AND NOT EXISTS(SELECT 1 FROM aiosources.torrent_history h WHERE h.run_id=r.id)
 AND NOT EXISTS(SELECT 1 FROM aiosources.run_record_identities i WHERE i.run_id=r.id)
 AND NOT EXISTS(SELECT 1 FROM aiosources.run_scope_memberships i WHERE i.run_id=r.id)
 AND NOT EXISTS(SELECT 1 FROM aiosources.run_scope_counts i WHERE i.run_id=r.id)
 AND NOT EXISTS(SELECT 1 FROM aiosources.run_scope_refresh_candidates i WHERE i.run_id=r.id)
 AND NOT EXISTS(SELECT 1 FROM aiosources.run_progress_identities i WHERE i.run_id=r.id)`, ids); err != nil {
				return err
			}
		}
		// Retroactively drain ephemeral work-state rows left behind by already
		// succeeded non-preview runs (for upgrades or runs completed before immediate cleanup)
		// after regular expiration so large backlogs never starve scheduled retention.
		for _, table := range ephemeralRunWorkTables {
			if err = exec(DeleteLegacySucceededWorkBatchSQL(table, ""), batchSize); err != nil {
				return err
			}
		}
		const noPendingMetadataChild = ` AND NOT EXISTS(SELECT 1 FROM aiosources.runs child WHERE child.metadata_parent_run_id=r.id AND child.status<>'succeeded')`
		if err = exec(DeleteLegacySucceededWorkBatchSQL(WorkTable{Name: "run_record_identities", OrderBy: "w.source_id"}, noPendingMetadataChild), batchSize); err != nil {
			return err
		}
		if err = exec(`DELETE FROM aiosources.run_filter_records WHERE ctid IN (
 SELECT f.ctid FROM aiosources.run_filter_records f
 JOIN aiosources.pages p ON p.id=f.page_id
 WHERE p.run_id IN (
  SELECT r.id FROM aiosources.runs r
  WHERE r.status='succeeded' AND r.mode<>'preview'
  AND EXISTS(SELECT 1 FROM aiosources.pages p2 JOIN aiosources.run_filter_records f2 ON f2.page_id=p2.id WHERE p2.run_id=r.id)
  LIMIT 64
 ) LIMIT $1)`, batchSize); err != nil {
			return err
		}
		exceeded = budgetExceeded()
		return postgres.Wrap("commit diagnostic history cleanup", tx.Commit(ctx))
	})
	if err != nil {
		return 0, err
	}
	if skipped || exceeded {
		return removed, nil
	}
	shared, err := s.pruneSharedHistory(ctx, cutoffs["sharing"], batchSize)
	return removed + shared, err
}

func (s *Cleanup) pruneSharedHistory(ctx context.Context, cutoff time.Time, batchSize int) (int64, error) {
	tx, err := s.worker.Begin(ctx)
	if err != nil {
		return 0, postgres.Wrap("begin shared history cleanup", err)
	}
	defer postgres.Rollback(tx)
	// Use the same lock order as catalog policy writers. Defer this part on
	// contention so active publications cannot delay diagnostic retention.
	for _, key := range []int32{postgres.CatalogPublicationLockID, postgres.CatalogEntityIndexLockID} {
		var locked bool
		if err = tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock($1,$2)`, postgres.MigrationLockNamespace, key).Scan(&locked); err != nil {
			return 0, postgres.Wrap("lock shared history cleanup", err)
		}
		if !locked {
			return 0, nil
		}
	}
	if _, err = tx.Exec(ctx, `SELECT set_config('aiosources.history_retention','on',true)`); err != nil {
		return 0, postgres.Wrap("authorize shared history cleanup", err)
	}
	// Keep the last state of each copy at the new boundary and all changes
	// above it. Readers whose checkpoint has expired still restart with Full.
	if _, err = tx.Exec(ctx, `SELECT aiosources.sync_catalog_tracking()`); err != nil {
		return 0, postgres.Wrap("reconcile catalog storage", err)
	}
	if _, err = tx.Exec(ctx, `SELECT aiosources.prune_catalog_entity_index()`); err != nil {
		return 0, postgres.Wrap("release inactive shared data index", err)
	}
	var initialized bool
	if err = tx.QueryRow(ctx, `SELECT initialized FROM aiosources.catalog_tracking WHERE singleton`).Scan(&initialized); err != nil {
		return 0, postgres.Wrap("check catalog baseline readiness", err)
	}
	if !initialized {
		if err = tx.Commit(ctx); err != nil {
			return 0, postgres.Wrap("commit deferred shared history cleanup", err)
		}
		return 0, nil
	}
	result, err := tx.Exec(ctx, `WITH expired AS MATERIALIZED (
 SELECT sequence,provider_id,source_id,origin,fields,deleted,recorded_at FROM aiosources.catalog_journal
 WHERE recorded_at<$1 ORDER BY recorded_at,sequence LIMIT $2
), boundary AS (
 UPDATE aiosources.catalog_retention SET floor=candidate.floor
 FROM (SELECT max(sequence) AS floor FROM expired) candidate
 WHERE singleton AND catalog_retention.floor<candidate.floor RETURNING catalog_retention.floor
), latest AS (
 SELECT DISTINCT ON(provider_id,source_id,origin) * FROM expired
 ORDER BY provider_id,source_id,origin,sequence DESC
), retained AS (
 INSERT INTO aiosources.catalog_baselines AS previous(provider_id,source_id,origin,fields,deleted,sequence,recorded_at)
 SELECT provider_id,source_id,origin,aiosources.catalog_fields(fields),deleted,sequence,recorded_at FROM latest
 ON CONFLICT(provider_id,source_id,origin) DO UPDATE SET fields=EXCLUDED.fields,deleted=EXCLUDED.deleted,
 sequence=EXCLUDED.sequence,recorded_at=EXCLUDED.recorded_at WHERE previous.sequence<EXCLUDED.sequence
 RETURNING 1
)
DELETE FROM aiosources.catalog_journal WHERE sequence IN (SELECT sequence FROM expired)`, cutoff, batchSize)
	if err != nil {
		return 0, postgres.Wrap("expire shared history batch", err)
	}
	if err = tx.Commit(ctx); err != nil {
		return 0, postgres.Wrap("commit shared history cleanup", err)
	}
	return result.RowsAffected(), nil
}
