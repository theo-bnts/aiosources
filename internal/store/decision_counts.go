package store

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/theo-bnts/aiosources/internal/model"
)

const (
	decisionCountsCacheThreshold = 100 * time.Millisecond
	decisionCountsCacheMinRows   = 50_000
	decisionCountsMaxSlices      = 6
	decisionCountsMaxEpochRows   = 256

	decisionCountsQuery = `SELECT t.provider_id,
 COALESCE(w.media_type,''),
 count(*) FILTER (WHERE s.r='pending'),
 count(*) FILTER (WHERE s.r='matched'),
 count(*) FILTER (WHERE s.r='ambiguous'),
 count(*) FILTER (WHERE s.r='unmatched')
FROM aiosources.torrents t` + aioDiagnosticJoins + `
CROSS JOIN LATERAL (VALUES (` + aioDiagnosticStatus + `)) AS s(r)
GROUP BY t.provider_id, w.media_type`
)

// Lowered in unit tests to exercise exported-snapshot parallel slicing on small fixtures.
var decisionCountsParallelMinRows int64 = 100_000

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

func (row *decisionCountRow) merge(other decisionCountRow) {
	row.total += other.total
	row.matched += other.matched
	row.ambiguous += other.ambiguous
	row.unmatched += other.unmatched
	row.pending += other.pending
}

type decisionCountsSnapshot struct {
	byProvider      map[string]decisionCountRow
	totals          decisionCountRow
	matchedByType   model.AIOMatchedByType
	snapshot        string
	computeDuration time.Duration
}

func newDecisionCountsSnapshot() decisionCountsSnapshot {
	return decisionCountsSnapshot{byProvider: map[string]decisionCountRow{}}
}

func (s *decisionCountsSnapshot) record(providerID, result, mediaType string, count int64) {
	row := s.byProvider[providerID]
	row.add(result, count)
	s.byProvider[providerID] = row
	s.totals.add(result, count)
	if result == "matched" {
		switch mediaType {
		case "movie", "tv":
			s.matchedByType.Videos += count
		case "game":
			s.matchedByType.Games += count
		case "software":
			s.matchedByType.Software += count
		case "music":
			s.matchedByType.Music += count
		case "book":
			s.matchedByType.Books += count
		}
	}
}

func (s *decisionCountsSnapshot) merge(part decisionCountsSnapshot) {
	for providerID, row := range part.byProvider {
		merged := s.byProvider[providerID]
		merged.merge(row)
		s.byProvider[providerID] = merged
	}
	s.totals.merge(part.totals)
	s.matchedByType.Videos += part.matchedByType.Videos
	s.matchedByType.Games += part.matchedByType.Games
	s.matchedByType.Software += part.matchedByType.Software
	s.matchedByType.Music += part.matchedByType.Music
	s.matchedByType.Books += part.matchedByType.Books
}

type decisionCountFlight struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	snap    decisionCountsSnapshot
	err     error
}

type decisionKeyBound struct {
	providerID string
	sourceID   string
}

func (s *Store) invalidateDecisionCounts() {
	s.decisionMu.Lock()
	s.decisionGen++
	s.decisionCache = nil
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

func readDecisionEpoch(ctx context.Context, reader rowQuerier) (string, int64, error) {
	var count, minID, maxID, sumID int64
	err := reader.QueryRow(ctx, `SELECT count(*)::bigint, COALESCE(min(id),0)::bigint, COALESCE(max(id),0)::bigint, COALESCE(sum(id),0)::bigint
FROM aiosources.decision_epochs`).Scan(&count, &minID, &maxID, &sumID)
	if err != nil {
		return "", 0, err
	}
	return fmt.Sprintf("epoch:%d:%d:%d:%d", count, minID, maxID, sumID), count, nil
}

// Reuse a cached aggregate while the lock-free decision_epochs watermark on the
// 4 decision tables (torrents, aio_matches, aio_match_queue, aio_works revisions/types)
// matches the snapshot. Unrelated writes elsewhere never invalidate this check.
func sameDecisionEpoch(ctx context.Context, reader rowQuerier, epoch string) bool {
	current, _, err := readDecisionEpoch(ctx, reader)
	return epoch != "" && err == nil && current == epoch
}

func (s *Store) cachedDecisionCounts(ctx context.Context, reader rowQuerier) (decisionCountsSnapshot, bool) {
	s.decisionMu.Lock()
	cached := s.decisionCache
	s.decisionMu.Unlock()
	if cached == nil || !cached.cacheable() || !sameDecisionEpoch(ctx, reader, cached.snapshot) {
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
			}
			s.decisionMu.Unlock()
		}
	}()
	return flight, nil
}

