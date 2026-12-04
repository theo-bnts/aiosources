package store

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/theo-bnts/aiosources/internal/books"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/music"
	"github.com/theo-bnts/aiosources/internal/software"
)

const aioPublishedMatch = `m.status='matched' AND m.fingerprint=t.fields_fingerprint AND m.revision=w.revision
AND NOT EXISTS(SELECT 1 FROM aiosources.aio_match_queue q WHERE q.provider_id=t.provider_id AND q.source_id=t.source_id) AND NOT w.adult`
const catalogReleaseSource = ` FROM aiosources.aio_matches m JOIN aiosources.torrents t USING(provider_id,source_id) WHERE m.work_id=w.id AND ` + aioPublishedMatch

// Localized labels do not change correspondence. A matching local alias is the
// query-language fallback, followed by the English primary title.
func catalogTitleLabel(locale, alias string) string {
	return `COALESCE(NULLIF(w.localized_titles->>` + locale + `,''),` + bookEditionTitle(locale) + `,` + alias + `,` + bookEditionTitle("'en'") + `,NULLIF(w.localized_titles->>'en',''),NULLIF(w.display_title,''),
 (SELECT title FROM aiosources.aio_titles WHERE work_id=w.id ORDER BY title LIMIT 1),'Untitled')`
}

func catalogQueryAlias(matching, normalized string) string {
	return `(SELECT title FROM (
 SELECT title,normalized FROM aiosources.aio_titles WHERE work_id=w.id
 UNION ALL SELECT title,normalized FROM aiosources.ol_editions WHERE w.media_type='book' AND work_keys && ARRAY(SELECT unnest(aiosources.ol_aliases(w.openlibrary_id)))
 ) local_titles WHERE ` + matching + ` ORDER BY public.similarity(` + normalized + `,normalized) DESC,length(normalized),title LIMIT 1)`
}

func catalogTitleColumns(locale, alias string) string {
	return `w.id,w.media_type,` + catalogTitleLabel(locale, alias) + `,` + bookWorkYears + `,COALESCE(w.tmdb_id,''),w.imdb_id,
 (SELECT count(*)` + catalogReleaseSource + `),ARRAY(SELECT DISTINCT t.provider_id` + catalogReleaseSource + ` ORDER BY t.provider_id),w.openlibrary_id,COALESCE(NULLIF(w.localized_posters->>split_part(` + locale + `,'-',1),''),NULLIF(w.localized_posters->>'en',''),w.poster_path),COALESCE(` + bookEditionLocalizedCover(locale) + `,NULLIF((w.book_data->>'cover')::bigint,0),0),CASE WHEN w.media_type='book' THEN ARRAY(SELECT a.name FROM aiosources.ol_authors a WHERE a.id=ANY(ARRAY(SELECT aiosources.ol_resolve(jsonb_array_elements_text(COALESCE(w.book_data->'author_keys','[]'))))) ORDER BY a.id) ELSE '{}'::text[] END,w.igdb_id,w.game_data->'platforms',w.musicbrainz_id,w.music_data,w.software_key,w.software_data`
}

func catalogYearFilter(year string) string {
	// Film years are alternatives. A series spans all locally known work,
	// season and episode years, including gaps between seasons.
	return `(` + year + `=ANY(w.years) OR (w.media_type='book' AND EXISTS(SELECT 1 FROM aiosources.ol_editions e WHERE e.work_keys && ARRAY(SELECT unnest(aiosources.ol_aliases(w.openlibrary_id))) AND e.year=` + year + `)) OR (w.media_type='tv' AND EXISTS(
 SELECT 1 FROM (SELECT unnest(w.years) AS year UNION ALL SELECT year FROM aiosources.aio_seasons WHERE work_id=w.id UNION ALL SELECT year FROM aiosources.aio_episodes WHERE work_id=w.id) known_years
 HAVING ` + year + ` BETWEEN min(year) AND max(year))))`
}

