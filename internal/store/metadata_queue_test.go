package store

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/scheduling"
)

// metadataWaiting lists the torrents of a source that wait for their details,
// in the order the source is asked for them.
func metadataWaiting(t *testing.T, ctx context.Context, db *Store, providerID string) []string {
	t.Helper()
	var ids []string
	if err := db.pool.QueryRow(ctx, `SELECT COALESCE(array_agg(source_id ORDER BY attempts,published_at DESC,source_id),'{}') FROM aiosources.metadata_queue WHERE provider_id=$1`, providerID).Scan(&ids); err != nil {
		t.Fatal(err)
	}
	next, err := db.Runs.NextMetadata(ctx, providerID)
	if err != nil || (next == nil) != (len(ids) == 0) || (next != nil && next.SourceID != ids[0]) {
		t.Fatalf("next torrent is not the head of the list: %+v %v %v", next, ids, err)
	}
	return ids
}

func metadataRuns(t *testing.T, ctx context.Context, db *Store, providerID string) []model.Run {
	t.Helper()
	list, err := db.Runs.ListRuns(ctx, model.ListOptions{ProviderID: providerID, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	var runs []model.Run
	for _, run := range list.Items {
		if run.Mode == model.ModeMetadata {
			runs = append(runs, run)
		}
	}
	return runs
}

func claimRun(t *testing.T, ctx context.Context, db *Store, mode model.RunMode) model.Run {
	t.Helper()
	run, err := db.ClaimNext(ctx)
	if err != nil || run == nil || run.Mode != mode {
		t.Fatalf("claim %s: %+v %v", mode, run, err)
	}
	return *run
}

// saveImport publishes a complete listing and ends its run.
func saveImport(t *testing.T, ctx context.Context, db *Store, run model.Run, ids ...string) model.Run {
	t.Helper()
	records := make([]model.Record, len(ids))
	for index, id := range ids {
		records[index] = coverageRecord(id)
	}
	saved, err := db.SavePage(ctx, run, model.Page{Items: records, Done: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	return mirrorFinish(t, ctx, db, saved, model.StatusSucceeded)
}

func detailPage(id string) model.Page {
	detail := coverageRecord(id)
	detail.Fields["external_ids"], detail.Fields["metadata"] = []any{}, false
	return model.Page{Items: []model.Record{detail}, Metadata: map[string]any{"requested_id": id, "auxiliary_response": true}, Next: json.RawMessage(`{"metadata_version":1,"after":"` + id + `"}`)}
}

func metadataSchedule(t *testing.T, provider model.Provider, revision string) scheduling.Source {
	t.Helper()
	plan, err := scheduling.Parse(provider.Schedule)
	if err != nil {
		t.Fatal(err)
	}
	return scheduling.Source{ID: provider.ID, Revision: revision, Provider: provider, Valid: true, Plan: plan}
}

func TestImportQueuesDetailsOfNewAcceptedTorrentsOnly(t *testing.T) {
	ctx, endpoint, db := activityDatabase(t)
	provider := metadataSource("metadata-scope")
	seed := mirrorClaim(t, ctx, db, provider, model.ModeIncremental)
	saveImport(t, ctx, db, seed, "10-old", "11-replaced-hash")
	provider.Traversal.MetadataAfterIncremental = true
	policy := model.CollectionPolicy{MaxQuotaRetries: 4, NoProgressAction: "warn", MaxDurationSeconds: 60}
	created, err := db.Runs.CreateRun(ctx, model.Run{ProviderID: provider.ID, ProviderName: "Frozen source name", Config: provider, Revision: "frozen", Mode: model.ModeIncremental, MaxPages: 7, Policy: &policy})
	if err != nil {
		t.Fatal(err)
	}
	parent := claimRun(t, ctx, db, model.ModeIncremental)
	if _, err := db.pool.Exec(ctx, "UPDATE aiosources.torrents SET first_seen_at=$2 WHERE provider_id=$1", provider.ID, parent.CreatedAt.Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	replaced, complete, partial := coverageRecord("11-replaced-hash"), coverageRecord("50-complete"), coverageRecord("30-partial")
	replaced.Fields["info_hash"] = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	complete.Fields["external_ids"], complete.Fields["metadata"] = []any{}, false
	partial.Fields["external_ids"] = []any{}
	dated := coverageRecord("40-published-first")
	dated.Fields["published_at"] = "2099-01-01T00:00:00Z"
	ignored, auxiliary := coverageRecord("60-ignored"), coverageRecord("70-auxiliary")
	ignored.Ignored, auxiliary.Auxiliary = true, true
	parent, err = db.SavePage(ctx, parent, model.Page{Items: []model.Record{
		coverageRecord("10-old"), replaced, coverageRecord("20-boundary"), partial, dated, complete, ignored, auxiliary,
	}, Done: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, "UPDATE aiosources.torrents SET first_seen_at=$2 WHERE provider_id=$1 AND source_id='20-boundary'", provider.ID, parent.CreatedAt); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"60-ignored", "70-auxiliary", "80-unaccepted"} {
		publishSharingRow(t, ctx, db, provider.ID, id, `{"info_hash":"0123456789012345678901234567890123456789"}`, nil)
	}
	parent = mirrorFinish(t, ctx, db, parent, model.StatusSucceeded)
	children := metadataRuns(t, ctx, db, provider.ID)
	if len(children) != 1 {
		t.Fatalf("successful import did not queue exactly one details run: %+v", children)
	}
	child := children[0]
	policy.MaxDurationSeconds = 0
	if parent.ID != created.ID || child.Status != model.StatusQueued || child.Trigger != parent.Trigger || child.Revision != parent.Revision ||
		child.ProviderName != parent.ProviderName || child.MaxPages != 0 || !reflect.DeepEqual(child.Config, parent.Config) || !reflect.DeepEqual(child.Policy, &policy) ||
		child.StartedAt != nil || child.FinishedAt != nil || child.Pages != 0 || child.Records != 0 || child.DistinctRecords != 0 || len(child.Cursor) != 0 || child.TraversalDone {
		t.Fatalf("details lost the import settings or inherited its budgets or progress: %+v", child)
	}
	want := []string{"40-published-first", "30-partial", "20-boundary"}
	if waiting := metadataWaiting(t, ctx, db, provider.ID); !reflect.DeepEqual(waiting, want) {
		t.Fatalf("list escaped the new accepted torrents or their order: %v", waiting)
	}
	var eventData []byte
	if err := db.pool.QueryRow(ctx, "SELECT data FROM aiosources.events WHERE run_id=$1 AND kind='metadata_queued'", parent.ID).Scan(&eventData); err != nil {
		t.Fatal(err)
	}
	var data map[string]any
	if err := json.Unmarshal(eventData, &data); err != nil || !reflect.DeepEqual(data, map[string]any{"metadata_run_id": child.ID}) {
		t.Fatalf("import event lacks a safe link to its details: %s %v", eventData, err)
	}
	db.Close()
	reopened, err := Open(ctx, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reopened.Close)
	if waiting := metadataWaiting(t, ctx, reopened, provider.ID); !reflect.DeepEqual(waiting, want) {
		t.Fatalf("restart changed the list: %v", waiting)
	}
	if claimed := claimRun(t, ctx, reopened, model.ModeMetadata); claimed.ID != child.ID {
		t.Fatalf("restart lost the queued details: %+v", claimed)
	}
	// Cancelling keeps the list for the next successful import.
	if _, err := reopened.Runs.RequestCancel(ctx, child.ID); err != nil {
		t.Fatal(err)
	}
	mirrorFinish(t, ctx, reopened, child, model.StatusCancelled)
	saveImport(t, ctx, reopened, mirrorClaim(t, ctx, reopened, provider, model.ModeIncremental))
	if runs := metadataRuns(t, ctx, reopened, provider.ID); len(runs) != 2 || !reflect.DeepEqual(metadataWaiting(t, ctx, reopened, provider.ID), want) {
		t.Fatalf("import without new torrents did not continue the list: %+v", runs)
	}
}

func TestImportQueuesDetailsOnlyAfterSuccessfulEligibleWork(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	cases := []struct {
		name    string
		mode    model.RunMode
		status  model.RunStatus
		control string
	}{
		{name: "opt-out"}, {name: "unsupported"}, {name: "no-records"}, {name: "old-only"}, {name: "full-old-only", mode: model.ModeFull}, {name: "complete-only"}, {name: "ignored-only"},
		{name: "preview", mode: model.ModePreview}, {name: "metadata", mode: model.ModeMetadata},
		{name: "budget-pause", status: model.StatusPaused}, {name: "failed", status: model.StatusFailed}, {name: "cancelled", status: model.StatusCancelled},
		{name: "pause-request", control: "pause"}, {name: "cancel-request", control: "cancel"}, {name: "unfinished"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			provider := metadataSource("details-" + tc.name)
			provider.Traversal.MetadataAfterIncremental = tc.name != "opt-out"
			if tc.name == "unsupported" {
				provider.Traversal.IDRecovery = nil
			}
			details := func() []model.Run {
				t.Helper()
				runs := metadataRuns(t, ctx, db, provider.ID)
				if tc.mode == model.ModeMetadata {
					runs = runs[1:]
				}
				return runs
			}
			mode := tc.mode
			if mode == "" {
				mode = model.ModeIncremental
			}
			if tc.name == "full-old-only" {
				seedProvider := provider
				seedTraversal := *provider.Traversal
				seedTraversal.MetadataAfterIncremental = false
				seedProvider.Traversal = &seedTraversal
				saveImport(t, ctx, db, mirrorClaim(t, ctx, db, seedProvider, model.ModeIncremental), "record")
				if _, err := db.pool.Exec(ctx, "UPDATE aiosources.torrents SET first_seen_at=NOW()-INTERVAL '1 hour' WHERE provider_id=$1", provider.ID); err != nil {
					t.Fatal(err)
				}
			}
			parent := mirrorClaim(t, ctx, db, provider, mode)
			record := coverageRecord("record")
			if tc.name == "complete-only" {
				record.Fields["external_ids"], record.Fields["metadata"] = []any{}, map[string]any{}
			}
			if tc.name == "ignored-only" {
				record.Ignored = true
			}
			items := []model.Record{record}
			if tc.name == "no-records" {
				items = nil
			}
			var err error
			parent, err = db.SavePage(ctx, parent, model.Page{Items: items, Done: tc.name != "unfinished"}, "")
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "old-only" {
				if _, err := db.pool.Exec(ctx, "UPDATE aiosources.torrents SET first_seen_at=$2 WHERE provider_id=$1", provider.ID, parent.CreatedAt.Add(-time.Second)); err != nil {
					t.Fatal(err)
				}
			}
			if tc.control == "pause" {
				if _, err := db.Runs.RequestPause(ctx, parent.ID); err != nil {
					t.Fatal(err)
				}
			} else if tc.control == "cancel" {
				if _, err := db.Runs.RequestCancel(ctx, parent.ID); err != nil {
					t.Fatal(err)
				}
			}
			status, reason := tc.status, model.PauseReason("")
			if status == "" {
				status = model.StatusSucceeded
			}
			if status == model.StatusPaused {
				reason = model.PauseBudget
			}
			finished, err := db.FinishRun(ctx, parent.ID, status, "", reason)
			if tc.name == "unfinished" {
				if !errors.Is(err, model.ErrConflict) {
					t.Fatalf("unfinished import accepted success: %+v %v", finished, err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if runs := details(); len(runs) != 0 || len(metadataWaiting(t, ctx, db, provider.ID)) != 0 {
				t.Fatalf("ineligible completion queued details: %+v", runs)
			}
			if tc.control == "pause" {
				if finished.Status != model.StatusPaused || finished.PauseReason != model.PauseManual {
					t.Fatalf("completion bypassed a pause request: %+v", finished)
				}
				if _, err := db.Runs.ResumeRun(ctx, parent.ID); err != nil {
					t.Fatal(err)
				}
				resumed := claimRun(t, ctx, db, model.ModeIncremental)
				mirrorFinish(t, ctx, db, resumed, model.StatusSucceeded)
				runs := details()
				if resumed.ID != parent.ID || len(runs) != 1 {
					t.Fatalf("explicit resume lost the details: %+v", runs)
				}
				if _, err := db.Runs.RequestCancel(ctx, runs[0].ID); err != nil {
					t.Fatal(err)
				}
			}
			if tc.control == "cancel" && finished.Status != model.StatusCancelled {
				t.Fatalf("completion bypassed a cancellation: %+v", finished)
			}
		})
	}
}

func TestImportAndItsDetailsCommitTogetherAndSurviveRestart(t *testing.T) {
	ctx, endpoint, db := activityDatabase(t)
	provider := metadataSource("metadata-recovery")
	provider.Traversal.MetadataAfterIncremental = true
	parent := mirrorClaim(t, ctx, db, provider, model.ModeIncremental)
	parent, err := db.SavePage(ctx, parent, model.Page{Items: []model.Record{coverageRecord("new")}, Done: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	// Fail after the details are queued. Neither success nor the details may
	// survive independently of the lifecycle event that links them.
	if _, err := db.pool.Exec(ctx, `CREATE FUNCTION aiosources.reject_metadata_event() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN IF NEW.kind='metadata_queued' THEN RAISE EXCEPTION 'synthetic details persistence failure'; END IF; RETURN NEW; END; $$;
CREATE TRIGGER reject_metadata_event BEFORE INSERT ON aiosources.events
FOR EACH ROW EXECUTE FUNCTION aiosources.reject_metadata_event()`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.FinishRun(ctx, parent.ID, model.StatusSucceeded, "", ""); err == nil {
		t.Fatal("details event failure did not roll back completion")
	}
	stored, err := db.Runs.GetRun(ctx, parent.ID)
	if err != nil || stored.Status != model.StatusRunning || !stored.TraversalDone || len(metadataRuns(t, ctx, db, provider.ID)) != 0 || len(metadataWaiting(t, ctx, db, provider.ID)) != 0 {
		t.Fatalf("failed completion left partial details: %+v %v", stored, err)
	}
	if _, err := db.pool.Exec(ctx, "DROP TRIGGER reject_metadata_event ON aiosources.events"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	reopened, err := Open(ctx, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reopened.Close)
	if err := reopened.Runs.RecoverInterrupted(ctx, map[string]bool{provider.ID: true}); err != nil {
		t.Fatal(err)
	}
	claimed := claimRun(t, ctx, reopened, model.ModeIncremental)
	if claimed.ID != parent.ID || !claimed.TraversalDone {
		t.Fatalf("recovery lost the completed checkpoint: %+v", claimed)
	}
	mirrorFinish(t, ctx, reopened, claimed, model.StatusSucceeded)
	if _, err := reopened.FinishRun(ctx, parent.ID, model.StatusSucceeded, "", ""); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("completed import was finalized again: %v", err)
	}
	child := claimRun(t, ctx, reopened, model.ModeMetadata)
	reopened.Close()
	restarted, err := Open(ctx, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restarted.Close)
	if err := restarted.Runs.RecoverInterrupted(ctx, map[string]bool{provider.ID: true}); err != nil {
		t.Fatal(err)
	}
	if resumed := claimRun(t, ctx, restarted, model.ModeMetadata); resumed.ID != child.ID {
		t.Fatalf("restart lost the interrupted details: %+v", resumed)
	}
	child, err = restarted.SavePage(ctx, child, detailPage("new"), "")
	if err != nil {
		t.Fatal(err)
	}
	mirrorFinish(t, ctx, restarted, child, model.StatusSucceeded)
	if runs := metadataRuns(t, ctx, restarted, provider.ID); len(runs) != 1 || len(metadataWaiting(t, ctx, restarted, provider.ID)) != 0 {
		t.Fatalf("recovery or finished details duplicated automatic work: %+v", runs)
	}
	var events int
	if err := restarted.pool.QueryRow(ctx, "SELECT count(*) FROM aiosources.events WHERE run_id=$1 AND kind='metadata_queued'", parent.ID).Scan(&events); err != nil || events != 1 {
		t.Fatalf("successful completion did not have exactly one durable event: %d %v", events, err)
	}
}

func TestDetailsGiveWayToScheduledImportsAndFollowEditedSettings(t *testing.T) {
	ctx, _, db := scheduleDatabase(t)
	provider := metadataSource("metadata-schedule")
	provider.Enabled = true
	provider.Schedule = model.Schedule{Every: "1m", FullEvery: "3m", MaxPages: 1}
	provider.Traversal.MetadataAfterIncremental = true
	source := metadataSchedule(t, provider, "original")
	seedCollectionBaseline(t, ctx, db, provider)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := db.Runs.ReconcileSchedules(ctx, []scheduling.Source{source}, start); err != nil {
		t.Fatal(err)
	}
	tick := func(minute int, mode model.RunMode) model.Run {
		t.Helper()
		clock, queued, err := db.Runs.AttemptSchedule(ctx, source, start.Add(time.Duration(minute)*time.Minute), nil)
		if err != nil || queued == nil || queued.Mode != mode || clock.LastError != "" {
			t.Fatalf("details held the import schedule: %+v %+v %v", clock, queued, err)
		}
		return *queued
	}
	first := tick(1, model.ModeIncremental)
	if yields, err := db.Runs.MetadataYields(ctx, provider.ID); err != nil || !yields {
		t.Fatalf("details ignored a queued import of their source: %t %v", yields, err)
	}
	saveImport(t, ctx, db, claimRun(t, ctx, db, model.ModeIncremental), "10", "20")
	details := claimRun(t, ctx, db, model.ModeMetadata)
	if yields, err := db.Runs.MetadataYields(ctx, provider.ID); err != nil || yields || details.Trigger != model.TriggerScheduled {
		t.Fatalf("details gave way to nothing: %+v %t %v", details, yields, err)
	}
	details, err := db.SavePage(ctx, details, detailPage("10"), "")
	if err != nil {
		t.Fatal(err)
	}
	// The next import waits while the details finish their request.
	second := tick(2, model.ModeIncremental)
	if yields, err := db.Runs.MetadataYields(ctx, provider.ID); err != nil || !yields {
		t.Fatalf("running details ignored the due import: %t %v", yields, err)
	}
	if claimed, err := db.ClaimNext(ctx); err != nil || claimed != nil {
		t.Fatalf("one source ran twice at once: %+v %v", claimed, err)
	}
	details = mirrorFinish(t, ctx, db, details, model.StatusQueued)
	if details.FinishedAt != nil || details.Error != "" || details.Pages != 1 {
		t.Fatalf("details lost their progress when they gave way: %+v", details)
	}
	claimed := claimRun(t, ctx, db, model.ModeIncremental)
	if claimed.ID != second.ID || claimed.ID == first.ID {
		t.Fatalf("details restarted before the due import: %+v", claimed)
	}
	if other, err := db.ClaimNext(ctx); err != nil || other != nil {
		t.Fatalf("details ran during the import of their source: %+v %v", other, err)
	}
	saveImport(t, ctx, db, claimed, "10", "20", "30")
	next := claimRun(t, ctx, db, model.ModeMetadata)
	replaced, err := db.Runs.GetRun(ctx, details.ID)
	if err != nil || replaced.Status != model.StatusSucceeded || replaced.FinishedAt == nil || next.ID == details.ID {
		t.Fatalf("import did not close the details it replaced: %+v %v", replaced, err)
	}
	if waiting := metadataWaiting(t, ctx, db, provider.ID); !reflect.DeepEqual(waiting, []string{"30", "20"}) {
		t.Fatalf("new torrents did not come before the earlier ones: %v", waiting)
	}
	mirrorFinish(t, ctx, db, next, model.StatusQueued)

	// Edited settings apply from the next import without holding anything.
	source.Revision = "edited"
	if _, err := db.Runs.ReconcileSchedules(ctx, []scheduling.Source{source}, start.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	tick(3, model.ModeIncremental)
	saveImport(t, ctx, db, claimRun(t, ctx, db, model.ModeIncremental), "10", "20", "30")
	if edited := claimRun(t, ctx, db, model.ModeMetadata); edited.Revision != "edited" || !reflect.DeepEqual(metadataWaiting(t, ctx, db, provider.ID), []string{"30", "20"}) {
		t.Fatalf("details kept the settings before the edit or lost their list: %+v", edited)
	}
}

func TestExplicitFullQueuesDetailsOnlyForNewTorrents(t *testing.T) {
	ctx, _, db := scheduleDatabase(t)
	provider := metadataSource("explicit-full-details")
	provider.Traversal.MetadataAfterIncremental = true
	for _, tc := range []struct{ published, want []string }{
		{published: []string{"10-initial", "20-initial"}, want: []string{"10-initial", "20-initial"}},
		// A torrent that stayed incomplete is not asked again by later imports.
		{published: []string{"10-initial", "20-initial", "30-new"}, want: []string{"30-new"}},
	} {
		queued, err := db.Runs.EnqueueRun(ctx, model.Run{ProviderID: provider.ID, Config: provider, Mode: model.ModeFull, MaxPages: 3})
		if err != nil || queued.InitialFull {
			t.Fatalf("enqueue explicit Full: %+v %v", queued, err)
		}
		saveImport(t, ctx, db, claimRun(t, ctx, db, model.ModeFull), tc.published...)
		details := claimRun(t, ctx, db, model.ModeMetadata)
		if waiting := metadataWaiting(t, ctx, db, provider.ID); !reflect.DeepEqual(waiting, tc.want) {
			t.Fatalf("explicit Full listed %v, want %v", waiting, tc.want)
		}
		for _, id := range tc.want {
			page := detailPage(id)
			page.Items, page.Metadata["detail_skip_reason"] = nil, "unavailable"
			if details, err = db.SavePage(ctx, details, page, ""); err != nil {
				t.Fatal(err)
			}
		}
		mirrorFinish(t, ctx, db, details, model.StatusSucceeded)
		if _, err := db.pool.Exec(ctx, "UPDATE aiosources.torrents SET first_seen_at=NOW()-INTERVAL '1 hour' WHERE provider_id=$1", provider.ID); err != nil {
			t.Fatal(err)
		}
	}
	if waiting := metadataWaiting(t, ctx, db, provider.ID); len(waiting) != 0 {
		t.Fatalf("handled torrents stayed in the list: %v", waiting)
	}
}

func TestDeferredDetailWaitsBehindTheOthersForItsDelay(t *testing.T) {
	ctx, _, db := scheduleDatabase(t)
	provider := metadataSource("metadata-deferred")
	provider.Schedule = model.Schedule{Every: "1m", RetryFailed: true}
	provider.Traversal.MetadataAfterIncremental = true
	saveImport(t, ctx, db, mirrorClaim(t, ctx, db, provider, model.ModeIncremental), "10", "20")
	next := func(want string, attempts int) {
		t.Helper()
		candidate, err := db.Runs.NextMetadata(ctx, provider.ID)
		if err != nil || (candidate == nil) != (want == "") || (candidate != nil && (candidate.SourceID != want || candidate.Attempts != attempts)) {
			t.Fatalf("next detail: %+v %v, want %q after %d attempts", candidate, err, want, attempts)
		}
	}
	deferDetail := func(id string, delay time.Duration) {
		t.Helper()
		if err := db.Runs.DeferMetadata(ctx, provider.ID, id, delay); err != nil {
			t.Fatal(err)
		}
	}
	next("10", 0)
	deferDetail("10", 0)
	next("20", 0)
	deferDetail("20", 0)
	next("10", 1)
	deferDetail("10", time.Hour)
	next("20", 1)
	deferDetail("20", time.Hour)
	next("", 0)
	if pending, err := db.Runs.PendingMetadata(ctx, []string{provider.ID}); err != nil || pending[provider.ID] != 2 {
		t.Fatalf("deferred details left the list: %v %v", pending, err)
	}
	// Failed details are not retried as a failed import would be.
	if failed, err := db.FinishRun(ctx, claimRun(t, ctx, db, model.ModeMetadata).ID, model.StatusFailed, "synthetic failure", ""); err != nil || failed.RetryFailed {
		t.Fatalf("finish failed details: %+v %v", failed, err)
	}
	saveImport(t, ctx, db, mirrorClaim(t, ctx, db, provider, model.ModeIncremental), "10", "20")
	if run, err := db.ClaimNext(ctx); err != nil || run != nil {
		t.Fatalf("details that must wait started a run: %+v %v", run, err)
	}
	saveImport(t, ctx, db, mirrorClaim(t, ctx, db, provider, model.ModeIncremental), "30")
	next("30", 0)
	if _, err := db.FinishRun(ctx, claimRun(t, ctx, db, model.ModeMetadata).ID, model.StatusSucceeded, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := db.FinishRun(ctx, mirrorClaim(t, ctx, db, provider, model.ModeIncremental).ID, model.StatusQueued, "", ""); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("an import went back to the queue: %v", err)
	}
}

func TestDetailsOnlyUseTheSlotsImportsLeave(t *testing.T) {
	ctx, _, db := scheduleDatabase(t)
	provider := metadataSource("metadata-slots")
	provider.Traversal.MetadataAfterIncremental = true
	saveImport(t, ctx, db, mirrorClaim(t, ctx, db, provider, model.ModeIncremental), "10")
	if claimed, err := db.ClaimNextImport(ctx); err != nil || claimed != nil {
		t.Fatalf("held details were claimed: %+v %v", claimed, err)
	}
	other := model.Provider{ID: "other-source", Adapter: "http_json"}
	if _, err := db.Runs.CreateRun(ctx, model.Run{ProviderID: other.ID, Config: other, Mode: model.ModeIncremental}); err != nil {
		t.Fatal(err)
	}
	if first := claimRun(t, ctx, db, model.ModeIncremental); first.ProviderID != other.ID {
		t.Fatalf("details came before a waiting import: %+v", first)
	}
	claimRun(t, ctx, db, model.ModeMetadata)
	third := model.Provider{ID: "third-source", Adapter: "http_json"}
	if _, err := db.Runs.CreateRun(ctx, model.Run{ProviderID: third.ID, Config: third, Mode: model.ModeIncremental}); err != nil {
		t.Fatal(err)
	}
	for workers, want := range map[int]bool{2: true, 3: false} {
		overview, err := db.Runs.CollectionSettings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		overview.Workers = workers
		if err := db.Runs.UpdateCollectionSettings(ctx, overview); err != nil {
			t.Fatal(err)
		}
		if yields, err := db.Runs.MetadataYields(ctx, provider.ID); err != nil || yields != want {
			t.Fatalf("details yield to another source with %d slots: %t %v", workers, yields, err)
		}
	}
}

func TestHeldDetailsNeverHoldImports(t *testing.T) {
	ctx, _, db := scheduleDatabase(t)
	provider := metadataSource("metadata-held")
	provider.Enabled = true
	provider.Schedule = model.Schedule{Every: "1m"}
	provider.Traversal.MetadataAfterIncremental = true
	source := metadataSchedule(t, provider, "original")
	seedCollectionBaseline(t, ctx, db, provider)
	saveImport(t, ctx, db, mirrorClaim(t, ctx, db, provider, model.ModeIncremental), "10")
	details := claimRun(t, ctx, db, model.ModeMetadata)
	if _, err := db.Runs.RequestPause(ctx, details.ID); err != nil {
		t.Fatal(err)
	}
	details = mirrorFinish(t, ctx, db, details, model.StatusQueued)
	if details.Status != model.StatusPaused || details.PauseReason != model.PauseManual {
		t.Fatalf("details ignored a pause request: %+v", details)
	}
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := db.Runs.ReconcileSchedules(ctx, []scheduling.Source{source}, start); err != nil {
		t.Fatal(err)
	}
	if _, queued, err := db.Runs.AttemptSchedule(ctx, source, start.Add(time.Minute), nil); err != nil || queued == nil || queued.Mode != model.ModeIncremental {
		t.Fatalf("held details held the schedule: %+v %v", queued, err)
	}
	saveImport(t, ctx, db, claimRun(t, ctx, db, model.ModeIncremental), "10", "20")
	if claimed, err := db.ClaimNext(ctx); err != nil || claimed != nil {
		t.Fatalf("an import bypassed the hold on details: %+v %v", claimed, err)
	}
	if _, err := db.Runs.ResumeRun(ctx, details.ID); err != nil {
		t.Fatal(err)
	}
	if resumed := claimRun(t, ctx, db, model.ModeMetadata); resumed.ID != details.ID || !reflect.DeepEqual(metadataWaiting(t, ctx, db, provider.ID), []string{"20", "10"}) {
		t.Fatalf("resumed details missed the torrents found meanwhile: %+v", resumed)
	}
}

func TestInterruptedImportResumesBeforeItsDetails(t *testing.T) {
	ctx, _, db := scheduleDatabase(t)
	provider := metadataSource("metadata-interrupted")
	provider.Traversal.MetadataAfterIncremental = true
	saveImport(t, ctx, db, mirrorClaim(t, ctx, db, provider, model.ModeIncremental), "10")
	mirrorFinish(t, ctx, db, claimRun(t, ctx, db, model.ModeMetadata), model.StatusQueued)
	run := mirrorClaim(t, ctx, db, provider, model.ModeIncremental)
	if _, err := db.FinishRun(ctx, run.ID, model.StatusPaused, "synthetic interruption", model.PauseInterrupted); err != nil {
		t.Fatal(err)
	}
	if claimed, err := db.ClaimNext(ctx); err != nil || claimed != nil {
		t.Fatalf("details took the place of an import that recovers: %+v %v", claimed, err)
	}
	if err := db.Runs.RecoverInterrupted(ctx, map[string]bool{provider.ID: true}); err != nil {
		t.Fatal(err)
	}
	if resumed := claimRun(t, ctx, db, model.ModeIncremental); resumed.ID != run.ID {
		t.Fatalf("recovery replaced the interrupted import: %+v", resumed)
	}
}

func TestScheduledDetailsFinishTheListBeforeFillingItAgain(t *testing.T) {
	ctx, _, db := scheduleDatabase(t)
	provider := metadataSource("metadata-only-schedule")
	provider.Enabled = true
	provider.Schedule = model.Schedule{Every: "1m", Mode: model.ModeMetadata, MaxPages: 1}
	saveImport(t, ctx, db, mirrorClaim(t, ctx, db, provider, model.ModeIncremental), "10", "20", "30")
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	minute := 0
	tick := func(want ...string) {
		t.Helper()
		minute++
		source := metadataSchedule(t, provider, "original")
		if _, err := db.Runs.ReconcileSchedules(ctx, []scheduling.Source{source}, start); err != nil {
			t.Fatal(err)
		}
		if _, queued, err := db.Runs.AttemptSchedule(ctx, source, start.Add(time.Duration(minute)*time.Minute), nil); err != nil || queued == nil || queued.Mode != model.ModeMetadata {
			t.Fatalf("queue scheduled details: %+v %v", queued, err)
		}
		if waiting := metadataWaiting(t, ctx, db, provider.ID); !reflect.DeepEqual(waiting, want) {
			t.Fatalf("tick %d started with %v, want %v", minute, waiting, want)
		}
		run := claimRun(t, ctx, db, model.ModeMetadata)
		page := detailPage(want[0])
		page.Items, page.Metadata["detail_skip_reason"] = nil, "unavailable"
		if _, err := db.SavePage(ctx, run, page, ""); err != nil {
			t.Fatal(err)
		}
		finished, err := db.FinishRun(ctx, run.ID, model.StatusPaused, "budget", model.PauseBudget)
		if err != nil || finished.Status != model.StatusSucceeded || finished.PauseReason != "" || finished.Error != "" {
			t.Fatalf("a spent budget left the details paused: %+v %v", finished, err)
		}
	}
	tick("10", "20", "30")
	tick("20", "30")
	tick("30")
	tick("10", "20", "30")
	// Details that failed do not keep the others from coming back.
	for _, id := range []string{"20", "30"} {
		if err := db.Runs.DeferMetadata(ctx, provider.ID, id, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	tick("10", "20", "30")
	pending, err := db.Runs.PendingMetadata(ctx, []string{provider.ID, "other-source"})
	if err != nil || !reflect.DeepEqual(pending, map[string]int64{provider.ID: 2}) {
		t.Fatalf("pending details: %v %v", pending, err)
	}
	// Other filters start the list again.
	provider.Schedule.MetadataFilters = &model.MetadataFilters{IdentificationStatuses: []string{"pending"}}
	if _, err := db.pool.Exec(ctx, `DELETE FROM aiosources.aio_match_queue WHERE source_id<>'10'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,revision,status,reason)
SELECT provider_id,source_id,fields_fingerprint,0,'unmatched','fixture' FROM aiosources.torrents WHERE source_id<>'10'`); err != nil {
		t.Fatal(err)
	}
	tick("10")
}

func TestQueuedDetailsLeaveWithTheirSource(t *testing.T) {
	ctx, _, db := scheduleDatabase(t)
	provider := metadataSource("metadata-deleted")
	provider.Traversal.MetadataAfterIncremental = true
	saveImport(t, ctx, db, mirrorClaim(t, ctx, db, provider, model.ModeIncremental), "10")
	details := claimRun(t, ctx, db, model.ModeMetadata)
	remove := func() error { return nil }
	if err := db.DeleteSourceData(ctx, provider.ID, remove); !errors.Is(err, model.ErrBusy) {
		t.Fatalf("deletion ignored a request in flight: %v", err)
	}
	mirrorFinish(t, ctx, db, details, model.StatusQueued)
	if err := db.DeleteSourceData(ctx, provider.ID, remove); err != nil {
		t.Fatal(err)
	}
	if runs := metadataRuns(t, ctx, db, provider.ID); len(runs) != 0 || len(metadataWaiting(t, ctx, db, provider.ID)) != 0 {
		t.Fatalf("deletion left details behind: %+v", runs)
	}
}

func TestReleasedFollowupsMoveToTheListOfTheirSource(t *testing.T) {
	ctx, db := releasedDatabase(t, 112)
	if err := db.migrateThrough(ctx, 144); err != nil {
		t.Fatal(err)
	}
	config := `{"id":"source","adapter":"http_json","traversal":{"enrich_fields":["external_ids"],"metadata_after_incremental":true}}`
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.runs(id,provider_id,provider_name,mode,status,max_pages,revision,config,trigger,created_at) VALUES
('import-1','source','Source','incremental','succeeded',0,'r','`+config+`','scheduled','2026-01-01'),
('import-2','source','Source','incremental','succeeded',0,'r','`+config+`','scheduled','2026-01-02'),
('import-3','source','Source','incremental','succeeded',0,'r','`+config+`','scheduled','2026-01-03')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.runs(id,provider_id,provider_name,mode,status,pause_reason,max_pages,revision,config,trigger,cursor,metadata_parent_run_id,finished_at) VALUES
('budget','source','Source','metadata','paused','budget',500,'r','`+config+`','scheduled','{"metadata_version":1,"after":"10"}','import-1',now()),
('queued','source','Source','metadata','queued','',500,'r','`+config+`','scheduled',NULL,'import-2',NULL),
('cancelled','source','Source','metadata','cancelled','',500,'r','`+config+`','scheduled',NULL,'import-3',now()),
('alone','source','Source','metadata','paused','budget',500,'r','`+config+`','scheduled','{"metadata_version":1,"after":"10"}',NULL,now())`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields,first_seen_at,last_seen_at)
SELECT 'source',id,fields::jsonb,seen::timestamptz,now() FROM (VALUES
('10','{"title":"Handled"}','2026-01-01'),
('20','{"title":"Waiting"}','2026-01-01'),
('21','{"title":"Complete","external_ids":[]}','2026-01-01'),
('30','{"title":"Known before","external_ids":null}','2025-12-31'),
('40','{"title":"Newer"}','2026-01-02'),
('50','{"title":"Cancelled"}','2026-01-03')) AS item(id,fields,seen)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.run_record_identities(run_id,source_id) VALUES
('import-1','10'),('import-1','20'),('import-1','21'),('import-1','30'),('import-2','40'),('import-3','50')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if waiting := metadataWaiting(t, ctx, db, "source"); !reflect.DeepEqual(waiting, []string{"40", "20"}) {
		t.Fatalf("migration lost waiting details or repeats handled ones: %v", waiting)
	}
	want := map[string]model.RunStatus{"budget": model.StatusSucceeded, "queued": model.StatusSucceeded, "cancelled": model.StatusCancelled, "alone": model.StatusPaused}
	for _, run := range metadataRuns(t, ctx, db, "source") {
		if run.Status != want[run.ID] || (run.Status == model.StatusSucceeded && (run.PauseReason != "" || run.FinishedAt == nil)) {
			t.Fatalf("migration left %s in %+v", run.ID, run)
		}
	}
	var events int
	if err := db.pool.QueryRow(ctx, `SELECT count(*) FROM aiosources.events WHERE run_id IN ('budget','queued') AND kind='succeeded'`).Scan(&events); err != nil || events != 2 {
		t.Fatalf("migration did not explain the moved details: %d %v", events, err)
	}
}
