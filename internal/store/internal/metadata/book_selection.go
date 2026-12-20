package metadata

import (
	"context"

	"github.com/theo-bnts/aiosources/internal/books"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/catalog"
)

// Build the optional local-title safety net once per bulk import, not once per
// edition. This reads published records only and retains bibliographic keys.
func (s *Importer) BookImportSelection(ctx context.Context, config model.AIOConfig) (books.ImportSelection, error) {
	selection := books.SelectionFromConfig(config)
	if !selection.RelevantOnly {
		return selection, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT `+catalog.RecordColumns+` FROM aiosources.torrents t`)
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
	if err = rows.Err(); err != nil {
		return selection, err
	}
	rows.Close()
	// A manual book choice is explicit local evidence even when an opaque source
	// filename has no book extension or category that the parser can recognize.
	rows, err = s.pool.Query(ctx, `SELECT openlibrary_id FROM aiosources.aio_match_reviews WHERE active AND media_type='book' AND openlibrary_id<>''
UNION SELECT aiosources.ol_resolve(openlibrary_id) FROM aiosources.aio_match_reviews WHERE active AND media_type='book' AND openlibrary_id<>''`)
	if err != nil {
		return selection, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return selection, err
		}
		if selection.Identifiers == nil {
			selection.Identifiers = map[string]bool{}
		}
		selection.Identifiers[id] = true
	}
	return selection, rows.Err()
}
