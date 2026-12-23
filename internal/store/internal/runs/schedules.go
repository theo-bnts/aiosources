package runs

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/scheduling"
	"github.com/theo-bnts/aiosources/internal/store/internal/auditlog"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

const scheduleLockNamespace int32 = 1768843110
const queueLockNamespace int32 = 1768843111

// Queue mutations use a short transaction lock, separate from the worker's
// session-long provider lease. Hash collisions only serialize unrelated queues.
func LockProviderQueue(ctx context.Context, tx pgx.Tx, providerID string) error {
	if err := postgres.LockSourceData(ctx, tx); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1,$2)", queueLockNamespace, int32(postgres.ProviderLockKey(providerID)))
	return err
}

// Manual admissions hold the source definitions, which every page, search and
// Stremio list reads, while a publication can keep the queue for minutes.
func limitAdmissionWait(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SET LOCAL lock_timeout='2s'`)
	return postgres.Wrap("limit collection queue wait", err)
}

func tryLockProviderQueue(ctx context.Context, tx pgx.Tx, providerID string) error {
	if err := postgres.LockSourceData(ctx, tx); err != nil {
		return err
	}
	var locked bool
	if err := tx.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock($1,$2)", queueLockNamespace, int32(postgres.ProviderLockKey(providerID))).Scan(&locked); err != nil {
		return postgres.Wrap("lock scheduled collection queue", err)
	}
	if !locked {
		return model.ErrBusy
	}
	return nil
}

type ScheduleClock struct {
	ProviderID    string
	Revision      string
	Profile       string
	Active        bool
	NextRunAt     *time.Time
	FullDueAt     *time.Time
	LastAttemptAt *time.Time
	LastError     string
}

const clockColumns = `provider_id,revision,active,next_run_at,full_due_at,last_attempt_at,last_error,profile`

// Publication refusals that no retry of the same collection can lift.
const (
	EmptyFullRefusal      = "Source returned no records; the published catalog was kept. Start a new Full to try again"
	RemoteBaselineRefusal = "Remote catalogue baseline changed; start a new sync"
)

// RetryableScheduledFailureSQL selects the failed collections, under the given
// runs alias, that a scheduled tick continues from their checkpoint. A total
// that changed or a refused publication would fail the same way forever, so the
// next tick starts a new collection instead.
func RetryableScheduledFailureSQL(alias string) string {
	return strings.ReplaceAll(`(run.status='failed' AND run.trigger='scheduled' AND NOT run.cancel_requested AND run.config @> '{"schedule":{"retry_failed":true}}'::jsonb
 AND run.error NOT IN ('`+EmptyFullRefusal+`','`+RemoteBaselineRefusal+`')
 AND COALESCE((SELECT p.metadata->>'failure_reason' FROM aiosources.pages p WHERE p.run_id=run.id ORDER BY p.id DESC LIMIT 1),'')<>'total_changed')`, "run.", alias+".")
}

// A newer manual sync can supersede an automatic mirror while it is paused.
// Keep explicit holds, but never schedule an obsolete snapshot for publication.
var scheduleContinuationFilter = `(status IN ('queued','running') OR pause_requested OR pause_reason IN ('manual','quota','no_progress')
 OR (status='paused' AND trigger='scheduled' AND NOT (remote_catalog AND pause_reason='budget' AND EXISTS (
   SELECT 1 FROM aiosources.remote_checkpoints rc WHERE rc.provider_id=runs.provider_id AND rc.last_synced_at>runs.finished_at)))
 OR ` + RetryableScheduledFailureSQL("runs") + `)`

func scanClock(row pgx.Row) (ScheduleClock, error) {
	var clock ScheduleClock
	err := row.Scan(&clock.ProviderID, &clock.Revision, &clock.Active, &clock.NextRunAt, &clock.FullDueAt, &clock.LastAttemptAt, &clock.LastError, &clock.Profile)
	return clock, err
}

// ReconcileSchedules must receive one locked, complete registry snapshot. A
// changed revision starts a fresh clock; unchanged revisions survive restarts.
func (s *Queue) ReconcileSchedules(ctx context.Context, sources []scheduling.Source, now time.Time) (map[string]ScheduleClock, error) {
	var clocks map[string]ScheduleClock
	err := postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return postgres.Wrap("begin schedule reconciliation", err)
		}
		defer postgres.Rollback(tx)
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1,$2)", scheduleLockNamespace, int32(1)); err != nil {
			return postgres.Wrap("lock schedule reconciliation", err)
		}
		rows, err := tx.Query(ctx, "SELECT "+clockColumns+" FROM aiosources.schedule_clocks")
		if err != nil {
			return postgres.Wrap("read schedule clocks", err)
		}
		stored, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (ScheduleClock, error) { return scanClock(row) })
		if err != nil {
			return postgres.Wrap("read schedule clocks", err)
		}
		obsolete := make(map[string]ScheduleClock, len(stored))
		for _, clock := range stored {
			obsolete[clock.ProviderID] = clock
		}
		attemptClocks := make(map[string]ScheduleClock, len(sources))
		changed := false
		for _, source := range sources {
			clock, exists := obsolete[source.ID]
			delete(obsolete, source.ID)
			// Every saved page reconciles the schedules, so write only a difference.
			if exists && clock.Revision == source.Revision && clock.Active == source.Active() && clock.Profile == source.Profile() {
				attemptClocks[source.ID] = clock
				continue
			}
			var next, fullDue *time.Time
			if source.Active() {
				value := source.Plan.Next(now)
				if value.IsZero() {
					return model.ErrInvalid
				}
				next = &value
				if source.Plan.FullEvery > 0 {
					deadline := now.Add(source.Plan.FullEvery).UTC()
					fullDue = &deadline
				}
			}
			clock, err := scanClock(tx.QueryRow(ctx, `INSERT INTO aiosources.schedule_clocks(provider_id,revision,active,next_run_at,full_due_at,profile)
VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(provider_id) DO UPDATE
SET revision=EXCLUDED.revision,active=EXCLUDED.active,next_run_at=EXCLUDED.next_run_at,full_due_at=EXCLUDED.full_due_at,profile=EXCLUDED.profile,last_error=''
RETURNING `+clockColumns, source.ID, source.Revision, source.Active(), next, fullDue, source.Profile()))
			if err != nil {
				return postgres.Wrap("reconcile schedule clock", err)
			}
			attemptClocks[source.ID] = clock
			changed = true
		}
		if len(obsolete) > 0 {
			if _, err := tx.Exec(ctx, "DELETE FROM aiosources.schedule_clocks WHERE provider_id=ANY($1::text[])", slices.Collect(maps.Keys(obsolete))); err != nil {
				return postgres.Wrap("remove deleted schedule clocks", err)
			}
			changed = true
		}
		if changed {
			if err := postgres.Notify(ctx, tx); err != nil {
				return postgres.Wrap("notify schedule reconciliation", err)
			}
		}
		if err := tx.Commit(ctx); err != nil {
			return postgres.Wrap("commit schedule reconciliation", err)
		}
		clocks = attemptClocks
		return nil
	})
	if err != nil {
		return nil, err
	}
	return clocks, nil
}

// ScheduleRuns includes every manual hold, even on an older manually queued
// collection, so a newer scheduled continuation cannot bypass it.
func (s *Queue) ScheduleRuns(ctx context.Context, providerIDs []string) (map[string][]model.Run, error) {
	result := make(map[string][]model.Run, len(providerIDs))
	if len(providerIDs) == 0 {
		return result, nil
	}
	rows, err := s.pool.Query(ctx, "SELECT "+Columns+` FROM aiosources.runs
WHERE provider_id=ANY($1::text[]) AND `+scheduleContinuationFilter+`
ORDER BY provider_id,created_at,id`, providerIDs)
	if err != nil {
		return nil, postgres.Wrap("list schedule collections", err)
	}
	defer rows.Close()
	for rows.Next() {
		run, err := Scan(rows)
		if err != nil {
			return nil, postgres.Wrap("read schedule collection", err)
		}
		result[run.ProviderID] = append(result[run.ProviderID], run)
	}
	return result, postgres.Wrap("list schedule collections", rows.Err())
}

// AttemptSchedule advances one due slot and queues or resumes its immutable run
// in the SAME transaction. The row lock makes duplicate ticks across processes
// harmless. Preparation failures consume the slot with a durable error instead
// of a hot retry loop. Persistence failures roll back the entire slot.
// Preparation must finish before this transaction begins. A continuation uses
// its immutable snapshot, including after an adapter-only file rename.
// ErrBusy leaves the slot due while another operation, such as a publication,
// keeps the queue of this source.
func (s *Queue) AttemptSchedule(ctx context.Context, source scheduling.Source, now time.Time, preparationErr error) (ScheduleClock, *model.Run, error) {
	var resultClock ScheduleClock
	var resultRun *model.Run
	err := postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		resultClock = ScheduleClock{}
		resultRun = nil
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return postgres.Wrap("begin scheduled collection", err)
		}
		defer postgres.Rollback(tx)
		// Acquire the shared source-data & queue lock before locking schedule_clocks
		// to match DeleteSourceData's lock order and prevent AB-BA deadlocks.
		if err := tryLockProviderQueue(ctx, tx, source.ID); err != nil {
			return err
		}
		clock, err := scanClock(tx.QueryRow(ctx, "SELECT "+clockColumns+" FROM aiosources.schedule_clocks WHERE provider_id=$1 FOR UPDATE", source.ID))
		if err != nil {
			resultClock = clock
			return postgres.Wrap("lock due schedule", err)
		}
		if !source.Active() || !clock.Active || clock.Revision != source.Revision || clock.NextRunAt == nil || clock.NextRunAt.After(now) {
			resultClock = clock
			return nil
		}
		rows, err := tx.Query(ctx, "SELECT "+Columns+` FROM aiosources.runs
WHERE provider_id=$1 AND `+scheduleContinuationFilter+`
ORDER BY created_at,id FOR UPDATE`, source.ID)
		if err != nil {
			resultClock = clock
			return postgres.Wrap("read scheduled continuation", err)
		}
		var runs []model.Run
		for rows.Next() {
			run, err := Scan(rows)
			if err != nil {
				rows.Close()
				resultClock = clock
				return postgres.Wrap("read scheduled continuation", err)
			}
			runs = append(runs, run)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			resultClock = clock
			return postgres.Wrap("read scheduled continuations", err)
		}
		for index, run := range runs {
			if run.Status != model.StatusRunning {
				continue
			}
			recovered, _, err := recoverRunTx(ctx, tx, run, preparationErr == nil)
			if err != nil {
				resultClock = clock
				return err
			}
			runs[index] = recovered
		}
		state, resume, message := source.RunState(runs)
		if state == "paused" && resume != nil && resume.MetadataParentRunID != "" && source.Plan.Mode == model.ModeIncremental && resume.FinishedAt != nil {
			// Alternate a bounded automatic enrichment attempt with discovery. Its
			// original snapshot/cursor stays paused; no second source worker runs.
			var discovered *time.Time
			if err := tx.QueryRow(ctx, `SELECT max(finished_at) FROM aiosources.runs WHERE provider_id=$1 AND status='succeeded' AND mode IN ('full','incremental')`, source.ID).Scan(&discovered); err != nil {
				resultClock = clock
				return postgres.Wrap("read last successful discovery", err)
			}
			if discovered != nil && !discovered.After(*resume.FinishedAt) {
				if err := LifecycleEvent(ctx, tx, resume.ID, "discovery_due", "New torrents will be collected before this metadata enrichment continues"); err != nil {
					resultClock = clock
					return err
				}
				state, resume = "waiting", nil
			}
		}
		var queued *model.Run
		if state == "waiting" || state == "paused" {
			switch {
			case preparationErr != nil:
				message = "Required secrets or saved source settings are unavailable; repair them before the next scheduled tick"
			case resume != nil:
				if err := LockProviderSecrets(ctx, tx, resume.Config); err != nil {
					resultClock = clock
					return err
				}
				run, err := Scan(tx.QueryRow(ctx, `UPDATE aiosources.runs SET status='queued',cancel_requested=FALSE,pause_requested=FALSE,pause_reason='',finished_at=NULL,error=''
WHERE id=$1 AND NOT pause_requested AND NOT cancel_requested AND
 ((status='paused' AND pause_reason='budget') OR
  (status='failed' AND trigger='scheduled' AND pause_reason NOT IN ('manual','quota','no_progress') AND config @> '{"schedule":{"retry_failed":true}}'::jsonb)) RETURNING `+Columns, resume.ID))
				if err == nil {
					message := "Scheduled collection queued for continuation"
					if resume.Status == model.StatusFailed {
						message = "Failed scheduled collection queued for retry from its saved checkpoint"
						_, err = tx.Exec(ctx, `WITH resumed AS (
 INSERT INTO aiosources.events(run_id,kind,message,data) VALUES($1,'resumed',$2,'{"from_status":"failed"}'::jsonb) RETURNING id)
 UPDATE aiosources.runs SET coverage_attempt=(SELECT id::text FROM resumed) WHERE id=$1`, run.ID, message)
					} else {
						err = LifecycleEvent(ctx, tx, run.ID, "resumed", message)
					}
				}
				if err != nil {
					resultClock = clock
					return postgres.Wrap("queue scheduled collection", err)
				}
				queued = &run
			default:
				run, err := newScheduledRunTx(ctx, tx, source, clock, now)
				if err != nil {
					resultClock = clock
					return err
				}
				queued = &run
			}
		}
		if queued != nil && resume == nil && queued.Mode == model.ModeFull && source.Plan.FullEvery > 0 {
			deadline := now.Add(source.Plan.FullEvery).UTC()
			clock.FullDueAt = &deadline
		}
		next := source.Plan.Next(now)
		if next.IsZero() {
			resultClock = clock
			return model.ErrInvalid
		}
		clock, err = scanClock(tx.QueryRow(ctx, `UPDATE aiosources.schedule_clocks
SET next_run_at=$2,last_attempt_at=$3,last_error=$4,full_due_at=$5 WHERE provider_id=$1 RETURNING `+clockColumns, source.ID, next, now, message, clock.FullDueAt))
		if err != nil {
			resultClock = clock
			return postgres.Wrap("advance schedule clock", err)
		}
		level, kind, runID := "error", "schedule.failed", ""
		if queued != nil {
			level, kind, runID = "info", "schedule.queued", queued.ID
		} else if state == "running" {
			// The active run already covers this tick, so its clock keeps no error.
			level, kind = "info", "schedule.skipped"
			message = "An active collection prevented this scheduled attempt; the next scheduled tick will retry"
		}
		if err := auditlog.RecordTx(ctx, tx, level, kind, message, source.ID, runID, nil); err != nil {
			resultClock = clock
			return postgres.Wrap("record scheduled collection activity", err)
		}
		if err := postgres.Notify(ctx, tx); err != nil {
			resultClock = clock
			return postgres.Wrap("notify scheduled collection", err)
		}
		if err := tx.Commit(ctx); err != nil {
			resultClock = clock
			return postgres.Wrap("commit scheduled collection", err)
		}
		resultClock = clock
		resultRun = queued
		return nil
	})
	return resultClock, resultRun, err
}

func newScheduledRunTx(ctx context.Context, tx pgx.Tx, source scheduling.Source, clock ScheduleClock, now time.Time) (model.Run, error) {
	config := source.Provider
	settings, err := scheduling.Settings(config)
	if err != nil {
		return model.Run{}, err
	}
	config.Schedule = settings
	run := model.Run{
		ProviderID: source.ID, Config: config, Revision: source.Revision,
		Trigger: model.TriggerScheduled, Mode: source.Plan.Mode,
		MaxPages: settings.MaxPages, MetadataFilters: settings.MetadataFilters,
	}
	if err := normalizeNewRun(&run); err != nil {
		return model.Run{}, err
	}
	run.Mode, run.InitialFull, err = initialCollectionMode(ctx, tx, config, run.Mode)
	if err != nil {
		return model.Run{}, err
	}
	if source.Plan.FullEvery > 0 && clock.FullDueAt != nil && !clock.FullDueAt.After(now) {
		run.Mode = model.ModeFull
	}
	return insertNewRunTx(ctx, tx, run, true)
}
