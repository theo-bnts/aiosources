// Package statistics aggregates storage, file and playback statistics.
package statistics

import "github.com/jackc/pgx/v5/pgxpool"

type Reports struct {
	pool *pgxpool.Pool
}

func New(pool *pgxpool.Pool) *Reports { return &Reports{pool: pool} }
