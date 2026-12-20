package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func (s *Store) SaveAIOWork(ctx context.Context, w model.AIOWork, normalized []string) error {
	return s.SaveAIOMetadataBatch(ctx, []AIOMetadataPublication{{Work: w, Normalized: normalized}})
}

func queueAIOAliases(ctx context.Context, tx pgx.Tx, workID int64, aliases []string) error {
	return queueAIOManyAliases(ctx, tx, []int64{workID}, aliases)
}

const aioWorkColumns = `w.id,w.media_type,COALESCE(w.tmdb_id,''),w.imdb_id,w.tvdb_id,` + bookWorkYears + `,w.revision,w.adult,w.display_title,w.localized_titles,w.original_language,
ARRAY(SELECT title FROM aiosources.aio_titles WHERE work_id=w.id UNION SELECT w.display_title WHERE w.media_type='book'),
CASE WHEN w.media_type='tv' THEN COALESCE((SELECT jsonb_object_agg(season,year) FROM aiosources.aio_seasons WHERE work_id=w.id),'{}') ELSE '{}'::jsonb END,
CASE WHEN w.media_type='tv' THEN COALESCE((SELECT jsonb_object_agg(season::text||':'||episode::text,year) FROM aiosources.aio_episodes WHERE work_id=w.id),'{}') ELSE '{}'::jsonb END,w.openlibrary_id,w.poster_path,w.localized_posters,
CASE WHEN w.media_type='book' THEN w.book_data || jsonb_build_object('author_aliases',COALESCE((SELECT jsonb_agg(alias) FROM (SELECT DISTINCT unnest(a.aliases) AS alias FROM aiosources.ol_authors a WHERE w.media_type='book' AND a.id=ANY(ARRAY(SELECT aiosources.ol_resolve(jsonb_array_elements_text(COALESCE(w.book_data->'author_keys','[]'))))) LIMIT 200) names),'[]'), 'authors',COALESCE((SELECT jsonb_agg(a.name ORDER BY a.id) FROM aiosources.ol_authors a WHERE a.id=ANY(ARRAY(SELECT aiosources.ol_resolve(jsonb_array_elements_text(COALESCE(w.book_data->'author_keys','[]')))))),'[]'),
'cover',COALESCE(NULLIF((w.book_data->>'cover')::bigint,0),` + bookEditionCover + `,0)) ELSE w.book_data END,w.igdb_id,w.game_data,w.musicbrainz_id,w.music_data,w.software_key,w.software_data`

func scanAIOWork(row scanner, extra ...any) (model.AIOWork, error) {
	var w model.AIOWork
	var seasons, episodes, book, game, musicData, softwareData []byte
	dest := append([]any{&w.ID, &w.Type, &w.TMDB, &w.IMDb, &w.TVDB, &w.Years, &w.Revision, &w.Adult, &w.DisplayTitle, &w.LocalizedTitles, &w.OriginalLanguage, &w.Titles, &seasons, &episodes, &w.OpenLibrary, &w.PosterPath, &w.LocalizedPosters, &book, &w.IGDB, &game, &w.MusicBrainz, &musicData, &w.SoftwareKey, &softwareData}, extra...)
	err := row.Scan(dest...)
	if err != nil {
		return w, err
	}
	if err = json.Unmarshal(seasons, &w.SeasonYears); err == nil {
		err = json.Unmarshal(episodes, &w.EpisodeYears)
	}
	if err == nil && w.Type == "book" {
		err = json.Unmarshal(book, &w.Book)
	}
	if err == nil && w.Type == "game" {
		err = json.Unmarshal(game, &w.Game)
	}
	if err == nil && w.Type == "music" {
		err = json.Unmarshal(musicData, &w.Music)
	}
	if err == nil && w.Type == "software" {
		err = json.Unmarshal(softwareData, &w.Software)
	}
	return w, err
}

