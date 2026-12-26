package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/books"
	"github.com/theo-bnts/aiosources/internal/games"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/catalog"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
	"github.com/theo-bnts/aiosources/internal/store/internal/settings"
)

// Torznab reads the current publication, not synchronization history. A single
// repeatable snapshot keeps totals and rows consistent during a Full publish.
// Episode filtering reuses the playback parser supplied by the API. It is only
// accepted with a title or identifier and streams candidates in constant space.
func (d *CatalogDownload) Torznab(ctx context.Context, q model.TorznabQuery, episodeMatch func(model.AIORecord) bool) (model.List[model.TorznabRecord], error) {
	ctx, cancel := context.WithDeadline(ctx, d.deadline)
	defer cancel()
	result := model.List[model.TorznabRecord]{Items: []model.TorznabRecord{}, Limit: q.Limit, Offset: q.Offset}
	if d.format != "torznab" {
		return result, ErrCatalogAuthentication
	}
	policy := TorznabVisibility{}
	tx, err := d.store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return result, postgres.Wrap("begin Torznab query", err)
	}
	defer postgres.Rollback(tx)
	var scope string
	var sources, media []string
	var encodedPreferences []byte
	err = tx.QueryRow(ctx, `SELECT scope,source_ids,media_types,torznab_preferences FROM aiosources.shares s WHERE id=$1 AND format='torznab' AND enabled AND revision=$2 AND (expires_at IS NULL OR expires_at>clock_timestamp()) AND EXISTS(SELECT 1 FROM aiosources.share_requests r WHERE r.share_id=s.id AND r.id=$3 AND lease_until>clock_timestamp())`, d.shareID, d.revision, d.id).Scan(&scope, &sources, &media, &encodedPreferences)
	if errors.Is(err, pgx.ErrNoRows) {
		return result, ErrCatalogAuthentication
	}
	if err != nil {
		return result, postgres.Wrap("authorize Torznab query", err)
	}
	var preferences model.TorznabPreferences
	if json.Unmarshal(encodedPreferences, &preferences) != nil || !preferences.Valid() {
		return result, model.ErrInvalid
	}
	q = q.WithPreferences(preferences)
	if q.CachedOnly || slices.ContainsFunc(q.Sorting, func(rule model.ResultSort) bool { return rule.Field == "cached" }) {
		config, e := settings.ReadAIOConfig(ctx, tx)
		if e != nil {
			return result, e
		}
		policy.CacheAfter = time.Now().Add(-time.Duration(config.CacheMinutes) * time.Minute)
	}
	result, err = d.store.torznabRows(ctx, tx, q, scope, sources, media, policy, episodeMatch)
	if err != nil {
		return result, err
	}
	if err = tx.Commit(ctx); err != nil {
		return result, postgres.Wrap("finish Torznab query", err)
	}
	// Write access time after releasing the repeatable-read snapshot. Updating
	// its grant inside that snapshot makes concurrent searches fail with 40001.
	// Recheck the revision and live admission so a changed policy fails closed.
	tag, err := d.store.pool.Exec(ctx, `UPDATE aiosources.shares s SET last_access_at=clock_timestamp()
WHERE id=$1 AND format='torznab' AND enabled AND revision=$2 AND (expires_at IS NULL OR expires_at>clock_timestamp())
AND EXISTS(SELECT 1 FROM aiosources.share_requests r WHERE r.share_id=s.id AND r.id=$3 AND lease_until>clock_timestamp())`, d.shareID, d.revision, d.id)
	if err != nil {
		return result, postgres.Wrap("record Torznab access", err)
	}
	if tag.RowsAffected() != 1 {
		return result, ErrCatalogAuthentication
	}
	return result, nil
}

// TorznabVisibility is a request-scoped policy. Unlisted sources are private;
// only an administrator's explicit public classification or a visitor's own
// currently permitted announce can authorize uncached results.
type TorznabVisibility struct {
	Public          bool
	UncachedSources []string
	CacheAfter      time.Time
}

