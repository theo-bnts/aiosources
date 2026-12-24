package jobs

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/connectors"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/providers"
	"github.com/theo-bnts/aiosources/internal/scheduling"
)

func TestRemoteCatalogExhaustedReadsKeepTheCommittedCheckpoint(t *testing.T) {
	for _, scenario := range []string{"scheduled", "manual", "retries disabled", "operator hold", "newer sync"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, _, db := schedulerDatabase(t)
			p := model.Provider{ID: "mirror", Enabled: true, Adapter: "json", URL: "https://catalog.example/peer",
				HTTP: model.HTTPConfig{Catalog: true}, CatalogSync: &model.CatalogSync{Enabled: true, IntervalMinutes: 1}}
			sources := scheduling.Sources(map[string]model.ProviderDocument{p.ID: {Provider: p, Revision: "saved"}})
			start := time.Now().UTC()
			if _, err := db.Runs.ReconcileSchedules(ctx, sources, start); err != nil {
				t.Fatal(err)
			}
			if scenario == "retries disabled" {
				settings, err := db.Runtime.RuntimeSection(ctx, "source_retries")
				if err != nil {
					t.Fatal(err)
				}
				settings.Values["retries"] = 0
				if err := db.Runtime.UpdateRuntimeSection(ctx, "source_retries", settings); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "manual" {
				if _, err := db.Runs.EnqueueRun(ctx, model.Run{ProviderID: p.ID, Config: p, Mode: model.ModeIncremental, Revision: "saved"}); err != nil {
					t.Fatal(err)
				}
			} else if _, _, err := db.Runs.AttemptSchedule(ctx, sources[0], start.Add(time.Minute), nil); err != nil {
				t.Fatal(err)
			}
			run, err := db.ClaimNext(ctx)
			if err != nil || run == nil || !run.InitialFull {
				t.Fatalf("claim initial sync: %+v %v", run, err)
			}
			origin := model.CatalogOrigin{InstanceID: "publisher", ProviderID: "original", SourceID: "1"}
			item := model.Record{SourceID: model.CatalogItemID(origin), Origin: &origin, Fields: map[string]any{"title": "first"}}
			next, _ := json.Marshal(model.CatalogCursor{Version: 1, Mode: "full", InstanceID: "publisher", Cursor: "second"})
			saved, err := db.SavePage(ctx, *run, model.Page{Next: next, Items: []model.Record{item}, ResetStaging: true, RequireUniqueIDs: true}, "first")
			if err != nil {
				t.Fatal(err)
			}
			registry, err := providers.New(t.TempDir(), connectors.Validate)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = registry.Close() })
			a := collectionAttempt{m: New(db, registry, nil, 1), run: saved, policy: saved.EffectivePolicy()}
			until := time.Now().UTC().Add(2 * time.Second)
			err = a.onTransientFailure(ctx, connectors.Response{ReadFailure: "timeout"}, until, a.policy.SourceRetries.Retries+1, false)
			status, message, reason := stopReason(ctx, err)
			finished, err := db.FinishRun(ctx, saved.ID, status, message, reason)
			if err != nil || !strings.Contains(finished.Error, "timed out") || !bytes.Equal(finished.Cursor, saved.Cursor) || finished.Pages != 1 || finished.Errors != 1 {
				t.Fatalf("lost checkpoint or diagnosis: %+v %v", finished, err)
			}
			if scenario == "manual" || scenario == "retries disabled" {
				if finished.Status != model.StatusFailed || finished.PauseReason != "" {
					t.Fatalf("manual recovery unexpectedly scheduled: %+v", finished)
				}
				return
			}
			if finished.Status != model.StatusPaused || finished.PauseReason != model.PauseBudget {
				t.Fatalf("missing budget pause: %+v", finished)
			}
			switch scenario {
			case "operator hold":
				if _, err := db.Runs.RequestPause(ctx, saved.ID); err != nil {
					t.Fatal(err)
				}
			case "newer sync":
				if _, err := db.Runs.CreateRun(ctx, model.Run{ProviderID: p.ID, Config: p, Mode: model.ModeFull}); err != nil {
					t.Fatal(err)
				}
				newer, err := db.ClaimNext(ctx)
				if err != nil || newer == nil {
					t.Fatal("manual replacement not claimed", err)
				}
				done, _ := json.Marshal(model.CatalogCursor{Version: 1, Mode: "full", InstanceID: "publisher", Checkpoint: "new", Done: true})
				if _, err := db.SavePage(ctx, *newer, model.Page{Next: done, Items: []model.Record{item}, ResetStaging: true, Done: true}, "first"); err != nil {
					t.Fatal(err)
				}
				if published, err := db.FinishRun(ctx, newer.ID, model.StatusSucceeded, "", ""); err != nil || published.Status != model.StatusSucceeded {
					t.Fatal("manual replacement did not publish", err)
				}
			}
			_, queued, err := db.Runs.AttemptSchedule(ctx, sources[0], start.Add(2*time.Minute), nil)
			if err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "operator hold":
				if queued != nil {
					t.Fatal("automatic sync bypassed manual hold")
				}
			case "newer sync":
				if queued == nil || queued.ID == saved.ID || queued.Mode != model.ModeIncremental {
					t.Fatal("automatic sync did not use the newer published baseline")
				}
			default:
				if queued == nil || queued.ID != saved.ID || !bytes.Equal(queued.Cursor, saved.Cursor) || queued.Pages != 1 {
					t.Fatal("next scheduled sync did not reuse the committed page")
				}
				if got, err := db.Runs.RunRetryAt(ctx, queued.ID); err != nil || !got.Equal(until) {
					t.Fatal("scheduled continuation lost the cooldown", got, err)
				}
			}
		})
	}
}
