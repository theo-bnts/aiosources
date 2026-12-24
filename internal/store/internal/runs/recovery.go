package runs

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

// RecoverInterrupted classifies orphaned attempts without admitting sources that
// are no longer eligible. The caller holds the registry lock through this call.
func (s *Queue) RecoverInterrupted(ctx context.Context, eligibleProviders map[string]bool) error {
	// Reading candidates does not classify them: only a transaction that owns
	// the provider lock may transition an orphaned running row.
	rows, err := s.pool.Query(ctx, "SELECT id FROM aiosources.runs WHERE status='running' OR (status='paused' AND pause_reason='interrupted') ORDER BY created_at,id")
	if err != nil {
		return postgres.Wrap("list interrupted collections", err)
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return postgres.Wrap("read interrupted collection", err)
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return postgres.Wrap("list interrupted collections", err)
	}
	for _, id := range ids {
		if err := s.recoverRun(ctx, id, eligibleProviders); err != nil {
			return err
		}
	}
	return nil
}

func (s *Queue) recoverRun(ctx context.Context, id string, eligibleProviders map[string]bool) error {
	return postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return postgres.Wrap("begin collection recovery", err)
		}
		defer postgres.Rollback(tx)
		var providerID string
		if err := tx.QueryRow(ctx, "SELECT provider_id FROM aiosources.runs WHERE id=$1", id).Scan(&providerID); err != nil {
			return postgres.Wrap("read recovery provider", err)
		}
		// Recognize another process's live worker before waiting for its queue
		// transaction. Full publication may hold that queue for a long time, but
		// recovery has no work to do while the session lease is still owned.
		var locked bool
		if err := tx.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock($1)", postgres.ProviderLockKey(providerID)).Scan(&locked); err != nil {
			return postgres.Wrap("lock collection recovery", err)
		}
		if !locked {
			return nil
		}
		if err := LockProviderQueue(ctx, tx, providerID); err != nil {
			return postgres.Wrap("lock recovery queue", err)
		}
		run, err := Scan(tx.QueryRow(ctx, "SELECT "+Columns+" FROM aiosources.runs WHERE id=$1 AND (status='running' OR (status='paused' AND pause_reason='interrupted')) FOR UPDATE SKIP LOCKED", id))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return postgres.Wrap("read collection recovery", err)
		}
		if _, recovered, err := recoverRunTx(ctx, tx, run, eligibleProviders[providerID]); err != nil || !recovered {
			return err
		}
		if err := postgres.Notify(ctx, tx); err != nil {
			return postgres.Wrap("notify recovery", err)
		}
		return postgres.Wrap("commit collection recovery", tx.Commit(ctx))
	})
}

