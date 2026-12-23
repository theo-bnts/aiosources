package store

import (
	"context"
	"testing"

	"github.com/theo-bnts/aiosources/internal/store/internal/sharing"
)

// sharedCounts follows every page and reports the torrents and metadata received.
func sharedCounts(t *testing.T, ctx context.Context, db *Store, request CatalogPageRequest, id, password string) (mode string, torrents, metadata int, checkpoint string) {
	t.Helper()
	for range 30 {
		page, err := db.CatalogPage(ctx, id, password, request)
		if err != nil {
			t.Fatal(err)
		}
		mode, torrents, metadata = page.Mode, torrents+len(page.Items), metadata+len(page.Supplement.Metadata)
		if page.Checkpoint != "" {
			return mode, torrents, metadata, page.Checkpoint
		}
		request.Cursor, request.Checkpoint = page.NextCursor, ""
	}
	t.Fatal("shared data traversal did not finish")
	return
}

// Positions issued after the backup are ahead of the restored database, then
// become valid numbers again. Subscribers must get a full snapshot either way.
func TestRestoredDatabaseRestartsSubscribers(t *testing.T) {
	ctx, endpoint := migratedDatabase(t)
	db := openBackupStore(t, ctx, endpoint)
	grant := catalogEntityFixture(t, ctx, db)
	archive := exportToFile(t, ctx, db)
	publishSharingRow(t, ctx, db, "allowed", "three", `{"title":"Example.Film.2021"}`, nil)
	share := grant.Share
	if _, err := db.pool.Exec(ctx, `UPDATE aiosources.shares SET revision=revision+1 WHERE id=$1`, share.ID); err != nil {
		t.Fatal(err)
	}
	request := CatalogPageRequest{Limit: 100, Entities: allCatalogEntities}
	_, torrents, metadata, checkpoint := sharedCounts(t, ctx, db, request, share.ID, grant.Password)
	if torrents != 3 || metadata != 1 {
		t.Fatalf("before restore: torrents=%d metadata=%d", torrents, metadata)
	}
	if err := db.RestoreDatabase(ctx, archive, t.TempDir(), RestoreCallbacks{}); err != nil {
		t.Fatal(err)
	}
	request.Checkpoint = checkpoint
	for _, published := range []string{"", "four", "five", "six"} {
		var want int
		if published != "" {
			publishSharingRow(t, ctx, db, "allowed", published, `{"title":"Example.Film.2022"}`, nil)
		}
		if err := db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.torrents`).Scan(&want); err != nil {
			t.Fatal(err)
		}
		mode, torrents, metadata, _ := sharedCounts(t, ctx, db, request, share.ID, grant.Password)
		if mode != "full" || torrents != want || metadata != 1 {
			t.Fatalf("after restore and %q: mode=%s torrents=%d metadata=%d, want %d torrents", published, mode, torrents, metadata, want)
		}
	}
	request.Checkpoint = ""
	_, _, _, request.Checkpoint = sharedCounts(t, ctx, db, request, share.ID, grant.Password)
	if mode, torrents, _, _ := sharedCounts(t, ctx, db, request, share.ID, grant.Password); mode != "incremental" || torrents != 0 {
		t.Fatalf("subscriber resumed after its full snapshot: mode=%s torrents=%d", mode, torrents)
	}
}

// A dump restored outside the application on another server keeps transaction
// numbers that the new server has not reached.
func TestStartupRealignsCatalogFromAnotherServer(t *testing.T) {
	ctx, db := sharingDatabase(t)
	grant := catalogEntityFixture(t, ctx, db)
	request := CatalogPageRequest{Limit: 100, Entities: allCatalogEntities}
	_, _, _, checkpoint := sharedCounts(t, ctx, db, request, grant.Share.ID, grant.Password)
	var key []byte
	if err := db.pool.QueryRow(ctx, `SELECT signing_key FROM aiosources.catalog_identity`).Scan(&key); err != nil {
		t.Fatal(err)
	}
	token, err := sharing.ParseToken(key, checkpoint)
	if err != nil {
		t.Fatal(err)
	}
	const offset = 100_000_000
	token.AuxHigh += offset
	if request.Checkpoint, err = sharing.SignToken(key, token); err != nil {
		t.Fatal(err)
	}
	if _, err = db.pool.Exec(ctx, `UPDATE aiosources.catalog_entity_changes SET changed_tx=changed_tx+$1`, offset); err != nil {
		t.Fatal(err)
	}
	floor := func() (value int64) {
		t.Helper()
		if err := db.pool.QueryRow(ctx, `SELECT floor FROM aiosources.catalog_retention`).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	for range 2 {
		previous := floor()
		if err = db.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		if mode, torrents, metadata, _ := sharedCounts(t, ctx, db, request, grant.Share.ID, grant.Password); mode != "full" || torrents != 2 || metadata != 1 {
			t.Fatalf("subscriber of the moved instance: mode=%s torrents=%d metadata=%d", mode, torrents, metadata)
		}
		if previous > 0 && floor() != previous {
			t.Fatal("a later start realigned the catalog again")
		}
	}
}
