// Package auditlog persists application activity with bounded diagnostic fields.
package auditlog

import (
	"github.com/jackc/pgx/v5/pgxpool"
)

type Log struct {
	pool *pgxpool.Pool
}

func New(pool *pgxpool.Pool) *Log {
	return &Log{pool: pool}
}
