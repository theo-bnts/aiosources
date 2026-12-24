package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/diagnostics"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
	"github.com/theo-bnts/aiosources/internal/store/internal/runs"
)

// Native updates replace supplied attribute values but retain absent keys.
const nativeFieldMerge = `(previous.fields || EXCLUDED.fields)
|| CASE WHEN jsonb_typeof(EXCLUDED.fields->'attributes')='object' THEN
jsonb_build_object('attributes',
    CASE WHEN jsonb_typeof(previous.fields->'attributes')='object' THEN previous.fields->'attributes' ELSE '{}'::jsonb END
    || (EXCLUDED.fields->'attributes')) ELSE '{}'::jsonb END`

const insertRawRecordSQL = `INSERT INTO aiosources.raw_records(run_id,provider_id,source_id,page_id,page_index,content_type,fields,error,ignored,auxiliary)
VALUES($1,$2,$3,$4,$5,$6,
CASE WHEN $11 OR jsonb_typeof($7::jsonb)<>'object' THEN $7::jsonb ELSE '{}'::jsonb END,
$8,$9,$10) RETURNING id`

type stagedPageUpdate struct {
	sourceID string
	fields   []byte
	origin   []byte
	rawID    *int64
	deleted  bool
}

type incrementalUpdate struct {
	sourceID string
	fields   []byte
	rawID    *int64
}

type pageRetentionOutcome struct {
	errorCount         int
	rejectedPrimary    bool
	recordIDs          []string
	latestCoverage     map[string][]string
	incrementalUpdates []incrementalUpdate
	stagedUpdates      []stagedPageUpdate
	metadataUpdates    []metadataUpdate
	rejectedIDs        []string
}

func validPostgresText(s string) bool {
	return strings.IndexByte(s, 0) < 0 && utf8.ValidString(s)
}

