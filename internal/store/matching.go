package store

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/catalog"
	"github.com/theo-bnts/aiosources/internal/store/internal/metadata"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

const aioCandidateLimit = 100

// A batch shares candidate lookups between release variants, and saves its
// results in one short transaction.
const AIOMaxMatchBatchSize = 100

// Keep year selectivity from turning a handful of exact aliases into a scan
// of every book, video and game. Each candidate uses the work primary key.
const gameCandidatesQuery = `WITH candidate_ids AS (
 SELECT id FROM aiosources.aio_works WHERE igdb_id<>'' AND igdb_id=$1 AND $1<>''
 UNION SELECT work_id FROM aiosources.aio_titles WHERE $1='' AND normalized=ANY($2::text[]) AND normalized<>''
) SELECT ` + metadata.WorkColumns + ` FROM candidate_ids c CROSS JOIN LATERAL (SELECT * FROM aiosources.aio_works WHERE id=c.id OFFSET 0) w
WHERE w.media_type='game' AND NOT w.adult AND ($3::int IS NULL OR $3=ANY(w.years)) ORDER BY w.id LIMIT 101`

func searchAIOCandidates(ctx context.Context, tx pgx.Tx, filter model.AIOCandidateFilter) ([]model.AIOWork, bool, error) {
	if filter.Type == "game" {
		rows, err := tx.Query(ctx, gameCandidatesQuery, filter.IGDB, filter.Titles, filter.Year)
		if err != nil {
			return nil, false, err
		}
		defer rows.Close()
		out := []model.AIOWork{}
		for rows.Next() {
			w, e := metadata.ScanWork(rows)
			if e != nil {
				return nil, false, e
			}
			out = append(out, w)
		}
		return out, len(out) > 100, rows.Err()
	}
	if filter.Type == "book" {
		return searchBookCandidates(ctx, tx, filter)
	}
	if filter.Type == "software" {
		return searchSoftwareCandidates(ctx, tx, filter)
	}
	if filter.Type == "music" {
		return searchMusicCandidates(ctx, tx, filter)
	}
	rows, err := tx.Query(ctx, aioCandidatesQuery, filter.Title, filter.TMDB, filter.IMDb, filter.TVDB, filter.Type, filter.Year, filter.Seasons, filter.Episode, filter.ExactOnly, filter.Titles)
	if err != nil {
		return nil, false, postgres.Wrap("find metadata candidates", err)
	}
	defer rows.Close()
	out := []model.AIOWork{}
	for rows.Next() {
		w, err := metadata.ScanWork(rows)
		if err != nil {
			return nil, false, postgres.Wrap("read metadata candidate", err)
		}
		out = append(out, w)
	}
	return out, len(out) > aioCandidateLimit, postgres.Wrap("find metadata candidates", rows.Err())
}

// MatchAIOBatch identifies queued torrents in two steps. The search takes seconds
// and blocks nobody: catalogs, imports and manual matches go on. Saving holds the
// metadata fence for a moment, and leaves in the queue what changed meanwhile.
func (s *Store) MatchAIOBatch(ctx context.Context, picks []model.AIORecord, decide func(model.AIORecord, model.CandidateSearch) (model.AIOMatchResult, error)) ([]model.AIOMatchResult, error) {
	if len(picks) == 0 {
		return nil, nil
	}
	if len(picks) > AIOMaxMatchBatchSize || decide == nil {
		return nil, model.ErrInvalid
	}
	found, generation, err := s.searchAIOMatches(ctx, picks, decide)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	var settled []model.AIOMatchResult
	err = postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		return postgres.WithTx(ctx, s.workerPool(), "correspondence batch", func(tx pgx.Tx) (err error) {
			settled, err = saveAIOMatches(ctx, tx, found, generation)
			return err
		})
	})
	if err != nil {
		return nil, err
	}
	return settled, nil
}

