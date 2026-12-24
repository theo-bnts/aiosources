package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
	"github.com/theo-bnts/aiosources/internal/store/internal/runs"
)

func (s *Store) ClaimNext(ctx context.Context) (*model.Run, error) {
	return s.claimNext(ctx, true)
}

// ClaimNextImport leaves source details queued.
func (s *Store) ClaimNextImport(ctx context.Context) (*model.Run, error) {
	return s.claimNext(ctx, false)
}

func (s *Store) claimNext(ctx context.Context, metadata bool) (*model.Run, error) {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return nil, errors.New("database store is closed")
	}
	select {
	case s.claimSlots <- struct{}{}:
	default:
		return nil, nil
	}
	conn, err := s.collectionPool.Acquire(ctx)
	if err != nil {
		<-s.claimSlots
		return nil, postgres.Wrap("acquire collection session", err)
	}
	retained := false
	var heldKey *int64
	defer func() {
		if !retained {
			if heldKey != nil {
				releaseConnection(conn, *heldKey)
			} else {
				conn.Release()
			}
			<-s.claimSlots
		}
	}()
	excluded := []string{}
	for {
		tx, err := conn.Begin(ctx)
		if err != nil {
			return nil, postgres.Wrap("begin collection claim", err)
		}
		if err := postgres.LockSourceData(ctx, tx); err != nil {
			postgres.Rollback(tx)
			return nil, err
		}
		// Serialize admission with other claimers and settings updates. A lower
		// limit holds queued work; it never interrupts already running attempts.
		var limit, running int
		if err := tx.QueryRow(ctx, "SELECT COALESCE(workers,$1) FROM aiosources.collection_settings WHERE singleton FOR UPDATE", model.DefaultCollectionWorkers).Scan(&limit); err != nil {
			postgres.Rollback(tx)
			return nil, postgres.Wrap("lock collection capacity", err)
		}
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM aiosources.runs WHERE status='running'").Scan(&running); err != nil {
			postgres.Rollback(tx)
			return nil, postgres.Wrap("read active collection count", err)
		}
		if running >= limit {
			postgres.Rollback(tx)
			return nil, nil
		}
		var candidateID, providerID string
		// Source details only use the slots that no import needs, and wait for
		// the import of their own source, even while it recovers.
		err = tx.QueryRow(ctx, `SELECT id,provider_id FROM aiosources.runs AS candidate
WHERE NOT (id=ANY($1::text[])) AND `+runs.AdmissibleRunSQL+`
AND (mode<>'metadata' OR ($2 AND NOT EXISTS (
    SELECT 1 FROM aiosources.runs AS import WHERE import.provider_id=candidate.provider_id AND import.mode<>'metadata'
    AND (import.status='running' OR (import.status='paused' AND import.pause_reason='interrupted')))))
ORDER BY mode='metadata',created_at,id LIMIT 1`, excluded, metadata).Scan(&candidateID, &providerID)
		if errors.Is(err, pgx.ErrNoRows) {
			postgres.Rollback(tx)
			return nil, nil
		}
		if err != nil {
			postgres.Rollback(tx)
			return nil, postgres.Wrap("select queued collection", err)
		}
		// Match enqueue/resume/pause/scheduler ordering: provider queue before
		// run row. Re-read after this lock so an accepted older hold cannot be
		// bypassed by a scheduled candidate selected from an earlier snapshot.
		if err := runs.LockProviderQueue(ctx, tx, providerID); err != nil {
			postgres.Rollback(tx)
			return nil, postgres.Wrap("lock collection queue", err)
		}
		run, err := runs.Scan(tx.QueryRow(ctx, "SELECT "+runs.Columns+` FROM aiosources.runs AS candidate
WHERE id=$1 AND `+runs.AdmissibleRunSQL+` FOR UPDATE SKIP LOCKED`, candidateID))
		if errors.Is(err, pgx.ErrNoRows) {
			excluded = append(excluded, candidateID)
			postgres.Rollback(tx)
			continue
		}
		if err != nil {
			postgres.Rollback(tx)
			return nil, postgres.Wrap("lock queued collection", err)
		}
		key := postgres.ProviderLockKey(run.ProviderID)
		var locked bool
		if err := tx.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", key).Scan(&locked); err != nil {
			postgres.Rollback(tx)
			// The server may have acquired the session lock before the response
			// was interrupted. Destroy this uncertain session rather than pool it.
			heldKey = &key
			return nil, postgres.Wrap("lock collection provider", err)
		}
		if !locked {
			excluded = append(excluded, run.ID)
			postgres.Rollback(tx)
			continue
		}
		heldKey = &key
		if err := runs.InitializeRemoteCursor(ctx, tx, run); err != nil {
			postgres.Rollback(tx)
			return nil, err
		}
		run, err = runs.Scan(tx.QueryRow(ctx, "UPDATE aiosources.runs SET status='running',started_at=COALESCE(started_at,NOW()) WHERE id=$1 RETURNING "+runs.Columns, run.ID))
		if err != nil {
			postgres.Rollback(tx)
			return nil, postgres.Wrap("claim collection", err)
		}
		if err := postgres.Notify(ctx, tx); err != nil {
			postgres.Rollback(tx)
			return nil, postgres.Wrap("notify collection claim", err)
		}
		if err := tx.Commit(ctx); err != nil {
			postgres.Rollback(tx)
			return nil, postgres.Wrap("commit collection claim", err)
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return nil, errors.New("database store is closed")
		}
		s.leases[run.ID] = &runLease{conn: conn, key: key}
		retained = true
		s.mu.Unlock()
		return &run, nil
	}
}

