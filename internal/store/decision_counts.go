package store

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

const decisionCountsMaxEpochRows = 256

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

func (s *Store) pruneDecisionEpochsIfNeeded(ctx context.Context, pool *pgxpool.Pool) {
	s.decisions.mu.Lock()
	epochCount := s.decisions.epochCount
	s.decisions.mu.Unlock()
	if epochCount <= decisionCountsMaxEpochRows {
		return
	}
	_, _ = pool.Exec(ctx, `DELETE FROM aiosources.decision_epochs d
USING (SELECT provider_id, max(id) AS id FROM aiosources.decision_epochs GROUP BY provider_id) latest
WHERE latest.provider_id = d.provider_id AND d.id < latest.id
 AND d.txid < pg_snapshot_xmin(pg_current_snapshot())`)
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

func (s *Store) computeDecisionCounts(ctx context.Context) (decisionCountsSnapshot, error) {
	started := time.Now()
	pool := s.workerPool()
	s.pruneDecisionEpochsIfNeeded(ctx, pool)

	s.decisions.mu.Lock()
	gen := s.decisions.generation
	var prev *decisionCountsSnapshot
	if s.decisions.snapshot != nil && len(s.decisions.snapshot.providerEpochs) > 0 {
		cloned := s.decisions.snapshot.clone()
		prev = &cloned
	}
	s.decisions.mu.Unlock()

	tx, err := beginRepeatableDecisionTx(ctx, pool, "", "decision counts")
	if err != nil {
		return decisionCountsSnapshot{}, err
	}
	defer postgres.Rollback(tx)

	s.decisions.mu.Lock()
	if s.decisions.generation != gen {
		prev = nil
	}
	s.decisions.mu.Unlock()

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
	s.decisions.mu.Lock()
	s.decisions.epochCount = epochCount
	s.decisions.mu.Unlock()
	snap.computeDuration = time.Since(started)
	return snap, nil
}
