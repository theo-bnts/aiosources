package catalog

import (
	"fmt"
	"strings"

	"github.com/theo-bnts/aiosources/internal/music"
)

// Scope catalog music search to works present in the local source catalog,
// mirroring catalogBookScopeCTE so artist, alias and label substring filters
// never scan millions of unrelated MusicBrainz rows.
const catalogMusicScopeCTE = `catalog_music_works AS MATERIALIZED(
 SELECT w.id,w.musicbrainz_id FROM catalog_matched_works m JOIN aiosources.aio_works w ON w.id=m.id WHERE m.media_type='music' AND w.musicbrainz_id<>''),
catalog_music_rgs AS MATERIALIZED(
 SELECT w.id AS work_id,rg.id AS rg_id,rg.artist_credit FROM catalog_music_works w JOIN aiosources.mb_release_groups rg ON rg.gid=w.musicbrainz_id),
catalog_music_artists AS MATERIALIZED(
 SELECT DISTINCT rg.work_id,a.id AS artist_id,a.normalized FROM catalog_music_rgs rg JOIN aiosources.mb_artist_credit_names acn ON acn.artist_credit=rg.artist_credit JOIN aiosources.mb_artists a ON a.id=acn.artist_id WHERE a.normalized<>''),
catalog_music_aliases AS MATERIALIZED(
 SELECT DISTINCT ma.work_id,al.normalized FROM catalog_music_artists ma JOIN aiosources.mb_aliases al ON al.entity='artist' AND al.entity_id=ma.artist_id WHERE al.normalized<>''),
catalog_music_labels AS MATERIALIZED(
 SELECT DISTINCT rg.work_id,l.normalized FROM catalog_music_rgs rg JOIN aiosources.mb_releases r ON r.release_group_id=rg.rg_id JOIN aiosources.mb_release_labels rl ON rl.release_id=r.id JOIN aiosources.mb_labels l ON l.id=rl.label_id WHERE l.normalized<>'')`

// MusicIdentifiers are the forms of a query compared with stored identifiers.
type MusicIdentifiers struct {
	queryArg, catalogNumberArg, precision string
}

// BindMusicIdentifiers adds the query as a label would file its catalog number.
func BindMusicIdentifiers(queryArg, identity string, args []any) (MusicIdentifiers, []any) {
	args = append(args, music.CatalogNumber(identity))
	return MusicIdentifiers{queryArg: queryArg, catalogNumberArg: fmt.Sprintf("$%d", len(args)), precision: identifierPrecision(identity)}, args
}

func musicDiscogsPredicate(queryArg string) string {
	return `u.discogs_id<>'' AND ((u.discogs_id=split_part(` + queryArg + `,':',2) AND split_part(` + queryArg + `,':',2)<>'' AND u.discogs_kind=split_part(` + queryArg + `,':',1)) OR u.discogs_id=` + queryArg + `)`
}

func catalogMusicCandidates(ids MusicIdentifiers, normalizedArg, matching string) string {
	queryArg := ids.queryArg
	resolved := `(SELECT aiosources.mb_resolve_rg(` + queryArg + `))`
	return `
 UNION ALL SELECT id,9,1::real FROM catalog_music_works WHERE musicbrainz_id=` + resolved + `
 UNION ALL SELECT w.id,9,1::real FROM aiosources.mb_releases r JOIN aiosources.mb_release_groups rg ON rg.id=r.release_group_id JOIN catalog_music_works w ON w.musicbrainz_id=rg.gid WHERE r.gid=` + queryArg + ` OR (r.barcode<>'' AND r.barcode=` + queryArg + `)
 UNION ALL SELECT w.id,` + ids.precision + `,1::real FROM aiosources.mb_urls u JOIN aiosources.mb_entity_urls eu ON eu.url_id=u.id LEFT JOIN aiosources.mb_releases r ON eu.entity='release' AND r.id=eu.entity_id JOIN aiosources.mb_release_groups rg ON rg.id=CASE WHEN eu.entity='release_group' THEN eu.entity_id ELSE r.release_group_id END JOIN catalog_music_works w ON w.musicbrainz_id=rg.gid WHERE (u.wikidata_id<>'' AND u.wikidata_id=` + queryArg + `) OR (` + musicDiscogsPredicate(queryArg) + `)
 UNION ALL SELECT w.id,` + ids.precision + `,1::real FROM aiosources.mb_release_labels rl JOIN aiosources.mb_releases r ON r.id=rl.release_id JOIN aiosources.mb_release_groups rg ON rg.id=r.release_group_id JOIN catalog_music_works w ON w.musicbrainz_id=rg.gid WHERE rl.catalog_normalized<>'' AND rl.catalog_normalized=` + ids.catalogNumberArg + `
 UNION ALL SELECT work_id,CASE WHEN normalized=` + normalizedArg + ` THEN 5 ELSE 2 END,similarity(` + normalizedArg + `,normalized) FROM catalog_music_artists WHERE ` + matching + `
 UNION ALL SELECT work_id,CASE WHEN normalized=` + normalizedArg + ` THEN 4 ELSE 2 END,similarity(` + normalizedArg + `,normalized) FROM catalog_music_aliases WHERE ` + matching + `
 UNION ALL SELECT work_id,2,similarity(` + normalizedArg + `,normalized) FROM catalog_music_labels WHERE ` + matching
}

