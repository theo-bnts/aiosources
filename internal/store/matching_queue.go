package store

import (
	"context"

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
