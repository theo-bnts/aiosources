package operations

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

const operationColumns = `id,kind,service,trigger,resource,status,phase,processed,errors,results,created_at,updated_at,finished_at,error`

func scanOperation(row pgx.Row) (model.OperationRun, error) {
	var run model.OperationRun
	var results []byte
	err := row.Scan(&run.ID, &run.Kind, &run.Service, &run.Trigger, &run.Resource, &run.Status, &run.Phase, &run.Processed, &run.Errors, &results, &run.CreatedAt, &run.UpdatedAt, &run.FinishedAt, &run.Error)
	if err == nil {
		err = json.Unmarshal(results, &run.Results)
	}
	return run, err
}

// The same lock that protects the actual worker protects recovery. A live
// worker in another instance must never be marked interrupted by this console.
func (s *Journal) RecoverOperations(ctx context.Context) error {
	_, err := s.worker.Exec(ctx, `WITH interrupted AS (
 UPDATE aiosources.operation_runs SET status='interrupted',finished_at=now(),updated_at=now(),error='The worker was interrupted. Saved data and pending work are preserved.'
 WHERE status='running' AND pg_try_advisory_xact_lock(lock_key) RETURNING id,processed,errors
) INSERT INTO aiosources.operation_events(run_id,phase,processed,errors) SELECT id,'interrupted',processed,errors FROM interrupted`)
	return postgres.Wrap("recover operation history", err)
}

