package store

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

const aioRecordColumns = `t.provider_id,t.source_id,t.fields,t.fields_fingerprint`

// Native MAL assertions are explicitly unverified. The index discovers all
// supported scalar/array representations, while scanAIORecord remains the
// authority for agreeing assertions and conflict vetoes.
const aioMALAssertionPredicate = `fields ? 'mal_id' OR fields ? 'mal'
OR fields->'external_ids' ?| ARRAY['mal','mal_id']
OR fields->'attributes' ?| ARRAY['mal','malid']`

// A TMDB number can refer to both a movie and an unrelated series.
// Preserve the namespace whenever a source supplies a qualified ID.
func splitTMDB(value string) (id, kind string, ok bool) {
	kind, id, qualified := strings.Cut(value, "/")
	if !qualified {
		return value, "", true
	}
	n, err := strconv.ParseUint(id, 10, 53)
	return id, kind, (kind == "movie" || kind == "tv") && err == nil && n > 0 && id[0] != '0'
}

func scanAIORecord(row scanner, extra ...any) (model.AIORecord, error) {
	return scanAIORecordQueue(row, false, extra...)
}
func scanAIORecordQueue(row scanner, queue bool, extra ...any) (model.AIORecord, error) {
	var r model.AIORecord
	var b []byte
	dest := []any{&r.Provider, &r.SourceID, &b, &r.Fingerprint}
	if queue {
		dest = append(dest, &r.QueueVersion)
	}
	dest = append(dest, extra...)
	if err := row.Scan(dest...); err != nil {
		return r, err
	}
	f, err := postgres.DecodeObject(b)
	if err != nil {
		return r, err
	}
	text := func(names ...string) string {
		for _, name := range names {
			if v := stringValue(f[name]); v != "" {
				return v
			}
		}
		return ""
	}
	r.Title = text("title", "name")
	r.VideoType = model.VideoTypeEvidence(f)
	r.BookHints = model.BookSourceHints(f)
	r.GameHints = model.GameSourceHints(f)
	r.SoftwareHints = model.SoftwareSourceHints(f)
	r.SoftwareKey = r.SoftwareHints.SoftwareKey
	r.MusicHints = model.MusicSourceHints(f)
	r.MusicBrainz = r.MusicHints.MBID
	r.Hash = strings.ToLower(text("info_hash", "hash", "infohash"))
	r.Size, _ = strconv.ParseInt(text("size"), 10, 64)
	if published, err := time.Parse(time.RFC3339Nano, text("published_at")); err == nil {
		published = published.UTC()
		r.PublishedAt = &published
	}
	if seconds, err := strconv.ParseFloat(text("duration"), 64); err == nil && seconds > 0 && !math.IsInf(seconds, 0) && seconds <= float64(1<<53-1)/1000 {
		r.DurationSeconds = seconds
	}
	ext, _ := f["external_ids"].(map[string]any)
	attrs, _ := f["attributes"].(map[string]any)
	for _, spec := range [...]struct {
		kind, idKey, attrKey string
		dst                  *string
	}{
		{"imdb", "imdb_id", "imdbid", &r.IMDb},
		{"tmdb", "tmdb_id", "tmdbid", &r.TMDB},
		{"tvdb", "tvdb_id", "tvdbid", &r.TVDB},
		{"mal", "mal_id", "malid", &r.MAL},
		{"igdb", "igdb_id", "igdbid", &r.IGDB},
	} {
		var values [8]any
		n := 2
		values[0], values[1] = f[spec.idKey], f[spec.kind]
		if spec.kind == "imdb" {
			values[n] = f["tt_id"]
			n++
		}
		if ext != nil {
			values[n], values[n+1] = ext[spec.kind], ext[spec.idKey]
			n += 2
		}
		if attrs != nil {
			values[n], values[n+1] = attrs[spec.kind], attrs[spec.attrKey]
			n += 2
			if spec.kind == "igdb" {
				values[n] = attrs["igdb_id"]
				n++
			}
		}
		established := ""
		for _, value := range values[:n] {
			v := stringValue(value)
			if v == "invalid conflicting values" {
				established = v
				break
			}
			if v == "" || v == "0" || v == "null" {
				continue
			}
			if spec.kind == "tmdb" {
				id, kind, ok := splitTMDB(v)
				if !ok || kind != "" && r.TMDBType != "" && kind != r.TMDBType {
					established = "invalid conflicting values"
					break
				}
				if kind != "" {
					r.TMDBType = kind
				}
				v = id
			}
			if spec.kind == "imdb" {
				v = model.CanonicalIMDb(v)
			} else if num, err := strconv.ParseUint(v, 10, 53); err == nil {
				v = strconv.FormatUint(num, 10)
			}
			if established != "" && established != v {
				established = "invalid conflicting values"
				break
			}
			established = v
		}
		*spec.dst = established
	}
	index := func(key string) *int {
		v := text(key)
		if v == "" && attrs != nil {
			v = stringValue(attrs[key])
		}
		if v == "" {
			return nil
		}
		n, e := strconv.ParseUint(v, 10, 31)
		if e != nil {
			i := -1
			return &i
		}
		i := int(n)
		return &i
	}
	r.GameHints.IGDB = r.IGDB
	r.Season = index("season")
	r.Episode = index("episode")
	// Source adapters use both ordinary fields and Torznab attributes. Only
	// explicit audio language fields belong here; raw/private fields stay private.
	var addLanguages func(any)
	addLanguages = func(value any) {
		switch value := value.(type) {
		case string:
			for _, language := range strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == '/' || r == ';' }) {
				language = strings.TrimSpace(language)
				if language != "" && !slices.Contains(r.Languages, language) {
					r.Languages = append(r.Languages, language)
				}
			}
		case []any:
			for _, language := range value {
				addLanguages(language)
			}
		}
	}
	for _, key := range []string{"audiolangs", "languages", "language"} {
		addLanguages(f[key])
	}
	if attributes, ok := f["attributes"].(map[string]any); ok {
		for _, key := range []string{"audiolangs", "languages", "language"} {
			addLanguages(attributes[key])
		}
	}

	// Matching queues do not need display-only metadata.
	if !queue {
		readAIOPresentation(f, &r)
	}
	return r, nil
}
func stringValue(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return string(x)
	case []any:
		if len(x) == 0 {
			return ""
		}
		first := stringValue(x[0])
		for _, v := range x {
			if stringValue(v) != first {
				return "invalid conflicting values"
			}
		}
		return first
	default:
		return ""
	}
}
func (s *Store) AIOMatchBatch(ctx context.Context, limit int) ([]model.AIORecord, error) {
	rows, err := s.workerPool().Query(ctx, `SELECT `+aioRecordColumns+`,q.version FROM aiosources.aio_match_queue q JOIN aiosources.torrents t USING(provider_id,source_id) ORDER BY q.provider_id,q.source_id LIMIT $1`, limit)
	if err != nil {
		return nil, postgres.Wrap("read matching queue", err)
	}
	defer rows.Close()
	out := []model.AIORecord{}
	for rows.Next() {
		v, e := scanAIORecordQueue(rows, true)
		if e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, postgres.Wrap("read matching queue", rows.Err())
}
func (s *Store) SaveAIOMatch(ctx context.Context, r model.AIORecord, status, reason string, work *model.AIOWork) error {
	tx, err := s.workerPool().Begin(ctx)
	if err != nil {
		return err
	}
	defer postgres.Rollback(tx)
	var generation int64
	if err = tx.QueryRow(ctx, `SELECT metadata_generation FROM aiosources.aio_state FOR SHARE`).Scan(&generation); err != nil {
		return postgres.Wrap("verify candidate generation", err)
	}
	if generation != r.CandidateGeneration {
		return nil
	}
	var current string
	if err = tx.QueryRow(ctx, `SELECT fields_fingerprint FROM aiosources.torrents WHERE provider_id=$1 AND source_id=$2 FOR SHARE`, r.Provider, r.SourceID).Scan(&current); errors.Is(err, pgx.ErrNoRows) {
		return nil
	} else if err != nil {
		return postgres.Wrap("lock matched torrent", err)
	}
	if current != r.Fingerprint {
		return nil
	}
	if reviewed, err := reviewedAIOMatch(ctx, tx, r); err != nil {
		return err
	} else if reviewed != nil {
		status, reason, work = reviewed.Status, reviewed.Reason, reviewed.Work
	}
	var id any
	var rev int64
	if work != nil {
		var actual int64
		if err = tx.QueryRow(ctx, `SELECT revision FROM aiosources.aio_works WHERE id=$1 FOR SHARE`, work.ID).Scan(&actual); err != nil {
			return postgres.Wrap("verify metadata revision", err)
		}
		if actual != work.Revision {
			return nil
		}
		id = work.ID
		rev = work.Revision
	}
	if err = lockCatalogEntityWrites(ctx, tx); err != nil {
		return err
	}
	var prevWorkID *int64
	if err = tx.QueryRow(ctx, `SELECT work_id FROM aiosources.aio_matches WHERE provider_id=$1 AND source_id=$2`, r.Provider, r.SourceID).Scan(&prevWorkID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return postgres.Wrap("read previous correspondence", err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason,normalized,book_kind,music_kind,software_kind,media_hint) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) ON CONFLICT(provider_id,source_id) DO UPDATE SET fingerprint=EXCLUDED.fingerprint,work_id=EXCLUDED.work_id,revision=EXCLUDED.revision,status=EXCLUDED.status,reason=EXCLUDED.reason,normalized=EXCLUDED.normalized,book_kind=EXCLUDED.book_kind,music_kind=EXCLUDED.music_kind,software_kind=EXCLUDED.software_kind,media_hint=EXCLUDED.media_hint,updated_at=now()`, r.Provider, r.SourceID, r.Fingerprint, id, rev, status, reason, r.Normalized, matchedBookKind(r, work), matchedMusicKind(r, work), matchedSoftwareKind(r, work), matchedMediaType(r, work))
	if err != nil {
		return postgres.Wrap("save correspondence", err)
	}
	if _, err = tx.Exec(ctx, `DELETE FROM aiosources.aio_match_queue WHERE provider_id=$1 AND source_id=$2 AND version=$3`, r.Provider, r.SourceID, r.QueueVersion); err != nil {
		return postgres.Wrap("finish matching queue", err)
	}
	affectedWorks := []int64{}
	if prevWorkID != nil && *prevWorkID > 0 {
		affectedWorks = append(affectedWorks, *prevWorkID)
	}
	if work != nil && work.ID > 0 {
		affectedWorks = append(affectedWorks, work.ID)
	}
	if err = enqueueReleaseCorrespondencesTx(ctx, tx, affectedWorks, []string{r.Hash}); err != nil {
		return err
	}
	return postgres.Wrap("publish correspondence", tx.Commit(ctx))
}

const aioOriginalLanguageExpr = `COALESCE((SELECT w.original_language FROM aiosources.aio_matches m JOIN aiosources.aio_works w ON w.id=m.work_id WHERE m.provider_id=t.provider_id AND m.source_id=t.source_id AND ` + aioPublishedMatch + `),'')`

func (s *Store) AIOStreams(ctx context.Context, kind, id, mediaType string) ([]model.AIORecord, error) {
	// The identifier column is selected from a closed allowlist, never user SQL.
	column := map[string]string{"imdb": "imdb_id", "tmdb": "tmdb_id", "tvdb": "tvdb_id", "openlibrary": "openlibrary_id", "igdb": "igdb_id", "software": "software_key", "musicbrainz": "musicbrainz_id"}[kind]
	typ := "tv"
	if mediaType == "movie" || mediaType == "book" || mediaType == "game" || mediaType == "software" || mediaType == "music" {
		typ = mediaType
	}
	order := ` ORDER BY COALESCE(t.search_published_at,t.first_seen_at) DESC,t.provider_id,t.source_id`
	if kind == "mal" {
		query := `SELECT ` + aioRecordColumns + `,` + aioPropagatedColumns + `,` + aioOriginalLanguageExpr + ` FROM aiosources.torrents t` + aioPropagatedJoin + ` WHERE (` + aioMALAssertionPredicate + `) AND aiosources.aio_native_mal_candidates(t.fields) @> ARRAY[$1::text]` + order
		rows, err := s.pool.Query(ctx, query, id)
		out, err := collectAIORecords(rows, err, false)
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
	query := `SELECT ` + aioRecordColumns + `,` + aioPropagatedColumns + `,w.original_language,w.imdb_id,COALESCE(w.tmdb_id,''),w.tvdb_id FROM aiosources.torrents t JOIN aiosources.aio_matches m USING(provider_id,source_id) JOIN aiosources.aio_works w ON w.id=m.work_id` + aioPropagatedJoin + ` WHERE ` + aioPublishedMatch + ` AND w.media_type=$2` + nonEmpty + ` AND w.` + column + `=$1` + order
	rows, err := s.pool.Query(ctx, query, id, typ)
	records, err := collectAIORecords(rows, err, true)
	if err == nil {
		err = s.applyAIOEpisodeReviews(ctx, records)
	}
	return records, err
}

// AIOTorrentMatchesResource checks with a targeted single-row lookup whether
// (provider, sourceID) is currently published for the requested resource,
// avoiding loading all streams for a work during playback authorization.
func (s *Store) AIOTorrentMatchesResource(ctx context.Context, provider, sourceID, kind, id, mediaType string) (bool, error) {
	if kind == "mal" {
		rows, err := s.pool.Query(ctx, `SELECT `+aioRecordColumns+`,`+aioPropagatedColumns+`,`+aioOriginalLanguageExpr+` FROM aiosources.torrents t`+aioPropagatedJoin+` WHERE t.provider_id=$1 AND t.source_id=$2 AND (`+aioMALAssertionPredicate+`) AND aiosources.aio_native_mal_candidates(t.fields) @> ARRAY[$3::text]`, provider, sourceID, id)
		out, err := collectAIORecords(rows, err, false)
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
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM aiosources.torrents t JOIN aiosources.aio_matches m USING(provider_id,source_id) JOIN aiosources.aio_works w ON w.id=m.work_id WHERE t.provider_id=$1 AND t.source_id=$2 AND `+aioPublishedMatch+` AND w.media_type=$4`+nonEmpty+` AND w.`+column+`=$3)`, provider, sourceID, id, typ).Scan(&exists)
	return exists, postgres.Wrap("verify published stream", err)
}

