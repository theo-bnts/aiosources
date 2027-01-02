package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/theo-bnts/aiosources/internal/books"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

// Open Library leaves a redirect behind every merged work.
var moveMergedBookAlertsSQL = moveReleaseAlertsSQL(`SELECT old.id AS old_id,kept.id AS new_id
 FROM aiosources.aio_works old JOIN aiosources.aio_works kept
  ON kept.openlibrary_id<>'' AND kept.openlibrary_id=aiosources.ol_resolve($1) AND kept.id<>old.id
 WHERE old.openlibrary_id<>'' AND old.openlibrary_id=$1`)

func (s *Books) RecordBookInformationActivity(ctx context.Context, updateErr error, processed, errorsCount int64) error {
	level, kind, message := "info", "openlibrary.sync_completed", "Book information is up to date."
	if updateErr != nil {
		level, kind = failedInformationActivity("openlibrary", updateErr)
		message = "Book information update failed. Saved progress is preserved."
		if errors.Is(updateErr, context.Canceled) {
			message = "Book information update interrupted. Saved progress is preserved."
		}
	} else {
		state, err := s.openLibraryStatus(ctx, s.worker)
		if err != nil {
			return err
		}
		if state.NeedsExport {
			level, kind, message = "warn", "openlibrary.recovery_pending", "Book information updated. A newer export is needed to recover missing changes."
		} else if state.CatchingUp || state.Pending > 0 || state.Error != "" {
			level, kind, message = "info", "openlibrary.sync_pending", "Book information updated. Pending changes and saved progress are preserved."
			if errorsCount > 0 || state.Error != "" {
				level = "warn"
			}
		} else if errorsCount > 0 {
			level, kind, message = "warn", "openlibrary.records_skipped", "Book information updated. Unreadable or oversized export records were skipped; review the update history."
		}
	}
	return s.recordInformationActivity(ctx, level, kind, message, "Book information update", "openlibrary", "record book information activity", processed)
}

func (s *Books) OpenLibraryStatus(ctx context.Context) (model.OpenLibraryStatus, error) {
	return s.openLibraryStatus(ctx, s.pool)
}

func (s *Books) openLibraryStatus(ctx context.Context, pool *pgxpool.Pool) (model.OpenLibraryStatus, error) {
	var out model.OpenLibraryStatus
	err := pool.QueryRow(ctx, `SELECT i.snapshot,i.position,i.imported,i.works,i.editions,i.authors,COALESCE(c.last_sync,i.last_sync),COALESCE(NULLIF(i.error,''),c.error),i.complete,i.skipped,
 i.generation,i.snapshot_at,i.data_complete,i.last_sync,c.changes_through,(SELECT count FROM aiosources.ol_change_job_counts WHERE singleton),NOT c.bootstrap_complete,c.needs_dump_after IS NOT NULL,
 i.selection,i.export_phase,i.phase_snapshot,i.phase_etag,i.phase_position,i.filtered
 FROM aiosources.ol_import_state i CROSS JOIN aiosources.ol_changes_state c WHERE i.singleton AND c.singleton`).Scan(&out.Snapshot, &out.Position, &out.Imported, &out.Works, &out.Editions, &out.Authors, &out.LastSync, &out.Error, &out.Complete, &out.Skipped, &out.Generation, &out.SnapshotAt, &out.DataComplete, &out.LastImport, &out.ChangesThrough, &out.Pending, &out.CatchingUp, &out.NeedsExport, &out.Selection, &out.ExportPhase, &out.PhaseSnapshot, &out.PhaseETag, &out.PhasePosition, &out.Filtered)
	return out, postgres.Wrap("read book information progress", err)
}

func (s *Books) OpenLibraryCheckpoint(ctx context.Context) (string, string, int64, error) {
	var snapshot, etag string
	var position int64
	err := s.worker.QueryRow(ctx, `SELECT snapshot,etag,position FROM aiosources.ol_import_state WHERE singleton`).Scan(&snapshot, &etag, &position)
	return snapshot, etag, position, err
}

func (s *Books) OpenLibraryDue(ctx context.Context, minutes int) (bool, error) {
	next, err := s.NextOpenLibraryUpdate(ctx, minutes)
	if err != nil {
		return false, err
	}
	return !next.After(time.Now()), nil
}