// The caller owns the queue and run row locks. Check the provider lease here
// too: scheduled recovery calls this directly, without the startup preflight.
func recoverRunTx(ctx context.Context, tx pgx.Tx, run model.Run, eligible bool) (model.Run, bool, error) {
	var locked bool
	if err := tx.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock($1)", postgres.ProviderLockKey(run.ProviderID)).Scan(&locked); err != nil {
		return run, false, postgres.Wrap("lock collection recovery", err)
	}
	if !locked {
		return run, false, nil
	}
	status, reason := model.StatusPaused, model.PauseInterrupted
	message := "Collection interrupted; resume from the last committed checkpoint"
	var unsafeFailure bool
	// Only the latest durable outcome counts. A successfully retried earlier
	// authentication failure must not poison a later genuine interruption.
	if err := tx.QueryRow(ctx, `SELECT COALESCE((SELECT data->>'failure_code' IN ('authentication','certificate','configuration')
FROM aiosources.events WHERE run_id=$1 AND kind IN ('page_error','source_error','page_saved')
ORDER BY id DESC LIMIT 1),FALSE)`, run.ID).Scan(&unsafeFailure); err != nil {
		return run, false, postgres.Wrap("read recovery safety", err)
	}
	if run.RequiresManualResume() {
		reason = run.PauseReason
		if run.PauseRequested {
			reason = model.PauseManual
		}
		message = "Collection paused; explicit resume is required"
	} else if unsafeFailure {
		status, reason = model.StatusFailed, ""
		message = "Source configuration needs attention before this collection can resume"
	} else if eligible {
		var resume bool
		if err := tx.QueryRow(ctx, "SELECT auto_resume_interrupted FROM aiosources.collection_settings WHERE singleton").Scan(&resume); err != nil {
			return run, false, postgres.Wrap("read automatic recovery", err)
		}
		if !resume {
			eligible = false
		}
	}
	if !run.RequiresManualResume() && !unsafeFailure && eligible {
		status, reason = model.StatusQueued, ""
		var active bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM aiosources.runs WHERE provider_id=$1 AND id<>$2 AND (mode='metadata')=$3 AND status IN ('queued','running'))", run.ProviderID, run.ID, run.Mode == model.ModeMetadata).Scan(&active); err != nil {
			return run, false, postgres.Wrap("check recovery queue", err)
		}
		if active {
			return run, false, nil
		}
		message = "Interrupted collection queued from its last committed checkpoint"
	}
	if run.CancelRequested {
		status, reason = model.StatusCancelled, ""
		message = "Collection cancelled"
	}
	if run.Status == model.StatusPaused && status == model.StatusPaused {
		return run, false, nil
	}
	recovered, err := Scan(tx.QueryRow(ctx, "UPDATE aiosources.runs SET status=$2,cancel_requested=FALSE,pause_requested=(pause_requested AND $2='paused'),pause_reason=$4,finished_at=CASE WHEN $2='queued' THEN NULL ELSE NOW() END,error=CASE WHEN $2='queued' THEN '' ELSE $3 END WHERE id=$1 RETURNING "+Columns, run.ID, status, message, reason))
	if err != nil {
		return run, false, postgres.Wrap("recover collection", err)
	}
	if err := LifecycleEvent(ctx, tx, run.ID, string(status), message); err != nil {
		return run, false, postgres.Wrap("record recovery event", err)
	}
	return recovered, true, nil
}