func collectAIORecords(rows pgx.Rows, err error, publishedIDs bool) ([]model.AIORecord, error) {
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
		v, e := scanAIORecord(rows, extra...)
		if e != nil {
			return nil, e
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
func (s *Store) AIOTorrent(ctx context.Context, provider, id string) (model.AIORecord, error) {
	var propAudio, propSubs []string
	var origLang string
	v, err := scanAIORecord(s.pool.QueryRow(ctx, `SELECT `+aioRecordColumns+`,`+aioPropagatedColumns+`,`+aioOriginalLanguageExpr+` FROM aiosources.torrents t`+aioPropagatedJoin+` WHERE t.provider_id=$1 AND t.source_id=$2`, provider, id), &propAudio, &propSubs, &origLang)
	if err == nil {
		v.PropagatedLanguages, v.PropagatedSubtitleLanguages = propAudio, propSubs
		v.OriginalLanguage = origLang
		records := []model.AIORecord{v}
		err = s.applyAIOEpisodeReviews(ctx, records)
		v = records[0]
	}
	return v, postgres.Wrap("read playback torrent", err)
}
func (s *Store) AIOResources(ctx context.Context, service, account string, after time.Time) ([]model.AIOResource, error) {
	rows, err := s.workerPool().Query(ctx, `SELECT resource,hashes,checked_at,last_attempt,retry FROM aiosources.aio_resources WHERE service=$1 AND account=$2 AND checked_at>$3 AND EXISTS(SELECT 1 FROM unnest(hashes) h WHERE NOT EXISTS(SELECT 1 FROM aiosources.aio_availability a WHERE a.service=$1 AND a.account=$2 AND a.hash=h AND a.cached AND a.checked_at>$3 AND a.checked_at<=now())) ORDER BY last_attempt LIMIT 64`, service, account, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.AIOResource{}
	for rows.Next() {
		v := model.AIOResource{Service: service, Account: account}
		if err = rows.Scan(&v.Key, &v.Hashes, &v.CheckedAt, &v.LastAttempt, &v.Retry); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
