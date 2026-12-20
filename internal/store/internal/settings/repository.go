// Package settings persists application configuration and caches runtime policies.
package settings

import (
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

type Connections struct {
	pool            *pgxpool.Pool
	networkCache    postgres.Snapshot[model.NetworkSettings]
	virustotalCache postgres.Snapshot[model.VirusTotalSettings]
}

func New(pool *pgxpool.Pool) *Connections {
	return &Connections{pool: pool}
}

// Invalidate discards both snapshots after restoring data or removing a trusted user.
func (s *Connections) Invalidate() {
	s.networkCache.Invalidate()
	s.virustotalCache.Invalidate()
}