// Display and admission use the same durable clocks, including an individual
// document retry, unfinished catch-up and the daily recovery-export check.
func (s *Books) NextOpenLibraryUpdate(ctx context.Context, minutes int) (time.Time, error) {
	if minutes < 5 || minutes > 1440 {
		return time.Time{}, model.ErrInvalid
	}
	var next time.Time
	err := s.pool.QueryRow(ctx, `SELECT GREATEST(i.retry_at,c.provider_retry_at,LEAST(
 CASE WHEN NOT i.complete THEN now() END,
 GREATEST(c.retry_at,COALESCE(c.checked_at+make_interval(mins=>$1),now())),
 (SELECT min(next_attempt) FROM aiosources.ol_change_jobs),
 CASE WHEN NOT c.bootstrap_complete AND c.needs_dump_after IS NULL THEN GREATEST(now(),c.retry_at) END,
 CASE WHEN c.needs_dump_after IS NOT NULL THEN COALESCE(c.dump_checked_at+interval '1 day',now()) END
 )) FROM aiosources.ol_import_state i CROSS JOIN aiosources.ol_changes_state c WHERE i.singleton AND c.singleton`, minutes).Scan(&next)
	return next, postgres.Wrap("read book update schedule", err)
}

func (s *Books) BeginOpenLibrary(ctx context.Context, snapshot, etag string) (int64, error) {
	if len(snapshot) > 2048 || len(etag) > 512 || snapshot == "" {
		return 0, model.ErrInvalid
	}
	var position int64
	var snapshotAt *time.Time
	if at, ok := books.ExportDate(snapshot); ok {
		snapshotAt = &at
	}
	err := s.worker.QueryRow(ctx, `UPDATE aiosources.ol_import_state SET position=CASE WHEN snapshot=$1 AND etag=$2 THEN position ELSE 0 END,
 imported=CASE WHEN snapshot=$1 AND etag=$2 THEN imported ELSE 0 END,skipped=CASE WHEN snapshot=$1 AND etag=$2 THEN skipped ELSE 0 END,
 generation=CASE WHEN snapshot=$1 AND etag=$2 AND generation>0 THEN generation ELSE generation+1 END,
 data_complete=CASE WHEN snapshot=$1 AND etag=$2 THEN data_complete ELSE FALSE END,
 prune_table=CASE WHEN snapshot=$1 AND etag=$2 THEN prune_table ELSE 0 END,prune_after=CASE WHEN snapshot=$1 AND etag=$2 THEN prune_after ELSE '' END,
 snapshot_at=$3,complete=FALSE,snapshot=$1,etag=$2,error='' WHERE singleton RETURNING position`, snapshot, etag, snapshotAt).Scan(&position)
	return position, postgres.Wrap("begin book information import", err)
}

// A batch and its checkpoint commit together. Replaying an export after a
// restart cannot skip uncommitted rows or create duplicate works/editions.
func (s *Books) SaveOpenLibraryBatch(ctx context.Context, snapshot string, expected, position int64, records []books.Record) error {
	return s.saveOpenLibraryBatch(ctx, snapshot, expected, position, records, 0, 0, 0)
}

func (s *Books) SaveBookExportPartBatch(ctx context.Context, snapshot string, expected, position int64, records []books.Record, phase int, phasePosition, filtered int64) error {
	if phase < 1 || phase > 4 || phasePosition < 1 || filtered < 0 {
		return model.ErrInvalid
	}
	return s.saveOpenLibraryBatch(ctx, snapshot, expected, position, records, phase, phasePosition, filtered)
}

func (s *Books) saveOpenLibraryBatch(ctx context.Context, snapshot string, expected, position int64, records []books.Record, phase int, phasePosition, filtered int64) error {
	limit := 250
	if phase > 0 {
		limit = 1000
	}
	if len(records) > limit || position <= expected {
		return model.ErrInvalid
	}
	return s.publish(ctx, "book information batch", func(tx pgx.Tx) error {
		return saveOpenLibraryBatchTx(ctx, tx, snapshot, expected, position, records, phase, phasePosition, filtered)
	})
}