func musicIdentifierCatalogCandidates(ids MusicIdentifiers) string {
	queryArg := ids.queryArg
	resolved := `(SELECT aiosources.mb_resolve_rg(` + queryArg + `))`
	return `
 UNION ALL SELECT id,9,1::real FROM aiosources.aio_works WHERE media_type='music' AND musicbrainz_id<>'' AND musicbrainz_id=` + resolved + `
 UNION ALL SELECT w.id,9,1::real FROM aiosources.mb_releases r JOIN aiosources.mb_release_groups rg ON rg.id=r.release_group_id JOIN aiosources.aio_works w ON w.media_type='music' AND w.musicbrainz_id<>'' AND w.musicbrainz_id=rg.gid WHERE r.gid=` + queryArg + ` OR (r.barcode<>'' AND r.barcode=` + queryArg + `)
 UNION ALL SELECT w.id,` + ids.precision + `,1::real FROM aiosources.mb_urls u JOIN aiosources.mb_entity_urls eu ON eu.url_id=u.id LEFT JOIN aiosources.mb_releases r ON eu.entity='release' AND r.id=eu.entity_id JOIN aiosources.mb_release_groups rg ON rg.id=CASE WHEN eu.entity='release_group' THEN eu.entity_id ELSE r.release_group_id END JOIN aiosources.aio_works w ON w.media_type='music' AND w.musicbrainz_id<>'' AND w.musicbrainz_id=rg.gid WHERE (u.wikidata_id<>'' AND u.wikidata_id=` + queryArg + `) OR (` + musicDiscogsPredicate(queryArg) + `)
 UNION ALL SELECT w.id,` + ids.precision + `,1::real FROM aiosources.mb_release_labels rl JOIN aiosources.mb_releases r ON r.id=rl.release_id JOIN aiosources.mb_release_groups rg ON rg.id=r.release_group_id JOIN aiosources.aio_works w ON w.media_type='music' AND w.musicbrainz_id<>'' AND w.musicbrainz_id=rg.gid WHERE rl.catalog_normalized<>'' AND rl.catalog_normalized=` + ids.catalogNumberArg
}

// catalogMatchedMusicScopeCTE collects only locally matched music works via
// the tiny partial index aio_matches_music_work so artist/alias/label
// substring matching reads denormalized music_data JSONB directly instead of
// fanning out across millions of unmatched MusicBrainz rows on broad queries.
const catalogMatchedMusicScopeCTE = `catalog_matched_music AS (
 SELECT w.id,w.music_data
 FROM (SELECT DISTINCT work_id FROM aiosources.aio_matches WHERE status='matched' AND work_id IS NOT NULL AND music_kind<>'') mm
 JOIN aiosources.aio_works w ON w.id=mm.work_id
 WHERE w.media_type='music' AND NOT w.adult)`