func (s *Store) PublicTorznabCatalog(ctx context.Context, q model.TorznabQuery, sources, media []string, policy TorznabVisibility, episodeMatch func(model.AIORecord) bool) (model.List[model.TorznabRecord], error) {
	result := model.List[model.TorznabRecord]{Items: []model.TorznabRecord{}, Limit: q.Limit, Offset: q.Offset}
	if !policy.Public {
		return result, model.ErrInvalid
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return result, postgres.Wrap("begin public Torznab query", err)
	}
	defer postgres.Rollback(tx)
	scope := "all"
	if len(sources) > 0 {
		scope = "selected"
	}
	result, err = s.torznabRows(ctx, tx, q, scope, sources, media, policy, episodeMatch)
	if err != nil {
		return result, err
	}
	return result, postgres.Wrap("finish public Torznab query", tx.Commit(ctx))
}

type torznabCountEntry struct {
	total      int64
	computedAt time.Time
}

const (
	torznabCountCacheTTL     = 30 * time.Second
	torznabCountCacheEntries = 64
)

func unfilteredTorznabCountKey(q model.TorznabQuery, filters model.SearchFilters, scope string, sources, media []string, policy TorznabVisibility) string {
	if filters.Query != "" || filters.MinSize != "" || filters.MaxSize != "" || filters.PublishedAfter != "" || filters.PublishedBefore != "" ||
		q.IMDb != "" || q.TMDB != "" || q.TVDB != "" || q.BookTitle != "" || q.Author != "" || q.ISBN != "" ||
		q.Artist != "" || q.Album != "" || q.Label != "" || q.Track != "" || q.MBID != "" || q.Year != 0 ||
		q.CachedOnly || policy.Public {
		return ""
	}
	// Preserve category selection semantics (nil means all, empty means
	// none) and the boundaries of individual source names in cache keys.
	sorted := func(values []string) []string {
		sortedValues := slices.Clone(values)
		slices.Sort(sortedValues)
		return sortedValues
	}
	categories := slices.Clone(q.Categories)
	slices.Sort(categories)
	key, _ := json.Marshal([]any{scope, q.Mode, q.MaxResults, sorted(sources), sorted(media),
		sorted(filters.Providers), sorted(q.MediaTypes), categories})
	return string(key)
}

func (s *Store) cachedTorznabCount(key string) (int64, uint64, bool) {
	if s == nil || key == "" {
		return 0, 0, false
	}
	s.torznabCountMu.Lock()
	defer s.torznabCountMu.Unlock()
	gen := s.torznabCountGen
	entry, ok := s.torznabCounts[key]
	if !ok || time.Since(entry.computedAt) > torznabCountCacheTTL {
		return 0, gen, false
	}
	return entry.total, gen, true
}

func (s *Store) storeTorznabCount(key string, gen uint64, total int64, elapsed time.Duration) {
	if s == nil || key == "" || (total < decisionCountsCacheMinRows && elapsed < decisionCountsCacheThreshold) {
		return
	}
	s.torznabCountMu.Lock()
	defer s.torznabCountMu.Unlock()
	if s.torznabCountGen != gen {
		return
	}
	if s.torznabCounts == nil {
		s.torznabCounts = make(map[string]torznabCountEntry, 8)
	} else if len(s.torznabCounts) >= torznabCountCacheEntries {
		clear(s.torznabCounts)
	}
	s.torznabCounts[key] = torznabCountEntry{total: total, computedAt: time.Now()}
}

// The feed shows, sorts and filters by one date, so that a record without a
// source date is never older for a filter than it looks.
const torznabDateSQL = "COALESCE(t.search_published_at,t.first_seen_at)"

