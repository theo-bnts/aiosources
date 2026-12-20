package store

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

const (
	decisionCountsCacheThreshold = 100 * time.Millisecond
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

// Lowered in unit tests to exercise exported-snapshot parallel slicing and
// incremental caching on small fixtures.
var (
	decisionCountsCacheMinRows    int64 = 50_000
	decisionCountsParallelMinRows int64 = 100_000
	decisionCountsDetachGrace           = 60 * time.Second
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

func (row *decisionCountRow) merge(other decisionCountRow) {
	row.total += other.total
	row.matched += other.matched
	row.ambiguous += other.ambiguous
	row.unmatched += other.unmatched
	row.pending += other.pending
}

type decisionEpochWatermark struct {
	count int64
	minID int64
	maxID int64
	sumID int64
}

type decisionCountsSnapshot struct {
	byProvider              map[string]decisionCountRow
	matchedByTypeByProvider map[string]model.AIOMatchedByType
	totals                  decisionCountRow
	matchedByType           model.AIOMatchedByType
	providerEpochs          map[string]decisionEpochWatermark
	snapshot                string
	computeDuration         time.Duration
}

func newDecisionCountsSnapshot() decisionCountsSnapshot {
	return decisionCountsSnapshot{
		byProvider:              map[string]decisionCountRow{},
		matchedByTypeByProvider: map[string]model.AIOMatchedByType{},
		providerEpochs:          map[string]decisionEpochWatermark{},
	}
}

func addMatchedByType(dst *model.AIOMatchedByType, mediaType string, count int64) {
	switch mediaType {
	case "movie", "tv":
		dst.Videos += count
	case "game":
		dst.Games += count
	case "software":
		dst.Software += count
	case "music":
		dst.Music += count
	case "book":
		dst.Books += count
	}
}

func mergeMatchedByType(dst *model.AIOMatchedByType, src model.AIOMatchedByType) {
	dst.Videos += src.Videos
	dst.Games += src.Games
	dst.Software += src.Software
	dst.Music += src.Music
	dst.Books += src.Books
}

func (s *decisionCountsSnapshot) record(providerID, result, mediaType string, count int64) {
	row := s.byProvider[providerID]
	row.add(result, count)
	s.byProvider[providerID] = row
	s.totals.add(result, count)
	if result == "matched" {
		byType := s.matchedByTypeByProvider[providerID]
		addMatchedByType(&byType, mediaType, count)
		s.matchedByTypeByProvider[providerID] = byType
		addMatchedByType(&s.matchedByType, mediaType, count)
	}
}

func (s *decisionCountsSnapshot) merge(part decisionCountsSnapshot) {
	for providerID, row := range part.byProvider {
		merged := s.byProvider[providerID]
		merged.merge(row)
		s.byProvider[providerID] = merged
	}
	for providerID, byType := range part.matchedByTypeByProvider {
		merged := s.matchedByTypeByProvider[providerID]
		mergeMatchedByType(&merged, byType)
		s.matchedByTypeByProvider[providerID] = merged
	}
	s.totals.merge(part.totals)
	mergeMatchedByType(&s.matchedByType, part.matchedByType)
}

func (s decisionCountsSnapshot) clone() decisionCountsSnapshot {
	cloned := decisionCountsSnapshot{
		byProvider:              maps.Clone(s.byProvider),
		matchedByTypeByProvider: maps.Clone(s.matchedByTypeByProvider),
		totals:                  s.totals,
		matchedByType:           s.matchedByType,
		providerEpochs:          maps.Clone(s.providerEpochs),
		snapshot:                s.snapshot,
		computeDuration:         s.computeDuration,
	}
	if cloned.byProvider == nil {
		cloned.byProvider = map[string]decisionCountRow{}
	}
	if cloned.matchedByTypeByProvider == nil {
		cloned.matchedByTypeByProvider = map[string]model.AIOMatchedByType{}
	}
	if cloned.providerEpochs == nil {
		cloned.providerEpochs = map[string]decisionEpochWatermark{}
	}
	return cloned
}

func (s *decisionCountsSnapshot) recomputeTotals() {
	s.totals = decisionCountRow{}
	for _, row := range s.byProvider {
		s.totals.merge(row)
	}
	s.matchedByType = model.AIOMatchedByType{}
	for _, byType := range s.matchedByTypeByProvider {
		mergeMatchedByType(&s.matchedByType, byType)
	}
}

type decisionCountFlight struct {
	done    chan struct{}
	cancel  context.CancelFunc
	grace   *time.Timer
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
		if s.decisionFlight.grace != nil {
			s.decisionFlight.grace.Stop()
			s.decisionFlight.grace = nil
		}
		s.decisionFlight.cancel()
		s.decisionFlight = nil
	}
	s.decisionMu.Unlock()
	s.torznabCountMu.Lock()
	s.torznabCountGen++
	s.torznabCounts = nil
	s.torznabCountMu.Unlock()
}

type rowsQuerier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func readDecisionEpochs(ctx context.Context, reader rowsQuerier) (map[string]decisionEpochWatermark, string, int64, error) {
	rows, err := reader.Query(ctx, `SELECT provider_id, count(*)::bigint, min(id)::bigint, max(id)::bigint, sum(id)::bigint
FROM aiosources.decision_epochs
GROUP BY provider_id
ORDER BY provider_id`)
	if err != nil {
		return nil, "", 0, err
	}
	defer rows.Close()
	epochs := map[string]decisionEpochWatermark{}
	var b strings.Builder
	b.WriteString("epochs:")
	var totalRows int64
	for rows.Next() {
		var providerID string
		var w decisionEpochWatermark
		if err := rows.Scan(&providerID, &w.count, &w.minID, &w.maxID, &w.sumID); err != nil {
			return nil, "", 0, err
		}
		epochs[providerID] = w
		totalRows += w.count
		fmt.Fprintf(&b, "%s=%d:%d:%d:%d;", providerID, w.count, w.minID, w.maxID, w.sumID)
	}
	if err := rows.Err(); err != nil {
		return nil, "", 0, err
	}
	return epochs, b.String(), totalRows, nil
}

// Reuse a cached aggregate while every per-provider and global decision_epochs
// watermark matches the cached snapshot. Unrelated writes elsewhere never invalidate.
func sameDecisionEpochs(ctx context.Context, reader rowsQuerier, expected map[string]decisionEpochWatermark) bool {
	if len(expected) == 0 {
		return false
	}
	current, _, _, err := readDecisionEpochs(ctx, reader)
	return err == nil && maps.Equal(current, expected)
}

func (s *Store) cachedDecisionCounts(ctx context.Context, reader rowsQuerier) (decisionCountsSnapshot, bool) {
	s.decisionMu.Lock()
	cached := s.decisionCache
	s.decisionMu.Unlock()
	if cached == nil || !cached.cacheable() || !sameDecisionEpochs(ctx, reader, cached.providerEpochs) {
		return decisionCountsSnapshot{}, false
	}
	return *cached, true
}

func (s *Store) hasFreshDecisionCounts(ctx context.Context) bool {
	_, ok := s.cachedDecisionCounts(ctx, s.pool)
	return ok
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
			if errors.Is(ctx.Err(), context.DeadlineExceeded) && decisionCountsDetachGrace > 0 {
				if flight.grace != nil {
					flight.grace.Stop()
				}
				f := flight
				flight.grace = time.AfterFunc(decisionCountsDetachGrace, func() {
					s.decisionMu.Lock()
					if s.decisionFlight == f && f.waiters == 0 {
						s.decisionFlight = nil
						f.cancel()
					}
					s.decisionMu.Unlock()
				})
			} else {
				if flight.grace != nil {
					flight.grace.Stop()
					flight.grace = nil
				}
				s.decisionFlight = nil
				flight.cancel()
			}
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
		if existing.grace != nil {
			existing.grace.Stop()
			existing.grace = nil
		}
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
	prevDone := s.decisionRunningDone
	if prevDone == nil {
		s.decisionRunningDone = flight.done
	}
	gen := s.decisionGen
	s.decisionFlight = flight
	s.decisionMu.Unlock()
	s.mu.Unlock()

	go func() {
		defer release()
		defer func() {
			s.decisionMu.Lock()
			if flight.grace != nil {
				flight.grace.Stop()
				flight.grace = nil
			}
			if s.decisionRunningDone == flight.done {
				s.decisionRunningDone = nil
			}
			if s.decisionFlight == flight {
				s.decisionFlight = nil
			}
			s.decisionMu.Unlock()
			close(flight.done)
		}()
		defer cancel()
		if prevDone != nil {
			select {
			case <-prevDone:
			case <-refreshCtx.Done():
				flight.err = refreshCtx.Err()
				return
			}
			s.decisionMu.Lock()
			if refreshCtx.Err() != nil {
				s.decisionMu.Unlock()
				flight.err = refreshCtx.Err()
				return
			}
			s.decisionRunningDone = flight.done
			s.decisionMu.Unlock()
		}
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
		return nil, postgres.Wrap("begin "+op, err)
	}
	if snapshotID != "" {
		if !validPostgresSnapshotID(snapshotID) {
			postgres.Rollback(tx)
			return nil, postgres.Wrap("configure "+op, errors.New("invalid snapshot identifier"))
		}
		if _, err := tx.Exec(ctx, "SET TRANSACTION SNAPSHOT '"+snapshotID+"'"); err != nil {
			postgres.Rollback(tx)
			return nil, postgres.Wrap("attach snapshot for "+op, err)
		}
	}
	if _, err := tx.Exec(ctx, `SET LOCAL max_parallel_workers_per_gather = 0; SET LOCAL plan_cache_mode = force_generic_plan; SET LOCAL statement_timeout = '180s'`); err != nil {
		postgres.Rollback(tx)
		return nil, postgres.Wrap("configure "+op, err)
	}
	return tx, nil
}

func decisionCountSlices(scopeTorrents int64, maxConns int) int {
	if scopeTorrents < decisionCountsParallelMinRows || maxConns < 4 {
		return 1
	}
	slicesCount := maxConns / 2
	if slicesCount > decisionCountsMaxSlices {
		slicesCount = decisionCountsMaxSlices
	}
	if slicesCount < 2 {
		return 1
	}
	return slicesCount
}

func decisionSliceBounds(ctx context.Context, tx pgx.Tx, slicesCount int, scopeTorrents int64, providers []string) ([]decisionKeyBound, error) {
	pct := math.Min(100.0, math.Max(0.05, 100.0*5000.0/float64(max(scopeTorrents, 1))))
	args := []any{slicesCount}
	where := ""
	if len(providers) > 0 {
		args = append(args, providers)
		where = ` WHERE provider_id=ANY($2::text[])`
	}
	query := fmt.Sprintf(`WITH sample AS (
 SELECT provider_id, source_id
 FROM aiosources.torrents TABLESAMPLE SYSTEM (%.4f)%s
), ordered AS (
 SELECT provider_id, source_id,
  ntile($1) OVER (ORDER BY provider_id, source_id) AS bucket
 FROM sample
)
SELECT DISTINCT ON (bucket) provider_id, source_id
FROM ordered
WHERE bucket < $1
ORDER BY bucket, provider_id DESC, source_id DESC`, pct, where)
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return nil, postgres.Wrap("sample identification decision ranges", err)
	}
	defer rows.Close()
	bounds := make([]decisionKeyBound, 0, slicesCount-1)
	for rows.Next() {
		var b decisionKeyBound
		if err := rows.Scan(&b.providerID, &b.sourceID); err != nil {
			return nil, postgres.Wrap("read identification decision range boundary", err)
		}
		if len(bounds) == 0 || bounds[len(bounds)-1] != b {
			bounds = append(bounds, b)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, postgres.Wrap("sample identification decision ranges", err)
	}
	return bounds, nil
}

// Push identical provider and half-open (provider_id, source_id) bounds into t,
// m, and q so PostgreSQL keeps an index Merge Left Join per range instead of
// falling back to nested loops or scanning unchanged providers.
func decisionRangeQuery(providers []string, lower, upper *decisionKeyBound) (string, []any) {
	if len(providers) == 0 && lower == nil && upper == nil {
		return decisionCountsQuery, nil
	}
	var tConds, subConds []string
	args := make([]any, 0, 5)
	if len(providers) > 0 {
		args = append(args, providers)
		pArg := fmt.Sprintf("$%d::text[]", len(args))
		tConds = append(tConds, `t.provider_id=ANY(`+pArg+`)`)
		subConds = append(subConds, `provider_id=ANY(`+pArg+`)`)
	}
	if lower != nil {
		args = append(args, lower.providerID, lower.sourceID)
		lPair := fmt.Sprintf(`($%d::text,$%d::text)`, len(args)-1, len(args))
		tConds = append(tConds, `(t.provider_id,t.source_id)>=`+lPair)
		subConds = append(subConds, `(provider_id,source_id)>=`+lPair)
	}
	if upper != nil {
		args = append(args, upper.providerID, upper.sourceID)
		uPair := fmt.Sprintf(`($%d::text,$%d::text)`, len(args)-1, len(args))
		tConds = append(tConds, `(t.provider_id,t.source_id)<`+uPair)
		subConds = append(subConds, `(provider_id,source_id)<`+uPair)
	}
	matchesJoin := ` LEFT JOIN aiosources.aio_matches m USING(provider_id,source_id)`
	queueJoin := ` LEFT JOIN aiosources.aio_match_queue q USING(provider_id,source_id)`
	if len(subConds) > 0 {
		subWhere := ` WHERE ` + strings.Join(subConds, " AND ")
		matchesJoin = ` LEFT JOIN (SELECT provider_id,source_id,fingerprint,work_id,revision,status FROM aiosources.aio_matches` + subWhere + `) m USING(provider_id,source_id)`
		queueJoin = ` LEFT JOIN (SELECT provider_id,source_id FROM aiosources.aio_match_queue` + subWhere + `) q USING(provider_id,source_id)`
	}
	tWhere := ""
	if len(tConds) > 0 {
		tWhere = ` WHERE ` + strings.Join(tConds, " AND ")
	}
	sql := `SELECT t.provider_id,
 COALESCE(w.media_type,''),
 count(*) FILTER (WHERE s.r='pending'),
 count(*) FILTER (WHERE s.r='matched'),
 count(*) FILTER (WHERE s.r='ambiguous'),
 count(*) FILTER (WHERE s.r='unmatched')
FROM aiosources.torrents t` + matchesJoin + queueJoin + `
LEFT JOIN aiosources.aio_works w ON w.id=m.work_id
CROSS JOIN LATERAL (VALUES (` + aioDiagnosticStatus + `)) AS s(r)` + tWhere + `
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
		return part, postgres.Wrap("count identification decisions", err)
	}
	defer rows.Close()
	for rows.Next() {
		var providerID, mediaType string
		var pending, matched, ambiguous, unmatched int64
		if err := rows.Scan(&providerID, &mediaType, &pending, &matched, &ambiguous, &unmatched); err != nil {
			return part, postgres.Wrap("read identification decision counts", err)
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
		return part, postgres.Wrap("count identification decisions", err)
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
	_, _ = pool.Exec(ctx, `DELETE FROM aiosources.decision_epochs d
WHERE d.txid < pg_snapshot_xmin(pg_current_snapshot())
 AND d.id < (SELECT max(m.id) FROM aiosources.decision_epochs m WHERE m.provider_id = d.provider_id)`)
}

func readImportedCountsByProvider(ctx context.Context, tx pgx.Tx) (map[string]int64, int64, error) {
	rows, err := tx.Query(ctx, `SELECT provider_id, imported FROM aiosources.source_torrent_counts WHERE imported > 0`)
	if err != nil {
		return nil, 0, postgres.Wrap("count published torrents for decisions", err)
	}
	defer rows.Close()
	byProvider := map[string]int64{}
	var total int64
	for rows.Next() {
		var pid string
		var imported int64
		if err := rows.Scan(&pid, &imported); err != nil {
			return nil, 0, postgres.Wrap("read published torrent counts for decisions", err)
		}
		byProvider[pid] = imported
		total += imported
	}
	if err := rows.Err(); err != nil {
		return nil, 0, postgres.Wrap("count published torrents for decisions", err)
	}
	return byProvider, total, nil
}

func dirtyDecisionProviders(epochs, prevEpochs map[string]decisionEpochWatermark, prevProviders map[string]decisionCountRow) []string {
	seen := make(map[string]struct{}, len(epochs)+len(prevEpochs)+len(prevProviders))
	for pid := range epochs {
		if pid != "" {
			seen[pid] = struct{}{}
		}
	}
	for pid := range prevEpochs {
		if pid != "" {
			seen[pid] = struct{}{}
		}
	}
	for pid := range prevProviders {
		if pid != "" {
			seen[pid] = struct{}{}
		}
	}
	var dirty []string
	for pid := range seen {
		curW, curOK := epochs[pid]
		prevW, prevOK := prevEpochs[pid]
		if curOK != prevOK || (curOK && curW != prevW) {
			dirty = append(dirty, pid)
		}
	}
	slices.Sort(dirty)
	return dirty
}

func (s *Store) scanDecisionScope(ctx context.Context, pool *pgxpool.Pool, tx pgx.Tx, providers []string, scopeTorrents int64) (decisionCountsSnapshot, error) {
	snap := newDecisionCountsSnapshot()
	slicesCount := decisionCountSlices(scopeTorrents, int(pool.Config().MaxConns))
	if freeSlots := int(pool.Config().MaxConns) - int(pool.Stat().AcquiredConns()); freeSlots < slicesCount-1 {
		slicesCount = max(1, 1+freeSlots)
	}
	var bounds []decisionKeyBound
	if slicesCount >= 2 {
		var snapshotID string
		if err := tx.QueryRow(ctx, `SELECT pg_export_snapshot()`).Scan(&snapshotID); err != nil {
			return decisionCountsSnapshot{}, postgres.Wrap("export decision counts snapshot", err)
		}
		var err error
		bounds, err = decisionSliceBounds(ctx, tx, slicesCount, scopeTorrents, providers)
		if err != nil {
			return decisionCountsSnapshot{}, err
		}
		if len(bounds) > 0 {
			k := len(bounds) + 1
			parts := make([]decisionCountsSnapshot, k)
			errs := make([]error, k)
			sliceCtx, sliceCancel := context.WithCancel(ctx)
			defer sliceCancel()

			var wg sync.WaitGroup
			for i := 1; i < k; i++ {
				idx := i
				l := bounds[idx-1]
				lower := &l
				var upper *decisionKeyBound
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
					defer postgres.Rollback(workerTx)
					sql, args := decisionRangeQuery(providers, lower, upper)
					part, err := scanDecisionRows(sliceCtx, workerTx, sql, args...)
					if err != nil {
						errs[idx] = err
						sliceCancel()
						return
					}
					if err := workerTx.Commit(sliceCtx); err != nil {
						errs[idx] = postgres.Wrap("finish decision counts slice", err)
						sliceCancel()
						return
					}
					parts[idx] = part
				}()
			}

			// Coordinator computes slice 0 on its own snapshot-exporting transaction
			// and waits for all workers before committing so the exported snapshot stays valid.
			sql0, args0 := decisionRangeQuery(providers, nil, &bounds[0])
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
				if err != nil && (firstErr == nil || errors.Is(firstErr, context.Canceled)) {
					firstErr = err
				}
			}
			if firstErr != nil {
				return decisionCountsSnapshot{}, firstErr
			}
			for _, part := range parts {
				snap.merge(part)
			}
			return snap, nil
		}
	}

	sql, args := decisionRangeQuery(providers, nil, nil)
	part, err := scanDecisionRows(ctx, tx, sql, args...)
	if err != nil {
		return decisionCountsSnapshot{}, err
	}
	snap.merge(part)
	return snap, nil
}

func (s *Store) computeDecisionCounts(ctx context.Context) (decisionCountsSnapshot, error) {
	started := time.Now()
	pool := s.workerPool()
	s.pruneDecisionEpochsIfNeeded(ctx, pool)

	s.decisionMu.Lock()
	gen := s.decisionGen
	var prev *decisionCountsSnapshot
	if s.decisionCache != nil && len(s.decisionCache.providerEpochs) > 0 {
		cloned := s.decisionCache.clone()
		prev = &cloned
	}
	s.decisionMu.Unlock()

	tx, err := beginRepeatableDecisionTx(ctx, pool, "", "decision counts")
	if err != nil {
		return decisionCountsSnapshot{}, err
	}
	defer postgres.Rollback(tx)

	s.decisionMu.Lock()
	if s.decisionGen != gen {
		prev = nil
	}
	s.decisionMu.Unlock()

	epochs, fp, epochCount, err := readDecisionEpochs(ctx, tx)
	if err != nil {
		return decisionCountsSnapshot{}, postgres.Wrap("read decision epoch", err)
	}

	importedByProvider, totalTorrents, err := readImportedCountsByProvider(ctx, tx)
	if err != nil {
		return decisionCountsSnapshot{}, err
	}

	var dirty []string
	incremental := false
	if prev != nil && epochs[""] == prev.providerEpochs[""] {
		dirty = dirtyDecisionProviders(epochs, prev.providerEpochs, prev.byProvider)
		var dirtyTorrents int64
		for _, pid := range dirty {
			dirtyTorrents += importedByProvider[pid]
		}
		if len(dirty) == 0 || dirtyTorrents == 0 || dirtyTorrents*100 < totalTorrents*60 {
			incremental = true
		}
	}

	var snap decisionCountsSnapshot
	if incremental {
		snap = prev.clone()
		snap.snapshot = fp
		snap.providerEpochs = epochs
		for _, pid := range dirty {
			delete(snap.byProvider, pid)
			delete(snap.matchedByTypeByProvider, pid)
		}
		var scanProviders []string
		var scanTorrents int64
		for _, pid := range dirty {
			if imported := importedByProvider[pid]; imported > 0 {
				scanProviders = append(scanProviders, pid)
				scanTorrents += imported
			}
		}
		if len(scanProviders) > 0 {
			scanned, err := s.scanDecisionScope(ctx, pool, tx, scanProviders, scanTorrents)
			if err != nil {
				return decisionCountsSnapshot{}, err
			}
			for pid, row := range scanned.byProvider {
				snap.byProvider[pid] = row
			}
			for pid, byType := range scanned.matchedByTypeByProvider {
				snap.matchedByTypeByProvider[pid] = byType
			}
		}
		snap.recomputeTotals()
	} else {
		scanned, err := s.scanDecisionScope(ctx, pool, tx, nil, totalTorrents)
		if err != nil {
			return decisionCountsSnapshot{}, err
		}
		snap = scanned
		snap.snapshot = fp
		snap.providerEpochs = epochs
		snap.recomputeTotals()
	}

	if err := tx.Commit(ctx); err != nil {
		return decisionCountsSnapshot{}, postgres.Wrap("finish decision counts", err)
	}
	s.decisionMu.Lock()
	s.decisionEpochCount = epochCount
	s.decisionMu.Unlock()
	snap.computeDuration = time.Since(started)
	return snap, nil
}