func scanCatalogTitle(row scanner, prefix ...any) (model.CatalogTitle, error) {
	var title model.CatalogTitle
	var poster string
	var cover int64
	var platforms, musicData, softwareData []byte
	dest := append(append([]any{}, prefix...), &title.ID, &title.Type, &title.Title, &title.Years, &title.TMDB, &title.IMDb, &title.Releases, &title.Providers, &title.OpenLibrary, &poster, &cover, &title.Authors, &title.IGDB, &platforms, &title.MusicBrainz, &musicData, &title.SoftwareKey, &softwareData)
	err := row.Scan(dest...)
	if err == nil && len(platforms) > 0 && string(platforms) != "null" {
		err = json.Unmarshal(platforms, &title.Platforms)
	}
	if err == nil && title.Type == "music" && len(musicData) > 0 && string(musicData) != "null" {
		var info model.MusicInformation
		if err = json.Unmarshal(musicData, &info); err == nil {
			title.Artists = info.Artists
			if len(title.Artists) == 0 && info.ArtistCredit != "" {
				title.Artists = []string{info.ArtistCredit}
			}
			title.MusicType = info.PrimaryType
			title.Labels = info.Labels
			title.DiscogsIDs = info.DiscogsIDs
			title.WikidataID = info.WikidataID
		}
	}
	if err == nil && title.Type == "software" && len(softwareData) > 0 && string(softwareData) != "null" {
		var info model.SoftwareInformation
		if err = json.Unmarshal(softwareData, &info); err == nil {
			title.Vendor = info.Vendor
			title.SoftwarePlatforms = info.Platforms
			title.Description = info.Description
			title.License = info.License
			title.LatestVersion = info.LatestVersion
			title.NVDCPE = info.NVDCPE
			title.WinGetID = info.WinGetID
			title.HomebrewCask = info.HomebrewCask
		}
	}
	title.Cover = model.CoverURL(title.Type, poster, cover)
	return title, err
}

func catalogWordFilter(normalized string, args []any) ([]any, string, string) {
	terms := []string{}
	anchor, longest := "", 0
	for _, word := range searchWords(normalized) {
		args = append(args, "%"+escapeSearchFragment.Replace(word)+"%")
		if len(word) > longest {
			longest = len(word)
			anchor = fmt.Sprintf("$%d", len(args))
		}
		terms = append(terms, fmt.Sprintf(`normalized LIKE $%d ESCAPE '\'`, len(args)))
	}
	if len(terms) < 2 || longest < 3 {
		anchor = ""
	}
	return args, strings.Join(terms, " AND "), anchor
}

func catalogWordStartFilter(normalized string, args []any) ([]any, string) {
	words := searchWords(normalized)
	if len(words) < 2 {
		return args, ""
	}
	terms := make([]string, 0, len(words))
	for _, word := range words {
		args = append(args, "% "+escapeSearchFragment.Replace(word)+"%")
		terms = append(terms, fmt.Sprintf(`(' '||normalized) LIKE $%d ESCAPE '\'`, len(args)))
	}
	return args, strings.Join(terms, " AND ")
}

// catalogTitlePrecisionSQL scores a normalized candidate title from highest to
// lowest match closeness without widening candidate discovery or adding extra scans:
//
//	8: exact normalized title match
//	7: exact title with leading article ("the luminest", "le brumelier")
//	6: starts with the full query phrase at a word boundary (with or without leading article)
//	4: full query phrase appears intact on word boundaries anywhere in the title
//	3: query starts a word or every query word matches at a word start
//	1: mid-word substring match
func catalogTitlePrecisionSQL(col, normalized, wordStarts string) string {
	esc := `replace(replace(replace(` + normalized + `,'\','\\'),'%','\%'),'_','\_')`
	prefixTier := col + ` LIKE ` + esc + `||'%' ESCAPE '\' OR (' '||` + col + `) LIKE '% '||` + esc + `||'%' ESCAPE '\'`
	if wordStarts != "" {
		prefixTier += ` OR (` + strings.ReplaceAll(wordStarts, "normalized", col) + `)`
	}
	return `CASE` +
		` WHEN ` + col + `=` + normalized + ` THEN 8` +
		` WHEN ` + col + ` IN ('the '||` + normalized + `,'a '||` + normalized + `,'an '||` + normalized + `,'le '||` + normalized + `,'la '||` + normalized + `,'les '||` + normalized + `,'l '||` + normalized + `) THEN 7` +
		` WHEN ` + col + ` LIKE ` + esc + `||' %' ESCAPE '\'` +
		` OR ` + col + ` LIKE 'the '||` + esc + `||' %' ESCAPE '\'` +
		` OR ` + col + ` LIKE 'a '||` + esc + `||' %' ESCAPE '\'` +
		` OR ` + col + ` LIKE 'an '||` + esc + `||' %' ESCAPE '\'` +
		` OR ` + col + ` LIKE 'le '||` + esc + `||' %' ESCAPE '\'` +
		` OR ` + col + ` LIKE 'la '||` + esc + `||' %' ESCAPE '\'` +
		` OR ` + col + ` LIKE 'les '||` + esc + `||' %' ESCAPE '\'` +
		` OR ` + col + ` LIKE 'l '||` + esc + `||' %' ESCAPE '\' THEN 6` +
		` WHEN (' '||` + col + `||' ') LIKE '% '||` + esc + `||' %' ESCAPE '\' THEN 4` +
		` WHEN ` + prefixTier + ` THEN 3` +
		` ELSE 1 END`
}

