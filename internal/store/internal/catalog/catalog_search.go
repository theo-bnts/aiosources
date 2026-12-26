package catalog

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
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

const PublishedMatch = `m.status='matched' AND m.fingerprint=t.fields_fingerprint AND m.revision=w.revision
AND NOT EXISTS(SELECT 1 FROM aiosources.aio_pending_identifications q WHERE q.provider_id=t.provider_id AND q.source_id=t.source_id) AND NOT w.adult`
const ReleaseSource = ` FROM aiosources.aio_matches m JOIN aiosources.torrents t USING(provider_id,source_id) WHERE m.work_id=w.id AND ` + PublishedMatch

const catalogNonTVReleaseSummary = ` LEFT JOIN LATERAL (
 SELECT count(*) AS releases,COALESCE(array_agg(DISTINCT t.provider_id ORDER BY t.provider_id),'{}'::text[]) AS providers
 FROM aiosources.aio_matches m
 JOIN aiosources.torrents t USING(provider_id,source_id)
 WHERE w.media_type<>'tv' AND m.work_id=w.id AND ` + PublishedMatch + `
) pub_other ON w.media_type<>'tv'`

func catalogTVReleaseSummary(workAlias, guardCond string) string {
	publishedMatch := strings.NewReplacer("w.revision", workAlias+".revision", "w.adult", workAlias+".adult").Replace(PublishedMatch)
	return `SELECT count(*)::bigint AS releases,COALESCE(array_agg(DISTINCT tv.provider_id ORDER BY tv.provider_id),'{}'::text[]) AS providers,
  count(*) FILTER (WHERE tv.ep_key LIKE 'e:%')::bigint AS episode_torrents,
  count(DISTINCT tv.ep_key) FILTER (WHERE tv.ep_key LIKE 'e:%')::bigint AS episodes,
  count(DISTINCT tv.ep_key) FILTER (WHERE tv.ep_key LIKE 's:%')::bigint AS seasons
 FROM (
  SELECT t.provider_id,` + TVEpisodeKeySQL("rev", "ek") + ` AS ep_key
  FROM aiosources.aio_matches m
  JOIN aiosources.torrents t USING(provider_id,source_id)
  LEFT JOIN aiosources.torrent_episode_keys ek ON ek.provider_id=t.provider_id AND ek.source_id=t.source_id
  LEFT JOIN (` + CurrentEpisodeReviewsSQL + `) rev ON rev.provider_id=t.provider_id AND rev.source_id=t.source_id
  WHERE ` + guardCond + ` AND m.work_id=` + workAlias + `.id AND ` + publishedMatch + `
 ) tv`
}

// Count releases and list their sources in one pass over the visible page.
// An unavailable title still has a row, with zero releases and an empty array.
var catalogReleaseSummary = ` LEFT JOIN LATERAL (
 ` + catalogTVReleaseSummary("w", "w.media_type='tv'") + `
) pub_tv ON w.media_type='tv'` + catalogNonTVReleaseSummary

// Localized labels do not change correspondence. A matching local alias is the
// query-language fallback, followed by the English primary title.
func buildCatalogTitleLabel(locale, localBookTitle, enBookTitle, alias string) string {
	return `COALESCE(NULLIF(w.localized_titles->>` + locale + `,''),` + localBookTitle + `,` + alias + `,` + enBookTitle + `,NULLIF(w.localized_titles->>'en',''),NULLIF(w.display_title,''),
 (SELECT title FROM aiosources.aio_titles WHERE work_id=w.id ORDER BY title LIMIT 1),'Untitled')`
}

func TitleLabel(locale, alias string) string {
	return buildCatalogTitleLabel(locale, BookEditionTitle(locale), BookEditionTitle("'en'"), alias)
}

func TitleLabelFromLateral(locale, alias string) string {
	return buildCatalogTitleLabel(locale, "be.local_title", "be.en_title", alias)
}