func saveOpenLibraryBatchTx(ctx context.Context, tx pgx.Tx, snapshot string, expected, position int64, records []books.Record, phase int, phasePosition, filtered int64) error {
	var current int64
	var source string
	var refresh bool
	if err := tx.QueryRow(ctx, `SELECT snapshot,position,last_sync IS NOT NULL FROM aiosources.ol_import_state WHERE singleton FOR UPDATE`).Scan(&source, &current, &refresh); err != nil {
		return err
	}
	if source != snapshot || current != expected {
		return model.ErrConflict
	}
	if phase > 0 {
		var actual int
		if err := tx.QueryRow(ctx, `SELECT export_phase FROM aiosources.ol_import_state WHERE singleton`).Scan(&actual); err != nil {
			return err
		}
		if actual != phase {
			return model.ErrConflict
		}
	}
	var generation int64
	if err := tx.QueryRow(ctx, `SELECT generation FROM aiosources.ol_import_state WHERE singleton`).Scan(&generation); err != nil {
		return err
	}
	delta, imported, skipped, err := saveOpenLibraryRecords(ctx, tx, records, refresh, generation)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE aiosources.ol_import_state SET position=$1,imported=imported+$2,works=works+$3,editions=editions+$4,authors=authors+$5,skipped=skipped+$6 WHERE singleton`, position, imported, delta[0], delta[1], delta[2], skipped)
	if err != nil {
		return err
	}
	if phase > 0 {
		if _, err = tx.Exec(ctx, `UPDATE aiosources.ol_import_state SET phase_position=$1,filtered=filtered+$2 WHERE singleton`, phasePosition, filtered); err != nil {
			return err
		}
		keys := []string{}
		preserved := []string{}
		for _, r := range records {
			if r.PreserveKey != "" {
				preserved = append(preserved, r.PreserveKey)
			}
			keys = append(keys, bookRecordReferences(r)...)
		}
		if len(keys) > 0 {
			if _, err = tx.Exec(ctx, `INSERT INTO aiosources.ol_import_references SELECT unnest($1::text[]) ON CONFLICT DO NOTHING`, keys); err != nil {
				return err
			}
		}
		if len(preserved) > 0 {
			for _, table := range []string{"aio_works", "ol_authors", "ol_redirects"} {
				filter := ""
				if table == "aio_works" {
					filter = "openlibrary_id<>'' AND "
				}
				if _, err = tx.Exec(ctx, `UPDATE aiosources.`+table+` SET ol_seen=$1 WHERE `+filter+openLibraryTableKey(table)+`=ANY($2::text[])`, generation, preserved); err != nil {
					return err
				}
			}
			if _, err = tx.Exec(ctx, `INSERT INTO aiosources.ol_import_references
 SELECT jsonb_array_elements_text(book_data->'author_keys') FROM aiosources.aio_works WHERE openlibrary_id<>'' AND openlibrary_id=ANY($1::text[]) AND media_type='book'
 ON CONFLICT DO NOTHING`, preserved); err != nil {
				return err
			}
		}
	}
	return nil
}

func openLibraryTableKey(table string) string {
	switch table {
	case "aio_works":
		return "openlibrary_id"
	case "ol_redirects":
		return "source"
	default:
		return "id"
	}
}

func saveOpenLibraryRecords(ctx context.Context, tx pgx.Tx, records []books.Record, refresh bool, generation int64) ([3]int64, int64, int64, error) {
	var delta [3]int64
	keys := []string{}
	for _, r := range records {
		switch {
		case r.Work != nil:
			keys = append(keys, r.Work.OpenLibrary)
		case r.Edition != nil:
			keys = append(keys, r.Edition.ID)
		case r.Author != nil:
			keys = append(keys, r.Author.ID)
		case r.Redirect != nil:
			keys = append(keys, r.Redirect.Source)
		case r.Deleted != "":
			keys = append(keys, r.Deleted)
		}
	}
	counts := func() ([3]int64, error) {
		var n [3]int64
		err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM aiosources.aio_works WHERE openlibrary_id<>'' AND openlibrary_id=ANY($1::text[])),(SELECT count(*) FROM aiosources.ol_editions WHERE id=ANY($1::text[])),(SELECT count(*) FROM aiosources.ol_authors WHERE id=ANY($1::text[]))`, keys).Scan(&n[0], &n[1], &n[2])
		return n, err
	}
	before, err := counts()
	if err != nil {
		return delta, 0, 0, err
	}
	versions, err := openLibraryVersions(ctx, tx, keys)
	if err != nil {
		return delta, 0, 0, err
	}
	batch := &pgx.Batch{}
	saveEntity := func(statement, columns, related string, args ...any) {
		if !refresh {
			batch.Queue(statement, args...)
			return
		}
		batch.Queue(`WITH changed AS (`+statement+` RETURNING `+columns+`),affected AS (
       UPDATE aiosources.aio_works w SET revision=revision+1,updated_at=now() WHERE w.media_type='book' AND w.openlibrary_id<>'' AND EXISTS(SELECT 1 FROM changed) AND (`+related+`) RETURNING w.id
      ) INSERT INTO aiosources.aio_match_queue(provider_id,source_id) SELECT m.provider_id,m.source_id FROM aiosources.aio_matches m JOIN affected a ON a.id=m.work_id ORDER BY m.provider_id,m.source_id ON CONFLICT(provider_id,source_id) DO UPDATE SET version=aiosources.aio_match_queue.version+1`, args...)
	}
	invalidate := func(key string) {
		if !refresh {
			return
		}
		// Look up each relationship through its own index. Combining the
		// edition subquery with the other predicates in one OR can scan all works.
		batch.Queue(`WITH related_keys(key) AS (
     SELECT $1::text UNION SELECT aiosources.ol_resolve($1)
     UNION SELECT aiosources.ol_resolve(unnest(e.work_keys)) FROM aiosources.ol_editions e WHERE e.id=$1
    ), related_works AS (
     SELECT w.id FROM related_keys k JOIN aiosources.aio_works w ON w.openlibrary_id=k.key
     WHERE w.media_type='book' AND w.openlibrary_id<>''
     UNION SELECT w.id FROM aiosources.aio_works w
     WHERE w.media_type='book' AND w.openlibrary_id<>'' AND (w.book_data->'author_keys') ?| (SELECT aiosources.ol_aliases($1))
    ), affected AS (
     UPDATE aiosources.aio_works w SET revision=revision+1,updated_at=now() FROM related_works r WHERE w.id=r.id RETURNING w.id
    ) INSERT INTO aiosources.aio_match_queue(provider_id,source_id) SELECT m.provider_id,m.source_id FROM aiosources.aio_matches m JOIN affected a ON a.id=m.work_id ORDER BY m.provider_id,m.source_id ON CONFLICT(provider_id,source_id) DO UPDATE SET version=aiosources.aio_match_queue.version+1`, key)
	}
	nw, ne, na, skipped := int64(0), int64(0), int64(0), int64(0)
	seenKeys := []string{}
	accepted := []books.Record{}
	for _, r := range records {
		if key := r.Key(); key != "" {
			if version := versions[key]; version > 0 && r.Revision <= version {
				seenKeys = append(seenKeys, key)
				continue
			}
			versions[key] = r.Revision
			accepted = append(accepted, r)
			if r.Deleted == "" {
				batch.Queue(`DELETE FROM aiosources.ol_deleted WHERE id=$1`, key)
			}
			if r.Redirect == nil {
				// An unmerge can restore a former alias as a standalone entry.
				invalidate(key)
				batch.Queue(`DELETE FROM aiosources.ol_redirects WHERE source=$1`, key)
			}
		}
		switch {
		case r.Skipped:
			skipped++
		case r.Redirect != nil:
			rd := r.Redirect
			invalidate(rd.Source)
			batch.Queue(`INSERT INTO aiosources.ol_redirects(source,target,ol_revision,ol_seen,ol_modified_at) VALUES($1,$2,$3,$4,$5) ON CONFLICT(source) DO UPDATE SET target=EXCLUDED.target,ol_revision=EXCLUDED.ol_revision,ol_seen=EXCLUDED.ol_seen,ol_modified_at=EXCLUDED.ol_modified_at`, rd.Source, rd.Target, r.Revision, generation, r.Modified)
			batch.Queue(`INSERT INTO aiosources.aio_match_queue(provider_id,source_id) SELECT provider_id,source_id FROM aiosources.aio_matches WHERE work_id=(SELECT id FROM aiosources.aio_works WHERE openlibrary_id<>'' AND openlibrary_id=$1) ORDER BY provider_id,source_id ON CONFLICT(provider_id,source_id) DO UPDATE SET version=aiosources.aio_match_queue.version+1`, rd.Source)
			batch.Queue(moveMergedBookAlertsSQL, rd.Source)
			batch.Queue(`DELETE FROM aiosources.aio_works WHERE openlibrary_id<>'' AND openlibrary_id=$1`, rd.Source)
			batch.Queue(`DELETE FROM aiosources.ol_editions WHERE id=$1`, rd.Source)
			batch.Queue(`DELETE FROM aiosources.ol_authors WHERE id=$1`, rd.Source)
		case r.Author != nil:
			a := r.Author
			na++
			saveEntity(`INSERT INTO aiosources.ol_authors(id,name,aliases,normalized,ol_revision,ol_seen,ol_modified_at) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(id) DO UPDATE SET name=EXCLUDED.name,aliases=EXCLUDED.aliases,normalized=EXCLUDED.normalized,ol_revision=EXCLUDED.ol_revision,ol_seen=EXCLUDED.ol_seen,ol_modified_at=EXCLUDED.ol_modified_at WHERE aiosources.ol_authors.ol_revision<EXCLUDED.ol_revision OR (aiosources.ol_authors.name,aiosources.ol_authors.aliases,aiosources.ol_authors.normalized) IS DISTINCT FROM (EXCLUDED.name,EXCLUDED.aliases,EXCLUDED.normalized)`, "id", `(w.book_data->'author_keys') ?| ARRAY(SELECT unnest(aiosources.ol_aliases(id)) FROM changed)`, a.ID, a.Name, a.Aliases, books.Normalize(strings.Join(append([]string{a.Name}, a.Aliases...), " ")), r.Revision, generation, r.Modified)
		case r.Work != nil:
			w := r.Work
			nw++
			data, _ := json.Marshal(w.Book)
			batch.Queue(`WITH changed AS (INSERT INTO aiosources.aio_works(media_type,tmdb_id,openlibrary_id,years,display_title,book_data,book_normalized,ol_revision,ol_seen,ol_modified_at) VALUES('book',NULL,$1,$2,$3,$4,$5,$6,$7,$8)
 ON CONFLICT(openlibrary_id) WHERE openlibrary_id<>'' DO UPDATE SET years=EXCLUDED.years,display_title=EXCLUDED.display_title,book_data=EXCLUDED.book_data,book_normalized=EXCLUDED.book_normalized,ol_revision=EXCLUDED.ol_revision,ol_seen=EXCLUDED.ol_seen,ol_modified_at=EXCLUDED.ol_modified_at,
 revision=aiosources.aio_works.revision+1,updated_at=now() WHERE aiosources.aio_works.ol_revision<EXCLUDED.ol_revision OR (aiosources.aio_works.years,aiosources.aio_works.display_title,aiosources.aio_works.book_data) IS DISTINCT FROM (EXCLUDED.years,EXCLUDED.display_title,EXCLUDED.book_data) RETURNING id) INSERT INTO aiosources.aio_match_queue(provider_id,source_id) SELECT m.provider_id,m.source_id FROM aiosources.aio_matches m JOIN changed ON changed.id=m.work_id ORDER BY m.provider_id,m.source_id ON CONFLICT(provider_id,source_id) DO UPDATE SET version=aiosources.aio_match_queue.version+1`, w.OpenLibrary, w.Years, w.DisplayTitle, data, books.Normalize(w.DisplayTitle), r.Revision, generation, r.Modified)
		case r.Edition != nil:
			e := r.Edition
			ne++
			if len(e.Works) > 0 && !(len(e.Works) == 1 && e.Works[0] == e.ID) {
				// An orphan edition may later be assigned to a canonical work.
				// Retire its former standalone entry instead of duplicating it.
				if len(e.Works) == 1 {
					batch.Queue(`INSERT INTO aiosources.ol_redirects(source,target,ol_revision,ol_seen,ol_modified_at) SELECT $1,$2,$3,$4,$5 WHERE EXISTS(SELECT 1 FROM aiosources.aio_works WHERE openlibrary_id<>'' AND openlibrary_id=$1) ON CONFLICT(source) DO UPDATE SET target=EXCLUDED.target,ol_revision=EXCLUDED.ol_revision,ol_seen=EXCLUDED.ol_seen,ol_modified_at=EXCLUDED.ol_modified_at`, e.ID, e.Works[0], r.Revision, generation, r.Modified)
				}
				batch.Queue(`INSERT INTO aiosources.aio_match_queue(provider_id,source_id) SELECT provider_id,source_id FROM aiosources.aio_matches WHERE work_id=(SELECT id FROM aiosources.aio_works WHERE openlibrary_id<>'' AND openlibrary_id=$1) ORDER BY provider_id,source_id ON CONFLICT(provider_id,source_id) DO UPDATE SET version=aiosources.aio_match_queue.version+1`, e.ID)
				batch.Queue(moveMergedBookAlertsSQL, e.ID)
				batch.Queue(`DELETE FROM aiosources.aio_works WHERE openlibrary_id<>'' AND openlibrary_id=$1`, e.ID)
			}
			saveEntity(`INSERT INTO aiosources.ol_editions(id,work_keys,title,normalized,isbn,author_keys,languages,year,format,cover,ol_revision,ol_seen,ol_modified_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
 ON CONFLICT(id) DO UPDATE SET work_keys=EXCLUDED.work_keys,title=EXCLUDED.title,normalized=EXCLUDED.normalized,isbn=EXCLUDED.isbn,author_keys=EXCLUDED.author_keys,languages=EXCLUDED.languages,year=EXCLUDED.year,format=EXCLUDED.format,cover=EXCLUDED.cover,ol_revision=EXCLUDED.ol_revision,ol_seen=EXCLUDED.ol_seen,ol_modified_at=EXCLUDED.ol_modified_at
 WHERE aiosources.ol_editions.ol_revision<EXCLUDED.ol_revision OR (aiosources.ol_editions.work_keys,aiosources.ol_editions.title,aiosources.ol_editions.isbn,aiosources.ol_editions.author_keys,aiosources.ol_editions.languages,aiosources.ol_editions.year,aiosources.ol_editions.format,aiosources.ol_editions.cover)
 IS DISTINCT FROM (EXCLUDED.work_keys,EXCLUDED.title,EXCLUDED.isbn,EXCLUDED.author_keys,EXCLUDED.languages,EXCLUDED.year,EXCLUDED.format,EXCLUDED.cover)`, "work_keys", `w.openlibrary_id IN(SELECT aiosources.ol_resolve(unnest(c.work_keys)) FROM changed c UNION SELECT aiosources.ol_resolve(unnest(old.work_keys)) FROM aiosources.ol_editions old WHERE old.id=$1)`, e.ID, e.Works, e.Title, e.Normalized, e.ISBN, e.Authors, e.Languages, e.Year, e.Format, e.Cover, r.Revision, generation, r.Modified)
			if len(e.Works) == 1 && e.Works[0] == e.ID {
				data, _ := json.Marshal(model.BookInformation{AuthorKeys: e.Authors, Cover: e.Cover, Languages: e.Languages})
				years := []int{}
				if e.Year != 0 {
					years = append(years, e.Year)
				}
				batch.Queue(`INSERT INTO aiosources.aio_works(media_type,tmdb_id,openlibrary_id,years,display_title,book_data,book_normalized,ol_revision,ol_seen,ol_modified_at) VALUES('book',NULL,$1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(openlibrary_id) WHERE openlibrary_id<>'' DO UPDATE SET years=EXCLUDED.years,display_title=EXCLUDED.display_title,book_data=EXCLUDED.book_data,book_normalized=EXCLUDED.book_normalized,ol_revision=EXCLUDED.ol_revision,ol_seen=EXCLUDED.ol_seen,ol_modified_at=EXCLUDED.ol_modified_at,revision=aiosources.aio_works.revision+1 WHERE aiosources.aio_works.ol_revision<EXCLUDED.ol_revision OR (aiosources.aio_works.years,aiosources.aio_works.display_title,aiosources.aio_works.book_data) IS DISTINCT FROM (EXCLUDED.years,EXCLUDED.display_title,EXCLUDED.book_data)`, e.ID, years, e.Title, data, e.Normalized, r.Revision, generation, r.Modified)
			}
		case r.Deleted != "":
			invalidate(r.Deleted)
			batch.Queue(`INSERT INTO aiosources.aio_match_queue(provider_id,source_id) SELECT provider_id,source_id FROM aiosources.aio_matches WHERE work_id=(SELECT id FROM aiosources.aio_works WHERE openlibrary_id<>'' AND openlibrary_id=$1) ORDER BY provider_id,source_id ON CONFLICT(provider_id,source_id) DO UPDATE SET version=aiosources.aio_match_queue.version+1`, r.Deleted)
			batch.Queue(`DELETE FROM aiosources.aio_works WHERE openlibrary_id<>'' AND openlibrary_id=$1`, r.Deleted)
			batch.Queue(`DELETE FROM aiosources.ol_editions WHERE id=$1`, r.Deleted)
			batch.Queue(`DELETE FROM aiosources.ol_authors WHERE id=$1`, r.Deleted)
			batch.Queue(`INSERT INTO aiosources.ol_deleted(id,ol_revision,ol_modified_at) VALUES($1,$2,$3) ON CONFLICT(id) DO UPDATE SET ol_revision=EXCLUDED.ol_revision,ol_modified_at=EXCLUDED.ol_modified_at`, r.Deleted, r.Revision, r.Modified)
		}
	}
	if len(seenKeys) > 0 {
		for _, table := range []string{"aio_works", "ol_editions", "ol_authors", "ol_redirects"} {
			filter := ""
			if table == "aio_works" {
				filter = "openlibrary_id<>'' AND "
			}
			batch.Queue("UPDATE aiosources."+table+" SET ol_seen=$1 WHERE "+filter+openLibraryTableKey(table)+"=ANY($2::text[]) AND ol_seen<>$1", generation, seenKeys)
		}
	}
	if err = tx.SendBatch(ctx, batch).Close(); err != nil {
		return delta, 0, 0, postgres.Wrap("save book information batch", err)
	}
	after, err := counts()
	if err != nil {
		return delta, 0, 0, err
	}
	for i := range delta {
		delta[i] = after[i] - before[i]
	}
	if refresh && len(accepted) > 0 {
		if err = queueOpenLibraryAliases(ctx, tx, accepted); err != nil {
			return delta, 0, 0, err
		}
		if _, err = tx.Exec(ctx, `UPDATE aiosources.aio_state SET metadata_generation=metadata_generation+1`); err != nil {
			return delta, 0, 0, err
		}
	}
	return delta, nw + ne + na, skipped, nil
}