// FinishRun ends an attempt. Only source details can go back to the queue; the
// message then tells the error that made the attempt move on to other torrents.
func (s *Store) FinishRun(ctx context.Context, id string, status model.RunStatus, errorMessage string, reason model.PauseReason) (model.Run, error) {
	lease, err := s.ownedLease(id)
	if err != nil {
		if _, readErr := s.Runs.GetRun(ctx, id); readErr != nil {
			return model.Run{}, readErr
		}
		return model.Run{}, err
	}
	defer lease.mu.Unlock()
	defer s.releaseLease(id, lease)
	if status != model.StatusSucceeded && status != model.StatusPaused && status != model.StatusFailed && status != model.StatusCancelled && status != model.StatusQueued {
		return model.Run{}, model.ErrConflict
	}
	var finished model.Run
	err = postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		attemptStatus, attemptMsg, attemptReason := status, errorMessage, reason
		tx, err := lease.conn.Begin(ctx)
		if err != nil {
			return postgres.Wrap("begin collection finish", err)
		}
		defer postgres.Rollback(tx)
		// Finalization may enqueue Metadata. Keep the same queue-before-row order
		// as claim, pause, resume and scheduling, using the already-owned session.
		run, err := runs.LockRunInQueue(ctx, tx, id, "read collection finish")
		if err != nil {
			return err
		}
		if run.Status != model.StatusRunning {
			return model.ErrConflict
		}
		metadata := run.Mode == model.ModeMetadata
		if attemptStatus == model.StatusQueued && !metadata {
			return model.ErrConflict
		}
		if metadata && attemptMsg != "" && (attemptStatus == model.StatusFailed || attemptStatus == model.StatusQueued) {
			if err := runs.PostponeMetadata(ctx, tx, run.ProviderID); err != nil {
				return err
			}
		}
		// The list of the source keeps the details that a budget leaves.
		if metadata && attemptReason == model.PauseBudget {
			attemptStatus, attemptMsg, attemptReason = model.StatusSucceeded, "", ""
		}
		if run.CancelRequested {
			attemptStatus, attemptMsg, attemptReason = model.StatusCancelled, "", ""
		} else if run.PauseRequested {
			attemptReason = model.PauseManual
			if attemptStatus == model.StatusSucceeded || attemptStatus == model.StatusPaused || attemptStatus == model.StatusQueued {
				attemptStatus, attemptMsg = model.StatusPaused, "collection manually paused; resume from the last committed checkpoint"
			}
		} else if run.PauseReason == model.PauseNoProgress && !run.TraversalDone && (attemptStatus == model.StatusSucceeded || attemptStatus == model.StatusPaused) {
			attemptStatus, attemptReason = model.StatusPaused, model.PauseNoProgress
			attemptMsg = "Collection paused after responses without a new source identity"
		}
		if attemptStatus != model.StatusPaused && !(attemptStatus == model.StatusFailed && run.PauseRequested) {
			attemptReason = ""
		}
		switch attemptReason {
		case "", model.PauseManual, model.PauseBudget, model.PauseQuota, model.PauseNoProgress, model.PauseInterrupted:
		default:
			return model.ErrInvalid
		}
		if attemptStatus == model.StatusSucceeded && run.Mode != model.ModePreview && !metadata && !run.TraversalDone {
			return model.ErrConflict
		}
		if attemptStatus == model.StatusSucceeded && run.Mode != model.ModePreview && runs.IsRemoteCatalog(run.Config) {
			// Match global lock order (3 -> aio_state) before checking ownership
			// or publishing imported metadata, preventing deadlocks with source
			// deletion and data resets.
			if _, err := tx.Exec(ctx, "LOCK TABLE aiosources.torrents IN ROW EXCLUSIVE MODE"); err != nil {
				return postgres.Wrap("lock remote publication", err)
			}
			if err := postgres.LockCatalogPublication(ctx, tx, "lock remote publication"); err != nil {
				return err
			}
			if run.Config.CatalogEntities.Metadata {
				if _, err := tx.Exec(ctx, `SELECT metadata_generation FROM aiosources.aio_state FOR UPDATE`); err != nil {
					return postgres.Wrap("lock remote metadata state", err)
				}
			}
			var native bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM aiosources.torrents WHERE provider_id=$1 AND origin IS NULL)", run.ProviderID).Scan(&native); err != nil {
				return postgres.Wrap("check remote destination ownership", err)
			}
			if native {
				attemptStatus, attemptMsg = model.StatusFailed, "Remote destination contains local records; use a new source identifier"
			} else {
				matches, err := runs.RemoteBaselineMatches(ctx, tx, run)
				if err != nil {
					return err
				}
				if !matches {
					attemptStatus, attemptMsg = model.StatusFailed, runs.RemoteBaselineRefusal
				}
			}
		}
		if attemptStatus == model.StatusSucceeded && run.Mode == model.ModeFull && !runs.IsRemoteCatalog(run.Config) {
			// An outage or lost permissions can look like an empty source. Only
			// deleting the source or its data empties a published catalog.
			var refused bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM aiosources.torrents WHERE provider_id=$1)
