package store

import (
	"context"
	"strings"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

func sourceStats(t *testing.T, ctx context.Context, db *Store, source string) model.SourceTorrentStats {
	t.Helper()
	items, err := db.SourceTorrentStats(ctx, []string{source})
	if err != nil || len(items.Items) != 1 {
		t.Fatalf("source counts: %+v %v", items, err)
	}
	return items.Items[0]
}

func TestSourceTorrentStatsKeepFullProgressSeparateAcrossResumeAndPublication(t *testing.T) {
	ctx, db := sharingDatabase(t)
	provider := model.Provider{ID: "native", Adapter: "http_json"}
	fields := `{"title":"Original film","info_hash":"0123456789012345678901234567890123456789"}`
	for _, source := range []string{"one", "two"} {
		publishSharingRow(t, ctx, db, provider.ID, source, fields, nil)
	}
	// Two distinct source IDs with the same hash must remain two torrents.
	if counts := sourceStats(t, ctx, db, provider.ID); counts.Imported != 2 || counts.Pending != 2 || counts.PendingImport != nil {
		t.Fatalf("hashes or observations replaced source identities: %+v", counts)
	}
	run := mirrorClaim(t, ctx, db, provider, model.ModeFull)
	one := model.Record{SourceID: "one", Fields: map[string]any{"title": "Changed film"}}
	three := model.Record{SourceID: "three", Fields: map[string]any{"title": "New film"}}
	run, err := db.SavePage(ctx, run, model.Page{Items: []model.Record{one, three}}, "")
	if err != nil {
		t.Fatal(err)
	}
	assertProgress := func(staged int64) {
		t.Helper()
		counts := sourceStats(t, ctx, db, provider.ID)
		if counts.Imported != 2 || counts.Pending != 2 || counts.PendingImport == nil || counts.PendingImport.RunID != run.ID || counts.PendingImport.Torrents != staged {
			t.Fatalf("incomplete Full changed published totals or lost progress: %+v", counts)
		}
		if counts.PendingImport.New != 1 || counts.PendingImport.Updates != 1 {
			t.Fatalf("pending imports confused new records with updates: %+v", counts.PendingImport)
		}
	}
	assertProgress(2)
	if _, err := db.FinishRun(ctx, run.ID, model.StatusPaused, "", model.PauseBudget); err != nil {
		t.Fatal(err)
	}
	assertProgress(2)
	// A later Preview is not a replacement for a resumable Full import.
	preview := mirrorClaim(t, ctx, db, provider, model.ModePreview)
	preview, err = db.SavePage(ctx, preview, model.Page{Items: []model.Record{one}, Done: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	mirrorFinish(t, ctx, db, preview, model.StatusSucceeded)
	assertProgress(2)
	if _, err := db.Runs.ResumeRun(ctx, run.ID, run.Config); err != nil {
		t.Fatal(err)
	}
	resumed, err := db.ClaimNext(ctx)
	if err != nil || resumed == nil || resumed.ID != run.ID {
		t.Fatalf("resume: %+v %v", resumed, err)
	}
	// Observing the same identity again must not inflate staged progress.
	run, err = db.SavePage(ctx, *resumed, model.Page{Items: []model.Record{one}, Done: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	assertProgress(2)
	mirrorFinish(t, ctx, db, run, model.StatusSucceeded)
	if counts := sourceStats(t, ctx, db, provider.ID); counts.Imported != 2 || counts.Pending != 2 || counts.PendingImport != nil {
		t.Fatalf("completed replacement was added to the previous catalogue: %+v", counts)
	}
	rows := mirrorRows(t, ctx, db, provider.ID)
	if rows["one"].Fields["title"] != "Changed film" || rows["three"].SourceID != "three" || len(rows) != 2 {
		t.Fatalf("published counts do not describe the current catalogue: %+v", rows)
	}
}

func TestSourceTorrentStatsSupersedeRetainedFailedProgressAndExcludeRemoteDeletions(t *testing.T) {
	ctx, db := sharingDatabase(t)
	p := mirrorSource("remote")
	a := mirrorItem("a", map[string]any{"title": "First"}, false)
	b := mirrorItem("b", map[string]any{"title": "Removed later"}, false)
	run := mirrorClaim(t, ctx, db, p, model.ModeIncremental)
	run = mirrorPage(t, ctx, db, run, "full", "first-page", false, a, b)
	mirrorFinish(t, ctx, db, run, model.StatusFailed)
	if counts := sourceStats(t, ctx, db, p.ID); counts.Imported != 0 || counts.PendingImport == nil || counts.PendingImport.Torrents != 2 {
		t.Fatalf("failed remote snapshot lost retained progress: %+v", counts)
	}
	// A newer attempt supersedes old retained staging immediately, even before
	// its first page. A later completion must not revive the older failed count.
	newRun := mirrorClaim(t, ctx, db, p, model.ModeIncremental)
	if counts := sourceStats(t, ctx, db, p.ID); counts.Imported != 0 || counts.PendingImport != nil {
		t.Fatalf("old failed progress leaked into a new attempt: %+v", counts)
	}
	newRun = mirrorPage(t, ctx, db, newRun, "full", "baseline", true, a, b)
	mirrorFinish(t, ctx, db, newRun, model.StatusSucceeded)
	if counts := sourceStats(t, ctx, db, p.ID); counts.Imported != 2 || counts.Pending != 2 || counts.PendingImport != nil {
		t.Fatalf("old failed progress revived after completion: %+v", counts)
	}
	// Explicitly resuming an older retained attempt makes it the current import,
	// without adding its overlapping records to the published catalogue.
	if _, err := db.Runs.ResumeRun(ctx, run.ID, run.Config); err != nil {
		t.Fatal(err)
	}
	resumed, err := db.ClaimNext(ctx)
	if err != nil || resumed == nil || resumed.ID != run.ID {
		t.Fatalf("resume old import: %+v %v", resumed, err)
	}
	if counts := sourceStats(t, ctx, db, p.ID); counts.Imported != 2 || counts.PendingImport == nil || counts.PendingImport.RunID != run.ID || counts.PendingImport.Torrents != 2 {
		t.Fatalf("resumed import hidden by a newer completed attempt: %+v", counts)
	}
	mirrorFinish(t, ctx, db, *resumed, model.StatusCancelled)
	delta := mirrorClaim(t, ctx, db, p, model.ModeIncremental)
	deleted := mirrorItem("b", nil, true)
	changed := mirrorItem("a", map[string]any{"title": "Changed"}, false)
	delta = mirrorPage(t, ctx, db, delta, "incremental", "next-page", false, deleted, changed)
	if counts := sourceStats(t, ctx, db, p.ID); counts.Imported != 2 || counts.PendingImport == nil || counts.PendingImport.RunID != delta.ID || counts.PendingImport.Torrents != 1 {
		t.Fatalf("remote deletion was counted as an incoming torrent: %+v", counts)
	}
	delta = mirrorPage(t, ctx, db, delta, "incremental", "new-baseline", true)
	mirrorFinish(t, ctx, db, delta, model.StatusSucceeded)
	if counts := sourceStats(t, ctx, db, p.ID); counts.Imported != 1 || counts.Pending != 1 || counts.PendingImport != nil {
		t.Fatalf("completed remote deletion did not update source counts: %+v", counts)
	}
	cancelled := mirrorClaim(t, ctx, db, p, model.ModeFull)
	cancelled = mirrorPage(t, ctx, db, cancelled, "full", "held-page", false, b)
	mirrorFinish(t, ctx, db, cancelled, model.StatusCancelled)
	if counts := sourceStats(t, ctx, db, p.ID); counts.Imported != 1 || counts.PendingImport != nil {
		t.Fatalf("cancelled progress remained in current counts: %+v", counts)
	}
	if items, err := db.SourceTorrentStats(ctx, nil); err != nil || items.Items == nil || len(items.Items) != 0 {
		t.Fatalf("empty source list was not an empty response: %+v %v", items, err)
	}
}

func TestFileCountsReflectPublishedChangesOnFirstRead(t *testing.T) {
	ctx, db := sharingDatabase(t)
	publishSharingRow(t, ctx, db, "alpha", "one", `{"title":"First"}`, nil)
	items, total, err := db.Statistics.FileCounts(ctx)
	if err != nil || total != 1 || items["alpha"] != 1 {
		t.Fatalf("initial file counts mismatch: %v, %d, %v", items, total, err)
	}
	// Upsert of existing row updates fields in place without double counting.
	publishSharingRow(t, ctx, db, "alpha", "one", `{"title":"First Revised"}`, nil)
	publishSharingRow(t, ctx, db, "beta", "two", `{"title":"Second"}`, nil)
	items, total, err = db.Statistics.FileCounts(ctx)
	if err != nil || total != 2 || items["alpha"] != 1 || items["beta"] != 1 {
		t.Fatalf("new publication or upsert absent from file counts: %v, %d, %v", items, total, err)
	}
	// Provider reassignment decrements source and increments destination atomically.
	if _, err = db.pool.Exec(ctx, `DELETE FROM aiosources.aio_match_queue WHERE provider_id='beta' AND source_id='two';
UPDATE aiosources.torrents SET provider_id='gamma' WHERE provider_id='beta' AND source_id='two'`); err != nil {
		t.Fatal(err)
	}
	items, total, err = db.Statistics.FileCounts(ctx)
	if err != nil || total != 2 || items["alpha"] != 1 || items["gamma"] != 1 || items["beta"] != 0 {
		t.Fatalf("moved row not reflected in file counts: %v, %d, %v", items, total, err)
	}
	if _, exists := items["beta"]; exists {
		t.Fatalf("zero-count provider leaked into FileCounts map: %v", items)
	}
	// Deleting remaining rows drops total to zero without needing a table scan.
	if _, err = db.pool.Exec(ctx, `DELETE FROM aiosources.torrents WHERE provider_id='gamma'`); err != nil {
		t.Fatal(err)
	}
	items, total, err = db.Statistics.FileCounts(ctx)
	if err != nil || total != 1 || items["alpha"] != 1 {
		t.Fatalf("deleted row lingered in file counts: %v, %d, %v", items, total, err)
	}
	if err := db.ResetSourceData(ctx, 1); err != nil {
		t.Fatalf("ResetSourceData: %v", err)
	}
	items, total, err = db.Statistics.FileCounts(ctx)
	if err != nil || total != 0 || len(items) != 0 {
		t.Fatalf("truncate did not clear file counts: %v, %d, %v", items, total, err)
	}
}

func TestStagedTorrentsActivePartialIndexExists(t *testing.T) {
	ctx, db := sharingDatabase(t)
	var indexDef string
	if err := db.pool.QueryRow(ctx, `SELECT indexdef FROM pg_indexes WHERE schemaname='aiosources' AND tablename='staged_torrents' AND indexname='staged_torrents_active'`).Scan(&indexDef); err != nil {
		t.Fatalf("staged_torrents_active index missing: %v", err)
	}
	if !strings.Contains(indexDef, "(run_id, source_id)") || !strings.Contains(indexDef, "NOT deleted") {
		t.Fatalf("unexpected staged_torrents_active definition: %s", indexDef)
	}
}