func validPostgresSnapshotID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') || c == '-'
		if !isHex {
			return false
		}
	}
	return true
}

func beginRepeatableDecisionTx(ctx context.Context, pool *pgxpool.Pool, snapshotID, op string) (pgx.Tx, error) {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, databaseError("begin "+op, err)
	}
	if snapshotID != "" {
		if !validPostgresSnapshotID(snapshotID) {
			rollback(tx)
			return nil, databaseError("configure "+op, errors.New("invalid snapshot identifier"))
		}
		if _, err := tx.Exec(ctx, "SET TRANSACTION SNAPSHOT '"+snapshotID+"'"); err != nil {
			rollback(tx)
			return nil, databaseError("attach snapshot for "+op, err)
		}
	}
	if _, err := tx.Exec(ctx, `SET LOCAL max_parallel_workers_per_gather = 0; SET LOCAL plan_cache_mode = force_generic_plan; SET LOCAL statement_timeout = '180s'`); err != nil {
		rollback(tx)
		return nil, databaseError("configure "+op, err)
	}
	return tx, nil
}

func decisionCountSlices(totalTorrents int64, maxConns int) int {
	if totalTorrents < decisionCountsParallelMinRows || maxConns < 4 {
		return 1
	}
	slices := maxConns / 2
	if slices > decisionCountsMaxSlices {
		slices = decisionCountsMaxSlices
	}
	if slices < 2 {
		return 1
	}
	return slices
}

