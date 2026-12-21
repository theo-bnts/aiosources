package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func Rollback(tx pgx.Tx) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = tx.Rollback(ctx)
}

// ExecBatch sends a pgx.Batch on tx, drains every queued Exec result, closes
// the batch cleanly, and wraps any error through Wrap.
func ExecBatch(ctx context.Context, tx pgx.Tx, batch *pgx.Batch, op string) error {
	if batch.Len() == 0 {
		return nil
	}
	results := tx.SendBatch(ctx, batch)
	for range batch.Len() {
		if _, err := results.Exec(); err != nil {
			_ = results.Close()
			return Wrap(op, err)
		}
	}
	return Wrap(op, results.Close())
}

// DefaultRetryAttempts is the default number of retries after an initial failed attempt.
const DefaultRetryAttempts = 3

// Retry replays fn when it returns a retryable database error (40001 or 40P01)
// using exponential backoff (50ms, 100ms, 200ms, ...).
// fn MUST be a pure, self-contained database transaction with no external side effects.
func Retry(ctx context.Context, maxRetries int, fn func() error) error {
	if maxRetries < 0 {
		maxRetries = 0
	}
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := fn()
		if err == nil || attempt >= maxRetries || !IsRetryable(err) {
			return err
		}
		timer := time.NewTimer(50 * time.Millisecond << attempt)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// WithTx runs fn inside a database transaction on pool, rolling back on error
// and wrapping begin/commit failures through Wrap.
func WithTx(ctx context.Context, pool *pgxpool.Pool, op string, fn func(pgx.Tx) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return Wrap("begin "+op, err)
	}
	defer Rollback(tx)
	if err := fn(tx); err != nil {
		return err
	}
	return Wrap("commit "+op, tx.Commit(ctx))
}
