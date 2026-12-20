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
 SELECT id FROM aiosources.aio_works WHERE $2<>'' AND media_type='music' AND musicbrainz_id<>'' AND musicbrainz_id=aiosources.mb_resolve_rg($2)
 UNION SELECT w.id FROM aiosources.mb_releases r JOIN aiosources.mb_release_groups rg ON rg.id=r.release_group_id JOIN aiosources.aio_works w ON w.media_type='music' AND w.musicbrainz_id<>'' AND w.musicbrainz_id=rg.gid
  WHERE $2<>'' AND (r.gid=$2 OR r.id IN (SELECT target_id FROM aiosources.mb_redirects WHERE entity='release' AND source_gid=$2))
 UNION SELECT w.id FROM aiosources.mb_urls u JOIN aiosources.mb_entity_urls eu ON eu.url_id=u.id
  LEFT JOIN aiosources.mb_releases r ON eu.entity='release' AND r.id=eu.entity_id
  JOIN aiosources.mb_release_groups rg ON rg.id=CASE WHEN eu.entity='release_group' THEN eu.entity_id ELSE r.release_group_id END
  JOIN aiosources.aio_works w ON w.media_type='music' AND w.musicbrainz_id<>'' AND w.musicbrainz_id=rg.gid
  WHERE $3<>'' AND u.discogs_id<>'' AND ((u.discogs_id=split_part($3,':',2) AND split_part($3,':',2)<>'' AND u.discogs_kind=split_part($3,':',1)) OR u.discogs_id=$3)
 UNION SELECT w.id FROM aiosources.mb_urls u JOIN aiosources.mb_entity_urls eu ON eu.url_id=u.id AND eu.entity='release_group'
  JOIN aiosources.mb_release_groups rg ON rg.id=eu.entity_id
  JOIN aiosources.aio_works w ON w.media_type='music' AND w.musicbrainz_id<>'' AND w.musicbrainz_id=rg.gid
  WHERE $4<>'' AND u.wikidata_id<>'' AND u.wikidata_id=$4
 UNION SELECT w.id FROM aiosources.mb_releases r JOIN aiosources.mb_release_groups rg ON rg.id=r.release_group_id JOIN aiosources.aio_works w ON w.media_type='music' AND w.musicbrainz_id<>'' AND w.musicbrainz_id=rg.gid
  WHERE $5<>'' AND r.barcode<>'' AND r.barcode=$5
 UNION SELECT w.id FROM aiosources.mb_release_labels rl JOIN aiosources.mb_releases r ON r.id=rl.release_id JOIN aiosources.mb_release_groups rg ON rg.id=r.release_group_id JOIN aiosources.aio_works w ON w.media_type='music' AND w.musicbrainz_id<>'' AND w.musicbrainz_id=rg.gid
  WHERE $6<>'' AND rl.catalog_normalized<>'' AND rl.catalog_normalized=$6
 UNION SELECT id FROM aiosources.aio_works WHERE $2='' AND $3='' AND $4='' AND $5='' AND $6='' AND media_type='music' AND music_normalized<>'' AND (
  music_normalized=ANY($7::text[]) OR (NOT $8::boolean AND $1<>'' AND music_normalized % $1)
 )
 UNION SELECT t.work_id FROM aiosources.aio_titles t JOIN aiosources.aio_works w ON w.id=t.work_id
  WHERE $2='' AND $3='' AND $4='' AND $5='' AND $6='' AND w.media_type='music' AND (
   t.normalized=ANY($7::text[]) OR (NOT $8::boolean AND $1<>'' AND t.normalized % $1)
  )
)
SELECT ` + metadata.WorkColumns + ` FROM candidate_ids c
CROSS JOIN LATERAL (SELECT * FROM aiosources.aio_works WHERE id=c.id OFFSET 0) w
WHERE w.media_type='music' AND NOT w.adult AND ($9::int IS NULL OR $9=ANY(w.years))
ORDER BY w.id LIMIT 101`

func searchMusicCandidates(ctx context.Context, tx pgx.Tx, f model.AIOCandidateFilter) ([]model.AIOWork, bool, error) {
	titles := []string{}
	for _, t := range append(slices.Clone(f.Titles), f.Title) {
		n := model.NormalizeTitle(t)
		if n != "" && !slices.Contains(titles, n) {
			titles = append(titles, n)
		}
	}
	rows, err := tx.Query(ctx, musicCandidateIDsSQL, f.Title, f.MusicBrainz, f.DiscogsID, f.WikidataID, f.Barcode, f.CatalogNumber, titles, f.ExactOnly, f.Year)
	if err != nil {
		return nil, false, postgres.Wrap("find music candidates", err)
	}
	defer rows.Close()
	out := []model.AIOWork{}
	// SQL applies its limit before the Go artist check. Discarding rows here
	// must never make a truncated candidate set look complete.
	scanned := 0
	for rows.Next() {
		scanned++
		w, e := metadata.ScanWork(rows)
		if e != nil {
			return nil, false, postgres.Wrap("read music candidate", e)
		}
		if f.MusicArtist != "" {
			sig := music.ArtistSignature(f.MusicArtist)
			matched := music.ArtistSignature(w.Music.ArtistCredit) == sig
			if !matched {
				for _, a := range w.Music.Artists {
					if music.ArtistSignature(a) == sig {
						matched = true
						break
					}
				}
			}
			if !matched {
				for _, al := range w.Music.ArtistAliases {
					if music.ArtistSignature(al) == sig {
						matched = true
						break
					}
				}
			}
			if !matched && f.MusicBrainz == "" && f.DiscogsID == "" && f.WikidataID == "" && f.Barcode == "" && f.CatalogNumber == "" {
				continue
			}
		}
		w.Music.YearVerified = f.Year != nil && slices.Contains(w.Years, *f.Year)
		out = append(out, w)
	}
	return out, scanned > aioCandidateLimit, postgres.Wrap("find music candidates", rows.Err())
}