var torznabCategorySQL = `CASE w.media_type WHEN 'movie' THEN 2000 WHEN 'tv' THEN 5000 WHEN 'game' THEN CASE WHEN t.fields->>'title' ~* '(?:^|[^[:alnum:]])(?:` + games.ConsolePlatforms + `|X360|XBOX(?:SX)?)(?:[^[:alnum:]]|$)' OR EXISTS(SELECT 1 FROM unnest(t.search_categories) c WHERE c ~ '^1[0-9]{3}$') THEN 1000 ELSE 4050 END WHEN 'software' THEN CASE m.software_kind WHEN '0day' THEN 4010 WHEN 'iso' THEN 4020 WHEN 'mac' THEN 4030 WHEN 'mobile' THEN 4040 WHEN 'ios' THEN 4060 WHEN 'android' THEN 4070 ELSE 4000 END WHEN 'book' THEN CASE WHEN ` + catalog.BookReleaseKindSQL("m") + `='audiobook' THEN 3030 WHEN t.fields->>'title' ~* '\m(cbz|cbr|cb7|cba|cbt)\M' THEN 7030 WHEN ` + catalog.BookReleaseKindSQL("m") + `='ebook' THEN 7020 ELSE 7000 END WHEN 'music' THEN CASE WHEN m.music_kind='lossless' THEN 3040 WHEN m.music_kind='mp3' THEN 3010 ELSE 3050 END ELSE 8000 END`

// Project only fields understood by the shared record decoder. No arbitrary
// JSON, source links, announce URLs, raw identities or secrets cross this boundary.
var torznabSelectColumns = `t.provider_id,''::text,jsonb_build_object('author',CASE WHEN w.media_type='book' THEN (SELECT string_agg(a.name,', ' ORDER BY a.id) FROM aiosources.ol_authors a WHERE a.id=ANY(ARRAY(SELECT aiosources.ol_resolve(jsonb_array_elements_text(COALESCE(w.book_data->'author_keys','[]')))))) END,'book_title',CASE WHEN w.media_type='book' THEN w.display_title END,'isbn',CASE WHEN w.media_type='book' AND m.reason='verified ISBN' THEN COALESCE(t.fields->>'isbn',t.fields->>'isbn_13',t.fields->>'isbn_10',t.fields#>>'{attributes,isbn,0}') END,'software_key',CASE WHEN w.media_type='software' THEN w.software_key END,'vendor',CASE WHEN w.media_type='software' THEN w.software_data->>'vendor' END,'artist',CASE WHEN w.media_type='music' THEN COALESCE(NULLIF(w.music_data->>'artist_credit',''),w.music_data->'artists'->>0) END,'album',CASE WHEN w.media_type='music' THEN w.display_title END,'label',CASE WHEN w.media_type='music' THEN w.music_data->'labels'->>0 END,'musicbrainz_id',CASE WHEN w.media_type='music' THEN w.musicbrainz_id END,'title',left(t.fields->>'title',4096),'info_hash',t.search_info_hash,'size',t.search_size,'published_at',` + torznabDateSQL + `,
'season',CASE WHEN review.provider_id IS NOT NULL THEN to_jsonb(review.season) ELSE COALESCE(t.fields->'season',t.fields#>'{attributes,season}') END,'episode',CASE WHEN review.provider_id IS NOT NULL THEN to_jsonb(review.episode) ELSE COALESCE(t.fields->'episode',t.fields#>'{attributes,episode}') END,
'languages',CASE WHEN pg_column_size(t.fields->'languages')<=4096 THEN t.fields->'languages' END,'language',CASE WHEN pg_column_size(t.fields->'language')<=256 THEN t.fields->'language' END,
'audiolangs',CASE WHEN pg_column_size(t.fields->'audiolangs')<=4096 THEN t.fields->'audiolangs' END,
'sublangs',CASE WHEN pg_column_size(t.fields->'sublangs')<=4096 THEN t.fields->'sublangs' END,
'subtitles',CASE WHEN pg_column_size(t.fields->'subtitles')<=4096 THEN t.fields->'subtitles' END,
'attributes',jsonb_build_object('language',CASE WHEN pg_column_size(t.fields#>'{attributes,language}')<=4096 THEN t.fields#>'{attributes,language}' END,'languages',CASE WHEN pg_column_size(t.fields#>'{attributes,languages}')<=4096 THEN t.fields#>'{attributes,languages}' END,'audiolangs',CASE WHEN pg_column_size(t.fields#>'{attributes,audiolangs}')<=4096 THEN t.fields#>'{attributes,audiolangs}' END,'sublangs',CASE WHEN pg_column_size(t.fields#>'{attributes,sublangs}')<=4096 THEN t.fields#>'{attributes,sublangs}' END)),t.fields_fingerprint,` + catalog.PropagatedColumns + `,COALESCE(w.original_language,''),(SELECT instance_id FROM aiosources.catalog_identity WHERE singleton)||':'||t.occurrence_id,` + torznabCategorySQL + `,COALESCE(w.imdb_id,''),COALESCE(w.tmdb_id,''),COALESCE(w.tvdb_id,''),review.provider_id IS NOT NULL`

