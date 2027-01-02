package availability

import (
	"context"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

// Account-specific rows are not mixed with shareable observations or counted
// once per credential.
func (s *Cache) SharedAvailabilityStats(ctx context.Context, window model.AvailabilityWindow) ([]model.SharedCacheStats, error) {
	rows, err := s.pool.Query(ctx, `SELECT a.service,count(*) FILTER(WHERE a.cached),count(*) FILTER(WHERE NOT a.cached),max(a.checked_at)
 FROM aiosources.aio_shared_availability a WHERE `+usableSQL+` GROUP BY a.service ORDER BY a.service`, windowArgs(window)...)
	if err != nil {
		return nil, postgres.Wrap("count shared availability", err)
	}
	defer rows.Close()
	items := []model.SharedCacheStats{}
	for rows.Next() {
		var item model.SharedCacheStats
		if err := rows.Scan(&item.Service, &item.Cached, &item.Uncached, &item.LastChecked); err != nil {
			return nil, postgres.Wrap("read shared availability counts", err)
		}
		items = append(items, item)
	}
	return items, postgres.Wrap("count shared availability", rows.Err())
}

// Account observations include negative AllDebrid checks that cannot safely be
// shared. This is the last result per hash, not a global cache coverage rate.
func (s *Cache) AvailabilityCheckStats(ctx context.Context, service, account string, after time.Time) (model.AvailabilityCheckStats, error) {
	var result model.AvailabilityCheckStats
	err := s.pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE cached),count(*) FILTER(WHERE NOT cached),max(checked_at)
 FROM aiosources.aio_availability WHERE service=$1 AND account=$2 AND checked_at>$3 AND checked_at<=now()`, service, account, after).Scan(&result.Cached, &result.Uncached, &result.LastChecked)
	return result, postgres.Wrap("read account availability statistics", err)
}
