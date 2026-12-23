package metadata

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/books"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/catalog"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

// Build the optional local-title safety net once per bulk import, not once per
// edition. This reads published records only and retains bibliographic keys.
func (s *Books) BookImportSelection(ctx context.Context, config model.AIOConfig) (books.ImportSelection, error) {
	selection := books.SelectionFromConfig(config)
	if !selection.Filtered() {
		return selection, nil
	}
	reviewed, err := reviewedBookKeys(ctx, s.worker)
	if err != nil {
		return selection, err
	}
	selection.Review(reviewed)
	if !selection.RelevantOnly {
		return selection, nil
	}
	rows, err := s.worker.Query(ctx, `SELECT `+catalog.RecordColumns+` FROM aiosources.torrents t`)
	if err != nil {
		return selection, err
	}
	defer rows.Close()
	for rows.Next() {
		record, err := catalog.ScanRecord(rows)
		if err != nil {
			return selection, err
		}
		selection.Include(books.ParseRecord(record))
	}
	return selection, rows.Err()
}

// A manual book choice is explicit local evidence, whatever the language of the
// book and even when its source filename does not look like one.
func reviewedBookKeys(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) ([]string, error) {
	var keys []string
	err := q.QueryRow(ctx, `SELECT ARRAY(SELECT openlibrary_id FROM aiosources.aio_match_reviews WHERE active AND media_type='book' AND openlibrary_id<>''
 UNION SELECT aiosources.ol_resolve(openlibrary_id) FROM aiosources.aio_match_reviews WHERE active AND media_type='book' AND openlibrary_id<>'')`).Scan(&keys)
	return keys, postgres.Wrap("read reviewed books", err)
}