type torznabQueryPlan struct {
	args          []any
	clauses       []string
	cachedExpr    string
	countFrom     string
	from          string
	needsWorkJoin bool
}

func (p *torznabQueryPlan) bind(value any) string {
	p.args = append(p.args, value)
	return fmt.Sprintf("$%d", len(p.args))
}

func (p *torznabQueryPlan) availabilityExpr(services []string, cacheAfter time.Time) string {
	if p.cachedExpr != "false" {
		return p.cachedExpr
	}
	if services == nil {
		services = model.DebridServices()
	}
	p.cachedExpr = "EXISTS(SELECT 1 FROM aiosources.aio_shared_availability availability WHERE availability.hash=t.search_info_hash AND availability.service=ANY(" + p.bind(services) + "::text[]) AND availability.cached AND availability.checked_at>" + p.bind(cacheAfter) + " AND availability.checked_at<=now())"
	return p.cachedExpr
}

func torznabMediaTypeCategories(mediaTypes []string) ([]int, error) {
	types := []int{}
	for _, typ := range mediaTypes {
		switch typ {
		case "movie":
			types = append(types, 2000)
		case "game":
			types = append(types, 1000, 4050)
		case "software":
			types = append(types, 4000, 4010, 4020, 4030, 4040, 4060, 4070)
		case "tv":
			types = append(types, 5000)
		case "book":
			types = append(types, 7000, 7020, 7030, 3030)
		case "ebook":
			types = append(types, 7020, 7030)
		case "audiobook":
			types = append(types, 3030)
		case "music":
			types = append(types, 3010, 3040, 3050)
		case "other":
			types = append(types, 8000)
		default:
			return nil, model.ErrInvalid
		}
	}
	return types, nil
}