// SavePage persists compact observations, derived rows and the checkpoint in one
// transaction on the connection holding the provider lock. Payloads stay in memory.
func (s *Store) SavePage(ctx context.Context, expected model.Run, page model.Page, fingerprint string) (model.Run, error) {
	lease, err := s.ownedLease(expected.ID)
	if err != nil {
		return model.Run{}, err
	}
	defer lease.mu.Unlock()
	var savedRun model.Run
	var stalled bool
	err = postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		stalled = false
		pageCopy := page
		pageCopy.Items = slices.Clone(page.Items)
		pageCopy.Metadata = maps.Clone(page.Metadata)
		tx, err := lease.conn.Begin(ctx)
		if err != nil {
			return postgres.Wrap("begin page retention", err)
		}
		defer postgres.Rollback(tx)
		run, err := runs.Scan(tx.QueryRow(ctx, "SELECT "+runs.Columns+" FROM aiosources.runs WHERE id=$1 FOR UPDATE", expected.ID))
		if err != nil {
			return postgres.Wrap("read page checkpoint", err)
		}
		remote := runs.IsRemoteCatalog(run.Config)
		if run.Status != model.StatusRunning || run.Pages != expected.Pages || run.Records != expected.Records || run.Errors != expected.Errors || !bytes.Equal(run.Cursor, expected.Cursor) {
			return model.ErrConflict
		}
		if _, err := tx.Exec(ctx, "SELECT set_config('aiosources.publication_run_id',$1,true)", run.ID); err != nil {
			return postgres.Wrap("set page publication context", err)
		}

		primaryCount := 0
		for index := range pageCopy.Items {
			record := &pageCopy.Items[index]
			record.Fields = model.WithoutSwarmCounts(record.Fields)
			if !record.Auxiliary {
				primaryCount++
			}
		}

		attemptStalled, err := checkPageStalled(ctx, tx, run, pageCopy, remote, primaryCount, fingerprint)
		if err != nil {
			return err
		}
		if attemptStalled {
			pageCopy.Error = model.ErrStalled.Error()
			if pageCopy.Metadata == nil {
				pageCopy.Metadata = make(map[string]any)
			}
			pageCopy.Metadata["failure_code"] = "stalled"
		}
		var pageFingerprint any
		if pageCopy.Error == "" && primaryCount > 0 && fingerprint != "" {
			pageFingerprint = fingerprint
		}
		if len(pageCopy.RefreshScopes) > 0 {
			if pageCopy.Metadata == nil {
				pageCopy.Metadata = make(map[string]any)
			}
			pageCopy.Metadata["coverage_refresh_scopes"] = pageCopy.RefreshScopes
			pageCopy.Metadata["coverage_refresh_applied"] = pageCopy.Error == ""
		}
		metadata, err := postgres.JSONObject(pageCopy.Metadata)
		if err != nil {
			return errors.New("cannot encode response metadata")
		}
		cursor, err := jsonCursor(run.Cursor)
		if err != nil {
			return err
		}
		if pageCopy.Error == "" {
			cursor, err = jsonCursor(pageCopy.Next)
			if err != nil {
				return err
			}
		}

		pageIndex := run.Pages + 1
		var pageID int64
		resetStaging := pageCopy.Error == "" && (run.Mode == model.ModeFull || remote) && pageCopy.ResetStaging
		if err := tx.QueryRow(ctx, `INSERT INTO aiosources.pages(run_id,provider_id,page_index,content_type,fingerprint,position,metadata,error,done)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id`, run.ID, run.ProviderID, pageIndex, pageCopy.ContentType, pageFingerprint, pageCopy.Position, metadata, pageCopy.Error, pageCopy.Error == "" && pageCopy.Done).Scan(&pageID); err != nil {
			return postgres.Wrap("save response observation", err)
		}

		outcome, err := retainPageRecords(ctx, tx, run, pageID, pageIndex, pageCopy, remote, primaryCount)
		if err != nil {
			return err
		}

		pages := 0
		if pageCopy.Error == "" && primaryCount > 0 {
			pages = 1
		}
		if (remote || run.Mode == model.ModeFull || run.Mode == model.ModeMetadata) && pageCopy.Error == "" && outcome.rejectedPrimary {
			cursor, err = markIncompletePage(ctx, tx, run, pageID, remote, &pageCopy)
			if err != nil {
				return err
			}
			pages = 0
		}

		if pageCopy.Error == "" {
			if candidate, ok := pageCopy.Metadata["requested_id"].(string); ok && run.Mode == model.ModeMetadata {
				if err := runs.CompleteMetadata(ctx, tx, run.ProviderID, candidate); err != nil {
					return err
				}
			}
			if err := applyPageStagingAndCoverage(ctx, tx, &run, pageCopy, remote, resetStaging, outcome); err != nil {
				return err
			}
			if err := updateNoProgressLedger(ctx, tx, &run, pageCopy, outcome.recordIDs, primaryCount, resetStaging); err != nil {
				return err
			}
			if !remote && run.Mode == model.ModeIncremental && primaryCount > 0 {
				if _, err := tx.Exec(ctx, "DELETE FROM aiosources.remote_checkpoints WHERE provider_id=$1", run.ProviderID); err != nil {
					return postgres.Wrap("invalidate replaced catalogue checkpoint", err)
				}
			}
			if pageCopy.KnownPageStreak != nil {
				if *pageCopy.KnownPageStreak < 0 {
					return model.ErrInvalid
				}
				run.KnownPageStreak = *pageCopy.KnownPageStreak
			}
			// Errored attempts contribute to observation/error counters but cannot
			// change traversal state or its completion evidence.
			if pageCopy.Metadata["traversal_phase"] == "options_list" && len(outcome.recordIDs) > 0 {
				if _, err := tx.Exec(ctx, `INSERT INTO aiosources.run_filter_records(page_id,source_id)
SELECT $1,source_id FROM unnest($2::text[]) AS accepted(source_id) ON CONFLICT DO NOTHING`, pageID, outcome.recordIDs); err != nil {
					return postgres.Wrap("retain filter coverage evidence", err)
				}
			}
		}

		run, err = runs.Scan(tx.QueryRow(ctx, `UPDATE aiosources.runs SET pages=pages+$2,records=records+$3,errors=errors+$4,
cursor=$5,traversal_done=CASE WHEN $6 THEN $7 ELSE traversal_done END,distinct_records=$8,
requests_without_new_ids=$9,progress_warning_sent=$10,pause_reason=$11,known_page_streak=$12,rejected_primary=rejected_primary OR $13
WHERE id=$1 RETURNING `+runs.Columns, run.ID, pages, primaryCount, outcome.errorCount, cursor, pageCopy.Error == "", pageCopy.Done, run.DistinctRecords, run.RequestsWithoutNewIDs, run.ProgressWarningSent, run.PauseReason, run.KnownPageStreak, pageCopy.Error == "" && outcome.rejectedPrimary))
		if err != nil {
			return postgres.Wrap("save collection checkpoint", err)
		}
		if err := recordPageEvent(ctx, tx, run, pageCopy, pageID, pageIndex, pages, primaryCount, outcome.errorCount); err != nil {
			return err
		}
		if err := postgres.Notify(ctx, tx); err != nil {
			return postgres.Wrap("notify retained page", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return postgres.Wrap("commit retained page", err)
		}
		savedRun = run
		stalled = attemptStalled
		return nil
	})
	if err != nil {
		return model.Run{}, err
	}
	if stalled {
		return savedRun, model.ErrStalled
	}
	return savedRun, nil
}

