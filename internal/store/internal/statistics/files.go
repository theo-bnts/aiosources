package statistics

import (
	"context"

	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

// FileCounts needs just published identities. Never start a decision scan or
// inspect staged imports for this view. The total includes all sources.
func (s *Reports) FileCounts(ctx context.Context) (map[string]int64, int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT provider_id, imported FROM aiosources.source_torrent_counts WHERE imported > 0`)
	if err != nil {
		return nil, 0, postgres.Wrap("count published files", err)
	}
	defer rows.Close()
	byProvider := make(map[string]int64)
	var total int64
	for rows.Next() {
		var id string
		var n int64
		if err := rows.Scan(&id, &n); err != nil {
			return nil, 0, postgres.Wrap("read published file counts", err)
		}
		byProvider[id] = n
		total += n
	}
	if err := rows.Err(); err != nil {
		return nil, 0, postgres.Wrap("count published files", err)
	}
	return byProvider, total, nil
}
