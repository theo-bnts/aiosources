package store

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/theo-bnts/aiosources/internal/model"
)

var privateSeederScopeRE = regexp.MustCompile(`^private:[A-Za-z0-9][A-Za-z0-9_-]{0,127}:[0-9a-f]{64}$`)

func validTrackerSeederScope(scope string) bool {
	return scope == "public" || privateSeederScopeRE.MatchString(scope)
}

// TrackerSeeders reads cached tracker scrape observations for one scope.
func (s *Store) TrackerSeeders(ctx context.Context, scope string, hashes []string, after time.Time) ([]model.TrackerSeeder, error) {
	if !validTrackerSeederScope(scope) || after.IsZero() {
		return nil, model.ErrInvalid
	}
	if len(hashes) == 0 {
		return []model.TrackerSeeder{}, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT scope,hash,seeders,leechers,checked_at
 FROM aiosources.aio_tracker_seeders
 WHERE scope=$1 AND hash=ANY($2) AND checked_at>$3 AND checked_at<=now()`, scope, hashes, after)
	if err != nil {
		return nil, databaseError("read tracker seeders", err)
	}
	defer rows.Close()
	out := make([]model.TrackerSeeder, 0, len(hashes))
	for rows.Next() {
		var item model.TrackerSeeder
		if err := rows.Scan(&item.Scope, &item.Hash, &item.Seeders, &item.Leechers, &item.CheckedAt); err != nil {
			return nil, databaseError("read tracker seeders", err)
		}
		out = append(out, item)
	}
	return out, databaseError("read tracker seeders", rows.Err())
}

// TrackerSeedersByScope reads cached observations for several authorized scopes
// in a single query. Callers must supply only scopes permitted for the viewer.
func (s *Store) TrackerSeedersByScope(ctx context.Context, scopeHashes map[string][]string, after time.Time) (map[string]map[string]model.TrackerSeeder, error) {
	if after.IsZero() {
		return nil, model.ErrInvalid
	}
	out := make(map[string]map[string]model.TrackerSeeder, len(scopeHashes))
	if len(scopeHashes) == 0 {
		return out, nil
	}
	scopes := make([]string, 0)
	hashes := make([]string, 0)
	for scope, list := range scopeHashes {
		if !validTrackerSeederScope(scope) {
			return nil, model.ErrInvalid
		}
		for _, h := range list {
			h = strings.ToLower(h)
			if !sharedHashRE.MatchString(h) {
				continue
			}
			scopes = append(scopes, scope)
			hashes = append(hashes, h)
		}
	}
	if len(scopes) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT ts.scope,ts.hash,ts.seeders,ts.leechers,ts.checked_at
 FROM unnest($1::text[],$2::text[]) AS req(scope,hash)
 JOIN aiosources.aio_tracker_seeders ts ON ts.scope=req.scope AND ts.hash=req.hash
 WHERE ts.checked_at>$3 AND ts.checked_at<=now()`, scopes, hashes, after)
	if err != nil {
		return nil, databaseError("read tracker seeders", err)
	}
	defer rows.Close()
	for rows.Next() {
		var item model.TrackerSeeder
		if err := rows.Scan(&item.Scope, &item.Hash, &item.Seeders, &item.Leechers, &item.CheckedAt); err != nil {
			return nil, databaseError("read tracker seeders", err)
		}
		perScope := out[item.Scope]
		if perScope == nil {
			perScope = map[string]model.TrackerSeeder{}
			out[item.Scope] = perScope
		}
		perScope[item.Hash] = item
	}
	return out, databaseError("read tracker seeders", rows.Err())
}

// SaveTrackerSeedersBatch persists tracker scrape results in one transaction,
// guarded by cache_generation so in-flight scrapes never survive a cache reset.
func (s *Store) SaveTrackerSeedersBatch(ctx context.Context, items []model.TrackerSeeder) error {
	if len(items) == 0 {
		return nil
	}
	const upsertSQL = `WITH generation AS MATERIALIZED(SELECT 1 FROM aiosources.aio_cache_state WHERE singleton AND cache_generation=$6 FOR SHARE)
INSERT INTO aiosources.aio_tracker_seeders(scope,hash,seeders,leechers,checked_at)
SELECT $1,$2,$3,$4,$5 FROM generation
ON CONFLICT(scope,hash) DO UPDATE
SET seeders=EXCLUDED.seeders,leechers=EXCLUDED.leechers,checked_at=EXCLUDED.checked_at
WHERE aiosources.aio_tracker_seeders.checked_at<=EXCLUDED.checked_at`

	var batch pgx.Batch
	for _, item := range items {
		hash := strings.ToLower(item.Hash)
		if !validTrackerSeederScope(item.Scope) || !sharedHashRE.MatchString(hash) || item.CheckedAt.IsZero() {
			return model.ErrInvalid
		}
		if (item.Seeders != nil && *item.Seeders < 0) || (item.Leechers != nil && *item.Leechers < 0) {
			return model.ErrInvalid
		}
		batch.Queue(upsertSQL, item.Scope, hash, item.Seeders, item.Leechers, item.CheckedAt, item.Generation)
	}
	return withTx(ctx, s.pool, "save tracker seeders", func(tx pgx.Tx) error {
		return execBatch(ctx, tx, &batch, "save tracker seeders")
	})
}
