package catalog

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

const RecordColumns = `t.provider_id,t.source_id,t.fields,t.fields_fingerprint`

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

func ScanRecord(row pgx.Row, extra ...any) (model.AIORecord, error) {
	return ScanRecordQueue(row, false, extra...)
}
func ScanRecordQueue(row pgx.Row, queue bool, extra ...any) (model.AIORecord, error) {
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
	if year := index("year"); year != nil && *year >= 1800 && *year < 2200 {
		r.Year = year
	}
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

const (
	PropagatedJoin    = ` LEFT JOIN aiosources.aio_release_group_members rgm ON rgm.provider_id=t.provider_id AND rgm.source_id=t.source_id AND rgm.fingerprint=t.fields_fingerprint`
	PropagatedColumns = `COALESCE(rgm.contributed_audio,ARRAY[]::text[]),COALESCE(rgm.contributed_subtitles,ARRAY[]::text[])`
)
