package catalog

import (
	"strings"

	"github.com/theo-bnts/aiosources/internal/books"
)

// Metadata identifiers stay in their own namespace. In particular, an OL ID
// can never be returned to a client in an IMDb or TMDB field.
func validBookQueryType(s string) bool {
	return s == "" || s == "book" || s == "ebook" || s == "audiobook" || s == "movie" || s == "tv" || s == "game" || s == "software" || s == "music"
}

// Unlike a title, a torrent may have no known type.
func validTorrentQueryType(s string) bool { return s == "other" || validBookQueryType(s) }

func BookReleaseKindSQL(alias string) string {
	return `COALESCE(NULLIF(` + alias + `.book_kind,''),'book')`
}

// Work dates are often absent from the export. A known edition can supply
// the first locally known publication year without rewriting every work.
const BookWorkYears = `CASE WHEN w.media_type='book' AND cardinality(w.years)=0 THEN
 ARRAY(SELECT min(year) FROM aiosources.ol_editions e WHERE e.work_keys && ARRAY(SELECT unnest(aiosources.ol_aliases(w.openlibrary_id))) AND year>0 HAVING min(year) IS NOT NULL)
 ELSE w.years END`

func bookLanguageSQL(locale string) string { return `ARRAY[split_part(` + locale + `,'-',1)]` }

func BookEditionTitle(locale string) string {
	return `CASE WHEN w.media_type='book' THEN (WITH editions AS MATERIALIZED(SELECT e.id,e.title FROM aiosources.ol_editions e WHERE e.work_keys && ARRAY(SELECT unnest(aiosources.ol_aliases(w.openlibrary_id))) AND e.languages && ` + bookLanguageSQL(locale) + `)
 SELECT title FROM editions ORDER BY id LIMIT 1) END`
}

// Resolve aliases once and select the work's editions before ordering. With a
// global ORDER BY/LIMIT, a selective lookup can otherwise walk the edition
// primary key and evaluate recursive redirects for millions of unrelated rows.
const BookEditionCover = `CASE WHEN w.media_type='book' THEN (WITH editions AS MATERIALIZED(SELECT e.id,e.cover FROM aiosources.ol_editions e WHERE e.work_keys && ARRAY(SELECT unnest(aiosources.ol_aliases(w.openlibrary_id))) AND e.cover>0)
 SELECT cover FROM editions ORDER BY id LIMIT 1) END`

// Cover language belongs to the edition, not the image server. Select from
// locally indexed editions, with English followed by a stable fallback.
func BookEditionLocalizedCover(locale string) string {
	return `CASE WHEN w.media_type='book' THEN (WITH editions AS MATERIALIZED(SELECT e.id,e.cover,e.languages FROM aiosources.ol_editions e WHERE e.work_keys && ARRAY(SELECT unnest(aiosources.ol_aliases(w.openlibrary_id))) AND e.cover>0)
 SELECT cover FROM editions ORDER BY COALESCE(languages && ` + bookLanguageSQL(locale) + `,false) DESC,COALESCE(languages && ARRAY['en'],false) DESC,id LIMIT 1) END`
}

// Resolve openlibrary aliases and scan ol_editions once per book work for
// localized title, cover, and fallback year instead of running 4 separate
// lateral subqueries per displayed book row.
func BookEditionLateral(locale string) string {
	lang := bookLanguageSQL(locale)
	return ` LEFT JOIN LATERAL (
 WITH editions AS MATERIALIZED (
  SELECT e.id,e.title,e.cover,e.languages,e.year
  FROM aiosources.ol_editions e
  WHERE w.media_type='book' AND e.work_keys && ARRAY(SELECT unnest(aiosources.ol_aliases(w.openlibrary_id)))
 )
 SELECT
  (SELECT title FROM editions WHERE languages && ` + lang + ` ORDER BY id LIMIT 1) AS local_title,
  (SELECT title FROM editions WHERE languages && ARRAY['en'] ORDER BY id LIMIT 1) AS en_title,
  (SELECT cover FROM editions WHERE cover>0 ORDER BY COALESCE(languages && ` + lang + `,false) DESC,COALESCE(languages && ARRAY['en'],false) DESC,id LIMIT 1) AS cover,
  CASE WHEN cardinality(w.years)=0 THEN (SELECT min(year) FROM editions WHERE year>0) END AS first_year
) be ON w.media_type='book'`
}

const BookEditionWorkYears = `CASE WHEN w.media_type='book' AND cardinality(w.years)=0 THEN CASE WHEN be.first_year IS NOT NULL THEN ARRAY[be.first_year] ELSE '{}'::int[] END ELSE w.years END`

// Start with the edition's small set of work identifiers, then follow the same
// eight-key, cycle-safe redirect paths as ol_aliases in the opposite direction.
// Keeping intermediate keys preserves editions while a redirect is being
// applied. Indexed work lookups avoid evaluating reverse aliases for every
// metadata entry, including videos, for each candidate edition.
const BookEditionWorks = `JOIN LATERAL (
 WITH RECURSIVE targets(id,seen) AS (
 SELECT key,ARRAY[key] FROM unnest(e.work_keys) key
 UNION ALL SELECT r.target,t.seen||r.target FROM targets t JOIN aiosources.ol_redirects r ON r.source=t.id
 WHERE cardinality(t.seen)<8 AND NOT r.target=ANY(t.seen)
 ) SELECT DISTINCT id FROM targets
) edition_work ON TRUE
JOIN aiosources.aio_works w ON w.media_type='book' AND w.openlibrary_id<>'' AND w.openlibrary_id=edition_work.id`

