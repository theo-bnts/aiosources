package store

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/music"
	"github.com/theo-bnts/aiosources/internal/store/internal/metadata"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func matchedMusicKind(record model.AIORecord, work *model.AIOWork) string {
	if work != nil && work.Type != "music" {
		return ""
	}
	kind := music.ParseRecord(record).Kind
	if kind == "" && work != nil && work.Type == "music" {
		return "music"
	}
	return kind
}

// Music candidate discovery prioritizes verified identifiers (MBID, Discogs ID,
// Wikidata ID, Barcode, CatalogNumber) before title/alias lookups, keeping
// queries fast even with millions of release groups.
const musicCandidateIDsSQL = `WITH candidate_ids AS (
 SELECT id FROM aiosources.aio_works WHERE $1<>'' AND media_type='music' AND musicbrainz_id<>'' AND musicbrainz_id=aiosources.mb_resolve_rg($1)
 UNION SELECT w.id FROM aiosources.mb_releases r JOIN aiosources.mb_release_groups rg ON rg.id=r.release_group_id JOIN aiosources.aio_works w ON w.media_type='music' AND w.musicbrainz_id<>'' AND w.musicbrainz_id=rg.gid
  WHERE $1<>'' AND (r.gid=$1 OR r.id IN (SELECT target_id FROM aiosources.mb_redirects WHERE entity='release' AND source_gid=$1))
 UNION SELECT w.id FROM aiosources.mb_urls u JOIN aiosources.mb_entity_urls eu ON eu.url_id=u.id
  LEFT JOIN aiosources.mb_releases r ON eu.entity='release' AND r.id=eu.entity_id
  JOIN aiosources.mb_release_groups rg ON rg.id=CASE WHEN eu.entity='release_group' THEN eu.entity_id ELSE r.release_group_id END
  JOIN aiosources.aio_works w ON w.media_type='music' AND w.musicbrainz_id<>'' AND w.musicbrainz_id=rg.gid
  WHERE $2<>'' AND u.discogs_id<>'' AND ((u.discogs_id=split_part($2,':',2) AND split_part($2,':',2)<>'' AND u.discogs_kind=split_part($2,':',1)) OR u.discogs_id=$2)
 UNION SELECT w.id FROM aiosources.mb_urls u JOIN aiosources.mb_entity_urls eu ON eu.url_id=u.id AND eu.entity='release_group'
  JOIN aiosources.mb_release_groups rg ON rg.id=eu.entity_id
  JOIN aiosources.aio_works w ON w.media_type='music' AND w.musicbrainz_id<>'' AND w.musicbrainz_id=rg.gid
  WHERE $3<>'' AND u.wikidata_id<>'' AND u.wikidata_id=$3
 UNION SELECT w.id FROM aiosources.mb_releases r JOIN aiosources.mb_release_groups rg ON rg.id=r.release_group_id JOIN aiosources.aio_works w ON w.media_type='music' AND w.musicbrainz_id<>'' AND w.musicbrainz_id=rg.gid
  WHERE $4<>'' AND r.barcode<>'' AND r.barcode=$4
 UNION SELECT w.id FROM aiosources.mb_release_labels rl JOIN aiosources.mb_releases r ON r.id=rl.release_id JOIN aiosources.mb_release_groups rg ON rg.id=r.release_group_id JOIN aiosources.aio_works w ON w.media_type='music' AND w.musicbrainz_id<>'' AND w.musicbrainz_id=rg.gid
  WHERE $5<>'' AND rl.catalog_normalized<>'' AND rl.catalog_normalized=$5
)
SELECT ` + metadata.WorkColumns + ` FROM candidate_ids c
CROSS JOIN LATERAL (SELECT * FROM aiosources.aio_works WHERE id=c.id OFFSET 0) w
WHERE w.media_type='music' AND NOT w.adult
ORDER BY w.id LIMIT 101`

// Thousands of artists share titles such as "Live" or "Greatest Hits". The
// artists of every titled album are compared before any limit applies.
const musicTitledSQL = `WITH candidate_ids AS (
 SELECT id FROM aiosources.aio_works WHERE media_type='music' AND music_normalized<>'' AND (
  music_normalized=ANY($2::text[]) OR (NOT $3::boolean AND $1<>'' AND music_normalized % $1)
 )
 UNION SELECT t.work_id FROM aiosources.aio_titles t JOIN aiosources.aio_works w ON w.id=t.work_id
  WHERE w.media_type='music' AND (
   t.normalized=ANY($2::text[]) OR (NOT $3::boolean AND $1<>'' AND t.normalized % $1)
  )
)
SELECT w.id,COALESCE(w.music_data->>'artist_credit',''),COALESCE(w.music_data->'artists','[]'),COALESCE(w.music_data->'artist_aliases','[]') FROM candidate_ids c
CROSS JOIN LATERAL (SELECT * FROM aiosources.aio_works WHERE id=c.id OFFSET 0) w
WHERE NOT w.adult AND ($4::int IS NULL OR $4=ANY(w.years))`

func searchMusicCandidates(ctx context.Context, tx pgx.Tx, f model.AIOCandidateFilter) ([]model.AIOWork, bool, error) {
	if f.MusicBrainz != "" || f.DiscogsID != "" || f.WikidataID != "" || f.Barcode != "" || f.CatalogNumber != "" {
		return readMusicCandidates(ctx, tx, musicCandidateIDsSQL, f.MusicBrainz, f.DiscogsID, f.WikidataID, f.Barcode, f.CatalogNumber)
	}
	rows, err := tx.Query(ctx, musicTitledSQL, f.Title, f.Titles, f.ExactOnly, f.Year)
	if err != nil {
		return nil, false, postgres.Wrap("find music titles", err)
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() && len(ids) <= aioCandidateLimit {
		var id int64
		var info model.MusicInformation
		if err = rows.Scan(&id, &info.ArtistCredit, &info.Artists, &info.ArtistAliases); err != nil {
			return nil, false, postgres.Wrap("read music title", err)
		}
		if len(f.MusicArtists) == 0 || slices.ContainsFunc(f.MusicArtists, func(artist string) bool { return music.IsCreditedTo(info, artist) }) {
			ids = append(ids, id)
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil || len(ids) == 0 {
		return nil, false, postgres.Wrap("find music titles", err)
	}
	return readMusicCandidates(ctx, tx, `SELECT `+metadata.WorkColumns+` FROM aiosources.aio_works w WHERE w.id=ANY($1::bigint[]) ORDER BY w.id`, ids)
}

func readMusicCandidates(ctx context.Context, tx pgx.Tx, sql string, args ...any) ([]model.AIOWork, bool, error) {
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, false, postgres.Wrap("find music candidates", err)
	}
	defer rows.Close()
	out := []model.AIOWork{}
	for rows.Next() {
		w, err := metadata.ScanWork(rows)
		if err != nil {
			return nil, false, postgres.Wrap("read music candidate", err)
		}
		out = append(out, w)
	}
	return out, len(out) > aioCandidateLimit, postgres.Wrap("find music candidates", rows.Err())
}