func buildTorznabQueryPlan(q model.TorznabQuery, filters model.SearchFilters, scope string, sources, media []string, policy TorznabVisibility) (*torznabQueryPlan, error) {
	for _, service := range q.Services {
		if !model.IsDebridService(service) {
			return nil, model.ErrInvalid
		}
	}
	plan := &torznabQueryPlan{
		clauses:    []string{`length(t.search_info_hash)=40`, `jsonb_typeof(t.fields->'title')='string' AND t.fields->>'title'<>''`, `(t.search_size IS NULL OR t.search_size BETWEEN 0 AND 9223372036854775807)`},
		cachedExpr: "false",
	}
	if scope == "selected" {
		plan.clauses = append(plan.clauses, "t.provider_id=ANY("+plan.bind(sources)+"::text[])")
	}
	if len(filters.Providers) > 0 {
		plan.clauses = append(plan.clauses, "t.provider_id=ANY("+plan.bind(filters.Providers)+"::text[])")
	}
	if policy.Public || q.CachedOnly {
		cached := plan.availabilityExpr(q.Services, policy.CacheAfter)
		if policy.Public {
			plan.clauses = append(plan.clauses, "(t.provider_id=ANY("+plan.bind(policy.UncachedSources)+"::text[]) OR "+cached+")")
		}
		if q.CachedOnly {
			plan.clauses = append(plan.clauses, cached)
		}
	}
	if len(media) > 0 {
		// Release format and Torznab category are separate: a known comic
		// category does not turn an unclassified release into an ebook.
		kind := `CASE WHEN w.media_type='book' THEN ` + catalog.BookReleaseKindSQL("m") + ` ELSE COALESCE(w.media_type,'other') END`
		plan.clauses = append(plan.clauses, kind+"=ANY("+plan.bind(media)+"::text[])")
	}
	switch q.Mode {
	case "movie", "book", "music":
		plan.clauses = append(plan.clauses, "w.media_type='"+q.Mode+"'")
	case "tvsearch":
		plan.clauses = append(plan.clauses, "w.media_type='tv'")
	}
	if q.Album != "" {
		if norm := catalog.EscapeSearchFragment.Replace(model.NormalizeTitle(q.Album)); norm != "" {
			pat := plan.bind("%" + norm + "%")
			plan.clauses = append(plan.clauses, `(w.music_normalized LIKE `+pat+` ESCAPE '\' OR EXISTS(SELECT 1 FROM aiosources.aio_titles at WHERE at.work_id=w.id AND at.normalized LIKE `+pat+` ESCAPE '\') OR `+catalog.TorrentTextSearchSQLFor("t", q.Album, plan.bind)+`)`)
		}
	}
	if q.Artist != "" {
		if norm := catalog.EscapeSearchFragment.Replace(model.NormalizeTitle(q.Artist)); norm != "" {
			pat := plan.bind("%" + norm + "%")
			plan.clauses = append(plan.clauses, `((w.musicbrainz_id<>'' AND EXISTS(SELECT 1 FROM aiosources.mb_release_groups rg JOIN aiosources.mb_artist_credit_names acn ON acn.artist_credit=rg.artist_credit JOIN aiosources.mb_artists a ON a.id=acn.artist_id WHERE rg.gid=w.musicbrainz_id AND (a.normalized LIKE `+pat+` ESCAPE '\' OR EXISTS(SELECT 1 FROM aiosources.mb_aliases al WHERE al.entity='artist' AND al.entity_id=a.id AND al.normalized LIKE `+pat+` ESCAPE '\')))) OR `+catalog.TorrentTextSearchSQLFor("t", q.Artist, plan.bind)+`)`)
		}
	}
	if q.Label != "" {
		if norm := catalog.EscapeSearchFragment.Replace(model.NormalizeTitle(q.Label)); norm != "" {
			pat := plan.bind("%" + norm + "%")
			plan.clauses = append(plan.clauses, `((w.musicbrainz_id<>'' AND EXISTS(SELECT 1 FROM aiosources.mb_release_groups rg JOIN aiosources.mb_releases r ON r.release_group_id=rg.id JOIN aiosources.mb_release_labels rl ON rl.release_id=r.id JOIN aiosources.mb_labels l ON l.id=rl.label_id WHERE rg.gid=w.musicbrainz_id AND l.normalized LIKE `+pat+` ESCAPE '\')) OR `+catalog.TorrentTextSearchSQLFor("t", q.Label, plan.bind)+`)`)
		}
	}
	if q.Track != "" {
		plan.clauses = append(plan.clauses, catalog.TorrentTextSearchSQLFor("t", q.Track, plan.bind))
	}
	if q.MBID != "" {
		plan.clauses = append(plan.clauses, "w.musicbrainz_id<>'' AND w.musicbrainz_id=aiosources.mb_resolve_rg("+plan.bind(q.MBID)+")")
	}
	if q.BookTitle != "" {
		plan.clauses = append(plan.clauses, catalog.BookTitleSearchSQL(q.BookTitle, plan.bind))
	}
	if q.Author != "" {
		plan.clauses = append(plan.clauses, "EXISTS(SELECT 1 FROM aiosources.ol_authors a WHERE a.id=ANY(ARRAY(SELECT aiosources.ol_resolve(jsonb_array_elements_text(COALESCE(w.book_data->'author_keys','[]'))))) AND a.normalized LIKE "+plan.bind("%"+catalog.EscapeSearchFragment.Replace(model.NormalizeTitle(q.Author))+"%")+` ESCAPE '\')`)
	}
	if q.ISBN != "" {
		plan.clauses = append(plan.clauses, "w.media_type='book' AND w.openlibrary_id<>'' AND EXISTS(SELECT 1 FROM aiosources.ol_editions e WHERE e.work_keys && aiosources.ol_aliases(w.openlibrary_id) AND e.isbn @> ARRAY["+plan.bind(q.ISBN)+"::text])")
	}
	if q.Categories != nil {
		plan.clauses = append(plan.clauses, torznabCategorySQL+"=ANY("+plan.bind(catalog.ExpandTorznabCategories(q.Categories))+"::int[])")
	}
	if len(q.MediaTypes) > 0 {
		types, err := torznabMediaTypeCategories(q.MediaTypes)
		if err != nil {
			return nil, err
		}
		plan.clauses = append(plan.clauses, torznabCategorySQL+"=ANY("+plan.bind(types)+"::int[])")
	}
	for _, f := range []struct {
		column, value string
		partial       bool
	}{{"imdb_id", q.IMDb, true}, {"tmdb_id", q.TMDB, false}, {"tvdb_id", q.TVDB, true}} {
		if f.value == "" {
			continue
		}
		if f.partial {
			plan.clauses = append(plan.clauses, "w."+f.column+"<>'' AND w."+f.column+"="+plan.bind(f.value))
		} else {
			plan.clauses = append(plan.clauses, "w."+f.column+"="+plan.bind(f.value))
		}
	}
	if q.Year != 0 {
		year := plan.bind(q.Year) + "::int"
		plan.clauses = append(plan.clauses, "("+year+"=ANY(w.years) OR (w.media_type='book' AND EXISTS(SELECT 1 FROM aiosources.ol_editions e WHERE e.work_keys && aiosources.ol_aliases(w.openlibrary_id) AND e.year="+year+")))")
	}
	if filters.Query != "" && q.IMDb == "" && q.TMDB == "" && q.TVDB == "" {
		plan.clauses = append(plan.clauses, catalog.TorrentTextSearchSQLFor("t", filters.Query, plan.bind))
	}
	for _, f := range []struct{ column, op, value string }{{"t.search_size", ">=", filters.MinSize}, {"t.search_size", "<=", filters.MaxSize}, {torznabDateSQL, ">=", filters.PublishedAfter}, {torznabDateSQL, "<=", filters.PublishedBefore}} {
		if f.value == "" {
			continue
		}
		typ := "::text::numeric"
		if strings.Contains(f.column, "published") {
			typ = "::text::timestamptz"
		}
		plan.clauses = append(plan.clauses, f.column+f.op+plan.bind(f.value)+typ)
	}
	countSourceJoin := "t.source_id"
	browse := filters.Query == "" && q.IMDb == "" && q.TMDB == "" && q.TVDB == "" && q.BookTitle == "" && q.Author == "" && q.ISBN == "" && q.Artist == "" && q.Album == "" && q.Label == "" && q.Track == "" && q.MBID == "" && q.Year == 0
	if browse && q.MaxResults == 0 {
		countSourceJoin = "t.source_id||''"
	}
	plan.needsWorkJoin = len(media) > 0 || q.Mode == "movie" || q.Mode == "tvsearch" || q.Mode == "book" || q.Mode == "music" ||
		q.Categories != nil || len(q.MediaTypes) > 0 ||
		q.IMDb != "" || q.TMDB != "" || q.TVDB != "" || q.Year != 0 ||
		q.BookTitle != "" || q.Author != "" || q.ISBN != "" ||
		q.Artist != "" || q.Album != "" || q.Label != "" || q.MBID != ""
	plan.countFrom = ` FROM aiosources.torrents t`
	if plan.needsWorkJoin {
		plan.countFrom += ` LEFT JOIN aiosources.aio_matches m ON m.provider_id=t.provider_id AND m.source_id=` + countSourceJoin + ` AND m.status='matched' AND COALESCE(m.fingerprint=t.fields_fingerprint,false)
LEFT JOIN aiosources.aio_pending_identifications q ON q.provider_id=t.provider_id AND q.source_id=t.source_id
LEFT JOIN aiosources.aio_works w ON w.id=m.work_id AND w.revision=m.revision AND NOT w.adult AND q.provider_id IS NULL`
	}
	workJoin := `LEFT JOIN aiosources.aio_works w ON w.id=m.work_id AND w.revision=m.revision AND NOT w.adult`
	if browse && (q.Mode == "tvsearch" || q.Mode == "movie") && len(q.Sorting) == 0 {
		// Walk the recent feed in order. A correlated lookup avoids expanding
		// every episode's metadata and release groups before the page limit.
		workJoin = `LEFT JOIN LATERAL (SELECT * FROM aiosources.aio_works
 WHERE id=m.work_id AND revision=m.revision AND NOT adult OFFSET 0) w ON true`
	}
	plan.from = ` FROM aiosources.torrents t LEFT JOIN aiosources.aio_matches m ON m.provider_id=t.provider_id AND m.source_id=t.source_id AND m.status='matched' AND COALESCE(m.fingerprint=t.fields_fingerprint,false)
` + workJoin + ` AND NOT EXISTS(SELECT 1 FROM aiosources.aio_pending_identifications q WHERE q.provider_id=t.provider_id AND q.source_id=t.source_id)
LEFT JOIN aiosources.aio_match_reviews review ON review.provider_id=t.provider_id AND review.source_id=t.source_id AND review.active AND review.override_episode AND review.media_type=w.media_type AND review.tmdb_id=w.tmdb_id AND review.evidence_fingerprint=md5(aiosources.aio_review_evidence(t.fields)::text)` + catalog.PropagatedJoin + `
WHERE ` + strings.Join(plan.clauses, " AND ")
	return plan, nil
}

