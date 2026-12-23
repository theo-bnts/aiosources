package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func (s *Games) GameStatus(ctx context.Context) (model.GameStatus, error) {
	return s.gameStatus(ctx, s.pool)
}

func (s *Games) gameStatus(ctx context.Context, pool *pgxpool.Pool) (model.GameStatus, error) {
	var v model.GameStatus
	err := pool.QueryRow(ctx, `SELECT complete,works,main_games,dlc,expansions,processed,total,phase,
 after_id,generation,started_at,last_sync,changes_through,last_reconciliation,retry_at,provider_retry_at,error
 FROM aiosources.igdb_state WHERE singleton`).Scan(
		&v.Complete, &v.Works, &v.MainGames, &v.DLC, &v.Expansions, &v.Processed, &v.Total, &v.Phase,
		&v.After, &v.Generation, &v.StartedAt, &v.LastSync, &v.ChangesThrough, &v.LastReconciliation, &v.RetryAt, &v.ProviderRetryAt, &v.Error,
	)
	v.Pending = v.StartedAt != nil
	return v, postgres.Wrap("read game information status", err)
}

// BeginGameUpdate starts an update or resumes the unfinished one. A fixed time
// boundary and an ID cursor avoid both offset drift and a lossy timestamp-only
// checkpoint when several hundred games change in one second.
func (s *Games) BeginGameUpdate(ctx context.Context, reconcileDays int) (model.GameStatus, int, error) {
	var attempt int
	err := s.worker.QueryRow(ctx, `UPDATE aiosources.igdb_state SET
 phase=CASE WHEN started_at IS NOT NULL THEN phase WHEN NOT complete THEN 'initial' WHEN last_reconciliation IS NULL OR last_reconciliation<now()-make_interval(days=>$1) THEN 'reconciliation' ELSE 'changes' END,
 after_id=CASE WHEN started_at IS NULL THEN 0 ELSE after_id END,
 processed=CASE WHEN started_at IS NULL THEN 0 ELSE processed END,
 generation=generation+CASE WHEN started_at IS NULL THEN 1 ELSE 0 END,
 started_at=COALESCE(started_at,date_trunc('second',clock_timestamp()-interval '2 minutes')),
 error='',`+catalogAttemptSQL+`
 WHERE singleton RETURNING sync_failures`, reconcileDays).Scan(&attempt)
	if err != nil {
		return model.GameStatus{}, 0, postgres.Wrap("begin game information update", err)
	}
	state, err := s.gameStatus(ctx, s.worker)
	return state, attempt, err
}

