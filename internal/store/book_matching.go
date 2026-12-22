package store

import (
	"context"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/books"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/metadata"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func matchedBookKind(record model.AIORecord, work *model.AIOWork) string {
	if work != nil && work.Type != "book" {
		return ""
	}
	kind := books.ParseRecord(record).Kind
	if kind == "" && work != nil && work.Type == "book" {
		return "book"
	}
	return kind
}

// Discover small bibliographic evidence rows before loading covers, years and
// aliases. A title counts toward the limit only when the same book corroborates
// the author in the same release name. Unrelated short titles must not hide a
// reliable match behind an artificial candidate overflow.
const bookCandidateEvidenceSQL = `WITH keys AS MATERIALIZED (
 SELECT openlibrary_id AS key,book_normalized AS normalized,'{}'::text[] AS author_keys,TRUE AS reference
 FROM aiosources.aio_works WHERE $2<>'' AND openlibrary_id<>'' AND openlibrary_id=aiosources.ol_resolve($2)
 UNION ALL SELECT unnest(work_keys),normalized,author_keys,TRUE FROM aiosources.ol_editions WHERE $2<>'' AND id=aiosources.ol_resolve($2)
 UNION ALL SELECT unnest(work_keys),normalized,author_keys,TRUE FROM aiosources.ol_editions WHERE $1<>'' AND isbn @> ARRAY[$1::text]
 UNION ALL SELECT openlibrary_id,book_normalized,'{}'::text[],FALSE FROM aiosources.aio_works
 WHERE $1='' AND $2='' AND media_type='book' AND book_normalized=ANY($3::text[])
 UNION ALL SELECT unnest(work_keys),normalized,author_keys,FALSE FROM aiosources.ol_editions
 WHERE $1='' AND $2='' AND normalized=ANY($3::text[])
), resolved AS MATERIALIZED (
 SELECT DISTINCT aiosources.ol_resolve(key) AS key,normalized,author_keys,reference FROM keys
), candidates AS MATERIALIZED (
 SELECT w.id,k.normalized,k.reference,w.book_data ? 'cover' AS cover,ARRAY(
 SELECT DISTINCT key FROM (
 SELECT jsonb_array_elements_text(COALESCE(w.book_data->'author_keys','[]')) AS key
 UNION ALL SELECT unnest(k.author_keys)) author_keys ORDER BY key) AS author_keys
 FROM resolved k JOIN aiosources.aio_works w ON w.media_type='book' AND w.openlibrary_id<>'' AND w.openlibrary_id=k.key
 WHERE NOT w.adult
 AND ($1='' OR EXISTS(SELECT 1 FROM aiosources.ol_editions e WHERE e.work_keys && ARRAY(SELECT unnest(aiosources.ol_aliases(w.openlibrary_id))) AND e.isbn @> ARRAY[$1::text]))
 AND ($2='' OR w.openlibrary_id=aiosources.ol_resolve($2) OR EXISTS(SELECT 1 FROM aiosources.ol_editions e WHERE e.id=aiosources.ol_resolve($2) AND e.work_keys && ARRAY(SELECT unnest(aiosources.ol_aliases(w.openlibrary_id)))))
)
SELECT c.id,c.normalized,c.reference,ARRAY(
 WITH authors AS MATERIALIZED(
 SELECT a.name,a.aliases FROM aiosources.ol_authors a WHERE a.id=ANY(ARRAY(SELECT aiosources.ol_resolve(key) FROM unnest(c.author_keys) key)))
 SELECT name FROM authors UNION ALL (SELECT DISTINCT unnest(aliases) FROM authors LIMIT 200))
FROM candidates c ORDER BY c.cover DESC,c.id,c.normalized`

// bookLookups lists the authors that each normalized title requires.
func bookLookups(f model.AIOCandidateFilter) (titles []string, authors map[string][][]string) {
	titles, authors = []string{}, map[string][][]string{}
	for _, reading := range f.BookReadings {
		for _, title := range books.TitleSpellings(reading.Title) {
			if _, known := authors[title]; !known {
				titles = append(titles, title)
			}
			authors[title] = append(authors[title], reading.Authors)
		}
	}
	return titles, authors
}

func discoverBookCandidates(ctx context.Context, tx pgx.Tx, f model.AIOCandidateFilter) ([]int64, bool, error) {
	titles, required := bookLookups(f)
	rows, err := tx.Query(ctx, bookCandidateEvidenceSQL, f.ISBN, f.OpenLibrary, titles)
	if err != nil {
		return nil, false, postgres.Wrap("find book candidate evidence", err)
	}
	ids, copies := []int64{}, map[string]int{}
	for rows.Next() {
		var id int64
		var title string
		var reference bool
		var authors []string
		if err = rows.Scan(&id, &title, &reference, &authors); err != nil {
			rows.Close()
			return nil, false, postgres.Wrap("read book candidate evidence", err)
		}
		if slices.Contains(ids, id) || !reference && !slices.ContainsFunc(required[title], func(names []string) bool { return books.IsCreditedTo(authors, names...) }) {
			continue
		}
		// Open Library holds popular books hundreds of times. A few copies are
		// enough to choose one, and other books keep their place.
		slices.Sort(authors)
		book := title + "\n" + strings.Join(authors, "\n")
		if copies[book]++; copies[book] > 10 {
			continue
		}
		ids = append(ids, id)
		if len(ids) > aioCandidateLimit {
			break
		}
	}
	rows.Close()
	return ids, len(ids) > aioCandidateLimit, postgres.Wrap("find book candidate evidence", rows.Err())
}

func searchBookCandidates(ctx context.Context, tx pgx.Tx, f model.AIOCandidateFilter) ([]model.AIOWork, bool, error) {
	ids, overflow, err := discoverBookCandidates(ctx, tx, f)
	if err != nil || len(ids) == 0 {
		return []model.AIOWork{}, overflow, err
	}
	rows, err := tx.Query(ctx, `SELECT `+metadata.WorkColumns+` FROM aiosources.aio_works w WHERE w.id=ANY($1::bigint[]) ORDER BY w.id`, ids)
	if err != nil {
		return nil, false, postgres.Wrap("find book candidates", err)
	}
	out := []model.AIOWork{}
	for rows.Next() {
		w, e := metadata.ScanWork(rows)
		if e != nil {
			rows.Close()
			return nil, false, e
		}
		out = append(out, w)
	}
	rows.Close()
	if rows.Err() != nil {
		return nil, false, postgres.Wrap("find book candidates", rows.Err())
	}
	titles, _ := bookLookups(f)
	if len(out) > 0 {
		olIDs := make([]string, len(out))
		for i := range out {
			out[i].Book.YearVerified = f.Year != nil && slices.Contains(out[i].Years, *f.Year)
			olIDs[i] = out[i].OpenLibrary
		}
		// Fetch edition evidence for all candidate works in a single batched
		// LATERAL query instead of up to 101 sequential round-trips per torrent.
		aliases, err := tx.Query(ctx, `WITH target_works AS (
 SELECT ord::int AS idx, ol_id FROM unnest($1::text[]) WITH ORDINALITY AS t(ol_id, ord)
)
SELECT tw.idx, ed.title, ed.year, ed.authors, ed.verified
FROM target_works tw
CROSS JOIN LATERAL (
 WITH editions AS MATERIALIZED(
  SELECT e.id,e.title,e.normalized,e.year,e.author_keys FROM aiosources.ol_editions e
  WHERE e.work_keys && ARRAY(SELECT unnest(aiosources.ol_aliases(tw.ol_id)))
  AND (e.normalized=ANY($2::text[]) OR ($3::int IS NOT NULL AND e.year=$3)))
 SELECT e.title,e.year,
  ARRAY(SELECT name FROM aiosources.ol_authors WHERE id=ANY(ARRAY(SELECT aiosources.ol_resolve(key) FROM unnest(e.author_keys) key))) AS authors,
  COALESCE(bool_or(e.year=$3) OVER(),FALSE) AS verified
 FROM editions e ORDER BY (e.normalized=ANY($2::text[])) DESC,e.id LIMIT 101
) ed`, olIDs, titles, f.Year)
		if err != nil {
			return nil, false, postgres.Wrap("find book edition evidence", err)
		}
		for aliases.Next() {
			var idx int
			var title string
			var year int
			var authors []string
			var verified bool
			if err = aliases.Scan(&idx, &title, &year, &authors, &verified); err != nil {
				aliases.Close()
				return nil, false, err
			}
			w := &out[idx-1]
			if !slices.Contains(w.Titles, title) {
				w.Titles = append(w.Titles, title)
			}
			w.Book.YearVerified = w.Book.YearVerified || verified
			for _, author := range authors {
				if !slices.Contains(w.Book.Authors, author) {
					w.Book.Authors = append(w.Book.Authors, author)
				}
			}
		}
		aliases.Close()
		if aliases.Err() != nil {
			return nil, false, aliases.Err()
		}
	}
	return out, overflow, nil
}
