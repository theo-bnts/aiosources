package metadata

import (
	"context"
	"time"

	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func (s *Books) RetainBookProviderCooldown(ctx context.Context, until time.Time) error {
	_, err := s.worker.Exec(ctx, `UPDATE aiosources.ol_changes_state SET provider_retry_at=GREATEST(provider_retry_at,$1) WHERE singleton`, until)
	return postgres.Wrap("retain book provider cooldown", err)
}

func (s *Books) BeginBookSync(ctx context.Context) (int, error) {
	var attempts int
	err := s.worker.QueryRow(ctx, `UPDATE aiosources.ol_import_state SET `+catalogAttemptSQL+` WHERE singleton RETURNING sync_failures`).Scan(&attempts)
	return attempts, postgres.Wrap("start book information update", err)
}
