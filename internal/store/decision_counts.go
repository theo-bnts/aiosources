package store

import (
	"context"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

const (
	decisionCountsCacheThreshold = 100 * time.Millisecond
	decisionCountsCacheMinRows   = 50_000

	// Compare fingerprints and the queue in primary-key order before joining
	// works. This lets PostgreSQL merge the covering indexes and discards both
	// fingerprints and source IDs before the much larger work/revision join.
	decisionCountsQuery = `SELECT d.provider_id,
 CASE WHEN d.decision='matched' AND (w.id IS NULL OR d.revision IS DISTINCT FROM w.revision)
 THEN 'pending' ELSE d.decision END AS result, COALESCE(w.media_type,''),count(*),
 pg_current_snapshot()::text
FROM (
 SELECT t.provider_id,m.work_id,m.revision,
 CASE WHEN ` + aioDecisionPending + ` THEN 'pending' ELSE m.status END AS decision
 FROM aiosources.torrents t
 LEFT JOIN aiosources.aio_matches m USING(provider_id,source_id)
 LEFT JOIN aiosources.aio_match_queue q USING(provider_id,source_id)
 ORDER BY t.provider_id,t.source_id
) d LEFT JOIN aiosources.aio_works w ON w.id=d.work_id
GROUP BY d.provider_id,result,w.media_type`
)

type decisionCountRow struct {
	total     int64
	matched   int64
	ambiguous int64
	unmatched int64
	pending   int64
}

func (row *decisionCountRow) add(result string, count int64) {
	row.total += count
	switch result {
	case "matched":
		row.matched += count
	case "ambiguous":
		row.ambiguous += count
	case "unmatched":
		row.unmatched += count
	case "pending":
		row.pending += count
	}
}

type decisionCountsSnapshot struct {
	byProvider      map[string]decisionCountRow
	totals          decisionCountRow
	matchedByType   model.AIOMatchedByType
	snapshot        string
	computeDuration time.Duration
}

type decisionCountFlight struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	snap    decisionCountsSnapshot
	err     error
}

func (s *Store) invalidateDecisionCounts() {
	s.decisionMu.Lock()
	s.decisionGen++
	s.decisionCache = nil
	s.fileCache = nil
	if s.decisionFlight != nil {
		s.decisionFlight.cancel()
		s.decisionFlight = nil
	}
	s.decisionMu.Unlock()
	s.torznabCountMu.Lock()
	s.torznabCountGen++
	s.torznabCounts = nil
	s.torznabCountMu.Unlock()
}

// Only reuse an aggregate if PostgreSQL still sees exactly the same committed
// transactions as the count statement. Unrelated writes may cause a miss, but
// even a queue change in another process is visible without polling or triggers.
// Diagnostics validate on their own repeatable-read transaction.
func sameSnapshot(ctx context.Context, reader rowQuerier, snapshot string) bool {
	var current string
	return snapshot != "" && reader.QueryRow(ctx, `SELECT pg_current_snapshot()::text`).Scan(&current) == nil && current == snapshot
}

func (s *Store) cachedDecisionCounts(ctx context.Context, reader rowQuerier) (decisionCountsSnapshot, bool) {
	s.decisionMu.Lock()
	cached := s.decisionCache
	s.decisionMu.Unlock()
	if cached == nil || !cached.cacheable() || !sameSnapshot(ctx, reader, cached.snapshot) {
		return decisionCountsSnapshot{}, false
	}
	return *cached, true
}

func (snap decisionCountsSnapshot) cacheable() bool {
	return snap.totals.total >= decisionCountsCacheMinRows || snap.computeDuration >= decisionCountsCacheThreshold
}