func checkPageStalled(ctx context.Context, tx pgx.Tx, run model.Run, page model.Page, remote bool, primaryCount int, fingerprint string) (bool, error) {
	if page.Error != "" {
		return false, nil
	}
	stalled := false
	if primaryCount > 0 && fingerprint != "" {
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM aiosources.pages WHERE run_id=$1 AND fingerprint=$2)", run.ID, fingerprint).Scan(&stalled); err != nil {
			return false, postgres.Wrap("check page progress", err)
		}
	}
	if stalled || !(run.Mode == model.ModeFull || remote) || !page.RequireUniqueIDs {
		return stalled, nil
	}
	seen := make(map[string]bool, primaryCount)
	ids := make([]string, 0, primaryCount)
	for _, record := range page.Items {
		if record.Auxiliary || record.Ignored || record.SourceID == "" || !validPostgresText(record.SourceID) {
			continue
		}
		if seen[record.SourceID] {
			return true, nil
		}
		seen[record.SourceID] = true
		ids = append(ids, record.SourceID)
	}
	// A requested reset defines a new traversal generation. Its prior
	// staging is irrelevant, but duplicate IDs in the new page still fail.
	if !page.ResetStaging && len(ids) > 0 {
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM aiosources.staged_torrents WHERE run_id=$1 AND source_id=ANY($2::text[]))", run.ID, ids).Scan(&stalled); err != nil {
			return false, postgres.Wrap("check staged identities", err)
		}
	}
	return stalled, nil
}

