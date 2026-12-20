// Package metadata persists imported works and metadata recovery checkpoints.
package metadata

import (
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/theo-bnts/aiosources/internal/store/internal/settings"
)

type Importer struct {
	pool    *pgxpool.Pool
	worker  *pgxpool.Pool
	runtime *settings.Runtime
}

func New(pool, worker *pgxpool.Pool, runtime *settings.Runtime) *Importer {
	return &Importer{pool: pool, worker: worker, runtime: runtime}
}