// Concurrent statistics requests share one read on the background pool. A
// navigation away cancels it only once the last interested caller has left.
func (s *Store) decisionCounts(ctx context.Context) (decisionCountsSnapshot, error) {
	if cached, ok := s.cachedDecisionCounts(ctx, s.pool); ok {
		return cached, nil
	}
	if err := ctx.Err(); err != nil {
		return decisionCountsSnapshot{}, err
	}
	flight, err := s.startDecisionCountsRefresh()
	if err != nil {
		return decisionCountsSnapshot{}, err
	}
	select {
	case <-flight.done:
		return flight.snap, flight.err
	case <-ctx.Done():
		s.decisionMu.Lock()
		flight.waiters--
		if flight.waiters == 0 && s.decisionFlight == flight {
			s.decisionFlight = nil
			flight.cancel()
		}
		s.decisionMu.Unlock()
		return decisionCountsSnapshot{}, ctx.Err()
	}
}

func (s *Store) startDecisionCountsRefresh() (*decisionCountFlight, error) {
	s.mu.Lock()
	s.decisionMu.Lock()
	if s.decisionFlight != nil {
		existing := s.decisionFlight
		existing.waiters++
		s.decisionMu.Unlock()
		s.mu.Unlock()
		return existing, nil
	}
	parent, release, err := s.beginBackgroundRefreshLocked()
	if err != nil {
		s.decisionMu.Unlock()
		s.mu.Unlock()
		return nil, err
	}
	refreshCtx, cancel := context.WithTimeout(parent, 3*time.Minute)
	flight := &decisionCountFlight{done: make(chan struct{}), cancel: cancel, waiters: 1}
	gen := s.decisionGen
	s.decisionFlight = flight
	s.decisionMu.Unlock()
	s.mu.Unlock()

	go func() {
		defer release()
		defer func() {
			s.decisionMu.Lock()
			if s.decisionFlight == flight {
				s.decisionFlight = nil
			}
			s.decisionMu.Unlock()
			close(flight.done)
		}()
		defer cancel()
		snap, err := s.computeDecisionCounts(refreshCtx)
		flight.snap = snap
		flight.err = err
		if err == nil {
			s.decisionMu.Lock()
			if s.decisionGen == gen && s.decisionFlight == flight {
				s.decisionCache = &snap
				s.fileCache = nil
			}
			s.decisionMu.Unlock()
		}
	}()
	return flight, nil
}

func (s *Store) computeDecisionCounts(ctx context.Context) (decisionCountsSnapshot, error) {
	started := time.Now()
	tx, err := beginBackgroundReadTx(ctx, s.workerPool(), "decision counts")
	if err != nil {
		return decisionCountsSnapshot{}, err
	}
	defer rollback(tx)

	rows, err := tx.Query(ctx, decisionCountsQuery)
	if err != nil {
		return decisionCountsSnapshot{}, databaseError("count identification decisions", err)
	}
	defer rows.Close()

	snap := decisionCountsSnapshot{
		byProvider: map[string]decisionCountRow{},
	}
	for rows.Next() {
		var providerID, result, mediaType string
		var count int64
		if err := rows.Scan(&providerID, &result, &mediaType, &count, &snap.snapshot); err != nil {
			return decisionCountsSnapshot{}, databaseError("read identification decision counts", err)
		}
		row := snap.byProvider[providerID]
		row.add(result, count)
		snap.byProvider[providerID] = row
		snap.totals.add(result, count)
		if result == "matched" {
			switch mediaType {
			case "movie", "tv":
				snap.matchedByType.Videos += count
			case "game":
				snap.matchedByType.Games += count
			case "software":
				snap.matchedByType.Software += count
			case "music":
				snap.matchedByType.Music += count
			case "book":
				snap.matchedByType.Books += count
			}
		}
	}
	if err := rows.Err(); err != nil {
		return decisionCountsSnapshot{}, databaseError("count identification decisions", err)
	}
	rows.Close()
	if err := tx.Commit(ctx); err != nil {
		return decisionCountsSnapshot{}, databaseError("finish decision counts", err)
	}
	snap.computeDuration = time.Since(started)
	return snap, nil
}
