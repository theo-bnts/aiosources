// Package catalog reads the published catalog, including search, streams and history.
package catalog

import "github.com/jackc/pgx/v5/pgxpool"

type Reader struct {
	pool *pgxpool.Pool
}

func New(pool *pgxpool.Pool) *Reader { return &Reader{pool: pool} }
