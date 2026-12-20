// Package sharing manages grants and exports authorized catalog snapshots and deltas.
package sharing

import "github.com/jackc/pgx/v5/pgxpool"

type Grants struct {
	pool *pgxpool.Pool
}

func New(pool *pgxpool.Pool) *Grants { return &Grants{pool: pool} }
