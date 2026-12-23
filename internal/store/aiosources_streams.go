package store

import (
	"context"
	"time"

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