// FailOrphanedRun marks an orphaned running collection as failed when its
// provider advisory lease is no longer held elsewhere. It is a no-op if the
// lease is still owned or the run is no longer running.
func (s *Queue) FailOrphanedRun(ctx context.Context, id, message string) error {
	return postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return postgres.Wrap("begin orphaned collection failure", err)
		}
		defer postgres.Rollback(tx)
		var providerID string
		err = tx.QueryRow(ctx, "SELECT provider_id FROM aiosources.runs WHERE id=$1", id).Scan(&providerID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return postgres.Wrap("read orphaned collection provider", err)
		}
		// Match recoverRun's order: check the provider advisory lease before
		// waiting on the queue lock, so a live worker is never blocked or stalled.
		var locked bool
		if err := tx.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock($1)", postgres.ProviderLockKey(providerID)).Scan(&locked); err != nil {
			return postgres.Wrap("lock orphaned collection", err)
		}
		if !locked {
			return nil
		}
		if err := LockProviderQueue(ctx, tx, providerID); err != nil {
			return postgres.Wrap("lock orphaned collection queue", err)
		}
		if _, err := Scan(tx.QueryRow(ctx, "SELECT "+Columns+" FROM aiosources.runs WHERE id=$1 AND status='running' FOR UPDATE SKIP LOCKED", id)); errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return postgres.Wrap("read orphaned collection", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE aiosources.runs
SET status='failed',cancel_requested=FALSE,pause_requested=FALSE,pause_reason='',finished_at=NOW(),error=$2
WHERE id=$1`, id, message); err != nil {
			return postgres.Wrap("fail orphaned collection", err)
		}
		if err := LifecycleEvent(ctx, tx, id, string(model.StatusFailed), message); err != nil {
			return postgres.Wrap("record orphaned collection failure", err)
		}
		if err := postgres.Notify(ctx, tx); err != nil {
			return postgres.Wrap("notify orphaned collection failure", err)
		}
		return postgres.Wrap("commit orphaned collection failure", tx.Commit(ctx))
	})
}

// LockRunInQueue acquires the provider queue lock before locking the run row
// FOR UPDATE, matching claim, pause, resume, cancellation and finish lock order.
func LockRunInQueue(ctx context.Context, tx pgx.Tx, id, op string) (model.Run, error) {
	var providerID string
	if err := tx.QueryRow(ctx, "SELECT provider_id FROM aiosources.runs WHERE id=$1", id).Scan(&providerID); err != nil {
		return model.Run{}, postgres.Wrap("read collection provider", err)
	}
	if err := LockProviderQueue(ctx, tx, providerID); err != nil {
		return model.Run{}, postgres.Wrap("lock collection queue", err)
	}
	run, err := Scan(tx.QueryRow(ctx, "SELECT "+Columns+" FROM aiosources.runs WHERE id=$1 FOR UPDATE", id))
	if err != nil {
		return model.Run{}, postgres.Wrap(op, err)
	}
	return run, nil
}

// ResumeRun queues a stopped run again. Its next attempt takes the current
// settings of the source, whose secrets must exist.
func (s *Queue) ResumeRun(ctx context.Context, id string, provider model.Provider) (model.Run, error) {
	var resumed model.Run
	err := postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return postgres.Wrap("begin collection resume", err)
		}
		defer postgres.Rollback(tx)
		if err := limitAdmissionWait(ctx, tx); err != nil {
			return err
		}
		run, err := LockRunInQueue(ctx, tx, id, "read collection resume")
		if err != nil {
			return postgres.BusyOnLockTimeout(err)
		}
		if run.Status != model.StatusPaused && run.Status != model.StatusFailed && run.Status != model.StatusCancelled {
			return model.ErrConflict
		}
		if err := LockProviderSecrets(ctx, tx, provider); err != nil {
			return err
		}
		previousStatus := run.Status
		run, err = Scan(tx.QueryRow(ctx, `UPDATE aiosources.runs SET status='queued',cancel_requested=FALSE,pause_requested=FALSE,
requests_without_new_ids=CASE WHEN pause_reason='no_progress' THEN 0 ELSE requests_without_new_ids END,
progress_warning_sent=CASE WHEN pause_reason='no_progress' THEN FALSE ELSE progress_warning_sent END,
pause_reason='',finished_at=NULL,error='' WHERE id=$1 RETURNING `+Columns, id))
		if err != nil {
			return postgres.Wrap("resume collection", err)
		}
		var eventID string
		if err := tx.QueryRow(ctx, "INSERT INTO aiosources.events(run_id,kind,message,data) VALUES($1,'resumed','Collection queued for resume',jsonb_build_object('from_status',$2::text)) RETURNING id::text", id, previousStatus).Scan(&eventID); err != nil {
			return postgres.Wrap("record resume event", err)
		}
		if previousStatus == model.StatusFailed {
			if _, err := tx.Exec(ctx, "UPDATE aiosources.runs SET coverage_attempt=$2 WHERE id=$1", id, eventID); err != nil {
				return postgres.Wrap("retain coverage attempt", err)
			}
		}
		if err := postgres.Notify(ctx, tx); err != nil {
			return postgres.Wrap("notify resume", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return postgres.Wrap("commit collection resume", err)
		}
		resumed = run
		return nil
	})
	if err != nil {
		return model.Run{}, err
	}
	return resumed, nil
}

// CoverageAttempt changes only after a retry of a failed collection,
// not after automatic budget continuation or interrupted-worker recovery.
func (s *Queue) CoverageAttempt(ctx context.Context, id string) (string, error) {
	var attempt string
	err := s.pool.QueryRow(ctx, `SELECT coverage_attempt FROM aiosources.runs WHERE id=$1`, id).Scan(&attempt)
	return attempt, postgres.Wrap("read collection coverage attempt", err)
}

// RequestPause shares the finalization row lock: whichever transaction commits
// first determines whether a traversal publishes or remains held for Resume.
// Running requests remain running until their in-flight page has committed.
func (s *Queue) RequestPause(ctx context.Context, id string) (model.Run, error) {
	var paused model.Run
	err := postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return postgres.Wrap("begin collection pause", err)
		}
		defer postgres.Rollback(tx)
		run, err := LockRunInQueue(ctx, tx, id, "read collection pause")
		if err != nil {
			return err
		}
		if run.CancelRequested {
			return model.ErrConflict
		}
		if run.PauseRequested {
			paused = run
			return nil
		}
		if run.Status != model.StatusQueued && run.Status != model.StatusRunning && run.Status != model.StatusPaused && !(run.Status == model.StatusFailed && run.RetryFailed) {
			return model.ErrConflict
		}
		kind, message := "pause_requested", "Pause requested; the current response checkpoint will be saved before stopping"
		statement := "UPDATE aiosources.runs SET pause_requested=TRUE,pause_reason='manual' WHERE id=$1 RETURNING "
		if run.Status != model.StatusRunning {
			kind, message = "paused", "Collection manually paused; resume from the last committed checkpoint"
			statement = "UPDATE aiosources.runs SET status='paused',pause_requested=TRUE,pause_reason='manual',finished_at=NOW(),error='' WHERE id=$1 RETURNING "
		}
		run, err = Scan(tx.QueryRow(ctx, statement+Columns, id))
		if err != nil {
			return postgres.Wrap("pause collection", err)
		}
		if err := LifecycleEvent(ctx, tx, id, kind, message); err != nil {
			return postgres.Wrap("record pause event", err)
		}
		if err := postgres.Notify(ctx, tx); err != nil {
			return postgres.Wrap("notify pause", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return postgres.Wrap("commit collection pause", err)
		}
		paused = run
		return nil
	})
	if err != nil {
		return model.Run{}, err
	}
	return paused, nil
}

func (s *Queue) RequestCancel(ctx context.Context, id string) (model.Run, error) {
	var cancelled model.Run
	err := postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return postgres.Wrap("begin collection cancellation", err)
		}
		defer postgres.Rollback(tx)
		run, err := LockRunInQueue(ctx, tx, id, "read collection cancellation")
		if err != nil {
			return err
		}
		var kind, message, statement string
		switch run.Status {
		case model.StatusQueued, model.StatusPaused, model.StatusFailed:
			if run.Status == model.StatusFailed && !run.PauseRequested && !run.RetryFailed {
				cancelled = run
				return nil
			}
			kind, message = "cancelled", "Collection cancelled"
			statement = "UPDATE aiosources.runs SET status='cancelled',cancel_requested=FALSE,pause_requested=FALSE,pause_reason='',finished_at=NOW(),error='' WHERE id=$1 RETURNING "
		case model.StatusRunning:
			if run.CancelRequested {
				cancelled = run
				return nil
			}
			kind, message = "cancel_requested", "Cancellation requested"
			statement = "UPDATE aiosources.runs SET cancel_requested=TRUE,pause_requested=FALSE,pause_reason='' WHERE id=$1 RETURNING "
		default:
			cancelled = run
			return nil
		}
		run, err = Scan(tx.QueryRow(ctx, statement+Columns, id))
		if err != nil {
			return postgres.Wrap("cancel collection", err)
		}
		if err := LifecycleEvent(ctx, tx, id, kind, message); err != nil {
			return postgres.Wrap("record cancellation event", err)
		}
		if err := postgres.Notify(ctx, tx); err != nil {
			return postgres.Wrap("notify cancellation", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return postgres.Wrap("commit cancellation", err)
		}
		cancelled = run
		return nil
	})
	if err != nil {
		return model.Run{}, err
	}
	return cancelled, nil
}
