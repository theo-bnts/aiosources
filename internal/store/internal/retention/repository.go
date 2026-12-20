// Package retention applies retention policies and drains expired collection state.
package retention

import (
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
	"github.com/theo-bnts/aiosources/internal/store/internal/settings"
)

type Cleanup struct {
	pool           *pgxpool.Pool
	worker         *pgxpool.Pool
	runtime        *settings.Runtime
	retentionCache postgres.Snapshot[model.StorageRetentionSettings]
}

func New(pool, worker *pgxpool.Pool, runtime *settings.Runtime) *Cleanup {
	return &Cleanup{pool: pool, worker: worker, runtime: runtime}
}

func (s *Cleanup) InvalidateRetention() { s.retentionCache.Invalidate() }