func hasTrigramAnchor(normalized string) bool {
	for _, word := range searchWords(normalized) {
		if len([]rune(word)) >= 3 {
			return true
		}
	}
	return false
}

// normalizeCatalogIdentity canonicalizes a user-supplied external work
// identifier (Open Library, software key/CPE/WinGet, MusicBrainz, Wikidata,
// Discogs, ISBN, and optionally barcode) for exact-match catalog lookups.
func normalizeCatalogIdentity(raw string, includeBarcode bool) string {
	identity := strings.TrimSpace(raw)
	if key := books.Key(identity); books.WorkKey(key) {
		identity = key
	} else if swKey := software.CanonicalSoftwareKey(identity); swKey != "" {
		identity = swKey
	} else if cpe := software.NVDCPE(identity); cpe != "" {
		identity = cpe
	} else if wg := software.WinGetID(identity); wg != "" {
		identity = wg
	} else if mbid := music.MBID(identity); mbid != "" {
		identity = mbid
	} else if wd := music.WikidataID(identity); wd != "" {
		identity = wd
	} else if did := music.DiscogsID(identity); did != "" {
		identity = did
	}
	if isbn := books.ISBN(identity); isbn != "" {
		identity = isbn
	} else if includeBarcode {
		if bc := music.Barcode(identity); bc != "" {
			identity = bc
		}
	}
	return identity
}

