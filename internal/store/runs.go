package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

const runColumns = `id,provider_id,provider_name,mode,status,cancel_requested,max_pages,pages,records,errors,revision,cursor,config,created_at,started_at,finished_at,error,traversal_done,trigger,distinct_records,pause_requested,policy,pause_reason,requests_without_new_ids,progress_warning_sent,known_page_streak,COALESCE(metadata_parent_run_id,''),initial_full,storage_mode,storage_options,metadata_filters`

type scanner interface{ Scan(...any) error }

func scanRun(row scanner) (model.Run, error) {
	var run model.Run
	var config, cursor, policy, storage, metadataFilters []byte
	err := row.Scan(&run.ID, &run.ProviderID, &run.ProviderName, &run.Mode, &run.Status, &run.CancelRequested, &run.MaxPages, &run.Pages, &run.Records, &run.Errors, &run.Revision, &cursor, &config, &run.CreatedAt, &run.StartedAt, &run.FinishedAt, &run.Error, &run.TraversalDone, &run.Trigger, &run.DistinctRecords, &run.PauseRequested, &policy, &run.PauseReason, &run.RequestsWithoutNewIDs, &run.ProgressWarningSent, &run.KnownPageStreak, &run.MetadataParentRunID, &run.InitialFull, &run.StorageMode, &storage, &metadataFilters)
	if err != nil {
		return run, err
	}
	if !run.StorageMode.Valid() {
		return run, errors.New("stored storage mode is invalid")
	}
	if len(storage) > 0 && string(storage) != "null" {
		if json.Unmarshal(storage, &run.StorageOptions) != nil || run.StorageOptions == nil || !run.StorageOptions.Valid() {
			return run, errors.New("stored data selection is invalid")
		}
	}
	if len(metadataFilters) > 0 && string(metadataFilters) != "null" {
		if json.Unmarshal(metadataFilters, &run.MetadataFilters) != nil || run.MetadataFilters == nil || !run.MetadataFilters.Valid() {
			return run, errors.New("stored metadata filters are invalid")
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(config))
	decoder.UseNumber()
	if err := decoder.Decode(&run.Config); err != nil {
		return run, errors.New("stored provider snapshot is invalid")
	}
	run.RemoteCatalog = run.Config.IsRemoteCatalog()
	run.RetryFailed = run.Trigger == model.TriggerScheduled && run.Config.Schedule.RetryFailed
	if len(policy) != 0 {
		if err := json.Unmarshal(policy, &run.Policy); err != nil || run.Policy == nil || !run.Policy.Valid() {
			return run, errors.New("stored collection policy is invalid")
		}
	}
	run.Cursor = cursor
	return run, nil
}

func (s *Store) CreateRun(ctx context.Context, run model.Run) (model.Run, error) {
	return s.createRun(ctx, run, false)
}

// EnqueueRun resolves a requested Incremental to an initial Full atomically
// with queue admission. CreateRun persists an already-selected execution mode.
func (s *Store) EnqueueRun(ctx context.Context, run model.Run) (model.Run, error) {
	return s.createRun(ctx, run, true)
}

func (s *Store) createRun(ctx context.Context, run model.Run, resolveInitial bool) (model.Run, error) {
	run.Trigger = model.TriggerManual
	if err := normalizeNewRun(&run); err != nil {
		return model.Run{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return model.Run{}, postgres.Wrap("begin collection", err)
	}
	defer postgres.Rollback(tx)
	if err := lockProviderQueue(ctx, tx, run.ProviderID); err != nil {
		return model.Run{}, postgres.Wrap("lock collection queue", err)
	}
	if resolveInitial {
		run.Mode, run.InitialFull, err = initialCollectionMode(ctx, tx, run.Config, run.Mode)
		if err != nil {
			return model.Run{}, err
		}
	}
	// Only CreateRun with an explicit policy already has its retry settings.
	captureRetries := run.Policy == nil || resolveInitial
	created, err := insertNewRunTx(ctx, tx, run, captureRetries)
	if err != nil {
		return model.Run{}, err
	}
	if err := postgres.Notify(ctx, tx); err != nil {
		return model.Run{}, postgres.Wrap("notify collection", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return model.Run{}, postgres.Wrap("commit collection", err)
	}
	return created, nil
}

func normalizeNewRun(run *model.Run) error {
	if run.ProviderID == "" || run.Config.ID != run.ProviderID || run.InitialFull || run.MetadataParentRunID != "" ||
		run.MaxPages < 0 || run.MaxPages > 10000 || (run.Policy != nil && !run.Policy.Valid()) {
		return model.ErrInvalid
	}
	switch run.Mode {
	case model.ModePreview, model.ModeIncremental, model.ModeFull:
		if run.MetadataFilters != nil {
			return model.ErrInvalid
		}
	case model.ModeMetadata:
		if !run.Config.SupportsMetadata() {
			return model.ErrInvalid
		}
		filters, err := run.MetadataFilters.Normalize()
		if err != nil {
			return model.ErrInvalid
		}
		run.MetadataFilters = filters
	default:
		return model.ErrInvalid
	}
	if run.ProviderName == "" {
		run.ProviderName = run.Config.Name
	}
	return nil
}

// The caller holds the provider queue lock and has selected the execution mode.
// Manual and scheduled collections freeze the same settings here. Continuations
// always reuse their original snapshot and never go through this path.
func insertNewRunTx(ctx context.Context, tx pgx.Tx, run model.Run, captureRetries bool) (model.Run, error) {
	if err := lockProviderSecrets(ctx, tx, run.Config); err != nil {
		return model.Run{}, err
	}
	if run.Policy == nil || run.Config.RequestTimeout == "" {
		settings, err := scanCollectionSettings(tx.QueryRow(ctx, "SELECT "+collectionSettingsColumns+" FROM aiosources.collection_settings WHERE singleton"))
		if err != nil {
			return model.Run{}, err
		}
		settings.ApplyDefaults(&run)
	}
	if captureRetries {
		if err := captureSourceRetryPolicy(ctx, tx, &run); err != nil {
			return model.Run{}, err
		}
	}
	id, err := postgres.NewID()
	if err != nil {
		return model.Run{}, err
	}
	config, err := json.Marshal(run.Config)
	if err != nil {
		return model.Run{}, errors.New("cannot encode provider snapshot")
	}
	policy, err := json.Marshal(run.Policy)
	if err != nil {
		return model.Run{}, errors.New("cannot encode collection policy")
	}
	var metadataFilters []byte
	if run.MetadataFilters != nil {
		metadataFilters, err = json.Marshal(run.MetadataFilters)
		if err != nil {
			return model.Run{}, errors.New("cannot encode metadata filters")
		}
	}
	created, err := scanRun(tx.QueryRow(ctx, `INSERT INTO aiosources.runs(
 id,provider_id,provider_name,mode,status,max_pages,revision,config,trigger,policy,initial_full,storage_mode,storage_options,metadata_filters)
VALUES($1,$2,$3,$4,'queued',$5,$6,$7,$8,$9,$10,
 (SELECT mode FROM aiosources.storage_settings WHERE singleton),
 (SELECT options FROM aiosources.storage_settings WHERE singleton),$11) RETURNING `+runColumns,
		id, run.ProviderID, run.ProviderName, run.Mode, run.MaxPages, run.Revision,
		config, run.Trigger, policy, run.InitialFull, metadataFilters))
	if err != nil {
		return model.Run{}, postgres.Wrap("create collection", err)
	}
	message := "Collection queued"
	if run.Trigger == model.TriggerScheduled {
		message = "Scheduled collection queued"
	}
	if err := lifecycleEvent(ctx, tx, id, "queued", message); err != nil {
		return model.Run{}, postgres.Wrap("record collection event", err)
	}
	if err := initialFullEvent(ctx, tx, created); err != nil {
		return model.Run{}, err
	}
	return created, nil
}

func captureSourceRetryPolicy(ctx context.Context, tx pgx.Tx, run *model.Run) error {
	policy := *run.Policy
	policy.SourceRetries = model.DefaultSourceRetryPolicy()
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT to_regclass('aiosources.runtime_settings') IS NOT NULL`).Scan(&exists); err != nil {
		return postgres.Wrap("locate source retry settings", err)
	}
	if exists {
		err := tx.QueryRow(ctx, `SELECT (values->>'retries')::int,(values->>'initial_seconds')::int,(values->>'maximum_seconds')::int FROM aiosources.runtime_settings WHERE section='source_retries'`).Scan(&policy.SourceRetries.Retries, &policy.SourceRetries.InitialSeconds, &policy.SourceRetries.MaximumSeconds)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return postgres.Wrap("capture source retry settings", err)
		}
	}
	if !policy.SourceRetries.Valid() {
		return model.ErrInvalid
	}
	run.Policy = &policy
	return nil
}

func (s *Store) GetRun(ctx context.Context, id string) (model.Run, error) {
	run, err := scanRun(s.pool.QueryRow(ctx, "SELECT "+runColumns+" FROM aiosources.runs WHERE id=$1", id))
	if err != nil {
		return run, postgres.Wrap("read collection", err)
	}
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM aiosources.staged_torrents WHERE run_id=$1)
OR EXISTS(SELECT 1 FROM aiosources.run_catalog_entities WHERE run_id=$1)`, id).Scan(&run.HasPreparedData); err != nil {
		return run, postgres.Wrap("check collection prepared data", err)
	}
	return run, nil
}

func (s *Store) HasActiveRun(ctx context.Context, providerID string) (bool, error) {
	var active bool
	err := s.pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM aiosources.runs WHERE provider_id=$1 AND status IN ('queued','running'))", providerID).Scan(&active)
	return active, postgres.Wrap("check active provider collection", err)
}

func (s *Store) LatestRuns(ctx context.Context, providerIDs []string) (map[string]model.Run, error) {
	result := make(map[string]model.Run, len(providerIDs))
	if len(providerIDs) == 0 {
		return result, nil
	}
	rows, err := s.pool.Query(ctx, "SELECT DISTINCT ON (provider_id) "+runColumns+" FROM aiosources.runs WHERE provider_id=ANY($1::text[]) ORDER BY provider_id,created_at DESC,id DESC", providerIDs)
	if err != nil {
		return nil, postgres.Wrap("list latest provider collections", err)
	}
	defer rows.Close()
	for rows.Next() {
		run, err := scanRun(rows)
		if err != nil {
			return nil, postgres.Wrap("read latest provider collection", err)
		}
		result[run.ProviderID] = run
	}
	if err := rows.Err(); err != nil {
		return nil, postgres.Wrap("list latest provider collections", err)
	}
	return result, nil
}

func (s *Store) ListRuns(ctx context.Context, opts model.ListOptions) (model.List[model.Run], error) {
	opts = postgres.PageOptions(opts)
	result := model.List[model.Run]{Items: []model.Run{}, Limit: opts.Limit, Offset: opts.Offset}
	if opts.SourceKind != "" && opts.SourceKind != "source" && opts.SourceKind != "remote" {
		return result, model.ErrInvalid
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return result, postgres.Wrap("begin collection listing", err)
	}
	defer postgres.Rollback(tx)
	filter := ` FROM aiosources.runs WHERE ($1='' OR provider_id=ANY(string_to_array($1,','))) AND ($2='' OR status=ANY(string_to_array($2,','))) AND ($3='' OR id=$3)`
	if opts.SourceKind == "remote" {
		filter += " AND remote_catalog"
	} else if opts.SourceKind == "source" {
		filter += " AND NOT remote_catalog"
	}
	if err := tx.QueryRow(ctx, "SELECT count(*)"+filter, opts.ProviderID, opts.Status, opts.RunID).Scan(&result.Total); err != nil {
		return result, postgres.Wrap("count collections", err)
	}
	rows, err := tx.Query(ctx, "SELECT "+runColumns+filter+" ORDER BY created_at DESC,id DESC LIMIT $4 OFFSET $5", opts.ProviderID, opts.Status, opts.RunID, opts.Limit, opts.Offset)
	if err != nil {
		return result, postgres.Wrap("list collections", err)
	}
	defer rows.Close()
	for rows.Next() {
		run, err := scanRun(rows)
		if err != nil {
			return result, postgres.Wrap("read collection", err)
		}
		result.Items = append(result.Items, run)
	}
	if err := rows.Err(); err != nil {
		return result, postgres.Wrap("list collections", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return result, postgres.Wrap("finish collection listing", err)
	}
	return result, nil
}

func (s *Store) ClaimNext(ctx context.Context) (*model.Run, error) {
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
		if err := lockSourceData(ctx, tx); err != nil {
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
		err = tx.QueryRow(ctx, `SELECT id,provider_id FROM aiosources.runs AS candidate
WHERE status='queued' AND NOT pause_requested AND NOT (id=ANY($1::text[]))
AND (trigger<>'scheduled' OR NOT EXISTS (
    SELECT 1 FROM aiosources.runs AS held WHERE held.provider_id=candidate.provider_id
    AND (held.pause_requested OR held.pause_reason IN ('manual','quota','no_progress'))))
ORDER BY created_at,id LIMIT 1`, excluded).Scan(&candidateID, &providerID)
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
		if err := lockProviderQueue(ctx, tx, providerID); err != nil {
			postgres.Rollback(tx)
			return nil, postgres.Wrap("lock collection queue", err)
		}
		run, err := scanRun(tx.QueryRow(ctx, "SELECT "+runColumns+` FROM aiosources.runs AS candidate
WHERE id=$1 AND status='queued' AND NOT pause_requested
AND (trigger<>'scheduled' OR NOT EXISTS (
    SELECT 1 FROM aiosources.runs AS held WHERE held.provider_id=candidate.provider_id
    AND (held.pause_requested OR held.pause_reason IN ('manual','quota','no_progress'))))
FOR UPDATE SKIP LOCKED`, candidateID))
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
		if err := initializeRemoteCursor(ctx, tx, run); err != nil {
			postgres.Rollback(tx)
			return nil, err
		}
		run, err = scanRun(tx.QueryRow(ctx, "UPDATE aiosources.runs SET status='running',started_at=COALESCE(started_at,NOW()) WHERE id=$1 RETURNING "+runColumns, run.ID))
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

// RecoverInterrupted classifies orphaned attempts without admitting sources that
// are no longer eligible. The caller holds the registry lock through this call.
func (s *Store) RecoverInterrupted(ctx context.Context, eligibleProviders map[string]bool) error {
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

func (s *Store) recoverRun(ctx context.Context, id string, eligibleProviders map[string]bool) error {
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
	if err := lockProviderQueue(ctx, tx, providerID); err != nil {
		return postgres.Wrap("lock recovery queue", err)
	}
	run, err := scanRun(tx.QueryRow(ctx, "SELECT "+runColumns+" FROM aiosources.runs WHERE id=$1 AND (status='running' OR (status='paused' AND pause_reason='interrupted')) FOR UPDATE SKIP LOCKED", id))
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
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM aiosources.runs WHERE provider_id=$1 AND id<>$2 AND status IN ('queued','running'))", run.ProviderID, run.ID).Scan(&active); err != nil {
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
	recovered, err := scanRun(tx.QueryRow(ctx, "UPDATE aiosources.runs SET status=$2,cancel_requested=FALSE,pause_requested=(pause_requested AND $2='paused'),pause_reason=$4,finished_at=CASE WHEN $2='queued' THEN NULL ELSE NOW() END,error=CASE WHEN $2='queued' THEN '' ELSE $3 END WHERE id=$1 RETURNING "+runColumns, run.ID, status, message, reason))
	if err != nil {
		return run, false, postgres.Wrap("recover collection", err)
	}
	if err := lifecycleEvent(ctx, tx, run.ID, string(status), message); err != nil {
		return run, false, postgres.Wrap("record recovery event", err)
	}
	return recovered, true, nil
}

// lockRunInQueue acquires the provider queue lock before locking the run row
// FOR UPDATE, matching claim, pause, resume, cancellation and finish lock order.
func lockRunInQueue(ctx context.Context, tx pgx.Tx, id, op string) (model.Run, error) {
	var providerID string
	if err := tx.QueryRow(ctx, "SELECT provider_id FROM aiosources.runs WHERE id=$1", id).Scan(&providerID); err != nil {
		return model.Run{}, postgres.Wrap("read collection provider", err)
	}
	if err := lockProviderQueue(ctx, tx, providerID); err != nil {
		return model.Run{}, postgres.Wrap("lock collection queue", err)
	}
	run, err := scanRun(tx.QueryRow(ctx, "SELECT "+runColumns+" FROM aiosources.runs WHERE id=$1 FOR UPDATE", id))
	if err != nil {
		return model.Run{}, postgres.Wrap(op, err)
	}
	return run, nil
}

func (s *Store) ResumeRun(ctx context.Context, id string) (model.Run, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return model.Run{}, postgres.Wrap("begin collection resume", err)
	}
	defer postgres.Rollback(tx)
	run, err := lockRunInQueue(ctx, tx, id, "read collection resume")
	if err != nil {
		return model.Run{}, err
	}
	if run.Status != model.StatusPaused && run.Status != model.StatusFailed && run.Status != model.StatusCancelled {
		return model.Run{}, model.ErrConflict
	}
	if err := lockProviderSecrets(ctx, tx, run.Config); err != nil {
		return model.Run{}, err
	}
	previousStatus := run.Status
	run, err = scanRun(tx.QueryRow(ctx, `UPDATE aiosources.runs SET status='queued',cancel_requested=FALSE,pause_requested=FALSE,
requests_without_new_ids=CASE WHEN pause_reason='no_progress' THEN 0 ELSE requests_without_new_ids END,
progress_warning_sent=CASE WHEN pause_reason='no_progress' THEN FALSE ELSE progress_warning_sent END,
pause_reason='',finished_at=NULL,error='' WHERE id=$1 RETURNING `+runColumns, id))
	if err != nil {
		return model.Run{}, postgres.Wrap("resume collection", err)
	}
	var eventID string
	if err := tx.QueryRow(ctx, "INSERT INTO aiosources.events(run_id,kind,message,data) VALUES($1,'resumed','Collection queued for resume',jsonb_build_object('from_status',$2::text)) RETURNING id::text", id, previousStatus).Scan(&eventID); err != nil {
		return model.Run{}, postgres.Wrap("record resume event", err)
	}
	if previousStatus == model.StatusFailed {
		if _, err := tx.Exec(ctx, "UPDATE aiosources.runs SET coverage_attempt=$2 WHERE id=$1", id, eventID); err != nil {
			return model.Run{}, postgres.Wrap("retain coverage attempt", err)
		}
	}
	if err := postgres.Notify(ctx, tx); err != nil {
		return model.Run{}, postgres.Wrap("notify resume", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return model.Run{}, postgres.Wrap("commit collection resume", err)
	}
	return run, nil
}

// CoverageAttempt changes only after a retry of a failed collection,
// not after automatic budget continuation or interrupted-worker recovery.
func (s *Store) CoverageAttempt(ctx context.Context, id string) (string, error) {
	var attempt string
	err := s.pool.QueryRow(ctx, `SELECT coverage_attempt FROM aiosources.runs WHERE id=$1`, id).Scan(&attempt)
	return attempt, postgres.Wrap("read collection coverage attempt", err)
}

// RequestPause shares the finalization row lock: whichever transaction commits
// first determines whether a traversal publishes or remains held for Resume.
// Running requests remain running until their in-flight page has committed.
func (s *Store) RequestPause(ctx context.Context, id string) (model.Run, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return model.Run{}, postgres.Wrap("begin collection pause", err)
	}
	defer postgres.Rollback(tx)
	run, err := lockRunInQueue(ctx, tx, id, "read collection pause")
	if err != nil {
		return model.Run{}, err
	}
	if run.CancelRequested {
		return model.Run{}, model.ErrConflict
	}
	if run.PauseRequested {
		return run, nil
	}
	if run.Status != model.StatusQueued && run.Status != model.StatusRunning && run.Status != model.StatusPaused && !(run.Status == model.StatusFailed && run.RetryFailed) {
		return model.Run{}, model.ErrConflict
	}
	kind, message := "pause_requested", "Pause requested; the current response checkpoint will be saved before stopping"
	statement := "UPDATE aiosources.runs SET pause_requested=TRUE,pause_reason='manual' WHERE id=$1 RETURNING "
	if run.Status != model.StatusRunning {
		kind, message = "paused", "Collection manually paused; resume from the last committed checkpoint"
		statement = "UPDATE aiosources.runs SET status='paused',pause_requested=TRUE,pause_reason='manual',finished_at=NOW(),error='' WHERE id=$1 RETURNING "
	}
	run, err = scanRun(tx.QueryRow(ctx, statement+runColumns, id))
	if err != nil {
		return model.Run{}, postgres.Wrap("pause collection", err)
	}
	if err := lifecycleEvent(ctx, tx, id, kind, message); err != nil {
		return model.Run{}, postgres.Wrap("record pause event", err)
	}
	if err := postgres.Notify(ctx, tx); err != nil {
		return model.Run{}, postgres.Wrap("notify pause", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return model.Run{}, postgres.Wrap("commit collection pause", err)
	}
	return run, nil
}

func (s *Store) RequestCancel(ctx context.Context, id string) (model.Run, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return model.Run{}, postgres.Wrap("begin collection cancellation", err)
	}
	defer postgres.Rollback(tx)
	run, err := lockRunInQueue(ctx, tx, id, "read collection cancellation")
	if err != nil {
		return model.Run{}, err
	}
	var kind, message, statement string
	switch run.Status {
	case model.StatusQueued, model.StatusPaused, model.StatusFailed:
		if run.Status == model.StatusFailed && !run.PauseRequested && !run.RetryFailed {
			return run, nil
		}
		kind, message = "cancelled", "Collection cancelled"
		statement = "UPDATE aiosources.runs SET status='cancelled',cancel_requested=FALSE,pause_requested=FALSE,pause_reason='',finished_at=NOW(),error='' WHERE id=$1 RETURNING "
	case model.StatusRunning:
		if run.CancelRequested {
			return run, nil
		}
		kind, message = "cancel_requested", "Cancellation requested"
		statement = "UPDATE aiosources.runs SET cancel_requested=TRUE,pause_requested=FALSE,pause_reason='' WHERE id=$1 RETURNING "
	default:
		return run, nil
	}
	run, err = scanRun(tx.QueryRow(ctx, statement+runColumns, id))
	if err != nil {
		return model.Run{}, postgres.Wrap("cancel collection", err)
	}
	if err := lifecycleEvent(ctx, tx, id, kind, message); err != nil {
		return model.Run{}, postgres.Wrap("record cancellation event", err)
	}
	if err := postgres.Notify(ctx, tx); err != nil {
		return model.Run{}, postgres.Wrap("notify cancellation", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return model.Run{}, postgres.Wrap("commit cancellation", err)
	}
	return run, nil
}

func (s *Store) FinishRun(ctx context.Context, id string, status model.RunStatus, errorMessage string, reason model.PauseReason) (model.Run, error) {
	lease, err := s.ownedLease(id)
	if err != nil {
		if _, readErr := s.GetRun(ctx, id); readErr != nil {
			return model.Run{}, readErr
		}
		return model.Run{}, err
	}
	defer lease.mu.Unlock()
	defer s.releaseLease(id, lease)
	if status != model.StatusSucceeded && status != model.StatusPaused && status != model.StatusFailed && status != model.StatusCancelled {
		return model.Run{}, model.ErrConflict
	}
	tx, err := lease.conn.Begin(ctx)
	if err != nil {
		return model.Run{}, postgres.Wrap("begin collection finish", err)
	}
	defer postgres.Rollback(tx)
	// Finalization may enqueue Metadata. Keep the same queue-before-row order
	// as claim, pause, resume and scheduling, using the already-owned session.
	run, err := lockRunInQueue(ctx, tx, id, "read collection finish")
	if err != nil {
		return model.Run{}, err
	}
	if run.Status != model.StatusRunning {
		return model.Run{}, model.ErrConflict
	}
	if run.CancelRequested {
		status, errorMessage, reason = model.StatusCancelled, "", ""
	} else if run.PauseRequested {
		reason = model.PauseManual
		if status == model.StatusSucceeded || status == model.StatusPaused {
			status, errorMessage = model.StatusPaused, "collection manually paused; resume from the last committed checkpoint"
		}
	} else if run.PauseReason == model.PauseNoProgress && !run.TraversalDone && (status == model.StatusSucceeded || status == model.StatusPaused) {
		status, reason = model.StatusPaused, model.PauseNoProgress
		errorMessage = "Collection paused after responses without a new source identity"
	}
	if status != model.StatusPaused && !(status == model.StatusFailed && run.PauseRequested) {
		reason = ""
	}
	switch reason {
	case "", model.PauseManual, model.PauseBudget, model.PauseQuota, model.PauseNoProgress, model.PauseInterrupted:
	default:
		return model.Run{}, model.ErrInvalid
	}
	if status == model.StatusSucceeded && run.Mode != model.ModePreview && !run.TraversalDone {
		return model.Run{}, model.ErrConflict
	}
	if status == model.StatusSucceeded && run.Mode != model.ModePreview && remoteCatalog(run.Config) {
		// Match global lock order (3 -> aio_state) before checking ownership
		// or publishing imported metadata, preventing deadlocks with source
		// deletion and data resets.
		if _, err := tx.Exec(ctx, "LOCK TABLE aiosources.torrents IN ROW EXCLUSIVE MODE"); err != nil {
			return model.Run{}, postgres.Wrap("lock remote publication", err)
		}
		if err := lockCatalogPublication(ctx, tx, "lock remote publication"); err != nil {
			return model.Run{}, err
		}
		if run.Config.CatalogEntities.Metadata {
			if _, err := tx.Exec(ctx, `SELECT metadata_generation FROM aiosources.aio_state FOR UPDATE`); err != nil {
				return model.Run{}, postgres.Wrap("lock remote metadata state", err)
			}
		}
		var native bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM aiosources.torrents WHERE provider_id=$1 AND origin IS NULL)", run.ProviderID).Scan(&native); err != nil {
			return model.Run{}, postgres.Wrap("check remote destination ownership", err)
		}
		if native {
			status, errorMessage = model.StatusFailed, "Remote destination contains local records; use a new source identifier"
		} else {
			matches, err := remoteBaselineMatches(ctx, tx, run)
			if err != nil {
				return model.Run{}, err
			}
			if !matches {
				status, errorMessage = model.StatusFailed, "Remote catalogue baseline changed; start a new sync"
			}
		}
	}
	var finishedAt time.Time
	if err := tx.QueryRow(ctx, "SELECT NOW()").Scan(&finishedAt); err != nil {
		return model.Run{}, postgres.Wrap("capture collection finish time", err)
	}
	if status == model.StatusSucceeded && run.Mode != model.ModePreview {
		if _, err := tx.Exec(ctx, "SELECT set_config('aiosources.publication_run_id',$1,true)", run.ID); err != nil {
			return model.Run{}, postgres.Wrap("set final publication context", err)
		}
		if err := publishStaged(ctx, tx, run, finishedAt); err != nil {
			return model.Run{}, err
		}
	}
	run, err = scanRun(tx.QueryRow(ctx, "UPDATE aiosources.runs SET status=$2,cancel_requested=FALSE,pause_requested=(pause_requested AND $2 IN ('paused','failed')),pause_reason=$4,finished_at=$5,error=$3 WHERE id=$1 RETURNING "+runColumns, id, status, errorMessage, reason, finishedAt))
	if err != nil {
		return model.Run{}, postgres.Wrap("finish collection", err)
	}
	if err := lifecycleEvent(ctx, tx, id, string(status), "Collection "+string(status)); err != nil {
		return model.Run{}, postgres.Wrap("record completion event", err)
	}
	if run.Status == model.StatusSucceeded && (run.Mode == model.ModeFull || run.Mode == model.ModeIncremental) {
		if err := retainCollectionBaseline(ctx, tx, run); err != nil {
			return model.Run{}, err
		}
	}
	if run.Status == model.StatusSucceeded && (run.Mode == model.ModeIncremental || run.Mode == model.ModeFull) && run.Config.SupportsMetadata() && run.Config.Traversal.MetadataAfterIncremental {
		if err := queueMetadataAfterDiscovery(ctx, tx, run); err != nil {
			return model.Run{}, err
		}
	}
	if run.Status == model.StatusSucceeded && run.Mode != model.ModePreview {
		if err := cleanupSucceededRunWorkState(ctx, tx, run); err != nil {
			return model.Run{}, err
		}
	}
	if err := postgres.Notify(ctx, tx); err != nil {
		return model.Run{}, postgres.Wrap("notify completion", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return model.Run{}, postgres.Wrap("commit collection finish", err)
	}
	return run, nil
}

// cleanupSucceededRunWorkState releases ephemeral per-run tracking tables once
// a run has succeeded and can no longer be resumed. If a discovery run queued
// an unfinished metadata follow-up child, its run_record_identities rows remain
// until that child succeeds.
func cleanupSucceededRunWorkState(ctx context.Context, tx pgx.Tx, run model.Run) error {
	for _, table := range []string{"run_progress_identities", "run_scope_memberships", "run_scope_counts", "run_scope_refresh_candidates"} {
		if _, err := tx.Exec(ctx, "DELETE FROM aiosources."+table+" WHERE run_id=$1", run.ID); err != nil {
			return postgres.Wrap("release completed run work state", err)
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM aiosources.run_filter_records
WHERE page_id IN (SELECT id FROM aiosources.pages WHERE run_id=$1)`, run.ID); err != nil {
		return postgres.Wrap("release completed run filter state", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM aiosources.run_record_identities
WHERE run_id=$1 AND NOT EXISTS(
	SELECT 1 FROM aiosources.runs child
	WHERE child.metadata_parent_run_id=$1 AND child.status<>'succeeded'
)`, run.ID); err != nil {
		return postgres.Wrap("release completed run identities", err)
	}
	if run.Mode == model.ModeMetadata && run.MetadataParentRunID != "" {
		if _, err := tx.Exec(ctx, `DELETE FROM aiosources.run_record_identities WHERE run_id=$1`, run.MetadataParentRunID); err != nil {
			return postgres.Wrap("release metadata parent identities", err)
		}
	}
	return nil
}

// DiscardRunPreparation releases staged catalog rows and resume state held by a
// paused, failed or cancelled run so its disk space becomes reusable and it no
// longer appears as awaiting import completion.
func (s *Store) DiscardRunPreparation(ctx context.Context, id string) (model.Run, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return model.Run{}, postgres.Wrap("begin discard prepared data", err)
	}
	defer postgres.Rollback(tx)
	if err := lockSourceData(ctx, tx); err != nil {
		return model.Run{}, err
	}
	run, err := lockRunInQueue(ctx, tx, id, "read collection discard")
	if err != nil {
		return model.Run{}, err
	}
	if run.Status != model.StatusPaused && run.Status != model.StatusFailed && run.Status != model.StatusCancelled {
		return model.Run{}, model.ErrConflict
	}
	for _, table := range []string{"staged_torrents", "run_catalog_entities", "run_scope_memberships", "run_scope_counts", "run_scope_refresh_candidates", "run_progress_identities"} {
		if _, err := tx.Exec(ctx, "DELETE FROM aiosources."+table+" WHERE run_id=$1", id); err != nil {
			return model.Run{}, postgres.Wrap("discard prepared run state", err)
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM aiosources.run_filter_records
WHERE page_id IN (SELECT id FROM aiosources.pages WHERE run_id=$1)`, id); err != nil {
		return model.Run{}, postgres.Wrap("discard prepared filter state", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM aiosources.run_record_identities
WHERE run_id=$1 AND NOT EXISTS(
	SELECT 1 FROM aiosources.runs child
	WHERE child.metadata_parent_run_id=$1 AND child.status<>'succeeded'
)`, id); err != nil {
		return model.Run{}, postgres.Wrap("discard prepared run identities", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE aiosources.pages SET fingerprint=NULL WHERE run_id=$1 AND fingerprint IS NOT NULL`, id); err != nil {
		return model.Run{}, postgres.Wrap("clear discarded page fingerprints", err)
	}
	run, err = scanRun(tx.QueryRow(ctx, `UPDATE aiosources.runs
SET status='cancelled',cancel_requested=FALSE,pause_requested=FALSE,pause_reason='',
cursor=NULL,traversal_done=FALSE,finished_at=COALESCE(finished_at,NOW()),error=''
WHERE id=$1 RETURNING `+runColumns, id))
	if err != nil {
		return model.Run{}, postgres.Wrap("update discarded collection", err)
	}
	run.HasPreparedData = false
	if err := lifecycleEvent(ctx, tx, id, "preparation_discarded", "Prepared import data discarded"); err != nil {
		return model.Run{}, postgres.Wrap("record discard event", err)
	}
	if err := postgres.Notify(ctx, tx); err != nil {
		return model.Run{}, postgres.Wrap("notify discard", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return model.Run{}, postgres.Wrap("commit discard prepared data", err)
	}
	return run, nil
}

func lifecycleEvent(ctx context.Context, tx pgx.Tx, id, kind, message string) error {
	_, err := tx.Exec(ctx, "INSERT INTO aiosources.events(run_id,kind,message) VALUES($1,$2,$3)", id, kind, message)
	return err
}

// RunRetryAt retains an explicit upstream cooldown across Pause and restart.
// A later source response observation supersedes the previous response deadline.
func (s *Store) RunRetryAt(ctx context.Context, id string) (time.Time, error) {
	var value string
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(metadata->>'retry_at','')
FROM (SELECT metadata FROM aiosources.pages WHERE run_id=$1 ORDER BY id DESC LIMIT 1) latest`, id).Scan(&value)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, postgres.Wrap("read collection cooldown", err)
	}
	if value == "" {
		return time.Time{}, nil
	}
	until, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, errors.New("stored collection cooldown is invalid")
	}
	return until, nil
}
