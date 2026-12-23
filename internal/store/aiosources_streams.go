package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/catalog"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func (s *Store) AIOMatchBatch(ctx context.Context, limit int) ([]model.AIORecord, error) {
	rows, err := s.workerPool().Query(ctx, `SELECT `+catalog.RecordColumns+`,q.version FROM aiosources.aio_match_queue q JOIN aiosources.torrents t USING(provider_id,source_id) ORDER BY q.provider_id,q.source_id LIMIT $1`, limit)
	if err != nil {
		return nil, postgres.Wrap("read matching queue", err)
	}
	defer rows.Close()
	out := []model.AIORecord{}
	for rows.Next() {
		v, e := catalog.ScanRecordQueue(rows, true)
		if e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, postgres.Wrap("read matching queue", rows.Err())
}
func (s *Store) SaveAIOMatch(ctx context.Context, r model.AIORecord, status, reason string, work *model.AIOWork) error {
	return postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		attemptStatus, attemptReason, attemptWork := status, reason, work
		tx, err := s.workerPool().Begin(ctx)
		if err != nil {
			return postgres.Wrap("begin correspondence", err)
		}
		defer postgres.Rollback(tx)
		var generation int64
		if err = tx.QueryRow(ctx, `SELECT metadata_generation FROM aiosources.aio_state FOR SHARE`).Scan(&generation); err != nil {
			return postgres.Wrap("verify candidate generation", err)
		}
		if generation != r.CandidateGeneration {
			return nil
		}
		var current string
		if err = tx.QueryRow(ctx, `SELECT fields_fingerprint FROM aiosources.torrents WHERE provider_id=$1 AND source_id=$2 FOR SHARE`, r.Provider, r.SourceID).Scan(&current); errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return postgres.Wrap("lock matched torrent", err)
		}
		if current != r.Fingerprint {
			return nil
		}
		if reviewed, err := reviewedAIOMatch(ctx, tx, r); err != nil {
			return err
		} else if reviewed != nil {
			attemptStatus, attemptReason, attemptWork = reviewed.Status, reviewed.Reason, reviewed.Work
		}
		var id any
		var rev int64
		if attemptWork != nil {
			var actual int64
			if err = tx.QueryRow(ctx, `SELECT revision FROM aiosources.aio_works WHERE id=$1 FOR SHARE`, attemptWork.ID).Scan(&actual); err != nil {
				return postgres.Wrap("verify metadata revision", err)
			}
			if actual != attemptWork.Revision {
				return nil
			}
			id = attemptWork.ID
			rev = attemptWork.Revision
		}
		if err = postgres.LockCatalogEntityWrites(ctx, tx); err != nil {
			return err
		}
		var prevWorkID *int64
		if err = tx.QueryRow(ctx, `SELECT work_id FROM aiosources.aio_matches WHERE provider_id=$1 AND source_id=$2`, r.Provider, r.SourceID).Scan(&prevWorkID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return postgres.Wrap("read previous correspondence", err)
		}
		_, err = tx.Exec(ctx, `INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason,normalized,book_kind,music_kind,software_kind,media_hint) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) ON CONFLICT(provider_id,source_id) DO UPDATE SET fingerprint=EXCLUDED.fingerprint,work_id=EXCLUDED.work_id,revision=EXCLUDED.revision,status=EXCLUDED.status,reason=EXCLUDED.reason,normalized=EXCLUDED.normalized,book_kind=EXCLUDED.book_kind,music_kind=EXCLUDED.music_kind,software_kind=EXCLUDED.software_kind,media_hint=EXCLUDED.media_hint,updated_at=now()`, r.Provider, r.SourceID, r.Fingerprint, id, rev, attemptStatus, attemptReason, r.Normalized, matchedBookKind(r, attemptWork), matchedMusicKind(r, attemptWork), matchedSoftwareKind(r, attemptWork), matchedMediaType(r, attemptWork))
		if err != nil {
			return postgres.Wrap("save correspondence", err)
		}
		if _, err = tx.Exec(ctx, `DELETE FROM aiosources.aio_match_queue WHERE provider_id=$1 AND source_id=$2 AND version=$3`, r.Provider, r.SourceID, r.QueueVersion); err != nil {
			return postgres.Wrap("finish matching queue", err)
		}
		affectedWorks := []int64{}
		if prevWorkID != nil && *prevWorkID > 0 {
			affectedWorks = append(affectedWorks, *prevWorkID)
		}
		if attemptWork != nil && attemptWork.ID > 0 {
			affectedWorks = append(affectedWorks, attemptWork.ID)
		}
		if err = enqueueReleaseCorrespondencesTx(ctx, tx, affectedWorks, []string{r.Hash}); err != nil {
			return err
		}
		return postgres.Wrap("publish correspondence", tx.Commit(ctx))
	})
}

// AIOResources returns the oldest incomplete resources accepted by due, up to
// limit. Rows are filtered as they arrive because most of them are waiting.
func (s *Store) AIOResources(ctx context.Context, service, account string, after time.Time, limit int, due func(model.AIOResource) bool) ([]model.AIOResource, error) {
	rows, err := s.workerPool().Query(ctx, `SELECT resource,hashes,checked_at,last_attempt,retry FROM aiosources.aio_resources WHERE service=$1 AND account=$2 AND checked_at>$3 AND EXISTS(SELECT 1 FROM unnest(hashes) h WHERE NOT EXISTS(SELECT 1 FROM aiosources.aio_availability a WHERE a.service=$1 AND a.account=$2 AND a.hash=h AND a.cached AND a.checked_at>$3 AND a.checked_at<=now())) ORDER BY last_attempt`, service, account, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.AIOResource{}
	for len(out) < limit && rows.Next() {
		v := model.AIOResource{Service: service, Account: account}
		if err = rows.Scan(&v.Key, &v.Hashes, &v.CheckedAt, &v.LastAttempt, &v.Retry); err != nil {
			return nil, err
		}
		if due(v) {
			out = append(out, v)
		}
	}
	return out, rows.Err()
}
