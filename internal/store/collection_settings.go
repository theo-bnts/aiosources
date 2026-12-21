package store

import (
	"context"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func (s *Store) CollectionOverview(ctx context.Context) (model.CollectionOverview, error) {
	var result model.CollectionOverview
	var err error
	result.Settings, err = s.Runs.CollectionSettings(ctx)
	if err != nil {
		return result, err
	}
	err = s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE status='running'),
count(*) FILTER (WHERE status='queued'),
count(*) FILTER (WHERE status='running' AND NOT remote_catalog),
count(*) FILTER (WHERE status='queued' AND NOT remote_catalog)
FROM aiosources.runs WHERE status IN ('running','queued')`).Scan(&result.Running, &result.Queued, &result.SourceRunning, &result.SourceQueued)
	result.Capacity = min(cap(s.claimSlots), model.MaxCollectionWorkers)
	return result, postgres.Wrap("read collection capacity", err)
}
