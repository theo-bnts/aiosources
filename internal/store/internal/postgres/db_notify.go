package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"
)

func Notify(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, "SELECT pg_notify($1, '')", NotificationChannel)
	return Wrap("notify run changes", err)
}

const NotificationChannel = "aiosources_run_changes"
