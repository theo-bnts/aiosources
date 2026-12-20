package store

import (
	"context"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/store/internal/postgres"
)

func TestInformationStatisticsDoNotWaitForTorrentDecisions(t *testing.T) {
	ctx, db := sharingDatabase(t)
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_works(media_type,tmdb_id,openlibrary_id,years)
VALUES('movie','101','',ARRAY[2024]),('tv','202','',ARRAY[2025]),('book',NULL,'OL300W',ARRAY[2023]);
UPDATE aiosources.ol_import_state SET works=1;
UPDATE aiosources.aio_state SET last_sync='2026-01-02',applied_through='2026-01-01',inventory_date='2026-01-01';`); err != nil {
		t.Fatal(err)
	}
	full, err := db.AIOStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer postgres.Rollback(lock)
	if _, err = lock.Exec(ctx, `LOCK TABLE aiosources.torrents,aiosources.aio_matches,aiosources.aio_match_queue IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	// A decision scan blocks behind this lock; information-only statistics must
	// remain available during an unrelated source or identification operation.
	read, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	info, err := db.AIOInformationStatus(read)
	if err != nil || info.Works != 3 || info.VideoWorks != 2 || info.VideoMovies != 1 || info.Pending != full.Pending || info.MetadataDue != full.MetadataDue ||
		info.InventoryDate != full.InventoryDate || info.LastSync == nil || info.AppliedThrough == nil ||
		!info.LastSync.Equal(*full.LastSync) || !info.AppliedThrough.Equal(*full.AppliedThrough) {
		t.Fatalf("information statistics depend on torrent decisions or lost a checkpoint: %+v, %v", info, err)
	}
	counts, err := db.VideoCounts(read)
	if err != nil || counts.VideoWorks != info.VideoWorks || counts.VideoMovies != info.VideoMovies {
		t.Fatalf("unexpected video totals: %+v, %v", counts, err)
	}
	if _, err := lock.Exec(ctx, `LOCK TABLE aiosources.aio_works,aiosources.aio_cleanup IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	schedule, err := db.VideoSchedule(read)
	if err != nil || schedule.Pending != info.Pending || schedule.InventoryDate != info.InventoryDate ||
		schedule.LastSync == nil || !schedule.LastSync.Equal(*info.LastSync) || schedule.AppliedThrough == nil || !schedule.AppliedThrough.Equal(*info.AppliedThrough) {
		t.Fatalf("video schedule waited on catalog or cleanup locks or lost a checkpoint: %+v, %v", schedule, err)
	}
}
