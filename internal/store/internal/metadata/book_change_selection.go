package metadata

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/store/internal/settings"

	"github.com/theo-bnts/aiosources/internal/books"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

// Incremental updates obey the same selection as the initial export. Unknown
// editions are inspected; unrelated work/author payloads are not retained.
func (s *Books) BookChangeRelevant(ctx context.Context, record books.Record) (bool, error) {
	if record.Skipped {
		return false, nil
	}
	c, err := settings.ReadAIOConfig(ctx, s.pool)
	if err != nil {
		return false, err
	}
	selection := books.SelectionFromConfig(c)
	if !selection.Filtered() || record.Deleted != "" {
		return true, nil
	}
	if record.Edition != nil {
		e := record.Edition
		reviewed, err := reviewedBookKeys(ctx, s.worker)
		if err != nil {
			return false, err
		}
		selection.Review(reviewed)
		if selection.Allows(*e) {
			return true, nil
		}
		languageOnly := selection
		languageOnly.RelevantOnly = false
		if !languageOnly.Allows(*e) {
			return false, nil
		}
		ids := []string{"ol:" + e.ID}
		for _, key := range e.Works {
			ids = append(ids, "ol:"+key)
		}
		for _, isbn := range e.ISBN {
			if len(isbn) == 13 {
				ids = append(ids, "isbn:"+isbn[:12])
			}
		}
		var local bool
		err = s.worker.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM aiosources.aio_matches WHERE normalized=$1 AND normalized<>'')
 OR EXISTS(SELECT 1 FROM aiosources.torrents WHERE (`+NativeBookAssertionPredicate+`) AND aiosources.aio_native_book_candidates(fields) && $2::text[])`, e.Normalized, ids).Scan(&local)
		return local, err
	}
	var selected bool
	if record.Work != nil {
		err = s.worker.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM aiosources.ol_editions WHERE work_keys && aiosources.ol_aliases($1))
 OR EXISTS(SELECT 1 FROM aiosources.ol_import_references WHERE id=$1 AND NOT (SELECT complete FROM aiosources.ol_import_state WHERE singleton))`, record.Key()).Scan(&selected)
	} else {
		err = s.worker.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM aiosources.ol_import_references WHERE id=$1)
 OR EXISTS(SELECT 1 FROM aiosources.ol_redirects WHERE source=$1)`, record.Key()).Scan(&selected)
	}
	return selected, err
}

func (s *Books) ExcludeBookChange(ctx context.Context, job BookChangeJob, record books.Record) error {
	if !record.Skipped && record.Key() != job.ID || record.Revision < job.Revision {
		return model.ErrInvalid
	}
	// Most changes concern documents that were never kept. Only their job is left
	// to settle, without waiting for the shared metadata lock.
	tag, err := s.worker.Exec(ctx, `DELETE FROM aiosources.ol_change_jobs WHERE id=$1 AND version=$2
 AND NOT EXISTS(SELECT 1 FROM aiosources.ol_editions WHERE id=$1)
 AND NOT EXISTS(SELECT 1 FROM aiosources.aio_works WHERE openlibrary_id<>'' AND openlibrary_id=$1)`, job.ID, job.Version)
	if err != nil || tag.RowsAffected() > 0 {
		return postgres.Wrap("settle unrelated book change", err)
	}
	return s.publish(ctx, "excluded book change", func(tx pgx.Tx) error {
		return excludeBookChangeTx(ctx, tx, job, record)
	})
}

func excludeBookChangeTx(ctx context.Context, tx pgx.Tx, job BookChangeJob, record books.Record) error {
	var removed int64
	keys := []string{}
	if record.Edition != nil {
		if err := tx.QueryRow(ctx, `SELECT COALESCE((SELECT work_keys FROM aiosources.ol_editions WHERE id=$1 AND ol_revision<=$2),'{}'::text[])`, job.ID, record.Revision).Scan(&keys); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM aiosources.ol_editions WHERE id=$1 AND ol_revision<=$2`, job.ID, record.Revision)
		if err != nil {
			return err
		}
		removed = tag.RowsAffected()
	} else if record.Work != nil {
		keys = append(keys, record.Key())
	}
	if len(keys) > 0 {
		if _, err := tx.Exec(ctx, `WITH affected AS(UPDATE aiosources.aio_works SET revision=revision+1,updated_at=now()
 WHERE media_type='book' AND openlibrary_id<>'' AND openlibrary_id=ANY($1::text[]) RETURNING id)
 INSERT INTO aiosources.aio_match_queue(provider_id,source_id) SELECT m.provider_id,m.source_id FROM aiosources.aio_matches m JOIN affected a ON a.id=m.work_id
 ORDER BY m.provider_id,m.source_id
 ON CONFLICT(provider_id,source_id) DO UPDATE SET version=aiosources.aio_match_queue.version+1`, keys); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM aiosources.aio_works w WHERE media_type='book' AND openlibrary_id<>'' AND openlibrary_id=ANY($1::text[])
 AND NOT EXISTS(SELECT 1 FROM aiosources.ol_editions e WHERE e.work_keys && aiosources.ol_aliases(w.openlibrary_id))`, keys)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE aiosources.ol_import_state SET works=GREATEST(0,works-$1) WHERE singleton`, tag.RowsAffected()); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE aiosources.ol_import_state SET editions=GREATEST(0,editions-$1) WHERE singleton`, removed); err != nil {
		return err
	}
	if removed > 0 || len(keys) > 0 {
		if _, err := tx.Exec(ctx, `UPDATE aiosources.aio_state SET metadata_generation=metadata_generation+1`); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `DELETE FROM aiosources.ol_change_jobs WHERE id=$1 AND version=$2`, job.ID, job.Version)
	return err
}

func bookRecordReferences(record books.Record) []string {
	keys := []string{}
	switch {
	case record.Edition != nil:
		keys = append(keys, record.Edition.Works...)
		keys = append(keys, record.Edition.Authors...)
	case record.Work != nil:
		keys = append(keys, record.Work.Book.AuthorKeys...)
	case record.Redirect != nil:
		keys = append(keys, record.Redirect.Target)
	}
	out := keys[:0]
	for _, key := range keys {
		if key != record.Key() && strings.HasPrefix(key, "OL") {
			out = append(out, key)
		}
	}
	return out
}