// Work publication, affected identifications and the provider cursor commit
// together. Restarting never acknowledges data which did not reach PostgreSQL.
func (s *Games) PublishGames(ctx context.Context, state model.GameStatus, works []model.AIOWork, after int64) error {
	if len(works) == 0 || len(works) > 100 || after <= state.After || state.StartedAt == nil {
		return model.ErrInvalid
	}
	ids := make([]string, len(works))
	last := state.After
	for i := range works {
		w := &works[i]
		id, e := strconv.ParseInt(w.IGDB, 10, 53)
		if e != nil || strconv.FormatInt(id, 10) != w.IGDB || id <= last || id > after || w.Type != "game" || len(w.Titles) == 0 || len(w.Titles) > 200 {
			return model.ErrInvalid
		}
		last = id
		ids[i] = w.IGDB
		w.Titles = append(w.Titles, model.PlainTitles(w.Titles)...)
		if w.LocalizedTitles == nil {
			w.LocalizedTitles = map[string]string{"en": w.DisplayTitle}
		}
		if w.LocalizedPosters == nil {
			w.LocalizedPosters = map[string]string{}
		}
		if w.Years == nil {
			w.Years = []int{}
		}
	}
	if last != after {
		return model.ErrInvalid
	}
	tx, err := s.worker.Begin(ctx)
	if err != nil {
		return err
	}
	defer postgres.Rollback(tx)
	if _, err = tx.Exec(ctx, `SELECT metadata_generation FROM aiosources.aio_state FOR UPDATE`); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT `+WorkColumns+` FROM aiosources.aio_works w WHERE media_type='game' AND igdb_id<>'' AND igdb_id=ANY($1::text[])`, ids)
	if err != nil {
		return err
	}
	previous := map[string]model.AIOWork{}
	for rows.Next() {
		w, e := ScanWork(rows)
		if e != nil {
			rows.Close()
			return e
		}
		previous[w.IGDB] = w
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	changed := []string{}
	aliases := []string{}
	var addedKinds, removedKinds []string
	for _, w := range works {
		old, exists := previous[w.IGDB]
		if !exists || old.Game.Kind != w.Game.Kind {
			addedKinds = append(addedKinds, w.Game.Kind)
			if exists {
				removedKinds = append(removedKinds, old.Game.Kind)
			}
		}
		if !exists || gameSignature(old) != gameSignature(w) {
			changed = append(changed, w.IGDB)
			aliases = appendNormalizedAliases(aliases, old.Titles, w.Titles)
		}
	}
	body, err := json.Marshal(works)
	if err != nil {
		return model.ErrInvalid
	}
	rows, err = tx.Query(ctx, `INSERT INTO aiosources.aio_works(media_type,igdb_id,display_title,localized_titles,localized_posters,poster_path,years,game_data,igdb_generation)
 SELECT 'game',igdb,display_title,localized_titles,COALESCE(localized_posters,'{}'::jsonb),COALESCE(poster_path,''),years,COALESCE(game,'{}'::jsonb),$2
 FROM jsonb_to_recordset($1::jsonb) AS i(igdb text,display_title text,localized_titles jsonb,localized_posters jsonb,poster_path text,years int[],game jsonb) ORDER BY igdb
 ON CONFLICT(igdb_id) WHERE igdb_id<>'' DO UPDATE SET display_title=EXCLUDED.display_title,localized_titles=EXCLUDED.localized_titles,localized_posters=EXCLUDED.localized_posters,poster_path=EXCLUDED.poster_path,years=EXCLUDED.years,game_data=EXCLUDED.game_data,igdb_generation=EXCLUDED.igdb_generation,
 revision=aiosources.aio_works.revision+CASE WHEN EXCLUDED.igdb_id=ANY($3::text[]) THEN 1 ELSE 0 END,updated_at=now() RETURNING id,igdb_id`, body, state.Generation, changed)
	if err != nil {
		return postgres.Wrap("publish game information", err)
	}
	byID := map[string]int64{}
	for rows.Next() {
		var id int64
		var key string
		if err = rows.Scan(&id, &key); err != nil {
			rows.Close()
			return err
		}
		byID[key] = id
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if len(changed) > 0 {
		changedIDs := make([]int64, 0, len(changed))
		worksByIGDB := make(map[string]model.AIOWork, len(works))
		for _, w := range works {
			worksByIGDB[w.IGDB] = w
		}
		titleRows := []catalogTitleRow{}
		for _, key := range changed {
			id, ok := byID[key]
			if ok {
				changedIDs = append(changedIDs, id)
			}
			for _, title := range worksByIGDB[key].Titles {
				titleRows = append(titleRows, catalogTitleRow{WorkID: id, Title: title, Normalized: model.NormalizeTitle(title)})
			}
		}
		if err = replaceChangedCatalogTitles(ctx, tx, gameProjectionTarget, changedIDs, changed, aliases, titleRows); err != nil {
			return err
		}
	}
	tag, err := tx.Exec(ctx, `WITH kinds AS (
 SELECT lower(trim(kind)) AS kind, 1 AS delta FROM unnest($6::text[]) AS kind
 UNION ALL
 SELECT lower(trim(kind)), -1 FROM unnest($7::text[]) AS kind
), counts AS (`+gameKindTotals+`)
UPDATE aiosources.igdb_state s SET after_id=$1,processed=processed+$2,
 works=s.works+counts.works,main_games=s.main_games+counts.main_games,
 dlc=s.dlc+counts.dlc,expansions=s.expansions+counts.expansions,error='',retry_at=NULL
 FROM counts WHERE singleton AND generation=$3 AND after_id=$4 AND started_at=$5`,
		after, len(works), state.Generation, state.After, state.StartedAt, addedKinds, removedKinds)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return model.ErrConflict
	}
	return postgres.Wrap("commit game information checkpoint", tx.Commit(ctx))
}

func gameSignature(w model.AIOWork) string {
	return catalogWorkSignature(w, model.GameInformation{Platforms: w.Game.Platforms})
}

func (s *Games) CompleteGameUpdate(ctx context.Context, state model.GameStatus) error {
	if state.StartedAt == nil {
		return model.ErrInvalid
	}
	pool := s.worker
	if state.Phase != "changes" {
		var current int
		err := pool.QueryRow(ctx, `SELECT 1 FROM aiosources.igdb_state WHERE singleton AND generation=$1 AND after_id=$2 AND started_at=$3`, state.Generation, state.After, state.StartedAt).Scan(&current)
		if errors.Is(err, pgx.ErrNoRows) {
			return model.ErrConflict
		}
		if err != nil {
			return postgres.Wrap("verify game update state", err)
		}
		if err := pruneStaleCatalogWorks(ctx, pool, state.Generation, staleGameWorksSpec); err != nil {
			return err
		}
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer postgres.Rollback(tx)
	if _, err = tx.Exec(ctx, `SELECT metadata_generation FROM aiosources.aio_state FOR UPDATE`); err != nil {
		return err
	}
	// A one-time discovery also covers catalogs populated by an earlier
	// preview. It does not repeatedly queue unchanged records on every poll.
	backfill, err := tx.Exec(ctx, `INSERT INTO aiosources.settings(key,value) VALUES('igdb.matching.v2','1') ON CONFLICT DO NOTHING`)
	if err != nil {
		return err
	}
	if state.Phase == "initial" || backfill.RowsAffected() == 1 {
		if _, err = tx.Exec(ctx, `INSERT INTO aiosources.aio_match_queue(provider_id,source_id) SELECT t.provider_id,t.source_id FROM aiosources.torrents t WHERE lower(COALESCE(t.fields->>'media_type',t.fields->>'type','')) IN ('game','games','videogame','video game','video_game') OR t.fields ?| ARRAY['igdb','igdb_id'] OR t.fields->'external_ids' ?| ARRAY['igdb','igdb_id'] OR t.fields->'attributes' ?| ARRAY['igdb','igdbid','igdb_id'] OR COALESCE(t.fields->'categories',t.fields->'category','null')::text ~ '\m(1[0-9]{3}|4050)\M' OR concat_ws(' ',t.fields->>'category_name',t.fields->>'subcategory_name',t.fields->>'category',t.fields->>'categories',t.fields#>>'{attributes,category}',t.fields#>>'{attributes,categories}') ~* '(games?|jeux|consoles?)' OR t.fields->>'title' ~* '\m(PS[1-5]|PSP|PS[ ._-]?Vita|Nintendo[ ._-]?(Switch|3DS|DS)|N3DS|NDS|3DS|NSW|Win32|Win64|XBOX[ ._-]?(360|ONE))\M' OR t.fields->>'title' ~* '-GOG\M' ORDER BY t.provider_id,t.source_id ON CONFLICT(provider_id,source_id) DO UPDATE SET version=aiosources.aio_match_queue.version+1`); err != nil {
			return err
		}
	}
	tag, err := tx.Exec(ctx, `UPDATE aiosources.igdb_state SET complete=TRUE,works=(SELECT count(*) FROM aiosources.aio_works WHERE media_type='game' AND igdb_id<>''),last_sync=now(),changes_through=started_at,
 last_reconciliation=CASE WHEN phase<>'changes' THEN now() ELSE last_reconciliation END,started_at=NULL,after_id=0,`+catalogSettledSQL+`
 WHERE singleton AND generation=$1 AND after_id=$2 AND started_at=$3`, state.Generation, state.After, state.StartedAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return model.ErrConflict
	}
	return postgres.Wrap("finish game information update", tx.Commit(ctx))
}

func (s *Games) GameUpdateFailure(ctx context.Context, message string, retryAt time.Time, requested bool) error {
	_, err := s.worker.Exec(ctx, `UPDATE aiosources.igdb_state SET `+catalogFailureSQL+` WHERE singleton`, message, retryAt, requested)
	return postgres.Wrap("retain game information retry", err)
}

func (s *Games) SetGameTotal(ctx context.Context, total int64) error {
	_, err := s.worker.Exec(ctx, `UPDATE aiosources.igdb_state SET total=$1 WHERE singleton`, total)
	return err
}

func (s *Games) RecordGameInformationActivity(ctx context.Context, updateErr error, message string, processed int64) error {
	level, kind := "info", "igdb.sync_completed"
	if updateErr != nil {
		level, kind = failedInformationActivity("igdb", updateErr)
	} else {
		message = "Game information is up to date."
	}
	return s.recordInformationActivity(ctx, level, kind, message, "Game information update", "igdb", "record game information activity", processed)
}
