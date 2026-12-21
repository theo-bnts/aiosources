package store

import (
	"errors"
	"fmt"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestAsyncCatalogTrackingSeedsLargeCatalogWithoutBlockingAndPreservesConcurrentWrites(t *testing.T) {
	ctx, db := sharingDatabase(t)

	// Insert 2,600 rows (just above the 2,500 inline threshold) so enabling
	// catalog sharing triggers asynchronous chunked baseline seeding.
	const initialRows = 2600
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id, source_id, fields)
SELECT 'bulk', 'item-' || lpad(g::text, 5, '0'),
       jsonb_build_object('title', 'Bulk Item ' || g, 'info_hash', lpad(to_hex(g), 40, '0'))
FROM generate_series(1, $1) g`, initialRows); err != nil {
		t.Fatal(err)
	}

	grant, err := db.Sharing.CreateShare(ctx, model.ShareInput{
		Name:    "Async seed check",
		Enabled: true,
		Scope:   "all",
		Fields:  []string{"title", "info_hash"},
	})
	if err != nil {
		t.Fatal(err)
	}

	pending, err := db.CatalogTrackingPending(ctx)
	if err != nil || !pending {
		t.Fatalf("expected catalog tracking backfill to be pending for >2500 rows, pending=%v err=%v", pending, err)
	}
	if _, err := db.CatalogPage(ctx, grant.Share.ID, grant.Password, CatalogPageRequest{}); !errors.Is(err, ErrCatalogPreparing) {
		t.Fatalf("expected ErrCatalogPreparing while baseline is seeding, got %v", err)
	}

	// Seed the first chunk (1,000 rows).
	more, err := db.SeedCatalogTrackingBatch(ctx, 1000)
	if err != nil || !more {
		t.Fatalf("expected more chunks after first batch, more=%v err=%v", more, err)
	}

	// While seeding is halfway through, perform live mutations across BOTH
	// already-seeded rows (item-00010, item-00020) and not-yet-seeded rows
	// (item-02500, item-02550), plus a brand-new insert (item-99999).
	if _, err := db.pool.Exec(ctx, `
UPDATE aiosources.torrents SET fields = jsonb_build_object('title', 'Updated Early', 'info_hash', repeat('a', 40))
 WHERE provider_id = 'bulk' AND source_id = 'item-00010';
DELETE FROM aiosources.torrents WHERE provider_id = 'bulk' AND source_id = 'item-00020';
UPDATE aiosources.torrents SET fields = jsonb_build_object('title', 'Updated Late', 'info_hash', repeat('b', 40))
 WHERE provider_id = 'bulk' AND source_id = 'item-02500';
DELETE FROM aiosources.torrents WHERE provider_id = 'bulk' AND source_id = 'item-02550';
INSERT INTO aiosources.torrents(provider_id, source_id, fields)
 VALUES('bulk', 'item-99999', jsonb_build_object('title', 'Inserted Live', 'info_hash', repeat('c', 40)));`); err != nil {
		t.Fatal(err)
	}

	// Drain remaining chunks.
	for steps := 0; more && steps < 20; steps++ {
		more, err = db.SeedCatalogTrackingBatch(ctx, 1000)
		if err != nil {
			t.Fatal(err)
		}
	}
	if more {
		t.Fatal("baseline seeding did not finish within expected chunks")
	}
	pending, err = db.CatalogTrackingPending(ctx)
	if err != nil || pending {
		t.Fatalf("expected pending=false after draining batches, pending=%v err=%v", pending, err)
	}

	// Paginate the entire Full catalog export and verify exact count and latest values.
	seen := map[string]string{}
	cursor := ""
	for pages := 0; pages < 20; pages++ {
		req := CatalogPageRequest{Limit: 500, Cursor: cursor}
		page, err := db.CatalogPage(ctx, grant.Share.ID, grant.Password, req)
		if err != nil {
			t.Fatalf("CatalogPage failed on page %d: %v", pages, err)
		}
		for _, item := range page.Items {
			title, _ := item.Fields["title"].(string)
			seen[item.ID] = title
		}
		if page.NextCursor == "" {
			if page.Checkpoint == "" {
				t.Fatal("final catalog page missing checkpoint")
			}
			break
		}
		cursor = page.NextCursor
	}
	// initialRows - 2 deleted + 1 inserted = 2599 live rows.
	const wantTotal = initialRows - 2 + 1
	if len(seen) != wantTotal {
		t.Fatalf("catalog export count mismatch after async seed: got %d want %d", len(seen), wantTotal)
	}
	titles := map[string]bool{}
	for _, title := range seen {
		titles[title] = true
	}
	for _, expected := range []string{"Updated Early", "Updated Late", "Inserted Live", fmt.Sprintf("Bulk Item %d", initialRows)} {
		if !titles[expected] {
			t.Fatalf("missing expected live title %q after async seed", expected)
		}
	}
	for _, deleted := range []string{"Bulk Item 20", "Bulk Item 2550"} {
		if titles[deleted] {
			t.Fatalf("deleted title %q leaked into catalog export", deleted)
		}
	}
}