func retainPageRecords(ctx context.Context, tx pgx.Tx, run model.Run, pageID int64, pageIndex int, page model.Page, remote bool, primaryCount int) (pageRetentionOutcome, error) {
	outcome := pageRetentionOutcome{
		latestCoverage: make(map[string][]string),
		recordIDs:      make([]string, 0, primaryCount),
	}
	if page.Error != "" {
		outcome.errorCount++
	}
	bulkValidated := false
	storageOptions := run.EffectiveStorageOptions()
	if !storageOptions.SuccessfulRecords && run.Mode != model.ModePreview && page.Error == "" {
		var err error
		bulkValidated, err = validateCompactRecords(ctx, tx, page.Items, page.ContentType)
		if err != nil {
			return outcome, err
		}
	}
	// Metadata updates wait until every observation is representable, so a bad
	// interpretation cannot partially enrich a page whose cursor must be retried.
	for _, record := range page.Items {
		if !record.Auxiliary && record.SourceID == "" && record.Error == "" {
			record.Error = "Record has no stable source identity"
		}
		fields, err := postgres.JSONObject(record.Fields)
		if err != nil {
			// Invalid interpretation remains an error observation, without
			// persisting either the original payload or invalid fields.
			fields = []byte("{}")
			if record.Error == "" {
				record.Error = "Record fields cannot be encoded"
			}
		}
		contentType := record.ContentType
		if contentType == "" {
			contentType = page.ContentType
		}
		rawID, err := persistOrValidateRawRecord(ctx, tx, run, storageOptions, pageID, pageIndex, page.Error, &record, contentType, fields, bulkValidated)
		if err != nil {
			return outcome, err
		}
		if record.Error != "" && !record.Auxiliary {
			explicitRejection := run.Config.RejectsInvalidHTMLRecords() && record.Rejected && record.Error == model.HTMLRejectedRecordError && record.SourceID != "" && len(record.Fields) == 0
			outcome.rejectedPrimary = outcome.rejectedPrimary || !explicitRejection
			if explicitRejection && run.Mode == model.ModeFull && page.Error == "" {
				outcome.rejectedIDs = append(outcome.rejectedIDs, record.SourceID)
			}
			outcome.errorCount++
		}
		if page.Error != "" || record.Error != "" || record.Auxiliary || record.SourceID == "" {
			continue
		}
		if record.Ignored {
			// A bounded adapter can explicitly attest that a valid identity
			// now matches no selected scope. Ordinary ignored observations
			// (unspecified or nonempty coverage) remain non-authoritative.
			if record.CoverageScopes != nil && len(record.CoverageScopes) == 0 {
				outcome.latestCoverage[record.SourceID] = record.CoverageScopes
			}
			continue
		}
		outcome.recordIDs = append(outcome.recordIDs, record.SourceID)
		if record.CoverageScopes != nil {
			outcome.latestCoverage[record.SourceID] = record.CoverageScopes
		}
		if run.Mode == model.ModePreview {
			continue
		}
		record.Fields = run.StoredFields(record.Fields)
		if remote {
			fields, err = postgres.JSONObject(record.Fields)
			if err != nil {
				return outcome, err
			}
			origin, err := json.Marshal(record.Origin)
			if err != nil || record.Origin == nil || !model.MatchesCatalogItemID(record.SourceID, *record.Origin) {
				return outcome, errors.New("invalid retained catalogue identity")
			}
			outcome.stagedUpdates = append(outcome.stagedUpdates, stagedPageUpdate{sourceID: record.SourceID, fields: fields, origin: origin, rawID: rawID, deleted: record.Deleted})
			continue
		}
		canonical, err := canonicalFields(record.Fields)
		if err != nil {
			return outcome, err
		}
		switch run.Mode {
		case model.ModeIncremental:
			outcome.incrementalUpdates = append(outcome.incrementalUpdates, incrementalUpdate{sourceID: record.SourceID, fields: canonical, rawID: rawID})
		case model.ModeFull:
			outcome.stagedUpdates = append(outcome.stagedUpdates, stagedPageUpdate{sourceID: record.SourceID, fields: canonical, rawID: rawID})
		case model.ModeMetadata:
			outcome.metadataUpdates = append(outcome.metadataUpdates, metadataUpdate{sourceID: record.SourceID, fields: canonical, rawID: rawID})
		default:
			return outcome, model.ErrInvalid
		}
	}
	if len(outcome.incrementalUpdates) > 0 {
		// Sort stably by source_id so concurrent transactions lock torrents rows
		// in canonical (provider_id, source_id) order while preserving merge order
		// for duplicate IDs within the same page.
		slices.SortStableFunc(outcome.incrementalUpdates, func(a, b incrementalUpdate) int {
			return strings.Compare(a.sourceID, b.sourceID)
		})
		mergedFields := `CASE WHEN $5 AND aiosources.torrent_hash(previous.fields->'info_hash') IS DISTINCT FROM aiosources.torrent_hash(EXCLUDED.fields->'info_hash')
THEN EXCLUDED.fields ELSE ` + nativeFieldMerge + ` END`
		supportsMetadata := run.Config.SupportsMetadata()
		for _, update := range outcome.incrementalUpdates {
			if _, err := tx.Exec(ctx, `INSERT INTO aiosources.torrents AS previous(provider_id,source_id,fields,raw_id)
VALUES($1,$2,$3,$4) ON CONFLICT(provider_id,source_id) DO UPDATE SET
fields=`+mergedFields+`,raw_id=EXCLUDED.raw_id,last_seen_at=NOW(),historical=FALSE,origin=NULL
WHERE previous.historical OR previous.origin IS NOT NULL OR previous.raw_id IS DISTINCT FROM EXCLUDED.raw_id
OR previous.fields IS DISTINCT FROM (`+mergedFields+`)`, run.ProviderID, update.sourceID, update.fields, update.rawID, supportsMetadata); err != nil {
				return outcome, postgres.Wrap("retain canonical record", err)
			}
		}
	}
	return outcome, nil
}