func (s *Store) CatalogTitles(ctx context.Context, opts model.ListOptions, normalized string, filters model.CatalogSearchFilters) (model.List[model.CatalogTitle], error) {
	opts = pageOptions(opts)
	result := model.List[model.CatalogTitle]{Items: []model.CatalogTitle{}, Limit: opts.Limit, Offset: opts.Offset}
	if !validSearchText(opts.Query, 500) || len([]rune(normalized)) < 2 || !model.ValidSelection(filters.Type, validBookQueryType) || (filters.Year != 0 && (filters.Year < 1000 || filters.Year > 9999)) {
		return result, model.ErrInvalid
	}
	locale := "en"
	if filters.Language != "" {
		locale = filters.Language
	}
	identity := normalizeCatalogIdentity(opts.Query, true)
	kinds := model.SelectionValues(filters.Type)
	media := []string{}
	formats := []string{}
	for _, kind := range kinds {
		if kind == "book" || kind == "ebook" || kind == "audiobook" {
			formats = append(formats, kind)
			kind = "book"
		}
		if !slices.Contains(media, kind) {
			media = append(media, kind)
		}
	}
	if filters.IncludeUnavailable {
		return s.catalogTitlesWithUnavailable(ctx, opts, identity, normalized, locale, media, formats, filters)
	}
	args, matching, anchor := catalogWordFilter(normalized, []any{identity, media, normalized})
	args, wordStarts := catalogWordStartFilter(normalized, args)
	includeBooks := len(media) == 0 || slices.Contains(media, "book")
	includeSoftware := len(media) == 0 || slices.Contains(media, "software")
	includeMusic := len(media) == 0 || slices.Contains(media, "music")
	titleMatching := strings.ReplaceAll(matching, "normalized ", "t.normalized ")
	var scopePrefix, filter string
	if hasTrigramAnchor(normalized) {
		// Index-first candidate discovery avoids materializing every matched work
		// and MusicBrainz/OpenLibrary graph on every search keystroke. Filter
		// raw candidates through aio_matches_published_work BEFORE touching
		// aio_works so broad queries like "star" never look up tens of thousands
		// of unmatched works.
		ctes := []string{}
		bookExtras := ""
		if includeBooks {
			bookExtras = bookCatalogCandidates("$1", "$3", matching, anchor, wordStarts)
		}
		softwareExtras := ""
		if includeSoftware {
			softwareExtras = softwareCatalogCandidates("$1", "$3", matching, wordStarts)
		}
		musicExtras := ""
		if includeMusic {
			ctes = append(ctes, catalogMatchedMusicScopeCTE)
			musicExtras = musicIndexedCatalogCandidates("$1", "$3", matching)
		}
		ctes = append(ctes, `matched_candidates AS MATERIALIZED(
 SELECT candidates.id,candidates.precision,candidates.text_sim,cm.match_count FROM (
  SELECT id,max(precision) AS precision,max(relevance) AS text_sim FROM (
   SELECT id,9 AS precision,1::real AS relevance FROM aiosources.aio_works WHERE (imdb_id<>'' AND imdb_id=$1) OR tmdb_id=$1 OR (tvdb_id<>'' AND tvdb_id=$1) OR (igdb_id<>'' AND igdb_id=$1)
   UNION ALL SELECT t.work_id,`+catalogTitlePrecisionSQL("t.normalized", "$3", wordStarts)+`,
   public.similarity($3,t.normalized) FROM aiosources.aio_titles t WHERE `+titleMatching+bookExtras+softwareExtras+musicExtras+`
  ) matches GROUP BY id
 ) candidates
 CROSS JOIN LATERAL (SELECT count(*)::integer AS match_count FROM aiosources.aio_matches m WHERE m.work_id=candidates.id AND m.status='matched' AND m.work_id IS NOT NULL) cm
 WHERE cm.match_count>0)`)
		scopePrefix = "WITH " + strings.Join(ctes, ",\n") + " "
		filter = ` FROM matched_candidates candidates
 JOIN aiosources.aio_works w ON w.id=candidates.id
 WHERE NOT w.adult AND (cardinality($2::text[])=0 OR w.media_type=ANY($2))
 AND EXISTS(SELECT 1` + catalogReleaseSource + `)`
	} else {
		// Very short queries without a 3-character trigram anchor cannot use
		// pg_trgm GIN indexes; keep them bounded to works present in the catalog.
		scopeCTEs := []string{
			catalogMatchedScope,
			`catalog_matched_works AS MATERIALIZED(
 SELECT w.id,w.media_type,w.imdb_id,w.tmdb_id,w.tvdb_id,w.igdb_id,w.software_key,m.match_count
 FROM catalog_matched_ids m JOIN aiosources.aio_works w ON w.id=m.id
 WHERE NOT w.adult AND (cardinality($2::text[])=0 OR w.media_type=ANY($2)))`,
		}
		bookExtras := ""
		if includeBooks {
			scopeCTEs = append(scopeCTEs, catalogBookScopeCTE)
			bookExtras = catalogBookCandidates("$1", "$3", matching, anchor, wordStarts)
		}
		softwareExtras := ""
		if includeSoftware {
			scopeCTEs = append(scopeCTEs, catalogSoftwareScopeCTE)
			softwareExtras = catalogSoftwareCandidates("$1", "$3", matching, wordStarts)
		}
		musicExtras := ""
		if includeMusic {
			scopeCTEs = append(scopeCTEs, catalogMusicScopeCTE)
			musicExtras = catalogMusicCandidates("$1", "$3", matching)
		}
		scopePrefix = "WITH " + strings.Join(scopeCTEs, ",\n") + " "
		filter = ` FROM (SELECT ranked.id,ranked.precision,ranked.text_sim,cm.match_count FROM (SELECT id,max(precision) AS precision,max(relevance) AS text_sim FROM (
 SELECT id,9 AS precision,1::real AS relevance FROM catalog_matched_works WHERE (imdb_id<>'' AND imdb_id=$1) OR tmdb_id=$1 OR (tvdb_id<>'' AND tvdb_id=$1) OR (igdb_id<>'' AND igdb_id=$1)
 UNION ALL SELECT t.work_id,` + catalogTitlePrecisionSQL("t.normalized", "$3", wordStarts) + `,
 public.similarity($3,t.normalized) FROM catalog_matched_works cm JOIN aiosources.aio_titles t ON t.work_id=cm.id WHERE ` + titleMatching + bookExtras + softwareExtras + musicExtras + `) matches GROUP BY id) ranked JOIN catalog_matched_ids cm ON cm.id=ranked.id) candidates
 JOIN aiosources.aio_works w ON w.id=candidates.id WHERE NOT w.adult AND (cardinality($2::text[])=0 OR w.media_type=ANY($2))
 AND EXISTS(SELECT 1` + catalogReleaseSource + `)`
	}
	allBookFormats := slices.Contains(formats, "book") && slices.Contains(formats, "ebook") && slices.Contains(formats, "audiobook")
	if len(formats) > 0 && !allBookFormats {
		args = append(args, formats)
		filter += " AND (w.media_type<>'book' OR EXISTS(SELECT 1" + catalogReleaseSource + " AND " + bookReleaseKindSQL("m") + fmt.Sprintf("=ANY($%d::text[])))", len(args))
	}
	if filters.Year != 0 {
		args = append(args, filters.Year)
		year := fmt.Sprintf("$%d::int", len(args))
		filter += ` AND ` + catalogYearFilter(year)
	}
	alias := catalogQueryAlias(matching, "$3")
	columns := catalogTitleColumns(fmt.Sprintf("$%d", len(args)+1), alias)

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return result, databaseError("begin catalog search", err)
	}
	defer rollback(tx)
	countArgs := append([]any{}, args...)
	args = append(args, locale, opts.Limit, opts.Offset)
	// Blend textual closeness with bounded log-popularity from catalog_matched_ids
	// within each precision tier so well-seeded titles surface ahead of obscure
	// homonyms without adding extra table scans.
	relevanceExpr := `(candidates.text_sim*0.55+least(ln(greatest(candidates.match_count,1)::double precision)/6.0,1.0)*0.45)::real`
	// The total and visible page share the same candidate search. In particular,
	// book editions/aliases must not be materialized twice for every search.
	pageSQL := scopePrefix + `SELECT page.total,page.precision,page.relevance,page.sort_year,` + columns + ` FROM (SELECT count(*) OVER() AS total,candidates.precision,` + relevanceExpr + ` AS relevance,COALESCE((SELECT min(y) FROM unnest(w.years) y),0) AS sort_year,w.id` + filter + fmt.Sprintf(` ORDER BY candidates.precision DESC,relevance DESC,sort_year DESC,w.id LIMIT $%d OFFSET $%d) page JOIN aiosources.aio_works w ON w.id=page.id ORDER BY page.precision DESC,page.relevance DESC,page.sort_year DESC,w.id`, len(args)-1, len(args))
	rows, err := tx.Query(ctx, pageSQL, args...)
	if err != nil {
		return result, databaseError("search catalog titles", err)
	}
	for rows.Next() {
		rank := &model.CatalogSearchRanking{}
		title, e := scanCatalogTitle(rows, &result.Total, &rank.Precision, &rank.Relevance, &rank.Year)
		if e != nil {
			rows.Close()
			return result, databaseError("read catalog title", e)
		}
		title.Ranking = rank
		result.Items = append(result.Items, title)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, databaseError("search catalog titles", err)
	}
	// An empty first page has an exact total of zero. Only an out-of-range
	// later page needs a separate count so pagination can recover correctly.
	if len(result.Items) == 0 && opts.Offset > 0 {
		if err = tx.QueryRow(ctx, scopePrefix+`SELECT count(*)`+filter, countArgs...).Scan(&result.Total); err != nil {
			return result, databaseError("count catalog titles", err)
		}
	}
	return result, databaseError("finish catalog search", tx.Commit(ctx))
}