func TryLockKeys(ctx context.Context, tx pgx.Tx, keys []int64, operation string) error {
	for _, key := range keys {
		var locked bool
		if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock($1)`, key).Scan(&locked); err != nil {
			return postgres.Wrap(operation, err)
		}
		if !locked {
			return model.ErrBusy
		}
	}
	return nil
}

// BeginOperation is called only after acquiring the existing AIOLock for
// lockName. It adds no extra long-lived connection or independent worker lease.
func (s *Journal) BeginOperation(ctx context.Context, run model.OperationRun, lockName string) (model.OperationRun, error) {
	if lockName == "" || !validOperation(run) {
		return run, model.ErrInvalid
	}
	id, err := postgres.NewID()
	if err != nil {
		return run, err
	}
	tx, err := s.worker.Begin(ctx)
	if err != nil {
		return run, postgres.Wrap("begin operation history", err)
	}
	defer postgres.Rollback(tx)
	key := postgres.ProviderLockKey("aiosources:" + lockName)
	_, err = tx.Exec(ctx, `WITH interrupted AS (
 UPDATE aiosources.operation_runs SET status='interrupted',finished_at=now(),updated_at=now(),error='The worker was interrupted. Saved data and pending work are preserved.'
 WHERE status='running' AND lock_key=$1 RETURNING id,processed,errors
) INSERT INTO aiosources.operation_events(run_id,phase,processed,errors) SELECT id,'interrupted',processed,errors FROM interrupted`, key)
	if err != nil {
		return run, postgres.Wrap("retain interrupted operation", err)
	}
	run, err = scanOperation(tx.QueryRow(ctx, `INSERT INTO aiosources.operation_runs(id,kind,service,trigger,resource,lock_key,status) VALUES($1,$2,$3,$4,$5,$6,'running') RETURNING `+operationColumns, id, run.Kind, run.Service, run.Trigger, run.Resource, key))
	if err == nil {
		_, err = tx.Exec(ctx, `INSERT INTO aiosources.operation_events(run_id,phase,processed,errors) VALUES($1,'configuration',0,0)`, id)
	}
	if err != nil {
		return run, postgres.Wrap("record operation start", err)
	}
	return run, postgres.Wrap("commit operation start", tx.Commit(ctx))
}

func validOperation(run model.OperationRun) bool {
	serviceOK := (run.Kind == "metadata" && (run.Service == "igdb" || run.Service == "tmdb" || run.Service == "software" || run.Service == "openlibrary" || run.Service == "musicbrainz")) || (run.Kind == "matching" && run.Service == "local") || ((run.Kind == "cache" || run.Kind == "download") && model.IsDebridService(run.Service)) || (run.Kind == "cleanup" && run.Service == "alldebrid")
	visitor := run.Trigger == "trusted" || run.Trigger == "public"
	triggerOK := run.Trigger == "manual" || run.Trigger == "automatic" || run.Trigger == "playback" || (visitor && (run.Kind == "cache" || run.Kind == "download"))
	return serviceOK && triggerOK && len(run.Resource) <= 256
}

func (s *Journal) SaveOperation(ctx context.Context, run model.OperationRun) error {
	if run.Processed < 0 || run.Errors < 0 {
		return model.ErrInvalid
	}
	for key, value := range run.Results {
		if value < 0 {
			return model.ErrInvalid
		}
		switch key {
		case "matched", "ambiguous", "unmatched", "cached", "uncached", "cleaned":
		case "correspondence_groups", "correspondence_enriched":
			if run.Kind != "matching" || run.Service != "local" {
				return model.ErrInvalid
			}
		case "snapshot_checked":
			if run.Kind != "metadata" || (run.Service != "openlibrary" && run.Service != "musicbrainz" && run.Service != "software") {
				return model.ErrInvalid
			}
		case "packets_applied", "export_checked":
			if run.Kind != "metadata" || run.Service != "musicbrainz" {
				return model.ErrInvalid
			}
		case "full_import":
			if run.Kind != "metadata" || run.Service != "musicbrainz" && run.Service != "software" {
				return model.ErrInvalid
			}
		case "sources_synced", "nvd_checked", "nvd_incremental":
			if run.Kind != "metadata" || run.Service != "software" {
				return model.ErrInvalid
			}
		default:
			return model.ErrInvalid
		}
	}
	results, err := json.Marshal(run.Results)
	if err != nil {
		return model.ErrInvalid
	}
	tx, err := s.worker.Begin(ctx)
	if err != nil {
		return postgres.Wrap("begin operation checkpoint", err)
	}
	defer postgres.Rollback(tx)
	var previous, kind string
	err = tx.QueryRow(ctx, `SELECT phase,kind FROM aiosources.operation_runs WHERE id=$1 AND status='running' FOR UPDATE`, run.ID).Scan(&previous, &kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.ErrConflict
	}
	if err != nil {
		return postgres.Wrap("read operation checkpoint", err)
	}
	_, err = tx.Exec(ctx, `UPDATE aiosources.operation_runs SET phase=$2,processed=$3,errors=$4,results=$5,status=$6,error=$7,updated_at=now(),finished_at=CASE WHEN $6='running' THEN NULL ELSE now() END WHERE id=$1`, run.ID, run.Phase, run.Processed, run.Errors, results, run.Status, run.Error)
	if err == nil && (previous != run.Phase || run.Status != "running") {
		phase := run.Phase
		if run.Status != "running" && !(run.Kind == "download" && run.Status == "succeeded" && run.Phase == "waiting") {
			phase = run.Status
		}
		_, err = tx.Exec(ctx, `INSERT INTO aiosources.operation_events(run_id,phase,processed,errors) VALUES($1,$2,$3,$4)`, run.ID, phase, run.Processed, run.Errors)
	}
	if err != nil {
		return postgres.Wrap("save operation checkpoint", err)
	}
	if kind == "matching" && run.Status != "running" && run.Status != "interrupted" {
		if _, err = tx.Exec(ctx, `UPDATE aiosources.aio_state SET last_match=now()`); err != nil {
			return postgres.Wrap("save identification schedule", err)
		}
	}
	return postgres.Wrap("commit operation checkpoint", tx.Commit(ctx))
}

func (s *Journal) Operation(ctx context.Context, id string) (model.OperationRun, error) {
	run, err := scanOperation(s.pool.QueryRow(ctx, `SELECT `+operationColumns+` FROM aiosources.operation_runs WHERE id=$1`, id))
	return run, postgres.Wrap("read operation history", err)
}

func (s *Journal) ListOperations(ctx context.Context, opts model.OperationFilter) (model.List[model.OperationRun], error) {
	opts.ListOptions = postgres.PageOptions(opts.ListOptions)
	result := model.List[model.OperationRun]{Items: []model.OperationRun{}, Limit: opts.Limit, Offset: opts.Offset}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return result, postgres.Wrap("begin operation history", err)
	}
	defer postgres.Rollback(tx)
	where := ` WHERE ($1='' OR kind=ANY(string_to_array($1,','))) AND ($2='' OR service=ANY(string_to_array($2,','))) AND ($3='' OR status=ANY(string_to_array($3,','))) AND ($4<>'metadata' OR kind IN ('metadata','matching')) AND ($4<>'debrid' OR kind IN ('cache','cleanup','download'))`
	args := []any{opts.Kind, opts.Service, opts.Status, opts.Group}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM aiosources.operation_runs`+where, args...).Scan(&result.Total); err != nil {
		return result, postgres.Wrap("count operation history", err)
	}
	args = append(args, opts.Limit, opts.Offset)
	rows, err := tx.Query(ctx, `SELECT `+operationColumns+` FROM aiosources.operation_runs`+where+` ORDER BY created_at DESC,id DESC LIMIT $5 OFFSET $6`, args...)
	if err != nil {
		return result, postgres.Wrap("list operation history", err)
	}
	defer rows.Close()
	for rows.Next() {
		run, err := scanOperation(rows)
		if err != nil {
			return result, postgres.Wrap("read operation history", err)
		}
		result.Items = append(result.Items, run)
	}
	return result, postgres.Wrap("read operation history", rows.Err())
}

