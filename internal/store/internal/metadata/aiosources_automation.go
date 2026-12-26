package metadata

import (
	"context"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

// Polling automation needs only indexed existence checks, not catalog-wide counts.
func (s *Automation) AIOAutomationStatus(ctx context.Context) (model.AIOStatus, error) {
	var v model.AIOStatus
	err := s.pool.QueryRow(ctx, `SELECT
 CASE WHEN EXISTS(SELECT 1 FROM aiosources.aio_works) THEN 1 ELSE 0 END,
 CASE WHEN EXISTS(SELECT 1 FROM aiosources.aio_match_queue) THEN 1 ELSE 0 END,
 CASE WHEN EXISTS(SELECT 1 FROM aiosources.aio_release_correspondence_queue) THEN 1 ELSE 0 END,
 EXISTS(SELECT 1 FROM aiosources.aio_metadata_jobs WHERE next_attempt<=now()),
 matching_policy<>(SELECT values FROM aiosources.runtime_settings WHERE section='matching'),
 last_sync,changes_through,inventory_date,retry_at,sync_failures,error,last_match,recovery_started_at,applied_through,provider_retry_at
 FROM aiosources.aio_state CROSS JOIN aiosources.tmdb_state`).Scan(
		&v.Works, &v.MatchingPending, &v.CorrespondencesPending, &v.MetadataDue, &v.MatchingPolicyDue, &v.LastSync, &v.ChangesThrough, &v.InventoryDate, &v.SyncRetryAt, &v.SyncFailures, &v.SyncError, &v.LastMatch, &v.RecoveryStartedAt, &v.AppliedThrough, &v.ProviderRetryAt)
	return v, postgres.Wrap("read metadata automation", err)
}

// Settings and debrid activity do not need catalog-wide identification counts.
// Keep the existence checks separate from the exact Statistics projection.
func (s *Automation) AIOControlStatus(ctx context.Context) (model.AIOStatus, error) {
	v, err := s.AIOAutomationStatus(ctx)
	if err == nil {
		v.CleanupPending, v.CleanupFailed, err = s.DebridCleanupCounts(ctx)
	}
	return v, err
}

func (s *Automation) DebridCleanupCounts(ctx context.Context) (int64, int64, error) {
	var pending, failed int64
	err := s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE NOT failed),count(*) FILTER (WHERE failed) FROM aiosources.aio_cleanup`).Scan(&pending, &failed)
	return pending, failed, postgres.Wrap("read metadata controls", err)
}

// The metadata worker owns its advisory lock before advancing this durable retry
// clock. A killed process therefore retains a bounded retry delay and its queue.
func (s *Automation) AIOBeginSync(ctx context.Context) (int, error) {
	var attempts int
	err := s.worker.QueryRow(ctx, `UPDATE aiosources.tmdb_state SET
 sync_failures=CASE WHEN provider_retry_at>now() THEN sync_failures ELSE LEAST(sync_failures+1,30) END,
 retry_at=CASE WHEN provider_retry_at>now() THEN provider_retry_at ELSE now()+INTERVAL '1 minute' END
 WHERE singleton RETURNING sync_failures`).Scan(&attempts)
	return attempts, postgres.Wrap("start information update", err)
}

func (s *Automation) AIOFailedSync(ctx context.Context, retry time.Time, message string) error {
	_, err := s.worker.Exec(ctx, `UPDATE aiosources.tmdb_state SET
 retry_at=CASE WHEN provider_retry_at>now() THEN provider_retry_at ELSE $1 END,error=$2 WHERE singleton`, retry, message)
	return postgres.Wrap("retain information update retry", err)
}
