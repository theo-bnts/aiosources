// Package availability stores account and shared cache entries, preparations and tracker counts.
package availability

import (
	"github.com/jackc/pgx/v5/pgxpool"
)

type Cache struct {
	pool   *pgxpool.Pool
	worker *pgxpool.Pool
}

func New(pool, worker *pgxpool.Pool) *Cache {
	return &Cache{pool: pool, worker: worker}
}