// catalogTitlesWithUnavailable searches across all local metadata works in
// aio_works, including titles without currently matched source releases.
func (s *Store) catalogTitlesWithUnavailable(ctx context.Context, opts model.ListOptions, identity, normalized, locale string, media, formats []string, filters model.CatalogSearchFilters) (model.List[model.CatalogTitle], error) {
	result := model.List[model.CatalogTitle]{Items: []model.CatalogTitle{}, Limit: opts.Limit, Offset: opts.Offset}
	args := []any{identity, media, normalized}
	matching, anchor, wordStarts := "", "", ""
	if len([]rune(normalized)) < 3 {
		// Short 2-character queries cannot use pg_trgm GIN indexes for LIKE;
		// keep full-catalog search bounded to exact normalized titles and IDs.
		matching = "normalized = $3"
	} else {
		args, matching, anchor = catalogWordFilter(normalized, args)
		args, wordStarts = catalogWordStartFilter(normalized, args)
	}
	includeBooks := len(media) == 0 || slices.Contains(media, "book")
	includeSoftware := len(media) == 0 || slices.Contains(media, "software")
	includeMusic := len(media) == 0 || slices.Contains(media, "music")
	bookExtras := ""
	if includeBooks {
		bookExtras = bookCatalogCandidates("$1", "$3", matching, anchor)
	}
	softwareExtras := ""
	if includeSoftware {
		softwareExtras = softwareCatalogCandidates("$1", "$3", matching)
	}
	musicExtras := ""
	if includeMusic {
		musicExtras = musicCatalogCandidates("$1", "$3")
	}
	scopePrefix := ""
	titleMatching := strings.ReplaceAll(matching, "normalized ", "t.normalized ")
	filter := ` FROM (SELECT id,max(precision) AS precision,max(relevance) AS text_sim FROM (
 SELECT id,9 AS precision,1::real AS relevance FROM aiosources.aio_works WHERE (imdb_id<>'' AND imdb_id=$1) OR tmdb_id=$1 OR (tvdb_id<>'' AND tvdb_id=$1) OR (igdb_id<>'' AND igdb_id=$1)
 UNION ALL SELECT t.work_id,` + catalogTitlePrecisionSQL("t.normalized", "$3", wordStarts) + `,
 public.similarity($3,t.normalized) FROM aiosources.aio_titles t WHERE ` + titleMatching + bookExtras + softwareExtras + musicExtras + `) matches GROUP BY id) candidates
 JOIN aiosources.aio_works w ON w.id=candidates.id
 CROSS JOIN LATERAL (SELECT count(*)::integer AS match_count FROM aiosources.aio_matches m WHERE m.work_id=w.id AND m.status='matched' AND m.work_id IS NOT NULL) cm
 WHERE NOT w.adult AND (cardinality($2::text[])=0 OR w.media_type=ANY($2))`
	allBookFormats := slices.Contains(formats, "book") && slices.Contains(formats, "ebook") && slices.Contains(formats, "audiobook")
	if len(formats) > 0 && !allBookFormats {
		args = append(args, formats)
		filter += " AND (w.media_type<>'book' OR NOT EXISTS(SELECT 1" + catalogReleaseSource + ") OR EXISTS(SELECT 1" + catalogReleaseSource + " AND " + bookReleaseKindSQL("m") + fmt.Sprintf("=ANY($%d::text[])))", len(args))
	}
	if filters.Year != 0 {
		args = append(args, filters.Year)
		year := fmt.Sprintf("$%d::int", len(args))
		filter += ` AND ` + catalogYearFilter(year)
	}
	alias := catalogQueryAlias(matching, "$3")
	columns := catalogTitleColumns(fmt.Sprintf("$%d", len(args)+1), alias)

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return result, databaseError("begin full catalog search", err)
	}
	defer rollback(tx)
	countArgs := append([]any{}, args...)
	args = append(args, locale, opts.Limit, opts.Offset)
	relevanceExpr := `(candidates.text_sim*0.55+least(ln(greatest(COALESCE(cm.match_count,0),1)::double precision)/6.0,1.0)*0.45)::real`
	pageSQL := scopePrefix + `SELECT page.total,page.precision,page.relevance,page.sort_year,` + columns + ` FROM (SELECT count(*) OVER() AS total,candidates.precision,(COALESCE(cm.match_count,0)>0) AS has_releases,` + relevanceExpr + ` AS relevance,COALESCE((SELECT min(y) FROM unnest(w.years) y),0) AS sort_year,w.id` + filter + fmt.Sprintf(` ORDER BY candidates.precision DESC,has_releases DESC,relevance DESC,sort_year DESC,w.id LIMIT $%d OFFSET $%d) page JOIN aiosources.aio_works w ON w.id=page.id ORDER BY page.precision DESC,page.has_releases DESC,page.relevance DESC,page.sort_year DESC,w.id`, len(args)-1, len(args))
	rows, err := tx.Query(ctx, pageSQL, args...)
	if err != nil {
		return result, databaseError("search full catalog titles", err)
	}
	for rows.Next() {
		rank := &model.CatalogSearchRanking{}
		title, e := scanCatalogTitle(rows, &result.Total, &rank.Precision, &rank.Relevance, &rank.Year)
		if e != nil {
			rows.Close()
			return result, databaseError("read full catalog title", e)
		}
		title.Ranking = rank
		result.Items = append(result.Items, title)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, databaseError("search full catalog titles", err)
	}
	if len(result.Items) == 0 && opts.Offset > 0 {
		if err = tx.QueryRow(ctx, scopePrefix+`SELECT count(*)`+filter, countArgs...).Scan(&result.Total); err != nil {
			return result, databaseError("count full catalog titles", err)
		}
	}
	return result, databaseError("finish full catalog search", tx.Commit(ctx))
}