func QueryAlias(matching, normalized string) string {
	return `(SELECT title FROM (
 SELECT title,normalized FROM aiosources.aio_titles WHERE work_id=w.id
 UNION ALL SELECT title,normalized FROM aiosources.ol_editions WHERE w.media_type='book' AND work_keys && ARRAY(SELECT unnest(aiosources.ol_aliases(w.openlibrary_id)))
 ) local_titles WHERE ` + matching + ` ORDER BY public.similarity(` + normalized + `,normalized) DESC,length(normalized),title LIMIT 1)`
}

func catalogTitleColumns(locale, alias string, tvFromPage bool) string {
	tvPrefix := "pub_tv"
	if tvFromPage {
		tvPrefix = "page"
	}
	return `w.id,w.media_type,` + TitleLabelFromLateral(locale, alias) + `,` + BookEditionWorkYears + `,COALESCE(w.tmdb_id,''),w.imdb_id,
 COALESCE(CASE WHEN w.media_type='tv' THEN ` + tvPrefix + `.releases ELSE pub_other.releases END,0),COALESCE(CASE WHEN w.media_type='tv' THEN ` + tvPrefix + `.providers ELSE pub_other.providers END,'{}'::text[]),COALESCE(` + tvPrefix + `.episode_torrents,0),COALESCE(` + tvPrefix + `.episodes,0),COALESCE(` + tvPrefix + `.seasons,0),w.openlibrary_id,COALESCE(NULLIF(w.localized_posters->>split_part(` + locale + `,'-',1),''),NULLIF(w.localized_posters->>'en',''),w.poster_path),COALESCE(be.cover,NULLIF((w.book_data->>'cover')::bigint,0),0),CASE WHEN w.media_type='book' THEN ARRAY(SELECT a.name FROM aiosources.ol_authors a WHERE a.id=ANY(ARRAY(SELECT aiosources.ol_resolve(jsonb_array_elements_text(COALESCE(w.book_data->'author_keys','[]'))))) ORDER BY a.id) ELSE '{}'::text[] END,w.igdb_id,w.game_data->'platforms',w.musicbrainz_id,w.music_data,w.software_key,w.software_data`
}

func YearFilter(year string) string {
	// Film years are alternatives. A series spans all locally known work,
	// season and episode years, including gaps between seasons.
	return `(` + year + `=ANY(w.years) OR (w.media_type='book' AND EXISTS(SELECT 1 FROM aiosources.ol_editions e WHERE e.work_keys && ARRAY(SELECT unnest(aiosources.ol_aliases(w.openlibrary_id))) AND e.year=` + year + `)) OR (w.media_type='tv' AND EXISTS(
 SELECT 1 FROM (SELECT unnest(w.years) AS year UNION ALL SELECT year FROM aiosources.aio_seasons WHERE work_id=w.id UNION ALL SELECT year FROM aiosources.aio_episodes WHERE work_id=w.id) known_years
 HAVING ` + year + ` BETWEEN min(year) AND max(year))))`
}