func (p *torznabQueryPlan) buildOrderBy(q model.TorznabQuery, policy TorznabVisibility) (string, error) {
	order := []string{}
	for _, rule := range q.Sorting {
		column := ""
		direction := strings.ToUpper(rule.Direction)
		switch rule.Field {
		case "size":
			column = "t.search_size"
		case "name":
			column = "lower(t.fields->>'title')"
		case "source":
			names, err := json.Marshal(q.SourceNames)
			if err != nil {
				return "", model.ErrInvalid
			}
			column = "lower(COALESCE(" + p.bind(string(names)) + "::jsonb->>t.provider_id,t.provider_id))"
		case "published", "age":
			column = torznabDateSQL
			if rule.Field == "age" {
				if direction == "ASC" {
					direction = "DESC"
				} else {
					direction = "ASC"
				}
			}
		case "cached":
			column = "(" + p.availabilityExpr(q.Services, policy.CacheAfter) + ")"
		}
		order = append(order, column+" "+direction+" NULLS LAST")
	}
	if len(order) == 0 {
		order = append(order, torznabDateSQL+" DESC")
	}
	order = append(order, "t.provider_id", "t.source_id")
	return strings.Join(order, ","), nil
}

func (s *Store) torznabRows(ctx context.Context, tx pgx.Tx, q model.TorznabQuery, scope string, sources, media []string, policy TorznabVisibility, episodeMatch func(model.AIORecord) bool) (model.List[model.TorznabRecord], error) {
	result := model.List[model.TorznabRecord]{Items: []model.TorznabRecord{}, Limit: q.Limit, Offset: q.Offset}
	filters, err := NormalizeSearchFilters(q.SearchFilters)
	if err != nil || !q.ResultPreferences.Valid(false) || q.Limit < 0 || q.Limit > 200 || q.Offset < 0 || q.Offset > 2147483647 || ((q.Season != nil || q.Episode != nil) && (episodeMatch == nil || (filters.Query == "" && q.IMDb == "" && q.TMDB == "" && q.TVDB == ""))) {
		return result, model.ErrInvalid
	}
	if (policy.Public || q.CachedOnly || slices.ContainsFunc(q.Sorting, func(rule model.ResultSort) bool { return rule.Field == "cached" })) && policy.CacheAfter.IsZero() {
		return result, model.ErrInvalid
	}
	plan, err := buildTorznabQueryPlan(q, filters, scope, sources, media, policy)
	if err != nil {
		return result, err
	}
	filtered := q.Season != nil || q.Episode != nil
	if !filtered {
		countKey := unfilteredTorznabCountKey(q, filters, scope, sources, media, policy)
		if cached, gen, ok := s.cachedTorznabCount(countKey); ok {
			result.Total = cached
		} else {
			countStarted := time.Now()
			selection := plan.countFrom + " WHERE " + strings.Join(plan.clauses, " AND ")
			countSQL, countArgs := "SELECT count(*)"+selection, plan.args
			if q.MaxResults > 0 {
				// Stop after the configured number of visible results. Keep this
				// parameter separate from the page's sorting and pagination.
				countArgs = append(slices.Clone(plan.args), q.MaxResults)
				countSQL = "SELECT count(*) FROM (SELECT 1" + selection +
					fmt.Sprintf(" LIMIT $%d) visible", len(countArgs))
			}
			if err = tx.QueryRow(ctx, countSQL, countArgs...).Scan(&result.Total); err != nil {
				return result, postgres.Wrap("count Torznab results", err)
			}
			s.storeTorznabCount(countKey, gen, result.Total, time.Since(countStarted))
		}
	}
	orderBy, err := plan.buildOrderBy(q, policy)
	if err != nil {
		return result, err
	}
	if q.MaxResults > 0 {
		q.Limit = min(q.Limit, max(0, q.MaxResults-q.Offset))
	}
	result.Limit = q.Limit
	if !filtered && (q.Limit == 0 || result.Total <= int64(q.Offset)) {
		if q.MaxResults > 0 {
			result.Total = min(result.Total, int64(q.MaxResults))
		}
		return result, nil
	}
	query := "SELECT " + torznabSelectColumns + plan.from + " ORDER BY " + orderBy
	if !filtered {
		query += " LIMIT " + plan.bind(q.Limit) + " OFFSET " + plan.bind(q.Offset)
	}
	return scanTorznabPage(ctx, tx, query, plan.args, q, filtered, episodeMatch, result)
}