func decisionSliceBounds(ctx context.Context, tx pgx.Tx, slices int, totalTorrents int64) ([]decisionKeyBound, error) {
	pct := math.Min(100.0, math.Max(0.05, 100.0*5000.0/float64(max(totalTorrents, 1))))
	query := fmt.Sprintf(`WITH sample AS (
 SELECT provider_id, source_id
 FROM aiosources.torrents TABLESAMPLE SYSTEM (%.4f)
), ordered AS (
 SELECT provider_id, source_id,
  ntile($1) OVER (ORDER BY provider_id, source_id) AS bucket
 FROM sample
)
SELECT DISTINCT ON (bucket) provider_id, source_id
FROM ordered
WHERE bucket < $1
ORDER BY bucket, provider_id DESC, source_id DESC`, pct)
	rows, err := tx.Query(ctx, query, slices)
	if err != nil {
		return nil, databaseError("sample identification decision ranges", err)
	}
	defer rows.Close()
	bounds := make([]decisionKeyBound, 0, slices-1)
	for rows.Next() {
		var b decisionKeyBound
		if err := rows.Scan(&b.providerID, &b.sourceID); err != nil {
			return nil, databaseError("read identification decision range boundary", err)
		}
		if len(bounds) == 0 || bounds[len(bounds)-1] != b {
			bounds = append(bounds, b)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, databaseError("sample identification decision ranges", err)
	}
	return bounds, nil
}

// Push the identical half-open (provider_id, source_id) bounds into t, m, and q
// subqueries rather than the LEFT JOIN ON clauses so PostgreSQL keeps an index
// Merge Left Join per slice instead of falling back to nested loops.
func decisionSliceQuery(lower, upper *decisionKeyBound) (string, []any) {
	var cond, tcond string
	args := make([]any, 0, 4)
	if lower != nil {
		args = append(args, lower.providerID, lower.sourceID)
		cond = fmt.Sprintf(`(provider_id,source_id)>=($%d::text,$%d::text)`, len(args)-1, len(args))
		tcond = fmt.Sprintf(`(t.provider_id,t.source_id)>=($%d::text,$%d::text)`, len(args)-1, len(args))
	}
	if upper != nil {
		args = append(args, upper.providerID, upper.sourceID)
		part := fmt.Sprintf(`(provider_id,source_id)<($%d::text,$%d::text)`, len(args)-1, len(args))
		tpart := fmt.Sprintf(`(t.provider_id,t.source_id)<($%d::text,$%d::text)`, len(args)-1, len(args))
		if cond != "" {
			cond += " AND " + part
			tcond += " AND " + tpart
		} else {
			cond = part
			tcond = tpart
		}
	}
	sql := `SELECT t.provider_id,
 COALESCE(w.media_type,''),
 count(*) FILTER (WHERE s.r='pending'),
 count(*) FILTER (WHERE s.r='matched'),
 count(*) FILTER (WHERE s.r='ambiguous'),
 count(*) FILTER (WHERE s.r='unmatched')
FROM aiosources.torrents t
LEFT JOIN (SELECT provider_id,source_id,fingerprint,work_id,revision,status FROM aiosources.aio_matches WHERE ` + cond + `) m USING(provider_id,source_id)
LEFT JOIN (SELECT provider_id,source_id FROM aiosources.aio_match_queue WHERE ` + cond + `) q USING(provider_id,source_id)
LEFT JOIN aiosources.aio_works w ON w.id=m.work_id
CROSS JOIN LATERAL (VALUES (` + aioDiagnosticStatus + `)) AS s(r)
WHERE ` + tcond + `
GROUP BY t.provider_id, w.media_type`
	return sql, args
}

func scanDecisionRows(ctx context.Context, tx pgx.Tx, query string, args ...any) (decisionCountsSnapshot, error) {
	part := newDecisionCountsSnapshot()
	queryArgs := make([]any, 0, 1+len(args))
	queryArgs = append(queryArgs, pgx.QueryExecModeCacheStatement)
	queryArgs = append(queryArgs, args...)
	rows, err := tx.Query(ctx, query, queryArgs...)
	if err != nil {
		return part, databaseError("count identification decisions", err)
	}
	defer rows.Close()
	for rows.Next() {
		var providerID, mediaType string
		var pending, matched, ambiguous, unmatched int64
		if err := rows.Scan(&providerID, &mediaType, &pending, &matched, &ambiguous, &unmatched); err != nil {
			return part, databaseError("read identification decision counts", err)
		}
		if pending > 0 {
			part.record(providerID, "pending", mediaType, pending)
		}
		if matched > 0 {
			part.record(providerID, "matched", mediaType, matched)
		}
		if ambiguous > 0 {
			part.record(providerID, "ambiguous", mediaType, ambiguous)
		}
		if unmatched > 0 {
			part.record(providerID, "unmatched", mediaType, unmatched)
		}
	}
	if err := rows.Err(); err != nil {
		return part, databaseError("count identification decisions", err)
	}
	return part, nil
}

func (s *Store) pruneDecisionEpochsIfNeeded(ctx context.Context, pool *pgxpool.Pool) {
	s.decisionMu.Lock()
	epochCount := s.decisionEpochCount
	s.decisionMu.Unlock()
	if epochCount <= decisionCountsMaxEpochRows {
		return
	}
	_, _ = pool.Exec(ctx, `DELETE FROM aiosources.decision_epochs
WHERE txid < pg_snapshot_xmin(pg_current_snapshot())
 AND id < (SELECT max(id) FROM aiosources.decision_epochs)`)
}

func (s *Store) computeDecisionCounts(ctx context.Context) (decisionCountsSnapshot, error) {
	started := time.Now()
	pool := s.workerPool()
	s.pruneDecisionEpochsIfNeeded(ctx, pool)

	tx, err := beginRepeatableDecisionTx(ctx, pool, "", "decision counts")
	if err != nil {
		return decisionCountsSnapshot{}, err
	}
	defer rollback(tx)

	epoch, epochCount, err := readDecisionEpoch(ctx, tx)
	if err != nil {
		return decisionCountsSnapshot{}, databaseError("read decision epoch", err)
	}

	var totalTorrents int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(sum(imported),0)::bigint FROM aiosources.source_torrent_counts`).Scan(&totalTorrents); err != nil {
		return decisionCountsSnapshot{}, databaseError("count published torrents for decisions", err)
	}

	snap := newDecisionCountsSnapshot()
	snap.snapshot = epoch

	slices := decisionCountSlices(totalTorrents, int(pool.Config().MaxConns))
	var bounds []decisionKeyBound
	var snapshotID string
	if slices >= 2 {
		if err := tx.QueryRow(ctx, `SELECT pg_export_snapshot()`).Scan(&snapshotID); err != nil {
			return decisionCountsSnapshot{}, databaseError("export decision counts snapshot", err)
		}
		bounds, err = decisionSliceBounds(ctx, tx, slices, totalTorrents)
		if err != nil {
			return decisionCountsSnapshot{}, err
		}
	}

	if len(bounds) == 0 {
		part, err := scanDecisionRows(ctx, tx, decisionCountsQuery)
		if err != nil {
			return decisionCountsSnapshot{}, err
		}
		snap.merge(part)
	} else {
		k := len(bounds) + 1
		parts := make([]decisionCountsSnapshot, k)
		errs := make([]error, k)
		sliceCtx, sliceCancel := context.WithCancel(ctx)
		defer sliceCancel()

		var wg sync.WaitGroup
		for i := 1; i < k; i++ {
			idx := i
			var lower, upper *decisionKeyBound
			l := bounds[idx-1]
			lower = &l
			if idx < len(bounds) {
				u := bounds[idx]
				upper = &u
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				workerTx, err := beginRepeatableDecisionTx(sliceCtx, pool, snapshotID, "decision counts slice")
				if err != nil {
					errs[idx] = err
					sliceCancel()
					return
				}
				defer rollback(workerTx)
				sql, args := decisionSliceQuery(lower, upper)
				part, err := scanDecisionRows(sliceCtx, workerTx, sql, args...)
				if err != nil {
					errs[idx] = err
					sliceCancel()
					return
				}
				if err := workerTx.Commit(sliceCtx); err != nil {
					errs[idx] = databaseError("finish decision counts slice", err)
					sliceCancel()
					return
				}
				parts[idx] = part
			}()
		}

		// Coordinator computes slice 0 on its own snapshot-exporting transaction
		// and waits for all workers before committing so the exported snapshot stays valid.
		sql0, args0 := decisionSliceQuery(nil, &bounds[0])
		part0, err0 := scanDecisionRows(sliceCtx, tx, sql0, args0...)
		if err0 != nil {
			errs[0] = err0
			sliceCancel()
		} else {
			parts[0] = part0
		}
		wg.Wait()

		if err := ctx.Err(); err != nil {
			return decisionCountsSnapshot{}, err
		}
		var firstErr error
		for _, err := range errs {
			if err != nil {
				if firstErr == nil || errors.Is(firstErr, context.Canceled) {
					firstErr = err
				}
			}
		}
		if firstErr != nil {
			return decisionCountsSnapshot{}, firstErr
		}
		for _, part := range parts {
			snap.merge(part)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return decisionCountsSnapshot{}, databaseError("finish decision counts", err)
	}
	s.decisionMu.Lock()
	s.decisionEpochCount = epochCount
	s.decisionMu.Unlock()
	snap.computeDuration = time.Since(started)
	return snap, nil
}