func scanCatalogTitle(row pgx.Row, prefix ...any) (model.CatalogTitle, error) {
	var title model.CatalogTitle
	var poster string
	var cover, epTorrents, epCount, seasonCount int64
	var platforms, musicData, softwareData []byte
	dest := append(append([]any{}, prefix...), &title.ID, &title.Type, &title.Title, &title.Years, &title.TMDB, &title.IMDb, &title.Releases, &title.Providers, &epTorrents, &epCount, &seasonCount, &title.OpenLibrary, &poster, &cover, &title.Authors, &title.IGDB, &platforms, &title.MusicBrainz, &musicData, &title.SoftwareKey, &softwareData)
	err := row.Scan(dest...)
	if err == nil && title.Type == "tv" {
		title.Episodes = epCount
		title.SeasonCount = seasonCount
		title.TorrentsPerEpisode, title.TorrentsPerSeason = computeTVActivityRates(title.Type, title.Releases, epTorrents, epCount, seasonCount)
	}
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

func longestCatalogWord(words []string) string {
	longest := ""
	for _, word := range words {
		if len(word) > len(longest) {
			longest = word
		}
	}
	return longest
}

func WordFilter(normalized string, args []any) ([]any, string, string) {
	words := searchWords(normalized)
	longest := longestCatalogWord(words)
	terms := []string{}
	anchor := ""
	for _, word := range words {
		args = append(args, "%"+EscapeSearchFragment.Replace(word)+"%")
		if word == longest && anchor == "" && len(words) > 1 && len(longest) >= 3 {
			anchor = fmt.Sprintf("$%d", len(args))
		}
		terms = append(terms, fmt.Sprintf(`normalized LIKE $%d ESCAPE '\'`, len(args)))
	}
	return args, strings.Join(terms, " AND "), anchor
}

func WordStartFilter(normalized string, args []any) ([]any, string) {
	words := searchWords(normalized)
	if len(words) < 2 {
		return args, ""
	}
	terms := make([]string, 0, len(words))
	for _, word := range words {
		args = append(args, "% "+EscapeSearchFragment.Replace(word)+"%")
		terms = append(terms, fmt.Sprintf(`(' '||normalized) LIKE $%d ESCAPE '\'`, len(args)))
	}
	return args, strings.Join(terms, " AND ")
}

// identifierPrecision ranks an identifier above every title. A plain number is
// as likely a title ("113"), so an exact title comes before that identifier.
func identifierPrecision(identity string) string {
	if strings.Trim(identity, "0123456789") == "" {
		return "7"
	}
	return "9"
}

// WorkIdentifierCandidates finds a film, series or game by its identifier.
func WorkIdentifierCandidates(queryArg, identity string) string {
	return strings.ReplaceAll(`SELECT id,`+identifierPrecision(identity)+` AS precision,1::real AS relevance FROM aiosources.aio_works WHERE (imdb_id<>'' AND imdb_id=$1) OR tmdb_id=$1 OR (tvdb_id<>'' AND tvdb_id=$1) OR (igdb_id<>'' AND igdb_id=$1)`, "$1", queryArg)
}

// TitlePrecisionSQL scores a normalized candidate title from highest to
// lowest match closeness without widening candidate discovery or adding extra scans:
//
//	8: exact normalized title match
//	7: exact title with leading article ("the luminest", "le brumelier")
//	6: starts with the full query phrase at a word boundary (with or without leading article)
//	4: full query phrase appears intact on word boundaries anywhere in the title
//	3: query starts a word or every query word matches at a word start
//	1: mid-word substring match
func TitlePrecisionSQL(col, normalized, wordStarts string) string {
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

// NormalizeCatalogIdentity canonicalizes a user-supplied external work
// identifier (Open Library, software key/CPE/WinGet, MusicBrainz, Wikidata,
// Discogs, ISBN, and optionally barcode) for exact-match catalog lookups.
func NormalizeCatalogIdentity(raw string, includeBarcode bool) string {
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

func (s *Reader) CatalogTitles(ctx context.Context, opts model.ListOptions, normalized string, filters model.CatalogSearchFilters) (model.List[model.CatalogTitle], error) {
	opts = postgres.PageOptions(opts)
	result := model.List[model.CatalogTitle]{Items: []model.CatalogTitle{}, Limit: opts.Limit, Offset: opts.Offset}
	if !ValidSearchText(opts.Query, 500) || len([]rune(normalized)) < 2 || !model.ValidSelection(filters.Type, validBookQueryType) || (filters.Year != 0 && (filters.Year < 1000 || filters.Year > 9999)) {
		return result, model.ErrInvalid
	}
	locale := "en"
	if filters.Language != "" {
		locale = filters.Language
	}
	identity := NormalizeCatalogIdentity(opts.Query, true)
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
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return result, postgres.Wrap("begin catalog search", err)
	}
	defer postgres.Rollback(tx)
	var candidates catalogTitleCandidates
	if filters.IncludeUnavailable {
		candidates = allCatalogCandidates(identity, normalized, media)
	} else {
		localBooks, err := useLocalBookScope(ctx, tx, normalized, media)
		if err != nil {
			return result, err
		}
		candidates = availableCatalogCandidates(identity, normalized, media, localBooks)
	}
	filter, args := candidates.filter, candidates.args
	allBookFormats := slices.Contains(formats, "book") && slices.Contains(formats, "ebook") && slices.Contains(formats, "audiobook")
	if len(formats) > 0 && !allBookFormats {
		args = append(args, formats)
		filter += " AND (w.media_type<>'book'"
		if filters.IncludeUnavailable {
			filter += " OR NOT EXISTS(SELECT 1" + ReleaseSource + ")"
		}
		filter += " OR EXISTS(SELECT 1" + ReleaseSource + " AND " + BookReleaseKindSQL("m") + fmt.Sprintf("=ANY($%d::text[])))", len(args))
	}
	if filters.Year != 0 {
		args = append(args, filters.Year)
		year := fmt.Sprintf("$%d::int", len(args))
		filter += ` AND ` + YearFilter(year)
	}
	includeTV := len(media) == 0 || slices.Contains(media, "tv")
	alias := QueryAlias(candidates.matching, "$3")
	localeParam := fmt.Sprintf("$%d", len(args)+1)
	columns := catalogTitleColumns(localeParam, alias, includeTV)

	countArgs := args
	args = append(args, locale, opts.Limit, opts.Offset)
	// Rank once before fetching releases. When the search includes the whole
	// metadata catalog, prefer available works within each precision tier.
	matchCount := "candidates.match_count"
	availability, crAvailability, crOrderAvailability, pageOrderAvailability := "", "", "", ""
	if filters.IncludeUnavailable {
		matchCount = "COALESCE(cm.match_count,0)"
		availability = "(" + matchCount + ">0) AS has_releases,"
		crAvailability = "cr.has_releases,"
		crOrderAvailability = "cr.has_releases DESC,"
		pageOrderAvailability = "page.has_releases DESC,"
	}
	var pageSQL string
	if !includeTV {
		pageSQL = candidates.scope + `SELECT page.total,page.precision,page.relevance,page.sort_year,` + columns + `
 FROM (SELECT count(*) OVER() AS total,cr.precision,` + crAvailability + `
  (cr.text_sim*0.55+least(ln(greatest(cr.match_count::double precision,1.0))/6.0,1.0)*0.45)::real AS relevance,
  cr.sort_year,cr.id
  FROM (SELECT candidates.precision,` + availability + `candidates.text_sim,` + matchCount + ` AS match_count,
   w.id,w.media_type,w.revision,w.adult,COALESCE((SELECT min(y) FROM unnest(w.years) y),0) AS sort_year` + filter + `) cr
  ORDER BY cr.precision DESC,` + crOrderAvailability + `relevance DESC,cr.sort_year DESC,cr.id` +
			fmt.Sprintf(` LIMIT $%d OFFSET $%d`, len(args)-1, len(args)) + `) page
 JOIN aiosources.aio_works w ON w.id=page.id` + BookEditionLateral(localeParam) + catalogReleaseSummary + `
 ORDER BY page.precision DESC,` + pageOrderAvailability + `page.relevance DESC,page.sort_year DESC,w.id`
	} else {
		ctePrefix := "WITH "
		if strings.TrimSpace(candidates.scope) != "" {
			ctePrefix = strings.TrimRight(candidates.scope, " \n\t") + ",\n"
		}
		tierGroupCols, tierOrderCols, tierJoinCond, crHasReleasesGuard := "precision", "precision DESC", "tb.precision=cr.precision", ""
		if filters.IncludeUnavailable {
			tierGroupCols = "precision,has_releases"
			tierOrderCols = "precision DESC,has_releases DESC"
			tierJoinCond = "tb.precision=cr.precision AND tb.has_releases=cr.has_releases"
			crHasReleasesGuard = " AND cr.has_releases"
		}
		limitParam := fmt.Sprintf("$%d", len(args)-1)
		offsetParam := fmt.Sprintf("$%d", len(args))
		windowCond := fmt.Sprintf("prev_rows < (%s::bigint + %s::bigint) AND cum_rows > %s::bigint", limitParam, offsetParam, offsetParam)
		pageOffset := fmt.Sprintf("GREATEST(%s::bigint - COALESCE((SELECT min(prev_rows) FROM tier_bounds WHERE %s),0),0)", offsetParam, windowCond)
		tvGuard := "cr.media_type='tv'" + crHasReleasesGuard
		tvRankJoin := ` LEFT JOIN LATERAL (
 ` + catalogTVReleaseSummary("cr", tvGuard) + `
) tv_rank ON ` + tvGuard
		scoreTorrents := `CASE WHEN cr.media_type='tv' THEN COALESCE(tv_rank.releases,0)::bigint ELSE cr.match_count::bigint END`
		activityScore := TVActivityScoreSQL("cr.media_type", scoreTorrents, "COALESCE(tv_rank.episode_torrents,0)", "COALESCE(tv_rank.episodes,0)", "COALESCE(tv_rank.seasons,0)")
		pageSQL = ctePrefix + `filtered_cr AS MATERIALIZED (
 SELECT candidates.precision,` + availability + `candidates.text_sim,` + matchCount + ` AS match_count,
  w.id,w.media_type,w.revision,w.adult,COALESCE((SELECT min(y) FROM unnest(w.years) y),0) AS sort_year` + filter + `
),
tier_bounds AS MATERIALIZED (
 SELECT ` + tierGroupCols + `,
  COALESCE(sum(count(*)) OVER (ORDER BY ` + tierOrderCols + ` ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING),0)::bigint AS prev_rows,
  sum(count(*)) OVER (ORDER BY ` + tierOrderCols + ` ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW)::bigint AS cum_rows,
  sum(count(*)) OVER ()::bigint AS total_rows
 FROM filtered_cr
 GROUP BY ` + tierGroupCols + `
),
active_cr AS (
 SELECT cr.*,tb.total_rows
 FROM filtered_cr cr
 JOIN tier_bounds tb ON ` + tierJoinCond + `
 WHERE ` + strings.ReplaceAll(strings.ReplaceAll(windowCond, "prev_rows", "tb.prev_rows"), "cum_rows", "tb.cum_rows") + `
)
SELECT page.total,page.precision,page.relevance,page.sort_year,` + columns + `
 FROM (SELECT cr.total_rows AS total,cr.precision,` + crAvailability + `
  (cr.text_sim*0.55+least(ln(greatest(` + activityScore + `,1.0))/6.0,1.0)*0.45)::real AS relevance,
  cr.sort_year,cr.id,
  COALESCE(tv_rank.releases,0)::bigint AS releases,
  COALESCE(tv_rank.providers,'{}'::text[]) AS providers,
  COALESCE(tv_rank.episode_torrents,0)::bigint AS episode_torrents,
  COALESCE(tv_rank.episodes,0)::bigint AS episodes,
  COALESCE(tv_rank.seasons,0)::bigint AS seasons
  FROM active_cr cr` + tvRankJoin + `
  ORDER BY cr.precision DESC,` + crOrderAvailability + `relevance DESC,cr.sort_year DESC,cr.id` +
			fmt.Sprintf(` LIMIT %s OFFSET %s`, limitParam, pageOffset) + `) page
 JOIN aiosources.aio_works w ON w.id=page.id` + BookEditionLateral(localeParam) + catalogNonTVReleaseSummary + `
 ORDER BY page.precision DESC,` + pageOrderAvailability + `page.relevance DESC,page.sort_year DESC,w.id`
	}
	rows, err := tx.Query(ctx, pageSQL, args...)
	if err != nil {
		return result, postgres.Wrap("search catalog titles", err)
	}
	for rows.Next() {
		rank := &model.CatalogSearchRanking{}
		title, e := scanCatalogTitle(rows, &result.Total, &rank.Precision, &rank.Relevance, &rank.Year)
		if e != nil {
			rows.Close()
			return result, postgres.Wrap("read catalog title", e)
		}
		title.Ranking = rank
		result.Items = append(result.Items, title)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, postgres.Wrap("search catalog titles", err)
	}
	// An empty first page has an exact total of zero. Only an out-of-range
	// later page needs a separate count so pagination can recover correctly.
	if len(result.Items) == 0 && opts.Offset > 0 {
		if err = tx.QueryRow(ctx, candidates.scope+`SELECT count(*)`+filter, countArgs...).Scan(&result.Total); err != nil {
			return result, postgres.Wrap("count catalog titles", err)
		}
	}
	return result, postgres.Wrap("finish catalog search", tx.Commit(ctx))
}

// Both searches return ranked candidate IDs. The shared pagination path
// applies the same filters, localized labels and release visibility rules.
type catalogTitleCandidates struct {
	scope, filter, matching string
	args                    []any
}

func availableCatalogCandidates(identity, normalized string, media []string, localBooks bool) catalogTitleCandidates {
	args, matching, anchor := WordFilter(normalized, []any{identity, media, normalized})
	wordPattern := anchor
	if wordPattern == "" {
		wordPattern = fmt.Sprintf("$%d", len(args))
	}
	args, wordStarts := WordStartFilter(normalized, args)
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
		if localBooks {
			ctes = append(ctes, catalogMatchedScope, catalogBookScopeCTE)
			bookExtras = BookCandidates("$1", "$3", matching, anchor, wordStarts)
		} else if includeBooks {
			bookExtras = BookCatalogCandidates("$1", "$3", matching, anchor, wordStarts)
		}
		softwareExtras := ""
		if includeSoftware {
			softwareExtras = SoftwareCatalogCandidates("$1", "$3", matching, wordStarts)
		}
		musicExtras := ""
		if includeMusic {
			ctes = append(ctes, catalogMatchedMusicScopeCTE)
			var ids MusicIdentifiers
			ids, args = BindMusicIdentifiers("$1", identity, args)
			musicExtras = musicIndexedCatalogCandidates(ids, "$3", matching, wordPattern)
		}
		ctes = append(ctes, `matched_candidates AS MATERIALIZED(
 SELECT candidates.id,candidates.precision,candidates.text_sim,cm.match_count FROM (
  SELECT id,max(precision) AS precision,max(relevance) AS text_sim FROM (
   `+WorkIdentifierCandidates("$1", identity)+`
   UNION ALL SELECT t.work_id,`+TitlePrecisionSQL("t.normalized", "$3", wordStarts)+`,
   public.similarity($3,t.normalized) FROM aiosources.aio_titles t WHERE `+titleMatching+bookExtras+softwareExtras+musicExtras+`
  ) matches GROUP BY id
 ) candidates
 CROSS JOIN LATERAL (SELECT count(*)::integer AS match_count FROM aiosources.aio_matches m WHERE m.work_id=candidates.id AND m.status='matched' AND m.work_id IS NOT NULL) cm
 WHERE cm.match_count>0)`)
		scopePrefix = "WITH " + strings.Join(ctes, ",\n") + " "
		filter = ` FROM matched_candidates candidates
 JOIN aiosources.aio_works w ON w.id=candidates.id
 WHERE NOT w.adult AND (cardinality($2::text[])=0 OR w.media_type=ANY($2))
 AND EXISTS(SELECT 1` + ReleaseSource + `)`
	} else {
		// Very short queries without a 3-character trigram anchor cannot use
		// pg_trgm GIN indexes; keep them bounded to works present in the catalog.
		scopeCTEs := []string{
			catalogMatchedScope,
			`catalog_matched_works AS MATERIALIZED(
 SELECT w.id,w.media_type
 FROM catalog_matched_ids m JOIN aiosources.aio_works w ON w.id=m.id
 WHERE NOT w.adult AND (cardinality($2::text[])=0 OR w.media_type=ANY($2)))`,
		}
		bookExtras := ""
		if includeBooks {
			scopeCTEs = append(scopeCTEs, catalogBookScopeCTE)
			bookExtras = BookCandidates("$1", "$3", matching, anchor, wordStarts)
		}
		softwareExtras := ""
		if includeSoftware {
			scopeCTEs = append(scopeCTEs, catalogSoftwareScopeCTE)
			softwareExtras = catalogSoftwareCandidates("$1", "$3", matching, wordStarts)
		}
		musicExtras := ""
		if includeMusic {
			scopeCTEs = append(scopeCTEs, catalogMusicScopeCTE)
			var ids MusicIdentifiers
			ids, args = BindMusicIdentifiers("$1", identity, args)
			musicExtras = catalogMusicCandidates(ids, "$3", matching)
		}
		scopePrefix = "WITH " + strings.Join(scopeCTEs, ",\n") + " "
		filter = ` FROM (SELECT ranked.id,ranked.precision,ranked.text_sim,cm.match_count FROM (SELECT id,max(precision) AS precision,max(relevance) AS text_sim FROM (
 ` + WorkIdentifierCandidates("$1", identity) + `
 UNION ALL SELECT t.work_id,` + TitlePrecisionSQL("t.normalized", "$3", wordStarts) + `,
 public.similarity($3,t.normalized) FROM catalog_matched_works cm JOIN aiosources.aio_titles t ON t.work_id=cm.id WHERE ` + titleMatching + bookExtras + softwareExtras + musicExtras + `) matches GROUP BY id) ranked JOIN catalog_matched_ids cm ON cm.id=ranked.id) candidates
 JOIN aiosources.aio_works w ON w.id=candidates.id WHERE NOT w.adult AND (cardinality($2::text[])=0 OR w.media_type=ANY($2))
 AND EXISTS(SELECT 1` + ReleaseSource + `)`
	}
	return catalogTitleCandidates{scope: scopePrefix, filter: filter, matching: matching, args: args}
}

func allCatalogCandidates(identity, normalized string, media []string) catalogTitleCandidates {
	args := []any{identity, media, normalized}
	matching, anchor, wordStarts := "", "", ""
	if len([]rune(normalized)) < 3 {
		// Short 2-character queries cannot use pg_trgm GIN indexes for LIKE;
		// keep full-catalog search bounded to exact normalized titles and IDs.
		matching = "normalized = $3"
	} else {
		args, matching, anchor = WordFilter(normalized, args)
		args, wordStarts = WordStartFilter(normalized, args)
	}
	includeBooks := len(media) == 0 || slices.Contains(media, "book")
	includeSoftware := len(media) == 0 || slices.Contains(media, "software")
	includeMusic := len(media) == 0 || slices.Contains(media, "music")
	bookExtras := ""
	if includeBooks {
		bookExtras = BookCatalogCandidates("$1", "$3", matching, anchor, wordStarts)
	}
	softwareExtras := ""
	if includeSoftware {
		softwareExtras = SoftwareCatalogCandidates("$1", "$3", matching, wordStarts)
	}
	musicExtras := ""
	if includeMusic {
		var ids MusicIdentifiers
		ids, args = BindMusicIdentifiers("$1", identity, args)
		musicExtras = MusicCatalogCandidates(ids, "$3")
	}
	titleMatching := strings.ReplaceAll(matching, "normalized ", "t.normalized ")
	filter := ` FROM (SELECT id,max(precision) AS precision,max(relevance) AS text_sim FROM (
 ` + WorkIdentifierCandidates("$1", identity) + `
 UNION ALL SELECT t.work_id,` + TitlePrecisionSQL("t.normalized", "$3", wordStarts) + `,
 public.similarity($3,t.normalized) FROM aiosources.aio_titles t WHERE ` + titleMatching + bookExtras + softwareExtras + musicExtras + `) matches GROUP BY id) candidates
 JOIN aiosources.aio_works w ON w.id=candidates.id
 CROSS JOIN LATERAL (SELECT count(*)::integer AS match_count FROM aiosources.aio_matches m WHERE m.work_id=w.id AND m.status='matched' AND m.work_id IS NOT NULL) cm
 WHERE NOT w.adult AND (cardinality($2::text[])=0 OR w.media_type=ANY($2))`
	return catalogTitleCandidates{filter: filter, matching: matching, args: args}
}

func (s *Reader) CatalogTitle(ctx context.Context, id int64, locales ...string) (model.CatalogTitle, error) {
	return s.catalogTitleByID(ctx, id, true, locales...)
}

// CatalogWork reads a non-adult local catalog work even when it has no matched
// source releases, as release alerts and the release list of an open page need.
func (s *Reader) CatalogWork(ctx context.Context, id int64, locales ...string) (model.CatalogTitle, error) {
	return s.catalogTitleByID(ctx, id, false, locales...)
}

func (s *Reader) catalogTitleByID(ctx context.Context, id int64, requireReleases bool, locales ...string) (model.CatalogTitle, error) {
	locale := "en"
	if len(locales) > 0 && locales[0] != "" {
		locale = locales[0]
	}
	args := []any{id, locale}
	alias := "NULL"
	if len(locales) > 1 && locales[1] != "" && len(locales[1]) <= 500 {
		var matching string
		args, matching, _ = WordFilter(locales[1], append(args, locales[1]))
		if matching != "" {
			alias = QueryAlias(matching, "$3")
		}
	}
	releaseClause := ""
	if requireReleases {
		releaseClause = ` AND COALESCE(CASE WHEN w.media_type='tv' THEN pub_tv.releases ELSE pub_other.releases END,0)>0`
	}
	title, err := scanCatalogTitle(s.pool.QueryRow(ctx, `SELECT `+catalogTitleColumns("$2", alias, false)+` FROM aiosources.aio_works w`+BookEditionLateral("$2")+catalogReleaseSummary+` WHERE w.id=$1 AND NOT w.adult`+releaseClause, args...))
	return title, postgres.Wrap("read catalog title", err)
}

type CatalogRecord struct {
	model.AIORecord
	OccurrenceID string
}

func (s *Reader) CatalogRecords(ctx context.Context, id int64) ([]CatalogRecord, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+RecordColumns+`,`+PropagatedColumns+`,w.original_language,t.occurrence_id,w.imdb_id,COALESCE(w.tmdb_id,''),w.tvdb_id FROM aiosources.aio_works w JOIN aiosources.aio_matches m ON m.work_id=w.id JOIN aiosources.torrents t USING(provider_id,source_id)`+PropagatedJoin+` WHERE w.id=$1 AND `+PublishedMatch+` ORDER BY COALESCE(t.search_published_at,t.first_seen_at) DESC,t.provider_id,t.source_id`, id)
	if err != nil {
		return nil, postgres.Wrap("find catalog releases", err)
	}
	out := []CatalogRecord{}
	records := []model.AIORecord{}
	for rows.Next() {
		var propAudio, propSubs []string
		var origLang, occurrence, imdb, tmdb, tvdb string
		record, e := ScanRecord(rows, &propAudio, &propSubs, &origLang, &occurrence, &imdb, &tmdb, &tvdb)
		if e != nil {
			rows.Close()
			return nil, postgres.Wrap("read catalog release", e)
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
		return nil, postgres.Wrap("find catalog releases", err)
	}
	if err = s.applyAIOEpisodeReviews(ctx, records); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].AIORecord = records[i]
	}
	return out, nil
}
