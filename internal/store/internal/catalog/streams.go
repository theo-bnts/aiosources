package catalog

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

// Apply only a review made against this exact published record. The file list
// remains the final authority for playback, even after correcting numbering.
func (s *Reader) applyAIOEpisodeReviews(ctx context.Context, records []model.AIORecord) error {
	if len(records) == 0 {
		return nil
	}
	providers, ids := []string{}, []string{}
	for _, record := range records {
		providers = append(providers, record.Provider)
		ids = append(ids, record.SourceID)
	}
	rows, err := s.pool.Query(ctx, `SELECT r.provider_id,r.source_id,t.fields_fingerprint,r.season,r.episode FROM aiosources.aio_match_reviews r JOIN aiosources.torrents t USING(provider_id,source_id)
 WHERE r.active AND r.override_episode AND r.evidence_fingerprint=md5(aiosources.aio_review_evidence(t.fields)::text) AND (r.provider_id,r.source_id) IN(SELECT * FROM unnest($1::text[],$2::text[]))`, providers, ids)
	if err != nil {
		return postgres.Wrap("read reviewed episode numbers", err)
	}
	defer rows.Close()
	for rows.Next() {
		var provider, id, fingerprint string
		var season, episode *int
		if err = rows.Scan(&provider, &id, &fingerprint, &season, &episode); err != nil {
			return postgres.Wrap("read reviewed episode numbers", err)
		}
		for i := range records {
			if records[i].Provider == provider && records[i].SourceID == id && records[i].Fingerprint == fingerprint {
				records[i].Season, records[i].Episode = season, episode
				records[i].ReviewedEpisode = true
			}
		}
	}
	return postgres.Wrap("apply reviewed episode numbers", rows.Err())
}

const aioOriginalLanguageExpr = `COALESCE((SELECT w.original_language FROM aiosources.aio_matches m JOIN aiosources.aio_works w ON w.id=m.work_id WHERE m.provider_id=t.provider_id AND m.source_id=t.source_id AND ` + PublishedMatch + `),'')`

func (s *Reader) AIOStreams(ctx context.Context, kind, id, mediaType string) ([]model.AIORecord, error) {
	// The identifier column is selected from a closed allowlist, never user SQL.
	column := map[string]string{"imdb": "imdb_id", "tmdb": "tmdb_id", "tvdb": "tvdb_id", "openlibrary": "openlibrary_id", "igdb": "igdb_id", "software": "software_key", "musicbrainz": "musicbrainz_id"}[kind]
	typ := "tv"
	if mediaType == "movie" || mediaType == "book" || mediaType == "game" || mediaType == "software" || mediaType == "music" {
		typ = mediaType
	}
	order := ` ORDER BY COALESCE(t.search_published_at,t.first_seen_at) DESC,t.provider_id,t.source_id`
	if kind == "mal" {
		query := `SELECT ` + RecordColumns + `,` + PropagatedColumns + `,` + aioOriginalLanguageExpr + ` FROM aiosources.torrents t` + PropagatedJoin + ` WHERE (` + aioMALAssertionPredicate + `) AND aiosources.aio_native_mal_candidates(t.fields) @> ARRAY[$1::text]` + order
		rows, err := s.pool.Query(ctx, query, id)
		out, err := CollectRecords(rows, err, false)
		// An indexed candidate is not an established assertion: every native
		// representation must agree. Never publish conflicting MAL values.
		return slices.DeleteFunc(out, func(r model.AIORecord) bool { return r.MAL != id }), err
	}
	if column == "" {
		return []model.AIORecord{}, nil
	}
	nonEmpty := ""
	if column != "tmdb_id" {
		nonEmpty = " AND w." + column + "<>''"
	}
	query := `SELECT ` + RecordColumns + `,` + PropagatedColumns + `,w.original_language,w.imdb_id,COALESCE(w.tmdb_id,''),w.tvdb_id FROM aiosources.torrents t JOIN aiosources.aio_matches m USING(provider_id,source_id) JOIN aiosources.aio_works w ON w.id=m.work_id` + PropagatedJoin + ` WHERE ` + PublishedMatch + ` AND w.media_type=$2` + nonEmpty + ` AND w.` + column + `=$1` + order
	rows, err := s.pool.Query(ctx, query, id, typ)
	records, err := CollectRecords(rows, err, true)
	if err == nil {
		err = s.applyAIOEpisodeReviews(ctx, records)
	}
	return records, err
}