func (s *Store) CatalogTitle(ctx context.Context, id int64, locales ...string) (model.CatalogTitle, error) {
	return s.catalogTitleByID(ctx, id, true, locales...)
}

// CatalogWork reads a non-adult local catalog work even when it has no matched
// source releases yet (used for release alerts).
func (s *Store) CatalogWork(ctx context.Context, id int64, locales ...string) (model.CatalogTitle, error) {
	return s.catalogTitleByID(ctx, id, false, locales...)
}

func (s *Store) catalogTitleByID(ctx context.Context, id int64, requireReleases bool, locales ...string) (model.CatalogTitle, error) {
	locale := "en"
	if len(locales) > 0 && locales[0] != "" {
		locale = locales[0]
	}
	args := []any{id, locale}
	alias := "NULL"
	if len(locales) > 1 && locales[1] != "" && len(locales[1]) <= 500 {
		var matching string
		args, matching, _ = catalogWordFilter(locales[1], append(args, locales[1]))
		if matching != "" {
			alias = catalogQueryAlias(matching, "$3")
		}
	}
	releaseClause := ""
	if requireReleases {
		releaseClause = ` AND EXISTS(SELECT 1` + catalogReleaseSource + `)`
	}
	title, err := scanCatalogTitle(s.pool.QueryRow(ctx, `SELECT `+catalogTitleColumns("$2", alias)+` FROM aiosources.aio_works w WHERE w.id=$1 AND NOT w.adult`+releaseClause, args...))
	return title, databaseError("read catalog title", err)
}