func persistOrValidateRawRecord(ctx context.Context, tx pgx.Tx, run model.Run, storageOptions model.StorageOptions, pageID int64, pageIndex int, pageErr string, record *model.Record, contentType string, fields []byte, bulkValidated bool) (*int64, error) {
	// Evaluate the JSONB interpretation in every mode, even when its fields
	// are not retained here. PostgreSQL can reject otherwise valid wire JSON
	// (for example U+0000 or an overflowing exponent).
	retainObservation := storageOptions.SuccessfulRecords || run.Mode == model.ModePreview || record.Error != "" || pageErr != ""
	if !retainObservation && bulkValidated {
		return nil, nil
	}
	itemTx, err := tx.Begin(ctx)
	if err != nil {
		return nil, postgres.Wrap("begin record retention", err)
	}
	var rawID *int64
	if retainObservation {
		err = itemTx.QueryRow(ctx, insertRawRecordSQL, run.ID, run.ProviderID, record.SourceID, pageID, pageIndex, contentType, fields, record.Error, record.Ignored, record.Auxiliary, run.Mode == model.ModePreview || storageOptions.RecordFields).Scan(&rawID)
	} else {
		// Validate the same interpretation without writing millions of empty
		// success observations. Durable identity/scope/filter ledgers below,
		// not diagnostic rows, establish coverage and recovery boundaries.
		var kind string
		var sourceLength, typeLength int
		err = itemTx.QueryRow(ctx, `SELECT jsonb_typeof($1::jsonb),length($2::text),length($3::text)`, fields, record.SourceID, contentType).Scan(&kind, &sourceLength, &typeLength)
	}
	if err != nil {
		postgres.Rollback(itemTx)
		if !recordRepresentationError(err) {
			return nil, postgres.Wrap("save record observation", err)
		}
		if !validPostgresText(record.SourceID) {
			record.SourceID = ""
		}
		if !validPostgresText(contentType) {
			contentType = ""
		}
		record.Error = "Record interpretation cannot be represented in database fields"
		if err := tx.QueryRow(ctx, insertRawRecordSQL, run.ID, run.ProviderID, record.SourceID, pageID, pageIndex, contentType, []byte("{}"), record.Error, record.Ignored, record.Auxiliary, run.Mode == model.ModePreview).Scan(&rawID); err != nil {
			return nil, postgres.Wrap("retain uninterpretable record", err)
		}
		return rawID, nil
	}
	if err := itemTx.Commit(ctx); err != nil {
		return nil, postgres.Wrap("finish record retention", err)
	}
	return rawID, nil
}