// AIOTorrentMatchesResource checks with a targeted single-row lookup whether
// (provider, sourceID) is currently published for the requested resource,
// avoiding loading all streams for a work during playback authorization.
func (s *Reader) AIOTorrentMatchesResource(ctx context.Context, provider, sourceID, kind, id, mediaType string) (bool, error) {
	if kind == "mal" {
		rows, err := s.pool.Query(ctx, `SELECT `+RecordColumns+`,`+PropagatedColumns+`,`+aioOriginalLanguageExpr+` FROM aiosources.torrents t`+PropagatedJoin+` WHERE t.provider_id=$1 AND t.source_id=$2 AND (`+aioMALAssertionPredicate+`) AND aiosources.aio_native_mal_candidates(t.fields) @> ARRAY[$3::text]`, provider, sourceID, id)
		out, err := CollectRecords(rows, err, false)
		if err != nil {
			return false, err
		}
		for _, rec := range out {
			if rec.MAL == id {
				return true, nil
			}
		}
		return false, nil
	}
	column := map[string]string{"imdb": "imdb_id", "tmdb": "tmdb_id", "tvdb": "tvdb_id", "openlibrary": "openlibrary_id", "igdb": "igdb_id", "software": "software_key", "musicbrainz": "musicbrainz_id"}[kind]
	if column == "" {
		return false, nil
	}
	typ := "tv"
	if mediaType == "movie" || mediaType == "book" || mediaType == "game" || mediaType == "software" || mediaType == "music" {
		typ = mediaType
	}
	nonEmpty := ""
	if column != "tmdb_id" {
		nonEmpty = " AND w." + column + "<>''"
	}
	var exists bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM aiosources.torrents t JOIN aiosources.aio_matches m USING(provider_id,source_id) JOIN aiosources.aio_works w ON w.id=m.work_id WHERE t.provider_id=$1 AND t.source_id=$2 AND `+PublishedMatch+` AND w.media_type=$4`+nonEmpty+` AND w.`+column+`=$3)`, provider, sourceID, id, typ).Scan(&exists)
	return exists, postgres.Wrap("verify published stream", err)
}

func CollectRecords(rows pgx.Rows, err error, publishedIDs bool) ([]model.AIORecord, error) {
	if err != nil {
		return nil, postgres.Wrap("search local streams", err)
	}
	defer rows.Close()
	out := []model.AIORecord{}
	for rows.Next() {
		var propAudio, propSubs []string
		var origLang, imdb, tmdb, tvdb string
		extra := []any{&propAudio, &propSubs, &origLang}
		if publishedIDs {
			extra = append(extra, &imdb, &tmdb, &tvdb)
		}
		v, e := ScanRecord(rows, extra...)
		if e != nil {
			return nil, postgres.Wrap("search local streams", e)
		}
		v.PropagatedLanguages, v.PropagatedSubtitleLanguages = propAudio, propSubs
		v.OriginalLanguage = origLang
		if publishedIDs {
			// This projection is already fenced by work revision, source
			// fingerprint and an empty queue. Use its verified identifiers,
			// including those absent from the unchanged native source fields.
			v.IMDb, v.TMDB, v.TVDB = imdb, tmdb, tvdb
		}
		out = append(out, v)
	}
	return out, postgres.Wrap("search local streams", rows.Err())
}
func (s *Reader) AIOTorrent(ctx context.Context, provider, id string) (model.AIORecord, error) {
	var propAudio, propSubs []string
	var origLang string
	v, err := ScanRecord(s.pool.QueryRow(ctx, `SELECT `+RecordColumns+`,`+PropagatedColumns+`,`+aioOriginalLanguageExpr+` FROM aiosources.torrents t`+PropagatedJoin+` WHERE t.provider_id=$1 AND t.source_id=$2`, provider, id), &propAudio, &propSubs, &origLang)
	if err == nil {
		v.PropagatedLanguages, v.PropagatedSubtitleLanguages = propAudio, propSubs
		v.OriginalLanguage = origLang
		records := []model.AIORecord{v}
		err = s.applyAIOEpisodeReviews(ctx, records)
		v = records[0]
	}
	return v, postgres.Wrap("read playback torrent", err)
}
