package metadata

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/music"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

type projectedReleaseGroup struct {
	ID            int
	GID           string
	Name          string
	ArtistCredit  string
	Artists       []string
	ArtistAliases []string
	PrimaryType   string
	Secondary     []string
	Labels        []string
	CatalogNos    []string
	Barcodes      []string
	Formats       []string
	TrackCounts   []int
	DiscogsIDs    []string
	WikidataID    string
	Languages     []string
	Years         []int
	Titles        []string
	OfficialCount int
	HasCover      bool
	Reviewed      bool
}

const projectMusicChunkSQL = `
WITH chunk_releases AS MATERIALIZED (
 SELECT r.id, r.release_group_id, r.name, r.barcode, r.language_id, r.status
 FROM aiosources.mb_releases r
 WHERE r.release_group_id=ANY($2::int[])
)
SELECT rg.id, rg.gid, rg.name,
 COALESCE(ac.name,''),
 COALESCE(ARRAY(SELECT DISTINCT a.name FROM aiosources.mb_artist_credit_names acn JOIN aiosources.mb_artists a ON a.id=acn.artist_id WHERE acn.artist_credit=rg.artist_credit ORDER BY a.name),'{}'::text[]),
 COALESCE(ARRAY(SELECT DISTINCT al.name FROM aiosources.mb_artist_credit_names acn JOIN aiosources.mb_aliases al ON al.entity='artist' AND al.entity_id=acn.artist_id WHERE acn.artist_credit=rg.artist_credit ORDER BY al.name LIMIT 100),'{}'::text[]),
 COALESCE(lower(pt.name),''),
 COALESCE(ARRAY(SELECT DISTINCT lower(st.name) FROM aiosources.mb_release_group_secondary_types rgs JOIN aiosources.mb_lookups st ON st.kind='release_group_secondary_type' AND st.id=rgs.secondary_type_id WHERE rgs.release_group_id=rg.id ORDER BY lower(st.name)),'{}'::text[]),
 COALESCE(ARRAY(SELECT DISTINCT l.name FROM chunk_releases r JOIN aiosources.mb_release_labels rl ON rl.release_id=r.id JOIN aiosources.mb_labels l ON l.id=rl.label_id WHERE r.release_group_id=rg.id ORDER BY l.name LIMIT 40),'{}'::text[]),
 COALESCE(ARRAY(SELECT DISTINCT rl.catalog_number FROM chunk_releases r JOIN aiosources.mb_release_labels rl ON rl.release_id=r.id WHERE r.release_group_id=rg.id AND rl.catalog_number<>'' ORDER BY rl.catalog_number LIMIT 60),'{}'::text[]),
 COALESCE(ARRAY(SELECT DISTINCT r.barcode FROM chunk_releases r WHERE r.release_group_id=rg.id AND r.barcode<>'' ORDER BY r.barcode LIMIT 60),'{}'::text[]),
 COALESCE(ARRAY(SELECT DISTINCT mf.name FROM chunk_releases r JOIN aiosources.mb_mediums m ON m.release_id=r.id JOIN aiosources.mb_lookups mf ON mf.kind='medium_format' AND mf.id=m.format_id WHERE r.release_group_id=rg.id ORDER BY mf.name LIMIT 20),'{}'::text[]),
 COALESCE(ARRAY(SELECT DISTINCT m.track_count FROM chunk_releases r JOIN aiosources.mb_mediums m ON m.release_id=r.id WHERE r.release_group_id=rg.id AND m.track_count>0 ORDER BY m.track_count LIMIT 20),'{}'::int[]),
 COALESCE(ARRAY(SELECT DISTINCT discogs FROM (
  SELECT u.discogs_kind||':'||u.discogs_id AS discogs FROM aiosources.mb_entity_urls eu JOIN aiosources.mb_urls u ON u.id=eu.url_id
   WHERE eu.entity='release_group' AND eu.entity_id=rg.id AND u.discogs_id<>''
  UNION ALL
  SELECT u.discogs_kind||':'||u.discogs_id AS discogs FROM chunk_releases r JOIN aiosources.mb_entity_urls eu ON eu.entity='release' AND eu.entity_id=r.id JOIN aiosources.mb_urls u ON u.id=eu.url_id
   WHERE r.release_group_id=rg.id AND u.discogs_id<>''
 ) d ORDER BY 1 LIMIT 30),'{}'::text[]),
 COALESCE((SELECT u.wikidata_id FROM aiosources.mb_entity_urls eu JOIN aiosources.mb_urls u ON u.id=eu.url_id WHERE eu.entity='release_group' AND eu.entity_id=rg.id AND u.wikidata_id<>'' ORDER BY u.id LIMIT 1),''),
 COALESCE(ARRAY(SELECT DISTINCT lang.name FROM chunk_releases r JOIN aiosources.mb_lookups lang ON lang.kind='language' AND lang.id=r.language_id WHERE r.release_group_id=rg.id ORDER BY lang.name LIMIT 20),'{}'::text[]),
 COALESCE(ARRAY(SELECT DISTINCT ry.year FROM chunk_releases r JOIN aiosources.mb_release_years ry ON ry.release_id=r.id WHERE r.release_group_id=rg.id ORDER BY ry.year),'{}'::int[]),
 COALESCE(ARRAY(SELECT DISTINCT title FROM (
  SELECT rg.name AS title
  UNION ALL SELECT name FROM aiosources.mb_aliases WHERE entity='release_group' AND entity_id=rg.id
  UNION ALL SELECT name FROM chunk_releases WHERE release_group_id=rg.id
  UNION ALL SELECT al.name FROM chunk_releases r JOIN aiosources.mb_aliases al ON al.entity='release' AND al.entity_id=r.id WHERE r.release_group_id=rg.id
 ) t WHERE title<>'' ORDER BY title LIMIT 100),'{}'::text[]),
 (SELECT count(*) FROM chunk_releases r LEFT JOIN aiosources.mb_lookups rs ON rs.kind='release_status' AND rs.id=r.status WHERE r.release_group_id=rg.id AND lower(COALESCE(rs.name,''))='official')::int,
 ($1::boolean AND (
  EXISTS(SELECT 1 FROM aiosources.mb_rg_cover_art c JOIN aiosources.mb_cover_art ca ON ca.release_id=c.release_id AND ca.is_front WHERE c.release_group_id=rg.id)
  OR EXISTS(SELECT 1 FROM chunk_releases r JOIN aiosources.mb_cover_art ca ON ca.release_id=r.id AND ca.is_front WHERE r.release_group_id=rg.id)
 )),
 EXISTS(SELECT 1 FROM aiosources.aio_match_reviews rev WHERE rev.active AND rev.media_type='music' AND rev.musicbrainz_id=rg.gid)
FROM aiosources.mb_release_groups rg
LEFT JOIN aiosources.mb_artist_credits ac ON ac.id=rg.artist_credit
LEFT JOIN aiosources.mb_lookups pt ON pt.kind='release_group_primary_type' AND pt.id=rg.primary_type
`

