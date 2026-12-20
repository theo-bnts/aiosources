package store

import (
	"context"
	"time"

	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func (s *Store) RetainBookProviderCooldown(ctx context.Context, until time.Time) error {
	_, err := s.workerPool().Exec(ctx, `UPDATE aiosources.ol_changes_state SET provider_retry_at=GREATEST(provider_retry_at,$1) WHERE singleton`, until)
	return postgres.Wrap("retain book provider cooldown", err)
}

func (s *Store) BeginBookSync(ctx context.Context) (int, error) {
	var attempts int
	err := s.workerPool().QueryRow(ctx, `UPDATE aiosources.ol_import_state SET sync_failures=LEAST(sync_failures+1,30),retry_at=now()+interval '1 minute' WHERE singleton RETURNING sync_failures`).Scan(&attempts)
	return attempts, postgres.Wrap("start book information update", err)
}