// searchAIOMatches decides the picks still queued from one snapshot, and returns
// the metadata generation of that snapshot.
func (s *Store) searchAIOMatches(ctx context.Context, picks []model.AIORecord, decide func(model.AIORecord, model.CandidateSearch) (model.AIOMatchResult, error)) ([]model.AIOMatchResult, int64, error) {
	tx, err := s.workerPool().BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, 0, postgres.Wrap("begin correspondence search", err)
	}
	defer postgres.Rollback(tx)
	var generation int64
	var policy model.MatchingPolicy
	var booksPending, musicPending, softwarePending bool
	if err = tx.QueryRow(ctx, `SELECT metadata_generation FROM aiosources.aio_state`).Scan(&generation); err != nil {
		return nil, 0, postgres.Wrap("read candidate generation", err)
	}
	if err = tx.QueryRow(ctx, `SELECT NOT complete AND last_sync IS NULL FROM aiosources.ol_import_state WHERE singleton`).Scan(&booksPending); err != nil {
		return nil, 0, err
	}
	if err = tx.QueryRow(ctx, `SELECT NOT complete AND last_sync IS NULL FROM aiosources.mb_state WHERE singleton`).Scan(&musicPending); err != nil {
		return nil, 0, err
	}
	if err = tx.QueryRow(ctx, `SELECT NOT complete AND last_sync IS NULL FROM aiosources.sw_sync_state WHERE singleton`).Scan(&softwarePending); err != nil {
		return nil, 0, err
	}
	if err = tx.QueryRow(ctx, `SELECT (values->>'minimum_similarity')::int,(values->>'ambiguity_margin')::int FROM aiosources.runtime_settings WHERE section='matching'`).Scan(&policy.MinimumSimilarity, &policy.AmbiguityMargin); err != nil {
		return nil, 0, postgres.Wrap("read identification policy", err)
	}
	if !policy.Valid() {
		return nil, 0, model.ErrInvalid
	}
	if _, err = tx.Exec(ctx, `SELECT set_config('pg_trgm.similarity_threshold','0.5',true)`); err != nil {
		return nil, 0, err
	}
	providers, ids := []string{}, []string{}
	for _, pick := range picks {
		providers, ids = append(providers, pick.Provider), append(ids, pick.SourceID)
	}
	rows, err := tx.Query(ctx, `SELECT `+catalog.RecordColumns+`,q.version,
 r.active IS TRUE,COALESCE(r.revision,0),COALESCE(r.fingerprint,''),COALESCE(r.media_type,''),COALESCE(r.tmdb_id,''),r.season,r.episode,
 COALESCE(r.override_episode,FALSE),COALESCE(r.updated_at,t.last_seen_at),COALESCE(r.openlibrary_id,''),COALESCE(r.igdb_id,''),COALESCE(r.musicbrainz_id,''),COALESCE(r.software_key,''),
 CASE WHEN r.active THEN r.evidence_fingerprint<>md5(aiosources.aio_review_evidence(t.fields)::text) ELSE FALSE END
FROM aiosources.aio_match_queue q JOIN aiosources.torrents t USING(provider_id,source_id)
LEFT JOIN aiosources.aio_match_reviews r USING(provider_id,source_id)
WHERE (t.provider_id,t.source_id) IN(SELECT * FROM unnest($1::text[],$2::text[]))
ORDER BY t.provider_id,t.source_id`, providers, ids)
	if err != nil {
		return nil, 0, postgres.Wrap("read queued correspondences", err)
	}
	records := []model.AIORecord{}
	reviews := []*model.AIOMatchReview{}
	for rows.Next() {
		var review model.AIOMatchReview
		r, err := catalog.ScanRecordQueue(rows, true, &review.Active, &review.Revision, &review.Fingerprint, &review.Type, &review.TMDB, &review.Season, &review.Episode, &review.OverrideEpisode, &review.UpdatedAt, &review.OpenLibrary, &review.IGDB, &review.MusicBrainz, &review.SoftwareKey, &review.SourceChanged)
		if err != nil {
			rows.Close()
			return nil, 0, err
		}
		r.ReviewRevision = review.Revision
		r.MatchingPolicy = policy
		r.BookInformationPending = booksPending
		r.MusicInformationPending = musicPending
		r.SoftwareInformationPending = softwarePending
		records = append(records, r)
		reviews = append(reviews, &review)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, 0, postgres.Wrap("read queued correspondences", err)
	}
	// Repeated releases often ask for the same candidates. Reuse only within
	// this small batch's snapshot, never across batches or generations.
	// Every filter field is in the key, including numbering and missing years.
	type candidateResult struct {
		works    []model.AIOWork
		overflow bool
	}
	candidates := map[string]candidateResult{}
	search := func(filter model.AIOCandidateFilter) ([]model.AIOWork, bool, error) {
		key, err := json.Marshal(filter)
		if err != nil {
			return nil, false, err
		}
		if previous, ok := candidates[string(key)]; ok {
			return previous.works, previous.overflow, nil
		}
		works, overflow, err := searchAIOCandidates(ctx, tx, filter)
		if err == nil {
			candidates[string(key)] = candidateResult{works, overflow}
		}
		return works, overflow, err
	}
	results := make([]model.AIOMatchResult, 0, len(records))
	for i, record := range records {
		reviewed, err := reviewedAIOResult(ctx, tx, record, reviews[i])
		if err != nil {
			return nil, 0, err
		}
		var result model.AIOMatchResult
		if reviewed != nil {
			result = *reviewed
		} else {
			result, err = decide(record, search)
		}
		if err != nil {
			return nil, 0, err
		}
		if result.Record.Provider != record.Provider || result.Record.SourceID != record.SourceID || result.Record.Fingerprint != record.Fingerprint || result.Record.QueueVersion != record.QueueVersion || (result.Status == "matched") != (result.Work != nil) {
			return nil, 0, model.ErrInvalid
		}
		results = append(results, result)
	}
	return results, generation, nil
}