func markIncompletePage(ctx context.Context, tx pgx.Tx, run model.Run, pageID int64, remote bool, page *model.Page) (any, error) {
	// Keep error observations without certifying an incomplete page.
	cursor, err := jsonCursor(run.Cursor)
	if err != nil {
		return nil, err
	}
	page.Error = "Remote catalogue records cannot be retained faithfully"
	if run.Mode == model.ModeMetadata {
		page.Error = "Metadata records cannot be represented in database fields"
	} else if !remote {
		page.Error = "Full collection records cannot be retained faithfully"
	}
	page.Done = false
	if _, err := tx.Exec(ctx, "UPDATE aiosources.pages SET error=$2,done=FALSE,fingerprint=NULL,metadata=jsonb_set(metadata,'{coverage_refresh_applied}','false'::jsonb,FALSE) WHERE id=$1", pageID, page.Error); err != nil {
		return nil, postgres.Wrap("mark incomplete catalogue page", err)
	}
	return cursor, nil
}

func applyPageStagingAndCoverage(ctx context.Context, tx pgx.Tx, run *model.Run, page model.Page, remote, resetStaging bool, outcome pageRetentionOutcome) error {
	if err := stageCatalogEntities(ctx, tx, *run, page.CatalogSupplement, resetStaging); err != nil {
		return err
	}
	if resetStaging {
		if _, err := tx.Exec(ctx, "DELETE FROM aiosources.staged_torrents WHERE run_id=$1", run.ID); err != nil {
			return postgres.Wrap("reset collection staging", err)
		}
	}
	if err := runs.RefreshCoverage(ctx, tx, run.ID, page.RefreshScopes, resetStaging); err != nil {
		return err
	}
	if len(page.RefreshScopes) > 0 {
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM aiosources.run_record_identities WHERE run_id=$1", run.ID).Scan(&run.DistinctRecords); err != nil {
			return postgres.Wrap("count refreshed identities", err)
		}
	}
	if len(outcome.rejectedIDs) > 0 {
		// Staged as deleted: never published, but known to be listed.
		if _, err := tx.Exec(ctx, `INSERT INTO aiosources.staged_torrents(run_id,provider_id,source_id,deleted)
SELECT $1,$2,unnest($3::text[]),TRUE ON CONFLICT(run_id,source_id) DO NOTHING`, run.ID, run.ProviderID, outcome.rejectedIDs); err != nil {
			return postgres.Wrap("stage rejected identities", err)
		}
	}
	if len(outcome.stagedUpdates) > 0 {
		var stagedBatch pgx.Batch
		for _, update := range outcome.stagedUpdates {
			if remote {
				stagedBatch.Queue(`INSERT INTO aiosources.staged_torrents(run_id,provider_id,source_id,fields,raw_id,origin,deleted)
VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(run_id,source_id) DO UPDATE SET
fields=EXCLUDED.fields,raw_id=EXCLUDED.raw_id,origin=EXCLUDED.origin,deleted=EXCLUDED.deleted,last_seen_at=NOW()`,
					run.ID, run.ProviderID, update.sourceID, update.fields, update.rawID, update.origin, update.deleted)
			} else {
				stagedBatch.Queue(`INSERT INTO aiosources.staged_torrents AS previous(run_id,provider_id,source_id,fields,raw_id)
VALUES($1,$2,$3,$4,$5) ON CONFLICT(run_id,source_id) DO UPDATE SET
fields=CASE WHEN aiosources.torrent_hash(previous.fields->'info_hash') IS DISTINCT FROM aiosources.torrent_hash(EXCLUDED.fields->'info_hash')
THEN EXCLUDED.fields ELSE `+nativeFieldMerge+` END,raw_id=EXCLUDED.raw_id,deleted=FALSE,last_seen_at=NOW()`, run.ID, run.ProviderID, update.sourceID, update.fields, update.rawID)
			}
		}
		if err := postgres.ExecBatch(ctx, tx, &stagedBatch, "stage canonical record"); err != nil {
			return err
		}
	}
	if len(outcome.metadataUpdates) > 0 {
		slices.SortStableFunc(outcome.metadataUpdates, func(a, b metadataUpdate) int {
			return strings.Compare(a.sourceID, b.sourceID)
		})
	}
	for _, update := range outcome.metadataUpdates {
		if err := saveMetadata(ctx, tx, *run, update); err != nil {
			return err
		}
	}
	if resetStaging {
		if _, err := tx.Exec(ctx, "DELETE FROM aiosources.run_record_identities WHERE run_id=$1", run.ID); err != nil {
			return postgres.Wrap("reset collection identities", err)
		}
		run.DistinctRecords = 0
	}
	if len(outcome.recordIDs) > 0 {
		var added int64
		if err := tx.QueryRow(ctx, `WITH inserted AS (
    INSERT INTO aiosources.run_record_identities(run_id,source_id)
    SELECT $1,source_id FROM unnest($2::text[]) AS observed(source_id)
    ON CONFLICT (run_id,source_id) DO NOTHING
    RETURNING 1
)
SELECT count(*) FROM inserted`, run.ID, outcome.recordIDs).Scan(&added); err != nil {
			return postgres.Wrap("retain collection identities", err)
		}
		run.DistinctRecords += added
	}
	if err := runs.SaveCoverage(ctx, tx, run.ID, outcome.latestCoverage); err != nil {
		return err
	}
	var outside []string
	for id, scopes := range outcome.latestCoverage {
		if len(scopes) == 0 {
			outside = append(outside, id)
		}
	}
	if len(outside) > 0 {
		if _, err := tx.Exec(ctx, "DELETE FROM aiosources.staged_torrents WHERE run_id=$1 AND source_id=ANY($2::text[])", run.ID, outside); err != nil {
			return postgres.Wrap("retire out-of-scope staging", err)
		}
		var retired int64
		if err := tx.QueryRow(ctx, `WITH removed AS (
DELETE FROM aiosources.run_record_identities WHERE run_id=$1 AND source_id=ANY($2::text[]) RETURNING 1
)
SELECT count(*) FROM removed`, run.ID, outside).Scan(&retired); err != nil {
			return postgres.Wrap("retire out-of-scope identities", err)
		}
		run.DistinctRecords -= retired
	}
	return nil
}