AND NOT EXISTS(SELECT 1 FROM aiosources.staged_torrents WHERE run_id=$2 AND NOT deleted)`, run.ProviderID, run.ID).Scan(&refused); err != nil {
				return postgres.Wrap("check empty publication", err)
			}
			if refused {
				attemptStatus, attemptMsg = model.StatusFailed, runs.EmptyFullRefusal
			}
		}
		var finishedAt time.Time
		if err := tx.QueryRow(ctx, "SELECT NOW()").Scan(&finishedAt); err != nil {
			return postgres.Wrap("capture collection finish time", err)
		}
		if attemptStatus == model.StatusSucceeded && run.Mode != model.ModePreview {
			if _, err := tx.Exec(ctx, "SELECT set_config('aiosources.publication_run_id',$1,true)", run.ID); err != nil {
				return postgres.Wrap("set final publication context", err)
			}
			if err := publishStaged(ctx, tx, run, finishedAt); err != nil {
				return err
			}
		}
		run, err = runs.Scan(tx.QueryRow(ctx, "UPDATE aiosources.runs SET status=$2,cancel_requested=FALSE,pause_requested=(pause_requested AND $2 IN ('paused','failed')),pause_reason=$4,finished_at=CASE WHEN $2='queued' THEN NULL ELSE $5::timestamptz END,error=CASE WHEN $2='queued' THEN '' ELSE $3 END WHERE id=$1 RETURNING "+runs.Columns, id, attemptStatus, attemptMsg, attemptReason, finishedAt))
		if err != nil {
			return postgres.Wrap("finish collection", err)
		}
		if err := runs.LifecycleEvent(ctx, tx, id, string(attemptStatus), "Collection "+string(attemptStatus)); err != nil {
			return postgres.Wrap("record completion event", err)
		}
		if run.Status == model.StatusSucceeded && (run.Mode == model.ModeFull || run.Mode == model.ModeIncremental) {
			if err := runs.RetainCollectionBaseline(ctx, tx, run); err != nil {
				return err
			}
		}
		if run.Status == model.StatusSucceeded && (run.Mode == model.ModeIncremental || run.Mode == model.ModeFull) && run.Config.SupportsMetadata() && run.Config.Traversal.MetadataAfterIncremental {
			if err := queueMetadataAfterDiscovery(ctx, tx, run); err != nil {
				return err
			}
		}
		if run.Status == model.StatusSucceeded && run.Mode != model.ModePreview {
			if err := cleanupSucceededRunWorkState(ctx, tx, run); err != nil {
				return err
			}
		}
		if err := postgres.Notify(ctx, tx); err != nil {
			return postgres.Wrap("notify completion", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return postgres.Wrap("commit collection finish", err)
		}
		finished = run
		return nil
	})
	if err != nil {
		return model.Run{}, err
	}
	return finished, nil
}

// cleanupSucceededRunWorkState releases ephemeral per-run tracking tables once
// a run has succeeded and can no longer be resumed.
func cleanupSucceededRunWorkState(ctx context.Context, tx pgx.Tx, run model.Run) error {
	for _, table := range []string{"run_record_identities", "run_progress_identities", "run_scope_memberships", "run_scope_counts", "run_scope_refresh_candidates"} {
		if _, err := tx.Exec(ctx, "DELETE FROM aiosources."+table+" WHERE run_id=$1", run.ID); err != nil {
			return postgres.Wrap("release completed run work state", err)
		}
	}
	_, err := tx.Exec(ctx, `DELETE FROM aiosources.run_filter_records
WHERE page_id IN (SELECT id FROM aiosources.pages WHERE run_id=$1)`, run.ID)
	return postgres.Wrap("release completed run filter state", err)
}
