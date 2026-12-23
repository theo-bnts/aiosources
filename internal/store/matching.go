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

// A bounded transaction shares candidate lookups between release variants.
// Keep batches small so metadata publication can acquire its exclusive fence.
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

// Matching keeps a small, shared metadata snapshot through discovery and
// publication. Workers partition their picks, and SKIP LOCKED handles source
// edits without holding an HTTP request or losing a queued observation.
func (s *Store) MatchAIOBatch(ctx context.Context, picks []model.AIORecord, decide func(model.AIORecord, model.CandidateSearch) (model.AIOMatchResult, error)) ([]model.AIOMatchResult, error) {
	if len(picks) == 0 {
		return nil, nil
	}
	if len(picks) > AIOMaxMatchBatchSize || decide == nil {
		return nil, model.ErrInvalid
	}
	var out []model.AIOMatchResult
	err := postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		tx, err := s.workerPool().Begin(ctx)
		if err != nil {
			return postgres.Wrap("begin correspondence batch", err)
		}
		defer postgres.Rollback(tx)
		if err = postgres.JoinCatalogPolicy(ctx, tx); err != nil {
			return err
		}
		var generation int64
		if err = tx.QueryRow(ctx, `SELECT metadata_generation FROM aiosources.aio_state FOR SHARE`).Scan(&generation); err != nil {
			return postgres.Wrap("lock candidate generation", err)
		}
		var policy model.MatchingPolicy
		var booksPending, musicPending, softwarePending bool
		if err = tx.QueryRow(ctx, `SELECT NOT complete AND last_sync IS NULL FROM aiosources.ol_import_state WHERE singleton`).Scan(&booksPending); err != nil {
			return err
		}
		if err = tx.QueryRow(ctx, `SELECT NOT complete AND last_sync IS NULL FROM aiosources.mb_state WHERE singleton`).Scan(&musicPending); err != nil {
			return err
		}
		if err = tx.QueryRow(ctx, `SELECT NOT complete AND last_sync IS NULL FROM aiosources.sw_sync_state WHERE singleton`).Scan(&softwarePending); err != nil {
			return err
		}
		if err = tx.QueryRow(ctx, `SELECT (values->>'minimum_similarity')::int,(values->>'ambiguity_margin')::int FROM aiosources.runtime_settings WHERE section='matching'`).Scan(&policy.MinimumSimilarity, &policy.AmbiguityMargin); err != nil {
			return postgres.Wrap("read identification policy", err)
		}
		if !policy.Valid() {
			return model.ErrInvalid
		}
		if _, err = tx.Exec(ctx, `SELECT set_config('pg_trgm.similarity_threshold','0.5',true)`); err != nil {
			return err
		}
		providers, ids := []string{}, []string{}
		for _, pick := range picks {
			providers, ids = append(providers, pick.Provider), append(ids, pick.SourceID)
		}
		rows, err := tx.Query(ctx, `SELECT `+catalog.RecordColumns+`,q.version,
 r.active IS TRUE,COALESCE(r.revision,0),COALESCE(r.fingerprint,''),COALESCE(r.media_type,''),COALESCE(r.tmdb_id,''),r.season,r.episode,
 COALESCE(r.override_episode,FALSE),COALESCE(r.updated_at,t.last_seen_at),COALESCE(r.openlibrary_id,''),COALESCE(r.igdb_id,''),COALESCE(r.musicbrainz_id,''),COALESCE(r.software_key,''),
 CASE WHEN r.active THEN r.evidence_fingerprint<>md5(aiosources.aio_review_evidence(t.fields)::text) ELSE FALSE END,
 prev_m.work_id,COALESCE(prev_rg.scope,''),COALESCE(prev_rg.scope_key,'')
FROM aiosources.aio_match_queue q JOIN aiosources.torrents t USING(provider_id,source_id)
LEFT JOIN aiosources.aio_match_reviews r USING(provider_id,source_id)
LEFT JOIN aiosources.aio_matches prev_m USING(provider_id,source_id)
LEFT JOIN aiosources.aio_release_group_members prev_rgm ON prev_rgm.provider_id=t.provider_id AND prev_rgm.source_id=t.source_id
LEFT JOIN aiosources.aio_release_groups prev_rg ON prev_rg.id=prev_rgm.group_id
WHERE (t.provider_id,t.source_id) IN(SELECT * FROM unnest($1::text[],$2::text[]))
ORDER BY t.provider_id,t.source_id FOR UPDATE OF t SKIP LOCKED`, providers, ids)
		if err != nil {
			return postgres.Wrap("lock queued correspondences", err)
		}
		records := []model.AIORecord{}
		reviews := []*model.AIOMatchReview{}
		previousWorks := []int64{}
		previousHashes := []string{}
		for rows.Next() {
			var review model.AIOMatchReview
			var prevWork *int64
			var prevScope, prevScopeKey string
			r, err := catalog.ScanRecordQueue(rows, true, &review.Active, &review.Revision, &review.Fingerprint, &review.Type, &review.TMDB, &review.Season, &review.Episode, &review.OverrideEpisode, &review.UpdatedAt, &review.OpenLibrary, &review.IGDB, &review.MusicBrainz, &review.SoftwareKey, &review.SourceChanged, &prevWork, &prevScope, &prevScopeKey)
			if err != nil {
				rows.Close()
				return err
			}
			r.CandidateGeneration = generation
			r.MatchingPolicy = policy
			r.BookInformationPending = booksPending
			r.MusicInformationPending = musicPending
			r.SoftwareInformationPending = softwarePending
			records = append(records, r)
			reviews = append(reviews, &review)
			if prevWork != nil && *prevWork > 0 {
				previousWorks = append(previousWorks, *prevWork)
			}
			switch prevScope {
			case "hash":
				if len(prevScopeKey) == 40 {
					previousHashes = append(previousHashes, prevScopeKey)
				}
			case "work":
				if wid, convErr := strconv.ParseInt(prevScopeKey, 10, 64); convErr == nil && wid > 0 {
					previousWorks = append(previousWorks, wid)
				}
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return postgres.Wrap("read locked correspondences", err)
		}
		// Repeated releases often ask for the same candidates. Reuse only within
		// this small batch's metadata fence, never across commits or generations.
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
		seasons := []model.AIOSeasonRequest{}
		for i, record := range records {
			reviewed, err := reviewedAIOResult(ctx, tx, record, reviews[i])
			if err != nil {
				return err
			}
			var result model.AIOMatchResult
			if reviewed != nil {
				result = *reviewed
			} else {
				result, err = decide(record, search)
			}
			if err != nil {
				return err
			}
			if result.Record.Provider != record.Provider || result.Record.SourceID != record.SourceID || result.Record.Fingerprint != record.Fingerprint || result.Record.QueueVersion != record.QueueVersion || result.Record.CandidateGeneration != generation || (result.Status == "matched") != (result.Work != nil) {
				return model.ErrInvalid
			}
			results, seasons = append(results, result), append(seasons, result.Seasons...)
		}
		// Verify every chosen work revision and adult flag in a single batched query
		// instead of N sequential lookups per matching batch.
		workIDs := make([]int64, 0, len(results))
		seenWorks := make(map[int64]struct{}, len(results))
		for _, result := range results {
			if result.Work != nil {
				if _, ok := seenWorks[result.Work.ID]; !ok {
					seenWorks[result.Work.ID] = struct{}{}
					workIDs = append(workIDs, result.Work.ID)
				}
			}
		}
		if len(workIDs) > 0 {
			type workCheck struct {
				revision int64
				adult    bool
			}
			verified := make(map[int64]workCheck, len(workIDs))
			checkRows, err := tx.Query(ctx, `SELECT id,revision,adult FROM aiosources.aio_works WHERE id=ANY($1::bigint[])`, workIDs)
			if err != nil {
				return postgres.Wrap("verify chosen candidates", err)
			}
			for checkRows.Next() {
				var id, rev int64
				var adult bool
				if err := checkRows.Scan(&id, &rev, &adult); err != nil {
					checkRows.Close()
					return postgres.Wrap("verify chosen candidates", err)
				}
				verified[id] = workCheck{revision: rev, adult: adult}
			}
			if err := checkRows.Err(); err != nil {
				checkRows.Close()
				return postgres.Wrap("verify chosen candidates", err)
			}
			checkRows.Close()
			for _, result := range results {
				if result.Work == nil {
					continue
				}
				actual, ok := verified[result.Work.ID]
				if !ok || actual.revision != result.Work.Revision || actual.adult {
					return model.ErrConflict
				}
			}
		}
		batch := &pgx.Batch{}
		affectedWorks := append([]int64(nil), previousWorks...)
		affectedHashes := append([]string(nil), previousHashes...)
		for _, result := range results {
			r := result.Record
			var workID any
			var revision int64
			if result.Work != nil {
				workID, revision = result.Work.ID, result.Work.Revision
				if result.Work.ID > 0 {
					affectedWorks = append(affectedWorks, result.Work.ID)
				}
			}
			if len(r.Hash) == 40 {
				affectedHashes = append(affectedHashes, r.Hash)
			}
			batch.Queue(`INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason,normalized,book_kind,music_kind,software_kind,media_hint)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) ON CONFLICT(provider_id,source_id) DO UPDATE SET
fingerprint=EXCLUDED.fingerprint,work_id=EXCLUDED.work_id,revision=EXCLUDED.revision,status=EXCLUDED.status,reason=EXCLUDED.reason,normalized=EXCLUDED.normalized,book_kind=EXCLUDED.book_kind,music_kind=EXCLUDED.music_kind,software_kind=EXCLUDED.software_kind,media_hint=EXCLUDED.media_hint,updated_at=now()`, r.Provider, r.SourceID, r.Fingerprint, workID, revision, result.Status, result.Reason, r.Normalized, matchedBookKind(r, result.Work), matchedMusicKind(r, result.Work), matchedSoftwareKind(r, result.Work), matchedMediaType(r, result.Work))
			batch.Queue(`DELETE FROM aiosources.aio_match_queue WHERE provider_id=$1 AND source_id=$2 AND version=$3`, r.Provider, r.SourceID, r.QueueVersion)
		}
		if err = postgres.LockCatalogEntityWrites(ctx, tx); err != nil {
			return err
		}
		if err = tx.SendBatch(ctx, batch).Close(); err != nil {
			return postgres.Wrap("save correspondence batch", err)
		}
		if err = enqueueReleaseCorrespondencesTx(ctx, tx, affectedWorks, affectedHashes); err != nil {
			return err
		}
		if err = requestAIOSeasons(ctx, tx, seasons); err != nil {
			return postgres.Wrap("queue required season information", err)
		}
		if err = tx.Commit(ctx); err != nil {
			return postgres.Wrap("publish correspondence batch", err)
		}
		out = results
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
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