func updateNoProgressLedger(ctx context.Context, tx pgx.Tx, run *model.Run, page model.Page, recordIDs []string, primaryCount int, resetStaging bool) error {
	// This ledger is append-only within a traversal generation. Coverage refresh
	// may retire derived rows, but must never make an old native ID look new.
	policy := run.EffectivePolicy()
	if policy.NoProgressRequests <= 0 {
		return nil
	}
	auxiliaryResponse, _ := page.Metadata["auxiliary_response"].(bool)
	// Numeric recovery can probe unused identities almost without end when the
	// source announces a record that it never shows.
	unusedID := page.Metadata["recovery_hole"] == true || page.Metadata["recovery_unresolved"] == true
	progressResponse := unusedID || page.Body != nil && !auxiliaryResponse && !(primaryCount == 0 && len(page.Items) > 0)
	if resetStaging {
		if _, err := tx.Exec(ctx, "DELETE FROM aiosources.run_progress_identities WHERE run_id=$1", run.ID); err != nil {
			return postgres.Wrap("reset useful-progress generation", err)
		}
		run.RequestsWithoutNewIDs, run.ProgressWarningSent = 0, false
	}
	var added int64
	if len(recordIDs) > 0 {
		if err := tx.QueryRow(ctx, `WITH inserted AS (
INSERT INTO aiosources.run_progress_identities(run_id,source_id)
SELECT $1,source_id FROM unnest($2::text[]) AS observed(source_id)
ON CONFLICT (run_id,source_id) DO NOTHING RETURNING 1)
SELECT count(*) FROM inserted`, run.ID, recordIDs).Scan(&added); err != nil {
			return postgres.Wrap("retain useful-progress identities", err)
		}
	}
	if added > 0 {
		run.RequestsWithoutNewIDs, run.ProgressWarningSent = 0, false
	} else if progressResponse {
		run.RequestsWithoutNewIDs++
	}
	if progressResponse && run.RequestsWithoutNewIDs >= int64(policy.NoProgressRequests) {
		if !run.ProgressWarningSent {
			if err := runs.LifecycleEvent(ctx, tx, run.ID, "no_progress", "Collection has reached its useful-progress threshold without a new source identity"); err != nil {
				return postgres.Wrap("record useful-progress warning", err)
			}
			run.ProgressWarningSent = true
		}
		if policy.NoProgressAction == "pause" && !page.Done && !run.PauseRequested && !run.CancelRequested {
			run.PauseReason = model.PauseNoProgress
		}
	}
	return nil
}