// saveAIOMatches publishes the results whose torrent, queue row, manual choice and
// work are still those of the search, and returns the ones that left the queue.
//
// A catalog published during the search queued again the torrents whose title it
// concerns. It could not see one that had no match with this title yet: this one is
// saved but stays queued, and its next identification settles it.
func saveAIOMatches(ctx context.Context, tx pgx.Tx, found []model.AIOMatchResult, generation int64) ([]model.AIOMatchResult, error) {
	if err := postgres.JoinCatalogPolicy(ctx, tx); err != nil {
		return nil, err
	}
	var published int64
	if err := tx.QueryRow(ctx, `SELECT metadata_generation FROM aiosources.aio_state FOR SHARE`).Scan(&published); err != nil {
		return nil, postgres.Wrap("lock candidate generation", err)
	}
	providers, ids, fingerprints, titles := []string{}, []string{}, []string{}, []string{}
	versions, reviews, workIDs, revisions := []int64{}, []int64{}, []int64{}, []int64{}
	for _, result := range found {
		r, workID, revision := result.Record, int64(0), int64(0)
		if result.Work != nil {
			workID, revision = result.Work.ID, result.Work.Revision
		}
		providers, ids, fingerprints, titles = append(providers, r.Provider), append(ids, r.SourceID), append(fingerprints, r.Fingerprint), append(titles, r.Normalized)
		versions, reviews, workIDs, revisions = append(versions, r.QueueVersion), append(reviews, r.ReviewRevision), append(workIDs, workID), append(revisions, revision)
	}
	// A manual match removes the queue row, and a new one starts again at the same
	// version: only the revision of the choice tells them apart. Lock the torrent
	// before its queue row, as every other writer does.
	rows, err := tx.Query(ctx, `SELECT found.position-1,$9 OR prev_m.normalized IS NOT DISTINCT FROM found.normalized,
 COALESCE(prev_m.work_id,0),COALESCE(prev_rg.scope,''),COALESCE(prev_rg.scope_key,'')
FROM unnest($1::text[],$2::text[],$3::text[],$4::text[],$5::bigint[],$6::bigint[],$7::bigint[],$8::bigint[]) WITH ORDINALITY
 AS found(provider_id,source_id,fingerprint,normalized,version,review,work_id,revision,position)
JOIN aiosources.torrents t USING(provider_id,source_id) JOIN aiosources.aio_match_queue q USING(provider_id,source_id)
LEFT JOIN aiosources.aio_match_reviews r USING(provider_id,source_id)
LEFT JOIN aiosources.aio_works w ON w.id=found.work_id AND w.revision=found.revision AND NOT w.adult
LEFT JOIN aiosources.aio_matches prev_m USING(provider_id,source_id)
LEFT JOIN aiosources.aio_release_group_members prev_rgm USING(provider_id,source_id)
LEFT JOIN aiosources.aio_release_groups prev_rg ON prev_rg.id=prev_rgm.group_id
WHERE t.fields_fingerprint=found.fingerprint AND q.version=found.version AND COALESCE(r.revision,0)=found.review
 AND (found.work_id=0 OR w.id IS NOT NULL)
ORDER BY t.provider_id,t.source_id FOR UPDATE OF t,q SKIP LOCKED`, providers, ids, fingerprints, titles, versions, reviews, workIDs, revisions, published == generation)
	if err != nil {
		return nil, postgres.Wrap("lock queued correspondences", err)
	}
	settled := []model.AIOMatchResult{}
	seasons := []model.AIOSeasonRequest{}
	affectedWorks, affectedHashes := []int64{}, []string{}
	batch := &pgx.Batch{}
	for rows.Next() {
		var position int
		var leaves bool
		var prevWork int64
		var prevScope, prevScopeKey string
		if err = rows.Scan(&position, &leaves, &prevWork, &prevScope, &prevScopeKey); err != nil {
			rows.Close()
			return nil, postgres.Wrap("read locked correspondences", err)
		}
		if prevWork > 0 {
			affectedWorks = append(affectedWorks, prevWork)
		}
		switch prevScope {
		case "hash":
			if len(prevScopeKey) == 40 {
				affectedHashes = append(affectedHashes, prevScopeKey)
			}
		case "work":
			if wid, convErr := strconv.ParseInt(prevScopeKey, 10, 64); convErr == nil && wid > 0 {
				affectedWorks = append(affectedWorks, wid)
			}
		}
		result := found[position]
		r := result.Record
		var workID any
		var revision int64
		if result.Work != nil {
			workID, revision = result.Work.ID, result.Work.Revision
			affectedWorks = append(affectedWorks, result.Work.ID)
		}
		if len(r.Hash) == 40 {
			affectedHashes = append(affectedHashes, r.Hash)
		}
		seasons = append(seasons, result.Seasons...)
		batch.Queue(`INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason,normalized,book_kind,music_kind,software_kind,media_hint)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) ON CONFLICT(provider_id,source_id) DO UPDATE SET
fingerprint=EXCLUDED.fingerprint,work_id=EXCLUDED.work_id,revision=EXCLUDED.revision,status=EXCLUDED.status,reason=EXCLUDED.reason,normalized=EXCLUDED.normalized,book_kind=EXCLUDED.book_kind,music_kind=EXCLUDED.music_kind,software_kind=EXCLUDED.software_kind,media_hint=EXCLUDED.media_hint,updated_at=now()`, r.Provider, r.SourceID, r.Fingerprint, workID, revision, result.Status, result.Reason, r.Normalized, matchedBookKind(r, result.Work), matchedMusicKind(r, result.Work), matchedSoftwareKind(r, result.Work), matchedMediaType(r, result.Work))
		if leaves {
			settled = append(settled, result)
			batch.Queue(`DELETE FROM aiosources.aio_match_queue WHERE provider_id=$1 AND source_id=$2`, r.Provider, r.SourceID)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, postgres.Wrap("read locked correspondences", err)
	}
	if batch.Len() == 0 {
		return settled, nil
	}
	if err = postgres.LockCatalogEntityWrites(ctx, tx); err != nil {
		return nil, err
	}
	if err = tx.SendBatch(ctx, batch).Close(); err != nil {
		return nil, postgres.Wrap("save correspondence batch", err)
	}
	if err = enqueueReleaseCorrespondencesTx(ctx, tx, affectedWorks, affectedHashes); err != nil {
		return nil, err
	}
	if err = requestAIOSeasons(ctx, tx, seasons); err != nil {
		return nil, postgres.Wrap("queue required season information", err)
	}
	return settled, nil
}

// Leave room for API/recovery work and concurrent metadata syncs on the
// configured pools. Small database pools still retain at least one worker.
func (s *Store) AIOMatchWorkers() int {
	conns := s.workerPool().Config().MaxConns
	if s.pool != nil {
		conns = min(conns, s.pool.Config().MaxConns)
	}
	return max(1, min(4, int(conns)-3))
}

func requestAIOSeasons(ctx context.Context, tx pgx.Tx, requests []model.AIOSeasonRequest) error {
	if len(requests) == 0 {
		return nil
	}
	ids, seasons := []string{}, []int{}
	for _, request := range requests {
		if request.TMDB == "" || request.Season < 0 || request.Season > 999 {
			return model.ErrInvalid
		}
		ids, seasons = append(ids, request.TMDB), append(seasons, request.Season)
	}
	_, err := tx.Exec(ctx, `WITH inserted AS (
INSERT INTO aiosources.aio_season_requests(tmdb_id,season)
SELECT DISTINCT tmdb_id,season FROM unnest($1::text[],$2::int[]) AS requested(tmdb_id,season) ORDER BY tmdb_id,season
ON CONFLICT DO NOTHING RETURNING tmdb_id)
INSERT INTO aiosources.aio_metadata_jobs(media_type,tmdb_id) SELECT DISTINCT 'tv',tmdb_id FROM inserted ORDER BY tmdb_id
ON CONFLICT(media_type,tmdb_id) DO UPDATE SET version=aiosources.aio_metadata_jobs.version+1,next_attempt=now()`, ids, seasons)
	return err
}

func matchedMediaType(r model.AIORecord, w *model.AIOWork) string {
	if w != nil {
		return w.Type
	}
	return r.IdentificationType
}
