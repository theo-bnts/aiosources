package metadata

import (
	"context"

	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

// moveReleaseAlertsSQL keeps the alerts of works merged into another one, which
// would otherwise be deleted with them. merged selects old_id and new_id; an
// owner who already follows the kept work keeps that alert only.
func moveReleaseAlertsSQL(merged string) string {
	return `UPDATE aiosources.release_alerts alert SET work_id=moved.new_id,updated_at=now() FROM (
 SELECT DISTINCT ON (a.owner_type,a.owner_id,m.new_id) a.id,m.new_id
 FROM (` + merged + `) m JOIN aiosources.release_alerts a ON a.work_id=m.old_id
 WHERE NOT EXISTS(SELECT 1 FROM aiosources.release_alerts kept
  WHERE kept.work_id=m.new_id AND kept.owner_type=a.owner_type AND kept.owner_id=a.owner_id)
 ORDER BY a.owner_type,a.owner_id,m.new_id,a.created_at,a.id
) moved WHERE alert.id=moved.id`
}

// ReleaseAlertCounts counts the alerts that removing each media type would delete.
func (s *Automation) ReleaseAlertCounts(ctx context.Context) (map[string]int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT media_type,count(*) FROM aiosources.release_alerts GROUP BY media_type`)
	if err != nil {
		return nil, postgres.Wrap("count release alerts", err)
	}
	defer rows.Close()
	counts := map[string]int64{}
	for rows.Next() {
		var mediaType string
		var count int64
		if err = rows.Scan(&mediaType, &count); err != nil {
			return nil, postgres.Wrap("count release alerts", err)
		}
		counts[mediaType] = count
	}
	return counts, postgres.Wrap("count release alerts", rows.Err())
}
