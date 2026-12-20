package store

import (
	"context"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

// For broad words it is cheaper to resolve editions for available works
// than to follow redirects for every matching edition in Open Library.
// The probe stops at 4097 hits. Neither search plan limits the results.
func useLocalBookScope(ctx context.Context, tx pgx.Tx, normalized string, media []string) (bool, error) {
	if (len(media) > 0 && !slices.Contains(media, "book")) || !hasTrigramAnchor(normalized) {
		return false, nil
	}
	word := longestCatalogWord(searchWords(normalized))
	pattern := "%" + escapeSearchFragment.Replace(word) + "%"
	var broad bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM aiosources.ol_editions
 WHERE normalized LIKE $1 ESCAPE '\' OFFSET 4096)`, pattern).Scan(&broad)
	return broad, postgres.Wrap("check catalog edition scope", err)
}

// Search only discovers works represented in the local source catalog. Resolve
// their editions before applying text predicates: joining globally matching
// editions back to these few works can traverse millions of unrelated entries.
// Aggregating match_count uses the same index-only scan on aio_matches_published_work
// so popularity ranking costs zero extra heap reads.
const catalogMatchedScope = `catalog_matched_ids AS MATERIALIZED(
 SELECT work_id AS id,count(*)::integer AS match_count FROM aiosources.aio_matches WHERE status='matched' AND work_id IS NOT NULL GROUP BY work_id)`

const catalogBookScopeCTE = `catalog_book_ids AS MATERIALIZED(
 SELECT w.id FROM catalog_matched_ids m JOIN aiosources.aio_works w ON w.id=m.id WHERE w.media_type='book'),
catalog_books AS MATERIALIZED(
 SELECT w.id,w.openlibrary_id,w.book_normalized,w.book_data,
 CASE WHEN w.openlibrary_id='' THEN '{}'::text[]
      WHEN EXISTS(SELECT 1 FROM aiosources.ol_redirects r WHERE r.target=w.openlibrary_id) THEN ARRAY(SELECT unnest(aiosources.ol_aliases(w.openlibrary_id)))
      ELSE ARRAY[w.openlibrary_id] END AS aliases
 FROM aiosources.aio_works w JOIN catalog_book_ids b ON b.id=w.id),
catalog_book_editions AS MATERIALIZED(
 SELECT w.id AS work_id,e.normalized FROM catalog_books w JOIN LATERAL (
 WITH editions AS MATERIALIZED(SELECT e.normalized FROM aiosources.ol_editions e WHERE e.work_keys && w.aliases)
 SELECT * FROM editions) e ON TRUE),
catalog_book_authors AS MATERIALIZED(
 WITH RECURSIVE keys(work_id,id,seen) AS (
 SELECT w.id,key,ARRAY[key] FROM catalog_books w,
 jsonb_array_elements_text(COALESCE(w.book_data->'author_keys','[]')) key
 UNION ALL SELECT k.work_id,r.target,k.seen||r.target FROM keys k JOIN aiosources.ol_redirects r ON r.source=k.id
 WHERE cardinality(k.seen)<8 AND NOT r.target=ANY(k.seen)),
 authors AS MATERIALIZED(SELECT id,normalized FROM aiosources.ol_authors WHERE id=ANY(ARRAY(SELECT DISTINCT id FROM keys)))
 SELECT DISTINCT k.work_id,a.id,a.normalized FROM keys k JOIN authors a ON a.id=k.id)`

const catalogBookScope = `WITH ` + catalogMatchedScope + `,
` + catalogBookScopeCTE + ` `

func catalogBookCandidates(query, normalized, matching, anchor string, extraWordStarts ...string) string {
	wordStarts := ""
	if len(extraWordStarts) > 0 {
		wordStarts = extraWordStarts[0]
	}
	workMatching := strings.ReplaceAll(matching, "normalized ", "book_normalized ")
	// This input is identical for every candidate. An InitPlan resolves it once,
	// instead of repeating the recursive lookup for each locally known edition.
	identity := `(SELECT aiosources.ol_resolve(` + query + `))`
	sql := ` UNION ALL SELECT id,` + catalogTitlePrecisionSQL("book_normalized", normalized, wordStarts) + `,public.similarity(` + normalized + `,book_normalized)
 FROM catalog_books WHERE ` + workMatching + `
 UNION ALL SELECT id,9,1::real FROM catalog_books WHERE openlibrary_id<>'' AND openlibrary_id=` + identity + `
 UNION ALL SELECT w.id,9,1::real FROM aiosources.ol_editions e JOIN catalog_books w ON e.work_keys && w.aliases WHERE e.isbn @> ARRAY[` + query + `::text] OR e.id=` + identity + `
 UNION ALL SELECT work_id,` + catalogTitlePrecisionSQL("normalized", normalized, wordStarts) + `,public.similarity(` + normalized + `,normalized)
 FROM catalog_book_editions WHERE ` + matching + `
 UNION ALL SELECT work_id,2,0.6::real FROM catalog_book_authors WHERE ` + matching
	if anchor != "" {
		// Preserve combined title/author ranking and the same longest-word
		// anchor used by full-catalog review, without a global edition scan.
		sql += ` UNION ALL SELECT id,3,public.similarity(` + normalized + `,normalized) FROM (
 WITH author_works AS MATERIALIZED(
 SELECT DISTINCT work_id AS id FROM catalog_book_authors WHERE normalized LIKE ` + anchor + ` ESCAPE '\'),
 aliases AS MATERIALIZED(
 SELECT id,book_normalized AS title FROM catalog_books WHERE book_normalized LIKE ` + anchor + ` ESCAPE '\'
 UNION SELECT w.id,w.book_normalized FROM catalog_books w JOIN author_works a USING(id)
 UNION SELECT e.work_id,e.normalized FROM catalog_book_editions e WHERE e.normalized LIKE ` + anchor + ` ESCAPE '\'
 UNION SELECT e.work_id,e.normalized FROM catalog_book_editions e JOIN author_works a ON a.id=e.work_id),
 author_labels AS MATERIALIZED(
 SELECT w.id,COALESCE((SELECT string_agg(a.normalized,' ') FROM aiosources.ol_authors a WHERE a.id=ANY(
 ARRAY(SELECT aiosources.ol_resolve(key) FROM jsonb_array_elements_text(COALESCE(w.book_data->'author_keys','[]')) key))), '') AS normalized
 FROM catalog_books w WHERE w.id IN (SELECT id FROM aliases))
 SELECT aliases.id,aliases.title||' '||a.normalized AS normalized FROM aliases JOIN author_labels a USING(id)
 ) combined_books WHERE ` + matching
	}
	return sql
}