const aioCandidatesQuery = `WITH candidate_ids AS (
 SELECT id FROM aiosources.aio_works WHERE $2<>'' AND tmdb_id=$2
 UNION SELECT id FROM aiosources.aio_works WHERE $3<>'' AND imdb_id<>'' AND imdb_id=$3
 UNION SELECT id FROM aiosources.aio_works WHERE $4<>'' AND tvdb_id<>'' AND tvdb_id=$4
 UNION SELECT work_id FROM aiosources.aio_titles WHERE normalized=$1
 UNION SELECT work_id FROM aiosources.aio_titles WHERE normalized=ANY($10::text[])
 UNION SELECT work_id FROM aiosources.aio_titles WHERE NOT $9::boolean AND normalized OPERATOR(public.%) $1 AND public.similarity(normalized,$1)>=0.5
) SELECT ` + aioWorkColumns + ` FROM candidate_ids c JOIN aiosources.aio_works w ON w.id=c.id
WHERE NOT w.adult AND w.media_type IN ('movie','tv') AND ($5='' OR w.media_type=$5) AND ($6::int IS NULL OR $6=ANY(w.years)
OR (w.media_type='tv' AND EXISTS(SELECT 1 FROM aiosources.aio_seasons s WHERE s.work_id=w.id AND s.season=ANY($7::int[]) AND s.year=$6))
OR (w.media_type='tv' AND EXISTS(SELECT 1 FROM aiosources.aio_episodes e WHERE e.work_id=w.id AND e.season=ANY($7::int[]) AND e.year=$6 AND ($8::int IS NULL OR (cardinality($7::int[])=1 AND e.episode=$8)))))
ORDER BY w.id LIMIT 101`

func (s *Store) AIOCandidates(ctx context.Context, title, tmdb, imdb, tvdb string) ([]model.AIOWork, bool, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, false, postgres.Wrap("find metadata candidates", err)
	}
	defer postgres.Rollback(tx)
	if _, err = tx.Exec(ctx, `SELECT set_config('pg_trgm.similarity_threshold','0.5',true)`); err != nil {
		return nil, false, err
	}
	out, overflow, err := searchAIOCandidates(ctx, tx, model.AIOCandidateFilter{Title: title, TMDB: tmdb, IMDb: imdb, TVDB: tvdb})
	if err != nil {
		return nil, false, err
	}
	return out, overflow, postgres.Wrap("read metadata candidates", tx.Commit(ctx))
}

func (s *Store) QueueAIOMetadata(ctx context.Context, typ string, ids []string, refresh bool) error {
	q := `INSERT INTO aiosources.aio_metadata_jobs(media_type,tmdb_id) SELECT $1,id FROM(SELECT DISTINCT unnest($2::text[]) id) i WHERE NOT EXISTS(SELECT 1 FROM aiosources.aio_works w WHERE w.media_type=$1 AND w.tmdb_id=i.id) ON CONFLICT DO NOTHING`
	if refresh {
		q = `INSERT INTO aiosources.aio_metadata_jobs(media_type,tmdb_id) SELECT $1,id FROM(SELECT DISTINCT unnest($2::text[]) id) i ON CONFLICT(media_type,tmdb_id) DO UPDATE SET version=aiosources.aio_metadata_jobs.version+1,next_attempt=now()`
	}
	_, err := s.workerPool().Exec(ctx, q, typ, ids)
	return postgres.Wrap("queue metadata", err)
}

// Replaying a day queues only newly observed IDs or their one closing refresh.
// Record discovery and enqueue together so either both survive a restart or neither does.
func (s *Store) QueueAIOMetadataChanges(ctx context.Context, typ string, day, through time.Time, closed bool, ids []string) error {
	_, err := s.workerPool().Exec(ctx, `WITH discovered AS (
 INSERT INTO aiosources.aio_metadata_changes AS c(change_date,media_type,tmdb_id,observed_through,closed)
 SELECT ($1::timestamptz AT TIME ZONE 'UTC')::date,$2,id,$3,$4 FROM (SELECT DISTINCT unnest($5::text[]) id) i ORDER BY id
 ON CONFLICT(change_date,media_type,tmdb_id) DO UPDATE SET closed=TRUE WHERE EXCLUDED.closed AND NOT c.closed
 RETURNING media_type,tmdb_id
)
 INSERT INTO aiosources.aio_metadata_jobs AS j(media_type,tmdb_id)
 SELECT media_type,tmdb_id FROM discovered ORDER BY media_type,tmdb_id
 ON CONFLICT(media_type,tmdb_id) DO UPDATE SET version=j.version+1`, day, typ, through, closed, ids)
	return postgres.Wrap("queue metadata changes", err)
}

