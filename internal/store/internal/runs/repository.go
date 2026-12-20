// Package runs queues collection runs, schedules their retries and records progress.
package runs

import "github.com/jackc/pgx/v5/pgxpool"

type Queue struct {
	pool *pgxpool.Pool
}

func New(pool *pgxpool.Pool) *Queue { return &Queue{pool: pool} }