func (s *Books) FinishOpenLibrary(ctx context.Context) error {
	if _, err := s.worker.Exec(ctx, `INSERT INTO aiosources.aio_match_queue(provider_id,source_id)
SELECT t.provider_id,t.source_id FROM aiosources.torrents t LEFT JOIN aiosources.aio_matches m USING(provider_id,source_id) LEFT JOIN aiosources.aio_works w ON w.id=m.work_id
WHERE w.media_type='book' OR COALESCE(t.fields->>'media_type',t.fields->>'type','') IN ('book','ebook','audiobook') OR COALESCE(t.fields->'categories',t.fields->'category','null')::text ~ '\m(70[0-9]{2}|3030)\M' OR COALESCE(t.fields->>'category_name','') ~* '\m(books?|livres?|ebooks?|comics?|mangas?)\M' OR t.fields ?| ARRAY['isbn','isbn_10','isbn_13','author','authors'] OR t.fields->>'title' ~* '\m(epub|pdf|mobi|azw3?|fb2|djvu|cb[rz7ta]|m4b|aaxc?|audiobook|ebook|livre audio)\M'
ORDER BY t.provider_id,t.source_id
ON CONFLICT(provider_id,source_id) DO UPDATE SET version=aiosources.aio_match_queue.version+1`); err != nil {
		return postgres.Wrap("finish book information import", err)
	}
	tx, err := s.worker.Begin(ctx)
	if err != nil {
		return postgres.Wrap("finish book information import", err)
	}
	defer postgres.Rollback(tx)
	if _, err = tx.Exec(ctx, `SELECT metadata_generation FROM aiosources.aio_state FOR UPDATE`); err != nil {
		return postgres.Wrap("finish book information import", err)
	}
	if _, err = tx.Exec(ctx, `UPDATE aiosources.aio_state SET metadata_generation=metadata_generation+1`); err != nil {
		return postgres.Wrap("finish book information import", err)
	}
	// Keep sync_failures until FinishBookChanges confirms the whole sync
	// succeeded: an export can finish during a run whose change feed failed.
	if _, err = tx.Exec(ctx, `UPDATE aiosources.ol_import_state SET complete=TRUE,last_sync=now(),checked_at=now(),retry_at=NULL,error='',selection_rebuild=FALSE WHERE singleton`); err != nil {
		return postgres.Wrap("finish book information import", err)
	}
	return postgres.Wrap("finish book information import", tx.Commit(ctx))
}

func (s *Books) FailOpenLibrary(ctx context.Context, message string, retryAt time.Time) error {
	_, err := s.worker.Exec(ctx, `UPDATE aiosources.ol_import_state SET error=$1,retry_at=$2 WHERE singleton`, message, retryAt)
	return err
}