func (rg projectedReleaseGroup) eligible(sel music.ImportSelection) bool {
	if rg.Reviewed {
		return true
	}
	if sel.ExcludeSpoken {
		for _, sec := range rg.Secondary {
			if slices.Contains(music.SpokenSecondaryTypes, sec) {
				return false
			}
		}
	}
	if len(sel.Types) > 0 {
		pt := rg.PrimaryType
		if pt == "" {
			pt = "other"
		}
		if !slices.Contains(sel.Types, pt) {
			return false
		}
	}
	if sel.OfficialOnly && rg.OfficialCount == 0 {
		return false
	}
	if len(sel.Languages) > 0 {
		matchedLang := false
		for _, l := range rg.Languages {
			if slices.Contains(sel.Languages, l) {
				matchedLang = true
				break
			}
		}
		if !matchedLang {
			return false
		}
	}
	return true
}

func (rg projectedReleaseGroup) toWork() model.AIOWork {
	poster := ""
	if rg.HasCover {
		poster = rg.GID
	}
	years := rg.Years
	if years == nil {
		years = []int{}
	}
	return model.AIOWork{
		Type:         "music",
		MusicBrainz:  rg.GID,
		DisplayTitle: rg.Name,
		LocalizedTitles: map[string]string{
			"en": rg.Name,
		},
		LocalizedPosters: map[string]string{},
		PosterPath:       poster,
		Years:            years,
		Titles:           projectedCatalogTitles(rg.Name, rg.Titles),
		Music: model.MusicInformation{
			ArtistCredit:   rg.ArtistCredit,
			Artists:        rg.Artists,
			ArtistAliases:  rg.ArtistAliases,
			PrimaryType:    rg.PrimaryType,
			SecondaryTypes: rg.Secondary,
			Labels:         rg.Labels,
			CatalogNumbers: rg.CatalogNos,
			Barcodes:       rg.Barcodes,
			Formats:        rg.Formats,
			TrackCounts:    rg.TrackCounts,
			DiscogsIDs:     rg.DiscogsIDs,
			WikidataID:     rg.WikidataID,
			Languages:      rg.Languages,
			HasCover:       rg.HasCover,
		},
	}
}