func ExpandTorznabCategories(cats []int) []int {
	out := append([]int{}, cats...)
	for _, c := range cats {
		if c == 7000 {
			out = append(out, 7020, 7030)
		}
		if c == 3000 {
			out = append(out, 3010, 3030, 3040, 3050)
		}
		if c == 4000 {
			out = append(out, 4010, 4020, 4030, 4040, 4050, 4060, 4070)
		}
		// Movies and series have no subcategory here. Sonarr asks for SD and HD.
		if parent := c - c%1000; c != parent && (parent == 2000 || parent == 5000) {
			out = append(out, parent)
		}
	}
	return out
}

// A Torznab book title identifies the work, which may have a different title
// in the source release. Locally known editions supply those translations.
func BookTitleSearchSQL(query string, bind func(any) string) string {
	raw := TorrentTextSearchSQLFor("t", query, bind)
	work, edition := []string{}, []string{}
	for _, word := range searchWords(books.Normalize(query)) {
		value := bind("%" + EscapeSearchFragment.Replace(word) + "%")
		work = append(work, `w.book_normalized LIKE `+value+` ESCAPE '\'`)
		edition = append(edition, `e.normalized LIKE `+value+` ESCAPE '\'`)
	}
	if len(work) == 0 {
		return raw
	}
	return `(` + raw + ` OR (` + strings.Join(work, " AND ") + `) OR EXISTS(
 SELECT 1 FROM aiosources.ol_editions e WHERE e.work_keys && aiosources.ol_aliases(w.openlibrary_id)
 AND ` + strings.Join(edition, " AND ") + `))`
}

// Both discovery and manual review search the same local work, edition,
// ISBN and author indexes. No search sends titles to a metadata API.
// Resolve author keys before checking the media type. Combining those two
// predicates can make PostgreSQL read the index of every book for one author.
func BookCatalogCandidates(query, normalized, matching, anchor, wordStarts string) string {
	combined := ""
	if anchor != "" {
		combined = bookCombinedCandidates(normalized, matching, anchor, wordStarts)
	}
	identity := `(SELECT aiosources.ol_resolve(` + query + `))`
	sql := ` UNION ALL SELECT id,` + TitlePrecisionSQL("book_normalized", normalized, wordStarts) + `,public.similarity(` + normalized + `,book_normalized) FROM aiosources.aio_works WHERE media_type='book' AND ` + strings.ReplaceAll(matching, "normalized ", "book_normalized ") + `
 UNION ALL SELECT id,9 AS precision,1::real AS relevance FROM aiosources.aio_works WHERE openlibrary_id<>'' AND openlibrary_id=` + identity + `
 UNION ALL SELECT w.id,9 AS precision,1::real AS relevance FROM aiosources.ol_editions e ` + BookEditionWorks + ` WHERE e.isbn @> ARRAY[` + query + `::text] OR e.id=` + identity + `
 UNION ALL SELECT w.id,` + TitlePrecisionSQL("e.normalized", normalized, wordStarts) + `,public.similarity(` + normalized + `,e.normalized)
 FROM aiosources.ol_editions e ` + BookEditionWorks + ` WHERE ` + strings.ReplaceAll(matching, "normalized ", "e.normalized ") + `
 UNION ALL (WITH author_works AS MATERIALIZED (
  SELECT id,media_type FROM aiosources.aio_works WHERE (book_data->'author_keys') ?| ARRAY(
   SELECT unnest(aiosources.ol_aliases(id)) FROM aiosources.ol_authors WHERE ` + matching + `)
 ) SELECT id,2 AS precision,0.6::real AS relevance FROM author_works WHERE media_type='book')` + combined
	return sql
}

// A title joined to its authors contains the title alone, so it follows the same
// ranks: parts of words stay last, and nothing reaches the ranks of a full title.
func combinedBookPrecision(normalized, wordStarts string) string {
	return `least(` + TitlePrecisionSQL("normalized", normalized, wordStarts) + `,3)`
}

// Anchor the combined search on its longest word before joining authors and
// editions. Every word may occur in a title or author without concatenating
// or scanning the complete bibliographic catalog.
func bookCombinedCandidates(normalized, matching, anchor, wordStarts string) string {
	return ` UNION ALL SELECT id,` + combinedBookPrecision(normalized, wordStarts) + ` AS precision,public.similarity(` + normalized + `,normalized) FROM (
 WITH author_keys AS MATERIALIZED(SELECT ARRAY(SELECT unnest(aiosources.ol_aliases(id)) FROM aiosources.ol_authors WHERE normalized LIKE ` + anchor + ` ESCAPE '\') AS ids),
 author_works AS MATERIALIZED(SELECT id,openlibrary_id,book_normalized FROM aiosources.aio_works w WHERE media_type='book' AND (book_data->'author_keys') ?| (SELECT ids FROM author_keys)),
 aliases AS (
 SELECT id,book_normalized AS title FROM aiosources.aio_works WHERE media_type='book' AND book_normalized LIKE ` + anchor + ` ESCAPE '\'
 UNION SELECT id,book_normalized FROM author_works
 UNION SELECT w.id,e.normalized FROM aiosources.ol_editions e ` + BookEditionWorks + ` WHERE e.normalized LIKE ` + anchor + ` ESCAPE '\'
 UNION SELECT w.id,e.normalized FROM author_works w JOIN aiosources.ol_editions e ON e.work_keys && aiosources.ol_aliases(w.openlibrary_id)
 ) SELECT aliases.id,aliases.title||' '||COALESCE((SELECT string_agg(a.normalized,' ') FROM aiosources.ol_authors a WHERE a.id=ANY(
 ARRAY(SELECT aiosources.ol_resolve(key) FROM jsonb_array_elements_text(COALESCE(w.book_data->'author_keys','[]')) key)
 )),'') AS normalized
 FROM aliases JOIN aiosources.aio_works w ON w.id=aliases.id
 ) combined_books WHERE ` + matching
}