// musicIndexedCatalogCandidates discovers matched music candidates by exact
// identifiers and exact B-tree MusicBrainz names plus denormalized music_data
// substring matching scoped strictly to locally matched music works.
// Normalization replaces punctuation with spaces, so each search word must
// already occur in the lowercase value. Test one word before running the
// regular expression, then verify every term on the same normalized name.
// Names outside ASCII can lose marks, so all of them are normalized.
func musicIndexedCatalogCandidates(ids MusicIdentifiers, normalizedArg, matching, wordPattern string) string {
	return musicIdentifierCatalogCandidates(ids) + `
 UNION ALL SELECT w.id,5,1::real FROM aiosources.mb_artists a JOIN aiosources.mb_artist_credit_names acn ON acn.artist_id=a.id JOIN aiosources.mb_release_groups rg ON rg.artist_credit=acn.artist_credit JOIN aiosources.aio_works w ON w.media_type='music' AND w.musicbrainz_id<>'' AND w.musicbrainz_id=rg.gid WHERE a.normalized<>'' AND a.normalized=` + normalizedArg + `
 UNION ALL SELECT w.id,4,1::real FROM aiosources.mb_aliases al JOIN aiosources.mb_artist_credit_names acn ON acn.artist_id=al.entity_id JOIN aiosources.mb_release_groups rg ON rg.artist_credit=acn.artist_credit JOIN aiosources.aio_works w ON w.media_type='music' AND w.musicbrainz_id<>'' AND w.musicbrainz_id=rg.gid WHERE al.entity='artist' AND al.normalized<>'' AND al.normalized=` + normalizedArg + `
 UNION ALL SELECT w.id,2,1::real FROM aiosources.mb_labels l JOIN aiosources.mb_release_labels rl ON rl.label_id=l.id AND rl.label_id>0 JOIN aiosources.mb_releases r ON r.id=rl.release_id JOIN aiosources.mb_release_groups rg ON rg.id=r.release_group_id JOIN aiosources.aio_works w ON w.media_type='music' AND w.musicbrainz_id<>'' AND w.musicbrainz_id=rg.gid WHERE l.normalized<>'' AND l.normalized=` + normalizedArg + `
 UNION ALL SELECT m.id,CASE WHEN n.normalized=` + normalizedArg + ` THEN term.precision ELSE 2 END,
  similarity(` + normalizedArg + `,n.normalized)
 FROM catalog_matched_music m
 CROSS JOIN LATERAL (
  SELECT value,5 AS precision FROM jsonb_array_elements_text(m.music_data->'artists')
  UNION ALL SELECT m.music_data->>'artist_credit',5
  UNION ALL SELECT value,4 FROM jsonb_array_elements_text(m.music_data->'artist_aliases')
  UNION ALL SELECT value,2 FROM jsonb_array_elements_text(m.music_data->'labels')
 ) term
 CROSS JOIN LATERAL (
  SELECT CASE WHEN octet_length(term.value)<>char_length(term.value) OR lower(term.value) LIKE ` + wordPattern + ` ESCAPE '\'
   THEN aiosources.music_term_norm(term.value) END AS normalized
 ) n
 WHERE n.normalized<>'' AND ` + strings.ReplaceAll(matching, "normalized ", "n.normalized ")
}

// MusicCatalogCandidates returns SQL UNION clauses for full-catalog review
// candidate discovery, using indexed lookups so searches never seq-scan
// millions of MusicBrainz artist, alias, label or URL rows.
func MusicCatalogCandidates(ids MusicIdentifiers, normalizedArg string) string {
	return musicIdentifierCatalogCandidates(ids) + `
 UNION ALL SELECT w.id,5,1::real FROM aiosources.mb_artists a JOIN aiosources.mb_artist_credit_names acn ON acn.artist_id=a.id JOIN aiosources.mb_release_groups rg ON rg.artist_credit=acn.artist_credit JOIN aiosources.aio_works w ON w.media_type='music' AND w.musicbrainz_id<>'' AND w.musicbrainz_id=rg.gid WHERE a.normalized<>'' AND a.normalized=` + normalizedArg + `
 UNION ALL SELECT w.id,4,1::real FROM aiosources.mb_aliases al JOIN aiosources.mb_artist_credit_names acn ON acn.artist_id=al.entity_id JOIN aiosources.mb_release_groups rg ON rg.artist_credit=acn.artist_credit JOIN aiosources.aio_works w ON w.media_type='music' AND w.musicbrainz_id<>'' AND w.musicbrainz_id=rg.gid WHERE al.entity='artist' AND al.normalized<>'' AND al.normalized=` + normalizedArg + `
 UNION ALL SELECT w.id,2,1::real FROM aiosources.mb_labels l JOIN aiosources.mb_release_labels rl ON rl.label_id=l.id AND rl.label_id>0 JOIN aiosources.mb_releases r ON r.id=rl.release_id JOIN aiosources.mb_release_groups rg ON rg.id=r.release_group_id JOIN aiosources.aio_works w ON w.media_type='music' AND w.musicbrainz_id<>'' AND w.musicbrainz_id=rg.gid WHERE l.normalized<>'' AND l.normalized=` + normalizedArg
}
