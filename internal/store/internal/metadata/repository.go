// Package metadata persists imported works and metadata recovery checkpoints.
package metadata

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
	"github.com/theo-bnts/aiosources/internal/store/internal/settings"
)

// Repositories separates import checkpoints and writes by media type. They
// share the store's pools but have no access to each other's operations.
type Repositories struct {
	Automation Automation
	Videos     Videos
	Books      Books
	Games      Games
	Music      Music
	Software   Software
}

type repository struct {
	pool    *pgxpool.Pool
	worker  *pgxpool.Pool
	runtime *settings.Runtime
}

type Automation struct{ repository }
type Videos struct{ repository }
type Books struct{ repository }
type Games struct{ repository }
type Music struct{ repository }
type Software struct{ repository }

func New(pool, worker *pgxpool.Pool, runtime *settings.Runtime) Repositories {
	db := repository{pool: pool, worker: worker, runtime: runtime}
	return Repositories{
		Automation: Automation{db},
		Videos:     Videos{db},
		Books:      Books{db},
		Games:      Games{db},
		Music:      Music{db},
		Software:   Software{db},
	}
}

// transact runs fn in one transaction. A source import queues the same torrents
// in another order, so PostgreSQL can cancel either side: fn then starts again,
// and must leave its inputs reusable.
func (s *repository) transact(ctx context.Context, op string, fn func(pgx.Tx) error) error {
	return postgres.Retry(ctx, postgres.DefaultRetryAttempts, func() error {
		return postgres.WithTx(ctx, s.worker, op, fn)
	})
}

// publish is transact for an update that holds the metadata lock from its start.
func (s *repository) publish(ctx context.Context, op string, fn func(pgx.Tx) error) error {
	return s.transact(ctx, op, func(tx pgx.Tx) error {
		if err := postgres.LockMetadata(ctx, tx, "lock "+op); err != nil {
			return err
		}
		return fn(tx)
	})
}