func readProjectedMusicChunk(ctx context.Context, pool *pgxpool.Pool, includeCovers bool, rgIDs []int) ([]projectedReleaseGroup, error) {
	rows, err := pool.Query(ctx, projectMusicChunkSQL+` WHERE rg.id=ANY($2::int[]) ORDER BY rg.id`, includeCovers, rgIDs)
	if err != nil {
		return nil, postgres.Wrap("read music projection rows", err)
	}
	ordered := make([]projectedReleaseGroup, 0, len(rgIDs))
	for rows.Next() {
		var rg projectedReleaseGroup
		if err = rows.Scan(
			&rg.ID, &rg.GID, &rg.Name, &rg.ArtistCredit, &rg.Artists, &rg.ArtistAliases,
			&rg.PrimaryType, &rg.Secondary, &rg.Labels, &rg.CatalogNos, &rg.Barcodes,
			&rg.Formats, &rg.TrackCounts, &rg.DiscogsIDs, &rg.WikidataID, &rg.Languages,
			&rg.Years, &rg.Titles, &rg.OfficialCount, &rg.HasCover, &rg.Reviewed,
		); err != nil {
			rows.Close()
			return nil, err
		}
		ordered = append(ordered, rg)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	return ordered, nil
}

// ProjectMusicCatalog materializes the validated snapshot into searchable works,
// persisting project_after per 500-group chunk so interrupted projections resume.
func (s *Music) ProjectMusicCatalog(ctx context.Context, generation int64, sel music.ImportSelection, onChunk func(int64)) (worksCount, filteredCount, coversCount int64, err error) {
	var prunedGen int64
	var after int
	if err = s.worker.QueryRow(ctx, `SELECT pruned_generation,project_after FROM aiosources.mb_state WHERE singleton AND generation=$1`, generation).Scan(&prunedGen, &after); err != nil {
		return 0, 0, 0, postgres.Wrap("read music projection cursor", err)
	}
	if prunedGen != generation {
		if err = s.pruneMusicDumpRows(ctx, generation, sel.IncludeCovers); err != nil {
			return 0, 0, 0, err
		}
		if _, err = s.worker.Exec(ctx, `UPDATE aiosources.mb_state SET pruned_generation=$1 WHERE singleton AND generation=$1`, generation); err != nil {
			return 0, 0, 0, postgres.Wrap("save music prune checkpoint", err)
		}
	}

	for {
		if err := ctx.Err(); err != nil {
			return worksCount, filteredCount, coversCount, err
		}
		rows, err := s.worker.Query(ctx, `SELECT id FROM aiosources.mb_release_groups WHERE id>$1 ORDER BY id LIMIT 500`, after)
		if err != nil {
			return worksCount, filteredCount, coversCount, postgres.Wrap("scan music release groups", err)
		}
		chunk := make([]int, 0, 500)
		for rows.Next() {
			var id int
			if err = rows.Scan(&id); err != nil {
				rows.Close()
				return worksCount, filteredCount, coversCount, err
			}
			chunk = append(chunk, id)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return worksCount, filteredCount, coversCount, err
		}
		if len(chunk) == 0 {
			break
		}
		// Read and assemble the projection chunk before acquiring aio_state FOR UPDATE
		// so heavy staging joins never block matching or other metadata writers.
		ordered, err := readProjectedMusicChunk(ctx, s.worker, sel.IncludeCovers, chunk)
		if err != nil {
			return worksCount, filteredCount, coversCount, err
		}
		tx, err := s.worker.Begin(ctx)
		if err != nil {
			return worksCount, filteredCount, coversCount, err
		}
		w, f, c, _, _, err := writeProjectedMusicTx(ctx, tx, generation, sel, ordered, false)
		if err != nil {
			postgres.Rollback(tx)
			return worksCount, filteredCount, coversCount, err
		}
		lastID := chunk[len(chunk)-1]
		tag, err := tx.Exec(ctx, `UPDATE aiosources.mb_state SET filtered=filtered+$1,project_after=$2 WHERE singleton AND generation=$3`, f, lastID, generation)
		if err != nil {
			postgres.Rollback(tx)
			return worksCount, filteredCount, coversCount, err
		}
		if tag.RowsAffected() != 1 {
			postgres.Rollback(tx)
			return worksCount, filteredCount, coversCount, model.ErrConflict
		}
		if err = tx.Commit(ctx); err != nil {
			return worksCount, filteredCount, coversCount, err
		}
		after = lastID
		worksCount += w
		filteredCount += f
		coversCount += c
		if onChunk != nil {
			onChunk(w)
		}
	}
	return worksCount, filteredCount, coversCount, nil
}

func writeProjectedMusicTx(ctx context.Context, tx pgx.Tx, generation int64, sel music.ImportSelection, ordered []projectedReleaseGroup, removeExcluded bool) (worksCount, filteredCount, coversCount, worksDelta, coversDelta int64, err error) {
	works := make([]model.AIOWork, 0, len(ordered))
	gids := make([]string, 0, len(ordered))
	excludedGIDs := []string{}
	for _, rg := range ordered {
		if !rg.eligible(sel) {
			filteredCount++
			excludedGIDs = append(excludedGIDs, rg.GID)
			continue
		}
		w := rg.toWork()
		works = append(works, w)
		gids = append(gids, w.MusicBrainz)
		worksCount++
		if rg.HasCover {
			coversCount++
		}
	}
	if len(works) == 0 && !(removeExcluded && len(excludedGIDs) > 0) {
		return worksCount, filteredCount, coversCount, 0, 0, nil
	}
	if _, err = tx.Exec(ctx, `SELECT metadata_generation FROM aiosources.aio_state FOR UPDATE`); err != nil {
		return 0, 0, 0, 0, 0, err
	}

	if len(works) > 0 {
		prevRows, err := tx.Query(ctx, `SELECT `+WorkColumns+` FROM aiosources.aio_works w WHERE media_type='music' AND musicbrainz_id<>'' AND musicbrainz_id=ANY($1::text[])`, gids)
		if err != nil {
			return 0, 0, 0, 0, 0, err
		}
		previous := map[string]model.AIOWork{}
		for prevRows.Next() {
			w, e := ScanWork(prevRows)
			if e != nil {
				prevRows.Close()
				return 0, 0, 0, 0, 0, e
			}
			previous[w.MusicBrainz] = w
		}
		err = prevRows.Err()
		prevRows.Close()
		if err != nil {
			return 0, 0, 0, 0, 0, err
		}

		changed := []string{}
		aliases := []string{}
		worksByGID := make(map[string]model.AIOWork, len(works))
		for _, w := range works {
			worksByGID[w.MusicBrainz] = w
			old, exists := previous[w.MusicBrainz]
			if !exists {
				worksDelta++
				if w.PosterPath != "" {
					coversDelta++
				}
			} else {
				if old.PosterPath == "" && w.PosterPath != "" {
					coversDelta++
				} else if old.PosterPath != "" && w.PosterPath == "" {
					coversDelta--
				}
			}
			if !exists || musicSignature(old) != musicSignature(w) {
				changed = append(changed, w.MusicBrainz)
				aliases = appendNormalizedAliases(aliases, old.Titles, w.Titles)
			}
		}

		type workRow struct {
			MusicBrainz     string                 `json:"musicbrainz"`
			DisplayTitle    string                 `json:"display_title"`
			Normalized      string                 `json:"normalized"`
			LocalizedTitles map[string]string      `json:"localized_titles"`
			PosterPath      string                 `json:"poster_path"`
			Years           []int                  `json:"years"`
			Music           model.MusicInformation `json:"music"`
		}
		payload := make([]workRow, len(works))
		for i, w := range works {
			payload[i] = workRow{
				MusicBrainz:     w.MusicBrainz,
				DisplayTitle:    w.DisplayTitle,
				Normalized:      model.NormalizeTitle(w.DisplayTitle),
				LocalizedTitles: w.LocalizedTitles,
				PosterPath:      w.PosterPath,
				Years:           w.Years,
				Music:           w.Music,
			}
		}
		body, err := json.Marshal(payload)
		if err != nil {
			return 0, 0, 0, 0, 0, err
		}
		retRows, err := tx.Query(ctx, `INSERT INTO aiosources.aio_works(media_type,musicbrainz_id,display_title,music_normalized,localized_titles,localized_posters,poster_path,years,music_data,mb_generation)
 SELECT 'music',musicbrainz,display_title,normalized,localized_titles,'{}'::jsonb,COALESCE(poster_path,''),years,COALESCE(music,'{}'::jsonb),$2
 FROM jsonb_to_recordset($1::jsonb) AS i(musicbrainz text,display_title text,normalized text,localized_titles jsonb,poster_path text,years int[],music jsonb) ORDER BY musicbrainz
 ON CONFLICT(musicbrainz_id) WHERE musicbrainz_id<>'' DO UPDATE SET
  display_title=EXCLUDED.display_title,music_normalized=EXCLUDED.music_normalized,localized_titles=EXCLUDED.localized_titles,
  poster_path=EXCLUDED.poster_path,years=EXCLUDED.years,music_data=EXCLUDED.music_data,mb_generation=EXCLUDED.mb_generation,
  revision=aiosources.aio_works.revision+CASE WHEN EXCLUDED.musicbrainz_id=ANY($3::text[]) THEN 1 ELSE 0 END,updated_at=now()
 RETURNING id,musicbrainz_id`, body, generation, changed)
		if err != nil {
			return 0, 0, 0, 0, 0, postgres.Wrap("publish music information", err)
		}
		byGID := map[string]int64{}
		for retRows.Next() {
			var id int64
			var gid string
			if err = retRows.Scan(&id, &gid); err != nil {
				retRows.Close()
				return 0, 0, 0, 0, 0, err
			}
			byGID[gid] = id
		}
		err = retRows.Err()
		retRows.Close()
		if err != nil {
			return 0, 0, 0, 0, 0, err
		}
		if len(changed) > 0 {
			changedIDs := make([]int64, 0, len(changed))
			titleRows := []catalogTitleRow{}
			for _, gid := range changed {
				wid := byGID[gid]
				changedIDs = append(changedIDs, wid)
				w := worksByGID[gid]
				for _, t := range w.Titles {
					titleRows = append(titleRows, catalogTitleRow{WorkID: wid, Title: t, Normalized: model.NormalizeTitle(t)})
				}
			}
			if err = replaceChangedCatalogTitles(ctx, tx, musicProjectionTarget, changedIDs, changed, aliases, titleRows); err != nil {
				return 0, 0, 0, 0, 0, err
			}
		}
	}

	if removeExcluded && len(excludedGIDs) > 0 {
		delWorks, delCovers, err := deleteMusicWorksByGIDs(ctx, tx, excludedGIDs)
		if err != nil {
			return 0, 0, 0, 0, 0, err
		}
		worksDelta -= delWorks
		coversDelta -= delCovers
	}
	return worksCount, filteredCount, coversCount, worksDelta, coversDelta, nil
}

// MusicBrainz leaves a redirect behind every merged release group.
var moveMergedMusicAlertsSQL = moveReleaseAlertsSQL(`SELECT old.id AS old_id,kept.id AS new_id
 FROM aiosources.aio_works old JOIN aiosources.mb_redirects r ON r.entity='release_group' AND r.source_gid=old.musicbrainz_id
 JOIN aiosources.mb_release_groups g ON g.id=r.target_id
 JOIN aiosources.aio_works kept ON kept.media_type='music' AND kept.musicbrainz_id<>'' AND kept.musicbrainz_id=g.gid AND kept.id<>old.id
 WHERE old.media_type='music' AND old.musicbrainz_id<>'' AND old.id IN (SELECT work_id FROM aiosources.release_alerts)`)

// deleteMusicWorksByGIDs retires music works inside a transaction that already
// holds aio_state FOR UPDATE.
func deleteMusicWorksByGIDs(ctx context.Context, tx pgx.Tx, gids []string) (worksDeleted, coversDeleted int64, err error) {
	rows, err := tx.Query(ctx, `SELECT id,poster_path<>'' FROM aiosources.aio_works WHERE media_type='music' AND musicbrainz_id<>'' AND musicbrainz_id=ANY($1::text[])`, gids)
	if err != nil {
		return 0, 0, err
	}
	var delIDs []int64
	for rows.Next() {
		var id int64
		var hasCover bool
		if err = rows.Scan(&id, &hasCover); err != nil {
			rows.Close()
			return 0, 0, err
		}
		delIDs = append(delIDs, id)
		if hasCover {
			coversDeleted++
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil || len(delIDs) == 0 {
		return 0, 0, err
	}
	if err = queueAliases(ctx, tx, delIDs, nil); err != nil {
		return 0, 0, err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM aiosources.aio_works WHERE id=ANY($1::bigint[])`, delIDs); err != nil {
		return 0, 0, err
	}
	if _, err = tx.Exec(ctx, `UPDATE aiosources.aio_state SET metadata_generation=metadata_generation+1`); err != nil {
		return 0, 0, err
	}
	return int64(len(delIDs)), coversDeleted, nil
}

func musicSignature(w model.AIOWork) string {
	return catalogWorkSignature(w, w.DisplayTitle, model.MusicInformation{
		ArtistCredit: w.Music.ArtistCredit, Artists: w.Music.Artists, ArtistAliases: w.Music.ArtistAliases,
		PrimaryType: w.Music.PrimaryType, SecondaryTypes: w.Music.SecondaryTypes, TrackCounts: w.Music.TrackCounts,
		CatalogNumbers: w.Music.CatalogNumbers, Barcodes: w.Music.Barcodes, DiscogsIDs: w.Music.DiscogsIDs, WikidataID: w.Music.WikidataID,
	})
}