type CatalogRecord struct {
	model.AIORecord
	OccurrenceID string
}

func (s *Store) CatalogRecords(ctx context.Context, id int64) ([]CatalogRecord, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+aioRecordColumns+`,`+aioPropagatedColumns+`,w.original_language,t.occurrence_id,w.imdb_id,COALESCE(w.tmdb_id,''),w.tvdb_id FROM aiosources.aio_works w JOIN aiosources.aio_matches m ON m.work_id=w.id JOIN aiosources.torrents t USING(provider_id,source_id)`+aioPropagatedJoin+` WHERE w.id=$1 AND `+aioPublishedMatch+` ORDER BY COALESCE(t.search_published_at,t.first_seen_at) DESC,t.provider_id,t.source_id`, id)
	if err != nil {
		return nil, databaseError("find catalog releases", err)
	}
	out := []CatalogRecord{}
	records := []model.AIORecord{}
	for rows.Next() {
		var propAudio, propSubs []string
		var origLang, occurrence, imdb, tmdb, tvdb string
		record, e := scanAIORecord(rows, &propAudio, &propSubs, &origLang, &occurrence, &imdb, &tmdb, &tvdb)
		if e != nil {
			rows.Close()
			return nil, databaseError("read catalog release", e)
		}
		record.PropagatedLanguages, record.PropagatedSubtitleLanguages = propAudio, propSubs
		record.OriginalLanguage = origLang
		record.IMDb, record.TMDB, record.TVDB = imdb, tmdb, tvdb
		out = append(out, CatalogRecord{AIORecord: record, OccurrenceID: occurrence})
		records = append(records, record)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, databaseError("find catalog releases", err)
	}
	if err = s.applyAIOEpisodeReviews(ctx, records); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].AIORecord = records[i]
	}
	return out, nil
}
