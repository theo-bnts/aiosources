package availability

import (
	"context"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

// Queries name the answers a and take the window first, so a release is never
// known in one place and unchecked in another. A release cannot be younger than
// the day it was first seen, whatever its source announces.
const (
	acceptedSQL    = `(SELECT r.accepted_at FROM aiosources.aio_accepted_releases r WHERE r.service=a.service AND r.hash=a.hash)`
	lastingMissSQL = `CASE
 WHEN $2::int>0 THEN a.checked_at+(a.checked_at-GREATEST(` + acceptedSQL + `,
  (SELECT min(LEAST(t.search_published_at,t.first_seen_at)) FROM aiosources.torrents t WHERE t.search_info_hash=a.hash)))*($2/100.0)>$4::timestamptz
 WHEN $3::int>0 THEN a.checked_at+make_interval(mins=>$3)>$4 AND a.checked_at>COALESCE(` + acceptedSQL + `,'-infinity')
 ELSE TRUE END`
	usableSQL = `a.checked_at>$1 AND a.checked_at<=now() AND (a.cached OR ` + lastingMissSQL + `)`
)

func windowArgs(window model.AvailabilityWindow, args ...any) []any {
	return append([]any{window.After, window.UncachedPercent, window.UncachedMinutes, window.At}, args...)
}

// UsableMisses returns the hashes whose uncached answer can still be used, for
// the answers that are deliberately kept out of the database.
func (s *Cache) UsableMisses(ctx context.Context, service string, misses []model.AIOAvailability, window model.AvailabilityWindow) (map[string]bool, error) {
	usable := map[string]bool{}
	if len(misses) == 0 {
		return usable, nil
	}
	hashes, checked := make([]string, len(misses)), make([]time.Time, len(misses))
	for i, miss := range misses {
		hashes[i], checked[i] = miss.Hash, miss.CheckedAt
	}
	rows, err := s.pool.Query(ctx, `SELECT a.hash FROM (SELECT $5::text AS service,* FROM unnest($6::text[],$7::timestamptz[]) miss(hash,checked_at)) a WHERE a.checked_at>$1 AND `+lastingMissSQL, windowArgs(window, service, hashes, checked)...)
	if err != nil {
		return nil, postgres.Wrap("read uncached answers", err)
	}
	defer rows.Close()
	for rows.Next() {
		var hash string
		if err := rows.Scan(&hash); err != nil {
			return nil, postgres.Wrap("read uncached answers", err)
		}
		usable[hash] = true
	}
	return usable, postgres.Wrap("read uncached answers", rows.Err())
}

// AcceptRelease records that a service delivered a release or started to fetch
// it. Its earlier uncached answers stop being used.
func (s *Cache) AcceptRelease(ctx context.Context, service, hash string, accepted time.Time) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO aiosources.aio_accepted_releases(service,hash,accepted_at) VALUES($1,$2,$3)
ON CONFLICT(service,hash) DO UPDATE SET accepted_at=EXCLUDED.accepted_at`, service, hash, accepted)
	return postgres.Wrap("save accepted release", err)
}
