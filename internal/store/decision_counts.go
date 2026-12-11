package store

import (
	"context"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

const (
	decisionCountsCacheThreshold = 100 * time.Millisecond
	decisionCountsCacheMinRows   = 50_000
	decisionCountsCacheTTL       = 30 * time.Second

	// Group the already joined work type with the current decision. This evaluates
	// the validity predicate once per torrent and keeps the breakdown in the same scan.
	decisionCountsQuery = `SELECT t.provider_id,` + aioDiagnosticStatus + ` AS result,
 COALESCE(w.media_type,''),count(*)` + aioDiagnosticSource + `
GROUP BY t.provider_id,result,w.media_type`

	aioStatusQuery = decisionCountsQuery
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
	computedAt      time.Time
	computeDuration time.Duration
}

type decisionCountFlight struct {
	done chan struct{}
	snap decisionCountsSnapshot
	err  error
}

func (s *Store) invalidateDecisionCounts() {
	s.decisionMu.Lock()
	s.decisionGen++
	s.decisionCache = nil
	s.decisionFlight = nil
	s.decisionMu.Unlock()
	s.torznabCountMu.Lock()
	s.torznabCountGen++
	s.torznabCounts = nil
	s.torznabCountMu.Unlock()
}

// cachedDecisionCounts returns the in-memory decision count snapshot only when
// a large/slow catalog cache entry is already warm, triggering background
// revalidation if stale. Small catalogs always fall through to exact queries.
func (s *Store) cachedDecisionCounts() (decisionCountsSnapshot, bool) {
	s.decisionMu.Lock()
	cached := s.decisionCache
	s.decisionMu.Unlock()
	if cached == nil || !cached.cacheable() {
		return decisionCountsSnapshot{}, false
	}
	if time.Since(cached.computedAt) > decisionCountsCacheTTL {
		s.refreshDecisionCountsAsync()
	}
	return *cached, true
}

func (snap decisionCountsSnapshot) cacheable() bool {
	return snap.totals.total >= decisionCountsCacheMinRows || snap.computeDuration >= decisionCountsCacheThreshold
}

// decisionCounts returns per-provider and global identification decision counts
// shared by SourceTorrentStats and AIOStatus. Concurrent callers coalesce onto
// a single serial (non-/dev/shm) database scan, and large or slow catalog scans
// are served stale-while-revalidate for 30s to keep rapid admin tab switching
// instantaneous and stable.
func (s *Store) decisionCounts(ctx context.Context) (decisionCountsSnapshot, error) {
	s.decisionMu.Lock()
	cached := s.decisionCache
	s.decisionMu.Unlock()
	if cached != nil && cached.cacheable() {
		if time.Since(cached.computedAt) > decisionCountsCacheTTL {
			s.refreshDecisionCountsAsync()
		}
		return *cached, nil
	}
	return s.refreshDecisionCounts(ctx)
}

// WarmDecisionCounts populates the shared decision-count cache in the
// background whenever identified matches exist.
func (s *Store) WarmDecisionCounts(ctx context.Context) error {
	var hasMatches bool
	if err := s.workerPool().QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM aiosources.aio_matches WHERE status='matched' AND work_id IS NOT NULL)`).Scan(&hasMatches); err != nil {
		return databaseError("check decision count matches", err)
	}
	if !hasMatches {
		return nil
	}
	s.decisionMu.Lock()
	cached := s.decisionCache
	s.decisionMu.Unlock()
	if cached != nil && cached.cacheable() && time.Since(cached.computedAt) <= decisionCountsCacheTTL {
		return nil
	}
	_, err := s.refreshDecisionCounts(ctx)
	return err
}

func (s *Store) refreshDecisionCounts(ctx context.Context) (decisionCountsSnapshot, error) {
	flight, err := s.startDecisionCountsRefresh()
	if err != nil {
		return decisionCountsSnapshot{}, err
	}
	select {
	case <-flight.done:
		return flight.snap, flight.err
	case <-ctx.Done():
		return decisionCountsSnapshot{}, ctx.Err()
	}
}

func (s *Store) refreshDecisionCountsAsync() {
	_, _ = s.startDecisionCountsRefresh()
}

func (s *Store) startDecisionCountsRefresh() (*decisionCountFlight, error) {
	s.mu.Lock()
	s.decisionMu.Lock()
	if s.decisionFlight != nil {
		existing := s.decisionFlight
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
	flight := &decisionCountFlight{done: make(chan struct{})}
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
		refreshCtx, cancel := context.WithTimeout(parent, 3*time.Minute)
		defer cancel()
		snap, err := s.computeDecisionCounts(refreshCtx)
		flight.snap = snap
		flight.err = err
		if err == nil {
			s.decisionMu.Lock()
			if s.decisionGen == gen {
				s.decisionCache = &snap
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
		if err := rows.Scan(&providerID, &result, &mediaType, &count); err != nil {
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
	snap.computedAt = time.Now()
	snap.computeDuration = time.Since(started)
	return snap, nil
}
