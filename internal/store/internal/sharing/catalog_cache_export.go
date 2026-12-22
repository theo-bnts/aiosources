package sharing

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
	"github.com/theo-bnts/aiosources/internal/store/internal/settings"
)

// Availability is a small, expiring view, not a historical journal. Refresh it
// at every sync so new torrent memberships can reuse already known hashes.
// Stable keyset pagination and a captured check-time ceiling bound traversal.
func catalogAvailabilityPage(ctx context.Context, tx pgx.Tx, share model.Share, cacheRequiresTorrent bool, state *Token, result *model.CatalogEnvelope) (bool, error) {
	config, err := settings.ReadAIOConfig(ctx, tx)
	if err != nil {
		return false, err
	}
	limit := min(state.Limit, 100)
	services := state.Entities.AvailabilityServices
	if len(services) == 0 {
		services = model.CatalogCacheServices()
	}
	query := `SELECT a.service,a.hash,a.checked_at,a.files FROM aiosources.aio_shared_availability a
WHERE (a.service,a.hash)>(split_part($1,':',1),split_part($1,':',2))
AND a.service=ANY($4::text[]) AND a.catalog_import_source='' AND a.cached
AND a.checked_at<=$2 AND a.checked_at>now()-make_interval(mins=>$3)`
	args := []any{state.AuxIdentity, state.CacheBefore, config.CacheMinutes, services}
	// Only the publisher can allow observations without a catalog match.
	// Omitting torrent records on a visitor link or receiver must never widen the cache.
	if share.Scope == "selected" {
		query += `
AND EXISTS(SELECT 1 FROM aiosources.torrents t WHERE t.search_info_hash=a.hash AND t.provider_id=ANY($5::text[]))
ORDER BY a.service,a.hash LIMIT $6`
		args = append(args, share.SourceIDs, limit+1)
	} else if cacheRequiresTorrent {
		query += `
AND EXISTS(SELECT 1 FROM aiosources.torrents t WHERE t.search_info_hash=a.hash)
ORDER BY a.service,a.hash LIMIT $5`
		args = append(args, limit+1)
	} else {
		query += `
ORDER BY a.service,a.hash LIMIT $5`
		args = append(args, limit+1)
	}
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return false, postgres.Wrap("read shared cache view", err)
	}
	type entry struct {
		obs   model.CatalogCacheObservation
		files []byte
	}
	items := make([]entry, 0, limit+1)
	for rows.Next() {
		var item entry
		if err = rows.Scan(&item.obs.Service, &item.obs.Hash, &item.obs.CheckedAt, &item.files); err != nil {
			rows.Close()
			return false, postgres.Wrap("read shared cache view", err)
		}
		items = append(items, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return false, postgres.Wrap("read shared cache view", err)
	}
	more := len(items) > limit
	if more {
		items = items[:limit]
	}
	bytes := 0
	now := time.Now()
	for _, item := range items {
		a := item.obs
		if json.Unmarshal(item.files, &a.Files) == nil && a.Valid(now) {
			data, _ := json.Marshal(a)
			if bytes+len(data) > 6<<20 {
				return true, nil
			}
			bytes += len(data)
			result.Supplement.Availability = append(result.Supplement.Availability, a)
		}
		state.AuxIdentity = a.Service + ":" + a.Hash
	}
	return more, nil
}
