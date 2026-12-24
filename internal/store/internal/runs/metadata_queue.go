package runs

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

// A detail that fails this many times leaves the list, so one broken page on a
// source cannot fail its details after every import forever.
const maxMetadataFailures = 3

// Newest torrents come first, and a detail that failed waits for all the others.
const metadataQueueOrder = `failures,published_at DESC,source_id`

const metadataMissingSQL = `EXISTS (SELECT 1 FROM unnest($2::text[]) AS required(name)
    WHERE COALESCE(record.fields->required.name,'null'::jsonb)='null'::jsonb)`

// queueCatalogMetadata adds the published native torrents that miss a detail and
// match the filters of this run. A scheduled run first empties the list, because
// torrents whose details stay incomplete would otherwise come back before older ones.
func queueCatalogMetadata(ctx context.Context, tx pgx.Tx, run model.Run) error {
	if !run.Config.Traversal.MetadataAfterIncremental {
		// The list only serves these runs, so it starts again with other filters.
		if _, err := tx.Exec(ctx, `DELETE FROM aiosources.metadata_queue WHERE provider_id=$1 AND (
SELECT previous.metadata_filters IS DISTINCT FROM created.metadata_filters
FROM aiosources.runs AS created JOIN aiosources.runs AS previous ON previous.provider_id=created.provider_id
WHERE created.id=$2 AND previous.mode='metadata' AND previous.id<>created.id
ORDER BY previous.created_at DESC,previous.id DESC LIMIT 1)`, run.ProviderID, run.ID); err != nil {
			return postgres.Wrap("restart metadata list", err)
		}
	}
	var categories, statuses []string
	if run.MetadataFilters != nil {
		categories, statuses = run.MetadataFilters.Categories, run.MetadataFilters.IdentificationStatuses
	}
	_, err := tx.Exec(ctx, `INSERT INTO aiosources.metadata_queue(provider_id,source_id,published_at)
SELECT record.provider_id,record.source_id,COALESCE(record.search_published_at,record.first_seen_at)
FROM aiosources.torrents AS record
LEFT JOIN aiosources.aio_matches AS m ON m.provider_id=record.provider_id AND m.source_id=record.source_id
LEFT JOIN aiosources.aio_match_queue AS q ON q.provider_id=record.provider_id AND q.source_id=record.source_id
LEFT JOIN aiosources.aio_works AS w ON w.id=m.work_id
WHERE record.provider_id=$1 AND record.origin IS NULL AND `+metadataMissingSQL+`
AND ($3::text[] IS NULL OR record.search_categories && ARRAY(
    SELECT encode(sha256(convert_to(lower(category),'UTF8')),'hex') FROM unnest($3::text[]) AS category))
AND ($4::text[] IS NULL OR (CASE WHEN m.provider_id IS NULL OR q.provider_id IS NOT NULL
    OR m.fingerprint IS DISTINCT FROM record.fields_fingerprint
    OR (m.status='matched' AND (w.id IS NULL OR m.revision IS DISTINCT FROM w.revision))
    THEN 'pending' ELSE m.status END)=ANY($4::text[]))
AND ($5<>'scheduled' OR NOT EXISTS (SELECT 1 FROM aiosources.metadata_queue WHERE provider_id=$1))
ON CONFLICT DO NOTHING`, run.ProviderID, run.MetadataFields(), categories, statuses, run.Trigger)
	return postgres.Wrap("queue catalogue metadata", err)
}