func scanTorznabPage(ctx context.Context, tx pgx.Tx, query string, args []any, q model.TorznabQuery, filtered bool, episodeMatch func(model.AIORecord) bool, result model.List[model.TorznabRecord]) (model.List[model.TorznabRecord], error) {
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return result, postgres.Wrap("search Torznab catalog", err)
	}
	defer rows.Close()
	for rows.Next() {
		if filtered && q.MaxResults > 0 && result.Total >= int64(q.MaxResults) {
			// No later match can join this page or change its capped total.
			break
		}
		var item model.TorznabRecord
		var propAudio, propSubs []string
		var origLang, imdb, tmdb, tvdb string
		var reviewed bool
		rec, e := catalog.ScanRecord(rows, &propAudio, &propSubs, &origLang, &item.OccurrenceID, &item.Category, &imdb, &tmdb, &tvdb, &reviewed)
		if e != nil {
			return result, e
		}
		rec.PropagatedLanguages, rec.PropagatedSubtitleLanguages = propAudio, propSubs
		rec.OriginalLanguage = origLang
		rec.IMDb, rec.TMDB, rec.TVDB, rec.ReviewedEpisode = imdb, tmdb, tvdb, reviewed
		rec.BookHints.ISBN = books.ISBN(rec.BookHints.ISBN)
		item.AIORecord = rec
		if filtered {
			if !episodeMatch(rec) {
				continue
			}
			result.Total++
			if result.Total <= int64(q.Offset) || len(result.Items) >= q.Limit {
				continue
			}
		}
		result.Items = append(result.Items, item)
	}
	if err := rows.Err(); err != nil {
		return result, postgres.Wrap("read Torznab results", err)
	}
	if q.MaxResults > 0 {
		result.Total = min(result.Total, int64(q.MaxResults))
	}
	return result, nil
}