func recordPageEvent(ctx context.Context, tx pgx.Tx, run model.Run, page model.Page, pageID int64, pageIndex, pages, primaryCount, errorCount int) error {
	eventKind, eventMessage := "page_saved", "Response observations and checkpoint saved"
	if page.Error != "" {
		eventKind, eventMessage = "page_error", "Response error recorded; checkpoint unchanged"
	}
	eventValues := map[string]any{
		"page_id": pageID, "page": pageIndex, "records": primaryCount,
		"auxiliary_records": len(page.Items) - primaryCount, "errors": errorCount,
		"done": page.Error == "" && page.Done, "emitted": pages > 0,
	}
	if page.Error == "" && len(page.CatalogSupplement.Metadata)+len(page.CatalogSupplement.Availability) > 0 {
		eventValues["metadata"] = len(page.CatalogSupplement.Metadata)
		eventValues["cache_observations"] = len(page.CatalogSupplement.Availability)
	}
	if page.Error == "" && run.Config.Traversal != nil && run.Config.Traversal.TotalMode == "at_least" {
		if scope, ok := page.Metadata["coverage_scope"].(string); ok {
			eventMessage = "Complete source category checked; collection target updated"
			eventValues["coverage_scope"] = scope
			for _, key := range []string{"coverage_advertised_total", "coverage_previous_target", "coverage_target"} {
				eventValues[key] = page.Metadata[key]
			}
		}
	}
	if page.Error != "" {
		code, _ := page.Metadata["failure_code"].(string)
		if !diagnostics.ValidFailureCode(code) {
			code = "unknown"
		}
		eventValues["failure_code"] = code
		// Event page is the observation index, not the source's logical page.
		// Keep it stable while carrying safe source pagination diagnostics.
		diagnostics.CopyFailureDiagnostics(eventValues, page.Metadata)
		eventValues["page"] = pageIndex
		if reason, ok := eventValues["failure_reason"].(string); ok {
			eventMessage = diagnostics.FailureReasonMessage(reason) + "; checkpoint unchanged"
		}
	}
	eventData, err := postgres.JSONObject(eventValues)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "INSERT INTO aiosources.events(run_id,kind,message,data) VALUES($1,$2,$3,$4)", run.ID, eventKind, eventMessage, eventData); err != nil {
		return postgres.Wrap("record retained page event", err)
	}
	return nil
}

// Known requires acceptance by a collection completed before this run began,
// without skipped primary records. Recovered request errors do not disqualify
// success, but a partially published failure cannot create a boundary.
func (s *Store) Known(ctx context.Context, providerID string, ids []string, before time.Time) (map[string]bool, error) {
	known := make(map[string]bool)
	if len(ids) == 0 {
		return known, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT record.source_id FROM aiosources.torrents AS record
WHERE record.provider_id=$1 AND record.source_id=ANY($2::text[]) AND record.first_seen_at<$3
AND record.collection_verified_at>=record.first_seen_at AND record.collection_verified_at<$3`, providerID, ids, before)
	if err != nil {
		return nil, postgres.Wrap("read known identities", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, postgres.Wrap("read known identity", err)
		}
		known[id] = true
	}
	if err := rows.Err(); err != nil {
		return nil, postgres.Wrap("read known identities", err)
	}
	return known, nil
}