func (s *Journal) OperationEvents(ctx context.Context, id string, opts model.ListOptions) (model.List[model.OperationEvent], error) {
	opts = postgres.PageOptions(opts)
	result := model.List[model.OperationEvent]{Items: []model.OperationEvent{}, Limit: opts.Limit, Offset: opts.Offset}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return result, postgres.Wrap("begin operation events", err)
	}
	defer postgres.Rollback(tx)
	if _, err := scanOperation(tx.QueryRow(ctx, `SELECT `+operationColumns+` FROM aiosources.operation_runs WHERE id=$1`, id)); err != nil {
		return result, postgres.Wrap("read operation history", err)
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM aiosources.operation_events WHERE run_id=$1`, id).Scan(&result.Total); err != nil {
		return result, postgres.Wrap("count operation events", err)
	}
	rows, err := tx.Query(ctx, `SELECT id,run_id,phase,processed,errors,created_at,duration_ms,http_status,error_code FROM aiosources.operation_events WHERE run_id=$1 ORDER BY id DESC LIMIT $2 OFFSET $3`, id, opts.Limit, opts.Offset)
	if err != nil {
		return result, postgres.Wrap("list operation events", err)
	}
	defer rows.Close()
	for rows.Next() {
		var event model.OperationEvent
		if err := rows.Scan(&event.ID, &event.RunID, &event.Phase, &event.Processed, &event.Errors, &event.CreatedAt, &event.DurationMS, &event.HTTPStatus, &event.ErrorCode); err != nil {
			return result, postgres.Wrap("read operation events", err)
		}
		result.Items = append(result.Items, event)
	}
	return result, postgres.Wrap("read operation events", rows.Err())
}

func (s *Journal) RecordProviderCall(ctx context.Context, runID, phase string, status int, duration int64, code string) error {
	if !(model.ProviderCall{Phase: phase, DurationMS: duration, HTTPStatus: status, ErrorCode: code}).Valid() {
		return model.ErrInvalid
	}
	tx, err := s.worker.Begin(ctx)
	if err != nil {
		return postgres.Wrap("begin provider diagnostics", err)
	}
	defer postgres.Rollback(tx)
	// Serialize the cap across concurrent checks without counting unbounded
	// history. The row lock is released before the next external request.
	var id string
	if err = tx.QueryRow(ctx, `SELECT id FROM aiosources.operation_runs WHERE id=$1 FOR UPDATE`, runID).Scan(&id); err != nil {
		return postgres.Wrap("lock provider diagnostics", err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO aiosources.operation_events(run_id,phase,processed,errors,duration_ms,http_status,error_code) SELECT $1,$2,0,CASE WHEN $5='' THEN 0 ELSE 1 END,$3,$4,$5 WHERE NOT EXISTS(SELECT 1 FROM aiosources.operation_events WHERE run_id=$1 OFFSET 999 LIMIT 1)`, runID, phase, duration, status, code)
	if err != nil {
		return postgres.Wrap("record provider call", err)
	}
	return postgres.Wrap("commit provider diagnostics", tx.Commit(ctx))
}
