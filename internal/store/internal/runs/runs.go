package runs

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

const Columns = `id,provider_id,provider_name,mode,status,cancel_requested,max_pages,pages,records,errors,revision,cursor,config,created_at,started_at,finished_at,error,traversal_done,trigger,distinct_records,pause_requested,policy,pause_reason,requests_without_new_ids,progress_warning_sent,known_page_streak,COALESCE(metadata_parent_run_id,''),initial_full,storage_mode,storage_options,metadata_filters`

func Scan(row pgx.Row) (model.Run, error) {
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

func (s *Queue) CreateRun(ctx context.Context, run model.Run) (model.Run, error) {
	return s.createRun(ctx, run, false)
}

// EnqueueRun resolves a requested Incremental to an initial Full atomically
// with queue admission. CreateRun persists an already-selected execution mode.
func (s *Queue) EnqueueRun(ctx context.Context, run model.Run) (model.Run, error) {
	return s.createRun(ctx, run, true)
}

func (s *Queue) createRun(ctx context.Context, run model.Run, resolveInitial bool) (model.Run, error) {
	run.Trigger = model.TriggerManual
	if err := normalizeNewRun(&run); err != nil {
		return model.Run{}, err
	}
	var created model.Run
	err := postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		attemptRun := run
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return postgres.Wrap("begin collection", err)
		}
		defer postgres.Rollback(tx)
		if err := limitAdmissionWait(ctx, tx); err != nil {
			return err
		}
		if err := LockProviderQueue(ctx, tx, attemptRun.ProviderID); err != nil {
			return postgres.BusyOnLockTimeout(postgres.Wrap("lock collection queue", err))
		}
		if resolveInitial {
			attemptRun.Mode, attemptRun.InitialFull, err = initialCollectionMode(ctx, tx, attemptRun.Config, attemptRun.Mode)
			if err != nil {
				return err
			}
		}
		// Only CreateRun with an explicit policy already has its retry settings.
		captureRetries := attemptRun.Policy == nil || resolveInitial
		result, err := insertNewRunTx(ctx, tx, attemptRun, captureRetries)
		if err != nil {
			return err
		}
		if err := postgres.Notify(ctx, tx); err != nil {
			return postgres.Wrap("notify collection", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return postgres.Wrap("commit collection", err)
		}
		created = result
		return nil
	})
	if err != nil {
		return model.Run{}, err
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
	if err := LockProviderSecrets(ctx, tx, run.Config); err != nil {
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
	created, err := Scan(tx.QueryRow(ctx, `INSERT INTO aiosources.runs(
 id,provider_id,provider_name,mode,status,max_pages,revision,config,trigger,policy,initial_full,storage_mode,storage_options,metadata_filters)
VALUES($1,$2,$3,$4,'queued',$5,$6,$7,$8,$9,$10,
 (SELECT mode FROM aiosources.storage_settings WHERE singleton),
 (SELECT options FROM aiosources.storage_settings WHERE singleton),$11) RETURNING `+Columns,
		id, run.ProviderID, run.ProviderName, run.Mode, run.MaxPages, run.Revision,
		config, run.Trigger, policy, run.InitialFull, metadataFilters))
	if err != nil {
		return model.Run{}, postgres.Wrap("create collection", err)
	}
	message := "Collection queued"
	if run.Trigger == model.TriggerScheduled {
		message = "Scheduled collection queued"
	}
	if err := LifecycleEvent(ctx, tx, id, "queued", message); err != nil {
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

func (s *Queue) GetRun(ctx context.Context, id string) (model.Run, error) {
	run, err := Scan(s.pool.QueryRow(ctx, "SELECT "+Columns+" FROM aiosources.runs WHERE id=$1", id))
	if err != nil {
		return run, postgres.Wrap("read collection", err)
	}
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM aiosources.staged_torrents WHERE run_id=$1)
OR EXISTS(SELECT 1 FROM aiosources.run_catalog_entities WHERE run_id=$1)`, id).Scan(&run.HasPreparedData); err != nil {
		return run, postgres.Wrap("check collection prepared data", err)
	}
	return run, nil
}

func (s *Queue) HasActiveRun(ctx context.Context, providerID string) (bool, error) {
	var active bool
	err := s.pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM aiosources.runs WHERE provider_id=$1 AND status IN ('queued','running'))", providerID).Scan(&active)
	return active, postgres.Wrap("check active provider collection", err)
}

func (s *Queue) LatestRuns(ctx context.Context, providerIDs []string) (map[string]model.Run, error) {
	result := make(map[string]model.Run, len(providerIDs))
	if len(providerIDs) == 0 {
		return result, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT latest.* FROM unnest($1::text[]) source(id) CROSS JOIN LATERAL (
SELECT `+Columns+` FROM aiosources.runs WHERE provider_id=source.id ORDER BY created_at DESC,id DESC LIMIT 1) latest`, providerIDs)
	if err != nil {
		return nil, postgres.Wrap("list latest provider collections", err)
	}
	defer rows.Close()
	for rows.Next() {
		run, err := Scan(rows)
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

func (s *Queue) ListRuns(ctx context.Context, opts model.ListOptions) (model.List[model.Run], error) {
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
	rows, err := tx.Query(ctx, "SELECT "+Columns+filter+" ORDER BY created_at DESC,id DESC LIMIT $4 OFFSET $5", opts.ProviderID, opts.Status, opts.RunID, opts.Limit, opts.Offset)
	if err != nil {
		return result, postgres.Wrap("list collections", err)
	}
	defer rows.Close()
	for rows.Next() {
		run, err := Scan(rows)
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

// DiscardRunPreparation releases staged catalog rows and resume state held by a
// paused, failed or cancelled run so its disk space becomes reusable and it no
// longer appears as awaiting import completion.
func (s *Queue) DiscardRunPreparation(ctx context.Context, id string) (model.Run, error) {
	var discarded model.Run
	err := postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return postgres.Wrap("begin discard prepared data", err)
		}
		defer postgres.Rollback(tx)
		if err := postgres.LockSourceData(ctx, tx); err != nil {
			return err
		}
		run, err := LockRunInQueue(ctx, tx, id, "read collection discard")
		if err != nil {
			return err
		}
		if run.Status != model.StatusPaused && run.Status != model.StatusFailed && run.Status != model.StatusCancelled {
			return model.ErrConflict
		}
		for _, table := range []string{"staged_torrents", "run_catalog_entities", "run_scope_memberships", "run_scope_counts", "run_scope_refresh_candidates", "run_progress_identities"} {
			if _, err := tx.Exec(ctx, "DELETE FROM aiosources."+table+" WHERE run_id=$1", id); err != nil {
				return postgres.Wrap("discard prepared run state", err)
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM aiosources.run_filter_records
WHERE page_id IN (SELECT id FROM aiosources.pages WHERE run_id=$1)`, id); err != nil {
			return postgres.Wrap("discard prepared filter state", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM aiosources.run_record_identities
WHERE run_id=$1 AND NOT EXISTS(
	SELECT 1 FROM aiosources.runs child
	WHERE child.metadata_parent_run_id=$1 AND child.status<>'succeeded'
)`, id); err != nil {
			return postgres.Wrap("discard prepared run identities", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE aiosources.pages SET fingerprint=NULL WHERE run_id=$1 AND fingerprint IS NOT NULL`, id); err != nil {
			return postgres.Wrap("clear discarded page fingerprints", err)
		}
		run, err = Scan(tx.QueryRow(ctx, `UPDATE aiosources.runs
SET status='cancelled',cancel_requested=FALSE,pause_requested=FALSE,pause_reason='',
cursor=NULL,traversal_done=FALSE,finished_at=COALESCE(finished_at,NOW()),error=''
WHERE id=$1 RETURNING `+Columns, id))
		if err != nil {
			return postgres.Wrap("update discarded collection", err)
		}
		run.HasPreparedData = false
		if err := LifecycleEvent(ctx, tx, id, "preparation_discarded", "Prepared import data discarded"); err != nil {
			return postgres.Wrap("record discard event", err)
		}
		if err := postgres.Notify(ctx, tx); err != nil {
			return postgres.Wrap("notify discard", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return postgres.Wrap("commit discard prepared data", err)
		}
		discarded = run
		return nil
	})
	if err != nil {
		return model.Run{}, err
	}
	return discarded, nil
}

func LifecycleEvent(ctx context.Context, tx pgx.Tx, id, kind, message string) error {
	_, err := tx.Exec(ctx, "INSERT INTO aiosources.events(run_id,kind,message) VALUES($1,$2,$3)", id, kind, message)
	return err
}

// RunRetryAt retains an explicit upstream cooldown across Pause and restart.
// A later source response observation supersedes the previous response deadline.
func (s *Queue) RunRetryAt(ctx context.Context, id string) (time.Time, error) {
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
