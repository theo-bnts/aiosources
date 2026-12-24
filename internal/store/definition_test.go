package store

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestChangedCatalogAddressStartsTheSyncOverAsFull(t *testing.T) {
	ctx, _, db := scheduleDatabase(t)
	p := mirrorSource("remote-copy")
	baseline := mirrorPage(t, ctx, db, mirrorClaim(t, ctx, db, p, model.ModeIncremental), "full", "baseline", true, mirrorItem("a", map[string]any{"title": "Published"}, false))
	mirrorFinish(t, ctx, db, baseline, model.StatusSucceeded)
	run := mirrorPage(t, ctx, db, mirrorClaim(t, ctx, db, p, model.ModeIncremental), "incremental", "page", false, mirrorItem("b", map[string]any{"title": "Staged"}, false))

	p.Name = "Renamed copy"
	renamed, err := db.Runs.ApplyDefinition(ctx, run.ID, p, "renamed")
	if err != nil || renamed.Mode != model.ModeIncremental || renamed.Pages != 1 || string(renamed.Cursor) != string(run.Cursor) ||
		renamed.ProviderName != p.Name || renamed.Revision != "renamed" || renamed.Config.RequestTimeout != model.DefaultRequestTimeout {
		t.Fatalf("a new name changed the progress of the sync: %+v %v", renamed, err)
	}

	p.URL = "https://another.example/api/catalogs/friend"
	moved, err := db.Runs.ApplyDefinition(ctx, run.ID, p, "moved")
	var state model.CatalogCursor
	if err != nil || json.Unmarshal(moved.Cursor, &state) != nil {
		t.Fatalf("apply another address: %+v %v", moved, err)
	}
	if moved.Mode != model.ModeFull || !moved.InitialFull || moved.Pages != 0 || moved.Records != 0 || moved.DistinctRecords != 0 ||
		state.Checkpoint != "" || state.Cursor != "" || state.BaseCheckpoint != "baseline" {
		t.Fatalf("another address kept the progress of the former one: %+v %+v", moved, state)
	}
	if stored, err := db.Runs.GetRun(ctx, run.ID); err != nil || stored.HasPreparedData {
		t.Fatalf("staged records of the former address remained: %+v %v", stored, err)
	}
	moved = mirrorPage(t, ctx, db, moved, "full", "moved", true, mirrorItem("c", map[string]any{"title": "Moved"}, false))
	mirrorFinish(t, ctx, db, moved, model.StatusSucceeded)
	mirrorCheckpoint(t, ctx, db, p, "moved")
	if rows := mirrorRows(t, ctx, db, p.ID); len(rows) != 1 || rows[mirrorItem("c", nil, false).SourceID].Fields["title"] != "Moved" {
		t.Fatalf("published records of the former address: %+v", rows)
	}
	if _, err := db.Runs.ApplyDefinition(ctx, run.ID, p, "late"); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("changed a finished run: %v", err)
	}
}

func TestStartingOverForgetsTheCoverageOfTheFormerSettings(t *testing.T) {
	ctx, _, db := scheduleDatabase(t)
	provider := model.Provider{ID: "coverage-source", Name: "Coverage source", Adapter: "json", URL: "https://archive.example/first"}
	run := mirrorClaim(t, ctx, db, provider, model.ModeFull)
	page := func(run model.Run, total int) model.Run {
		t.Helper()
		saved, err := db.SavePage(ctx, run, model.Page{Next: json.RawMessage(`{"page":2}`),
			Metadata: map[string]any{"traversal_phase": "options_list", "fingerprint_scope": "listing", "total": total},
			Items:    []model.Record{{SourceID: "one", Fields: map[string]any{"title": "One"}, CoverageScopes: []string{"scope"}}}}, "listing")
		if err != nil {
			t.Fatal(err)
		}
		return saved
	}
	run = page(run, 7)
	provider.URL = "https://archive.example/second"
	run, err := db.Runs.ApplyDefinition(ctx, run.ID, provider, "moved")
	if err != nil || len(run.Cursor) != 0 {
		t.Fatalf("start over: %+v %v", run, err)
	}
	// The same response identity is new again, and only its own total counts.
	page(run, 1)
	if complete, err := db.Runs.FilterComplete(ctx, run.ID, "scope", []string{"listing"}); err != nil || !complete {
		t.Fatalf("former settings changed the coverage: %t %v", complete, err)
	}
	if counts, err := db.Runs.ScopeCounts(ctx, run.ID); err != nil || counts["scope"] != 1 {
		t.Fatalf("scope counts: %v %v", counts, err)
	}
}
