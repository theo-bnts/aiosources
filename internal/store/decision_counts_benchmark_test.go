package store

import "testing"

// Exercise the same per-source aggregation with and without a warm snapshot.
func BenchmarkDecisionCounts(b *testing.B) {
	ctx, db := sharingDatabase(b)
	if _, err := db.pool.Exec(ctx, `
INSERT INTO aiosources.torrents(provider_id,source_id,fields)
SELECT 'source-'||(n%4), n::text, jsonb_build_object('title','Release '||n)
FROM generate_series(1, 12000) n;
INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,revision,status,reason)
SELECT provider_id,source_id,fields_fingerprint,0,'unmatched','fixture' FROM aiosources.torrents;
DELETE FROM aiosources.aio_match_queue;
ANALYZE aiosources.torrents;
ANALYZE aiosources.aio_matches;`); err != nil {
		b.Fatal(err)
	}
	prev := decisionCountsCacheMinRows
	decisionCountsCacheMinRows = 1
	defer func() { decisionCountsCacheMinRows = prev }()
	b.Run("Refresh", func(b *testing.B) {
		for b.Loop() {
			db.invalidateDecisionCounts()
			snap, err := db.decisionCounts(ctx)
			if err != nil || snap.totals.unmatched != 12000 {
				b.Fatal(err, snap.totals)
			}
		}
	})
	b.Run("Cached", func(b *testing.B) {
		if _, err := db.decisionCounts(ctx); err != nil {
			b.Fatal(err)
		}
		for b.Loop() {
			snap, ok := db.cachedDecisionCounts(ctx, db.pool)
			if !ok || snap.totals.unmatched != 12000 {
				b.Fatal("missing cached snapshot")
			}
		}
	})
}