// QueueImportMetadata adds the native torrents that this import discovered and
// that miss a detail, and reports whether the source has details to fetch.
func QueueImportMetadata(ctx context.Context, tx pgx.Tx, run model.Run) (bool, error) {
	fields := run.MetadataFields()
	if len(fields) == 0 {
		// The stored data no longer includes any of these details.
		_, err := tx.Exec(ctx, `DELETE FROM aiosources.metadata_queue WHERE provider_id=$1`, run.ProviderID)
		return false, postgres.Wrap("clear metadata list", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO aiosources.metadata_queue(provider_id,source_id,published_at)
SELECT record.provider_id,record.source_id,COALESCE(record.search_published_at,record.first_seen_at)
FROM aiosources.run_record_identities AS accepted
JOIN aiosources.torrents AS record ON record.provider_id=$1 AND record.source_id=accepted.source_id
WHERE accepted.run_id=$3 AND record.origin IS NULL AND record.first_seen_at>=$4 AND `+metadataMissingSQL+`
ON CONFLICT DO NOTHING`, run.ProviderID, fields, run.ID, run.CreatedAt); err != nil {
		return false, postgres.Wrap("queue discovery metadata", err)
	}
	var waiting bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM aiosources.metadata_queue WHERE provider_id=$1)`, run.ProviderID).Scan(&waiting)
	return waiting, postgres.Wrap("check metadata list", err)
}

// CompleteMetadata removes a handled torrent, including one without details.
func CompleteMetadata(ctx context.Context, tx pgx.Tx, providerID, sourceID string) error {
	_, err := tx.Exec(ctx, `DELETE FROM aiosources.metadata_queue WHERE provider_id=$1 AND source_id=$2`, providerID, sourceID)
	return postgres.Wrap("complete metadata", err)
}

// PostponeMetadata moves the detail that ended an attempt behind all the others.
func PostponeMetadata(ctx context.Context, tx pgx.Tx, providerID string) error {
	if _, err := tx.Exec(ctx, `UPDATE aiosources.metadata_queue SET failures=failures+1
WHERE provider_id=$1 AND source_id=(SELECT source_id FROM aiosources.metadata_queue
    WHERE provider_id=$1 ORDER BY `+metadataQueueOrder+` LIMIT 1)`, providerID); err != nil {
		return postgres.Wrap("postpone metadata", err)
	}
	_, err := tx.Exec(ctx, `DELETE FROM aiosources.metadata_queue WHERE provider_id=$1 AND failures>=$2`, providerID, maxMetadataFailures)
	return postgres.Wrap("drop failing metadata", err)
}

// NextMetadata reads the next torrent whose details are missing, or nil. It
// stays in the list until its response is committed.
func (s *Queue) NextMetadata(ctx context.Context, providerID string) (*model.MetadataCandidate, error) {
	var candidate model.MetadataCandidate
	err := s.pool.QueryRow(ctx, `SELECT record.source_id,COALESCE(record.search_info_hash,'')
FROM (SELECT source_id FROM aiosources.metadata_queue WHERE provider_id=$1 ORDER BY `+metadataQueueOrder+` LIMIT 1) AS waiting
JOIN aiosources.torrents AS record ON record.provider_id=$1 AND record.source_id=waiting.source_id`, providerID).Scan(&candidate.SourceID, &candidate.InfoHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, postgres.Wrap("read next metadata", err)
	}
	return &candidate, nil
}

// PendingMetadata counts the torrents of each source that wait for their details.
func (s *Queue) PendingMetadata(ctx context.Context, providerIDs []string) (map[string]int64, error) {
	result := make(map[string]int64)
	rows, err := s.pool.Query(ctx, `SELECT provider_id,count(*) FROM aiosources.metadata_queue
WHERE provider_id=ANY($1::text[]) GROUP BY provider_id`, providerIDs)
	if err != nil {
		return nil, postgres.Wrap("count pending metadata", err)
	}
	defer rows.Close()
	for rows.Next() {
		var providerID string
		var count int64
		if err := rows.Scan(&providerID, &count); err != nil {
			return nil, postgres.Wrap("read pending metadata", err)
		}
		result[providerID] = count
	}
	return result, postgres.Wrap("count pending metadata", rows.Err())
}

// AdmissibleRunSQL selects queued candidates that no explicit hold keeps
// waiting. Held details do not concern the imports of their source.
const AdmissibleRunSQL = `candidate.status='queued' AND NOT candidate.pause_requested
AND (candidate.trigger<>'scheduled' OR NOT EXISTS (
    SELECT 1 FROM aiosources.runs AS held WHERE held.provider_id=candidate.provider_id
    AND (held.mode<>'metadata' OR candidate.mode='metadata')
    AND (held.pause_requested OR held.pause_reason IN ('manual','quota','no_progress'))))`

// MetadataYields reports whether the details of a source must give way to one
// of its imports, or to another import that only waits for a free slot.
func (s *Queue) MetadataYields(ctx context.Context, providerID string) (bool, error) {
	var yields bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM aiosources.runs AS candidate
WHERE candidate.mode<>'metadata' AND `+AdmissibleRunSQL+`
AND (candidate.provider_id=$1 OR (
    (SELECT count(*) FROM aiosources.runs WHERE status='running')>=(SELECT COALESCE(workers,$2) FROM aiosources.collection_settings WHERE singleton)
    AND NOT EXISTS (SELECT 1 FROM aiosources.runs AS active WHERE active.provider_id=candidate.provider_id AND active.status='running'))))`,
		providerID, model.DefaultCollectionWorkers).Scan(&yields)
	return yields, postgres.Wrap("check waiting imports", err)
}