func (s *Store) QueueAIOInventory(ctx context.Context, typ string, ids []string, date string) error {
	tx, err := s.workerPool().Begin(ctx)
	if err != nil {
		return err
	}
	defer postgres.Rollback(tx)
	if _, err = tx.Exec(ctx, `INSERT INTO aiosources.aio_inventory(media_type,tmdb_id,export_date) SELECT $1,id,$3 FROM(SELECT DISTINCT unnest($2::text[]) id) i ON CONFLICT(media_type,tmdb_id) DO UPDATE SET export_date=EXCLUDED.export_date WHERE aiosources.aio_inventory.export_date IS DISTINCT FROM EXCLUDED.export_date`, typ, ids, date); err != nil {
		return postgres.Wrap("store inventory", err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO aiosources.aio_metadata_jobs(media_type,tmdb_id) SELECT $1,id FROM(SELECT DISTINCT unnest($2::text[]) id) i WHERE NOT EXISTS(SELECT 1 FROM aiosources.aio_works w WHERE w.media_type=$1 AND w.tmdb_id=i.id) ON CONFLICT DO NOTHING`, typ, ids); err != nil {
		return postgres.Wrap("queue inventory", err)
	}
	return postgres.Wrap("commit inventory page", tx.Commit(ctx))
}
func (s *Store) ReconcileAIOInventory(ctx context.Context, date string) error {
	for {
		// An export is a dated snapshot, not the current catalog. Keep works
		// refreshed since its UTC day began; a subsequent export can reconcile them.
		rows, err := s.workerPool().Query(ctx, `SELECT media_type,tmdb_id FROM aiosources.aio_works w WHERE w.media_type IN ('movie','tv') AND w.updated_at < ($1::text::date::timestamp AT TIME ZONE 'UTC') AND NOT EXISTS(SELECT 1 FROM aiosources.aio_inventory i WHERE i.media_type=w.media_type AND i.tmdb_id=w.tmdb_id AND i.export_date=$1) LIMIT 100`, date)
		if err != nil {
			return postgres.Wrap("reconcile metadata inventory", err)
		}
		jobs := []AIOJob{}
		for rows.Next() {
			var j AIOJob
			if err = rows.Scan(&j.Type, &j.ID); err != nil {
				rows.Close()
				return err
			}
			jobs = append(jobs, j)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if len(jobs) == 0 {
			break
		}
		for _, j := range jobs {
			if err = s.DeleteAIOWork(ctx, j.Type, j.ID); err != nil {
				return err
			}
		}
	}
	_, err := s.workerPool().Exec(ctx, `DELETE FROM aiosources.aio_inventory WHERE export_date<>$1`, date)
	return postgres.Wrap("finish inventory reconciliation", err)
}

type AIOJob struct {
	Type, ID string
	Version  int64
	Attempts int
}

func (s *Store) AIOMetadataJobs(ctx context.Context) ([]AIOJob, error) {
	limit, err := s.RuntimeValue(ctx, "metadata", "queue_batch")
	if err != nil {
		return nil, err
	}
	rows, err := s.workerPool().Query(ctx, `SELECT media_type,tmdb_id,version,attempts FROM aiosources.aio_metadata_jobs WHERE next_attempt<=now() ORDER BY next_attempt,media_type,tmdb_id LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AIOJob{}
	for rows.Next() {
		var v AIOJob
		if err := rows.Scan(&v.Type, &v.ID, &v.Version, &v.Attempts); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (s *Store) FinishAIOMetadata(ctx context.Context, j AIOJob, success bool) error {
	var err error
	if success {
		_, err = s.workerPool().Exec(ctx, `DELETE FROM aiosources.aio_metadata_jobs WHERE media_type=$1 AND tmdb_id=$2 AND version=$3`, j.Type, j.ID, j.Version)
	} else {
		policy, e := s.RuntimeValues(ctx, "metadata_retries")
		if e != nil {
			return e
		}
		_, err = s.workerPool().Exec(ctx, `UPDATE aiosources.aio_metadata_jobs SET attempts=attempts+1,next_attempt=now()+make_interval(secs=>LEAST($5::int,$4::int*power(2,LEAST(attempts,20)))::int) WHERE media_type=$1 AND tmdb_id=$2 AND version=$3`, j.Type, j.ID, j.Version, policy["detail_retry_seconds"], policy["detail_retry_max_seconds"])
	}
	return postgres.Wrap("finish metadata job", err)
}
func (s *Store) DeleteAIOWork(ctx context.Context, typ, id string) error {
	return s.deleteAIOWork(ctx, typ, id, nil)
}

// A confirmed deletion and its versioned acknowledgement publish together.
// A later change notification must remain queued even if an older GET was 404.
func (s *Store) DeleteAIOMetadataJob(ctx context.Context, job AIOJob) error {
	return s.deleteAIOWork(ctx, job.Type, job.ID, &job)
}

func (s *Store) deleteAIOWork(ctx context.Context, typ, id string, job *AIOJob) error {
	tx, err := s.workerPool().Begin(ctx)
	if err != nil {
		return err
	}
	defer postgres.Rollback(tx)
	if _, err = tx.Exec(ctx, `SELECT metadata_generation FROM aiosources.aio_state FOR UPDATE`); err != nil {
		return postgres.Wrap("lock metadata removal", err)
	}
	var workID int64
	if err = tx.QueryRow(ctx, `SELECT id FROM aiosources.aio_works WHERE media_type=$1 AND tmdb_id=$2 FOR UPDATE`, typ, id).Scan(&workID); errors.Is(err, pgx.ErrNoRows) {
		if job == nil {
			return nil
		}
		if err = finishAIOJobs(ctx, tx, []AIOJob{*job}); err != nil {
			return err
		}
		return postgres.Wrap("acknowledge missing metadata", tx.Commit(ctx))
	} else if err != nil {
		return postgres.Wrap("lock removed metadata", err)
	}
	var aliases []string
	if err = tx.QueryRow(ctx, `SELECT ARRAY(SELECT normalized FROM aiosources.aio_titles WHERE work_id=$1)`, workID).Scan(&aliases); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE aiosources.aio_state SET metadata_generation=metadata_generation+1`); err != nil {
		return err
	}
	if err = queueAIOAliases(ctx, tx, workID, aliases); err != nil {
		return err
	}
	if err = lockCatalogEntityWrites(ctx, tx); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM aiosources.aio_works WHERE id=$1`, workID); err != nil {
		return postgres.Wrap("remove deleted metadata", err)
	}
	if job != nil {
		if err = finishAIOJobs(ctx, tx, []AIOJob{*job}); err != nil {
			return err
		}
	}
	return postgres.Wrap("publish metadata removal", tx.Commit(ctx))
}
func (s *Store) AIOInventoryDate(ctx context.Context, date string) error {
	_, err := s.workerPool().Exec(ctx, `UPDATE aiosources.aio_state SET inventory_date=$1`, date)
	return postgres.Wrap("save inventory checkpoint", err)
}
func (s *Store) AIOChangesThrough(ctx context.Context, at time.Time) error {
	// An older day can be retired once the discovery checkpoint has passed it.
	_, err := s.workerPool().Exec(ctx, `WITH checkpoint AS (
 UPDATE aiosources.aio_state SET changes_through=$1 RETURNING changes_through
)
 DELETE FROM aiosources.aio_metadata_changes c USING checkpoint
 WHERE c.change_date<(checkpoint.changes_through AT TIME ZONE 'UTC')::date`, at)
	return postgres.Wrap("save change checkpoint", err)
}
func (s *Store) AIORequestedSeasons(ctx context.Context, tmdb, imdb, tvdb string) ([]int, error) {
	rows, err := s.workerPool().Query(ctx, `SELECT season FROM aiosources.aio_season_requests WHERE tmdb_id=$1
UNION SELECT DISTINCT COALESCE(fields->>'season',(regexp_match(fields->>'title','[sS]([0-9]{1,3})[eE]'))[1])::int
FROM aiosources.torrents
WHERE COALESCE(fields->>'season',(regexp_match(fields->>'title','[sS]([0-9]{1,3})[eE]'))[1]) ~ '^[0-9]{1,3}$'
AND (($1<>'' AND (fields->>'tmdb_id') IS NOT NULL AND fields->>'tmdb_id'=$1)
 OR ($2<>'' AND (fields->>'imdb_id') IS NOT NULL AND regexp_replace(fields->>'imdb_id','^tt','','i')=regexp_replace($2,'^tt',''))
 OR ($3<>'' AND (fields->>'tvdb_id') IS NOT NULL AND fields->>'tvdb_id'=$3)) ORDER BY 1`, tmdb, imdb, tvdb)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int{}
	for rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
func (s *Store) RequestAIOSeason(ctx context.Context, tmdb string, season int) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer postgres.Rollback(tx)
	tag, err := tx.Exec(ctx, `INSERT INTO aiosources.aio_season_requests(tmdb_id,season) VALUES($1,$2) ON CONFLICT DO NOTHING`, tmdb, season)
	if err != nil {
		return err
	}
	if tag.RowsAffected() > 0 {
		if _, err = tx.Exec(ctx, `INSERT INTO aiosources.aio_metadata_jobs(media_type,tmdb_id) VALUES('tv',$1) ON CONFLICT(media_type,tmdb_id) DO UPDATE SET version=aiosources.aio_metadata_jobs.version+1,next_attempt=now()`, tmdb); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
