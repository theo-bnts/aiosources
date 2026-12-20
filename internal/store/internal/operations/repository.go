// Package operations tracks resumable background operations and download checkpoints.
package operations

import (
	"github.com/jackc/pgx/v5/pgxpool"
)

type Journal struct {
	pool   *pgxpool.Pool
	worker *pgxpool.Pool
}

func New(pool, worker *pgxpool.Pool) *Journal {
	return &Journal{pool: pool, worker: worker}
}
