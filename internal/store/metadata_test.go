package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/scheduling"
)

func metadataSource(id string) model.Provider {
	return model.Provider{ID: id, Adapter: "http_json",
		Mapping: model.Mapping{ID: "id", Fields: map[string]string{"title": "title", "info_hash": "infoHash", "language": "language"}},
		Traversal: &model.JSONTraversal{EnrichFields: []string{"external_ids", "metadata"}, IDRecovery: &model.JSONIDRecovery{
			Mapping: model.Mapping{ID: "id", Fields: map[string]string{
				"title": "title", "info_hash": "infoHash", "external_ids": "externalIds", "metadata": "metadata", "description": "description",
			}},
		}},
	}
}

func TestMetadataCandidatesUsePublishedNativeKeysetAndCreationBoundary(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	provider := metadataSource("metadata-candidates")
	// Legacy definitions may still request counters: known durable metadata
	// must not become a permanent candidate merely because counters are retired.
	provider.Traversal.EnrichFields = append(provider.Traversal.EnrichFields, "seeders")
	seed := mirrorClaim(t, ctx, db, provider, model.ModeIncremental)
	complete, partial := coverageRecord("20"), coverageRecord("30")
	complete.Fields["external_ids"], complete.Fields["metadata"] = []any{}, false
	partial.Fields["external_ids"] = []any{}
	hashless := coverageRecord("35")
	delete(hashless.Fields, "info_hash")
	seed, err := db.SavePage(ctx, seed, model.Page{Items: []model.Record{coverageRecord("10"), complete, partial, hashless, coverageRecord("40")}, Done: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	mirrorFinish(t, ctx, db, seed, model.StatusSucceeded)
	// Explicit JSON null also needs enrichment; it differs from known emptiness.
	if _, err := db.pool.Exec(ctx, `UPDATE aiosources.torrents SET fields=fields || '{"metadata":null}'::jsonb WHERE provider_id=$1 AND source_id='40'`, provider.ID); err != nil {
		t.Fatal(err)
	}
	origin := model.CatalogOrigin{InstanceID: "friend", ProviderID: "remote", SourceID: "15"}
	publishSharingRow(t, ctx, db, provider.ID, model.CatalogItemID(origin), `{"info_hash":"0123456789012345678901234567890123456789"}`, &origin)
	run := mirrorClaim(t, ctx, db, provider, model.ModeMetadata)
	publishSharingRow(t, ctx, db, provider.ID, "50", `{"info_hash":"0123456789012345678901234567890123456789"}`, nil)
	if _, err := db.pool.Exec(ctx, "UPDATE aiosources.torrents SET first_seen_at=$2 WHERE provider_id=$1 AND source_id='50'", provider.ID, run.CreatedAt.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	publishSharingRow(t, ctx, db, "another-provider", "05", `{"info_hash":"0123456789012345678901234567890123456789"}`, nil)
	first, err := db.MetadataCandidates(ctx, run, "", 2)
	want := []model.MetadataCandidate{{SourceID: "10", InfoHash: "0123456789012345678901234567890123456789"}, {SourceID: "30", InfoHash: "0123456789012345678901234567890123456789"}}
	if err != nil || !reflect.DeepEqual(first, want) {
		t.Fatalf("candidate selection collapsed hash siblings, exceeded its bound or ignored known values: %+v %v", first, err)
	}
	next, err := db.MetadataCandidates(ctx, run, first[1].SourceID, 2)
	if err != nil || !reflect.DeepEqual(next, []model.MetadataCandidate{{SourceID: "35"}, {SourceID: "40", InfoHash: want[0].InfoHash}}) {
		t.Fatalf("candidate continuation skipped null fields or a hashless native record: %+v %v", next, err)
	}
	last, err := db.MetadataCandidates(ctx, run, "40", 100)
	if err != nil || len(last) != 0 {
		t.Fatalf("metadata included newly published or remote-origin rows: %+v %v", last, err)
	}
	if _, err := db.MetadataCandidates(ctx, run, "", 101); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("unbounded metadata query accepted: %v", err)
	}
}

func TestMetadataUpdatesOnlyMissingValuesAndResumesCommittedCandidates(t *testing.T) {
	ctx, endpoint, db := activityDatabase(t)
	provider := metadataSource("metadata-update")
	seed := mirrorClaim(t, ctx, db, provider, model.ModeIncremental)
	original := coverageRecord("10")
	original.Fields["external_ids"] = []any{}
	original.Fields["attributes"] = map[string]any{"language": []any{"7"}}
	seed, err := db.SavePage(ctx, seed, model.Page{Items: []model.Record{original, coverageRecord("20"), coverageRecord("30")}, Done: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	mirrorFinish(t, ctx, db, seed, model.StatusSucceeded)
	before := mirrorRows(t, ctx, db, provider.ID)
	run := mirrorClaim(t, ctx, db, provider, model.ModeMetadata)
	detail := coverageRecord("10")
	detail.Fields["title"] = "Do not replace known title"
	detail.Fields["external_ids"] = []any{"do-not-replace-empty"}
	detail.Fields["metadata"] = map[string]any{"imdb": "tt123"}
	detail.Fields["attributes"] = map[string]any{"language": []any{"99"}, "imdbid": []any{"tt123"}}
	cursor := json.RawMessage(`{"metadata_version":1,"after":"10"}`)
	run, err = db.SavePage(ctx, run, model.Page{Body: []byte("detail response"), Items: []model.Record{detail}, Metadata: map[string]any{"auxiliary_response": true}, Next: cursor}, "detail-10")
	if err != nil {
		t.Fatal(err)
	}
	after := mirrorRows(t, ctx, db, provider.ID)
	if len(after) != len(before) || after["10"].Fields["title"] != "10" || !after["10"].FirstSeenAt.Equal(before["10"].FirstSeenAt) ||
		!reflect.DeepEqual(after["10"].Fields["external_ids"], []any{}) ||
		!reflect.DeepEqual(after["10"].Fields["metadata"], detail.Fields["metadata"]) ||
		!reflect.DeepEqual(after["10"].Fields["attributes"], map[string]any{"language": []any{"7"}, "imdbid": []any{"tt123"}}) ||
		!reflect.DeepEqual(after["20"], before["20"]) {
		t.Fatalf("metadata overwrote known values, timestamps or native membership: %+v", after)
	}
	// An unavailable/mismatched candidate stays incomplete, but its committed
	// keyset position must still prevent replay after a process restart.
	skipped := coverageRecord("different-native-id")
	skipped.Auxiliary, skipped.Ignored = true, true
	run, err = db.SavePage(ctx, run, model.Page{Body: []byte("mismatched detail"), Items: []model.Record{skipped}, Metadata: map[string]any{"auxiliary_response": true, "detail_skip_reason": "native_id_mismatch"}, Next: json.RawMessage(`{"metadata_version":1,"after":"20"}`)}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.FinishRun(ctx, run.ID, model.StatusPaused, "", model.PauseBudget); err != nil {
		t.Fatal(err)
	}
	db.Close()
	reopened, err := Open(ctx, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reopened.Close)
	if _, err := reopened.Runs.ResumeRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	claimed, err := reopened.ClaimNext(ctx)
	if err != nil || claimed == nil || claimed.ID != run.ID {
		t.Fatalf("metadata could not resume: %+v %v", claimed, err)
	}
	run = *claimed
	var state struct {
		After string `json:"after"`
	}
	if err := json.Unmarshal(run.Cursor, &state); err != nil || state.After != "20" {
		t.Fatalf("metadata checkpoint changed on restart: %s %v", run.Cursor, err)
	}
	candidates, err := reopened.MetadataCandidates(ctx, run, state.After, 100)
	if err != nil || len(candidates) != 1 || candidates[0].SourceID != "30" {
		t.Fatalf("metadata replayed a committed skip or lost hash sibling: %+v %v", candidates, err)
	}
	wrongHash, nonexistent := coverageRecord("20"), coverageRecord("new")
	wrongHash.Fields["info_hash"] = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	wrongHash.Fields["metadata"], nonexistent.Fields["metadata"] = "wrong identity", "not a member"
	run, err = reopened.SavePage(ctx, run, model.Page{Items: []model.Record{wrongHash, nonexistent}, Metadata: map[string]any{"auxiliary_response": true}, Next: json.RawMessage(`{"metadata_version":1,"after":"30","done":true}`), Done: true}, "guards")
	if err != nil {
		t.Fatal(err)
	}
	mirrorFinish(t, ctx, reopened, run, model.StatusSucceeded)
	guarded := mirrorRows(t, ctx, reopened, provider.ID)
	if !reflect.DeepEqual(guarded, after) {
		t.Fatalf("metadata inserted/deleted membership or applied another hash: before=%+v after=%+v", after, guarded)
	}
	changes, err := reopened.Catalog.RunChanges(ctx, run.ID, model.ListOptions{})
	if err != nil || changes.Counts != (model.PublicationCounts{Updated: 1}) {
		t.Fatalf("metadata history did not expose exactly one enriched occurrence: %+v %v", changes, err)
	}
}

func TestMetadataInvalidFieldsKeepWholePageAndCheckpointUnapplied(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	provider := metadataSource("metadata-invalid")
	publishSharingRow(t, ctx, db, provider.ID, "10", `{"title":"Historical","info_hash":"0123456789012345678901234567890123456789"}`, nil)
	before := mirrorRows(t, ctx, db, provider.ID)
	run := mirrorClaim(t, ctx, db, provider, model.ModeMetadata)
	valid, invalid := coverageRecord("10"), coverageRecord("10")
	valid.Fields["metadata"] = "must not partially commit"
	invalid.Fields["metadata"] = "unrepresentable\u0000value"
	saved, err := db.SavePage(ctx, run, model.Page{Body: []byte("source bytes"), Items: []model.Record{valid, invalid}, Metadata: map[string]any{"auxiliary_response": true}, Next: json.RawMessage(`{"after":"10"}`), Done: true}, "invalid")
	if err != nil || saved.Errors != 1 || saved.TraversalDone || !bytes.Equal(saved.Cursor, run.Cursor) || saved.Pages != 0 {
		t.Fatalf("invalid metadata advanced its checkpoint: %+v %v", saved, err)
	}
	if after := mirrorRows(t, ctx, db, provider.ID); !reflect.DeepEqual(after, before) {
		t.Fatalf("invalid metadata page partially published: %+v", after)
	}
	valid.Fields["external_ids"] = []any{}
	saved, err = db.SavePage(ctx, saved, model.Page{Items: []model.Record{valid}, Metadata: map[string]any{"auxiliary_response": true}, Next: json.RawMessage(`{"after":"10","done":true}`), Done: true}, "retry")
	if err != nil {
		t.Fatal(err)
	}
	mirrorFinish(t, ctx, db, saved, model.StatusSucceeded)
	row := mirrorRows(t, ctx, db, provider.ID)["10"]
	if row.Fields["metadata"] != valid.Fields["metadata"] || row.Fields["title"] != "Historical" || !row.FirstSeenAt.Equal(before["10"].FirstSeenAt) {
		t.Fatalf("metadata retry failed to enrich historical identity: %+v", row)
	}
}

func TestFullPreservesOnlySameIdentityDetailMetadataAtAtomicPublication(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	setStorageMode(t, ctx, db, model.StorageFull)
	provider := metadataSource("full-metadata")
	seed := mirrorClaim(t, ctx, db, provider, model.ModeIncremental)
	enriched := func(id string) model.Record {
		r := coverageRecord(id)
		r.Fields["external_ids"], r.Fields["metadata"] = []any{"tt123"}, map[string]any{"imdb": "tt123"}
		r.Fields["description"], r.Fields["obsolete"] = "detail description", "not mapped detail"
		r.Fields["attributes"] = map[string]any{"imdbid": []any{"tt123"}, "language": []any{"1"}}
		return r
	}
	seed, err := db.SavePage(ctx, seed, model.Page{Items: []model.Record{enriched("keep"), enriched("changed"), enriched("removed")}, Done: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	mirrorFinish(t, ctx, db, seed, model.StatusSucceeded)
	before := mirrorRows(t, ctx, db, provider.ID)
	run := mirrorClaim(t, ctx, db, provider, model.ModeFull)
	// A moving catalogue can replace the hash between two observations within
	// the same Full; its earlier staged details must not contaminate the new hash.
	run, err = db.SavePage(ctx, run, model.Page{Items: []model.Record{enriched("changed")}}, "")
	if err != nil {
		t.Fatal(err)
	}
	keep, changed, sibling := coverageRecord("keep"), coverageRecord("changed"), coverageRecord("sibling")
	keep.Fields["title"], keep.Fields["external_ids"] = "Authoritative list title", []any{}
	keep.Fields["attributes"] = map[string]any{"language": []any{"20"}}
	changed.Fields["info_hash"] = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	run, err = db.SavePage(ctx, run, model.Page{Items: []model.Record{keep, changed, sibling}, Done: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	if rows := mirrorRows(t, ctx, db, provider.ID); !reflect.DeepEqual(rows, before) {
		t.Fatalf("full metadata preservation published before completion: %+v", rows)
	}
	mirrorFinish(t, ctx, db, run, model.StatusSucceeded)
	rows := mirrorRows(t, ctx, db, provider.ID)
	got := rows["keep"]
	if len(rows) != 3 || rows["removed"].SourceID != "" || got.Fields["title"] != keep.Fields["title"] || got.Fields["description"] != "detail description" || got.Fields["obsolete"] != nil ||
		!reflect.DeepEqual(got.Fields["metadata"], before["keep"].Fields["metadata"]) || !reflect.DeepEqual(got.Fields["external_ids"], []any{}) ||
		!reflect.DeepEqual(got.Fields["attributes"], map[string]any{"imdbid": []any{"tt123"}, "language": []any{"20"}}) ||
		!got.FirstSeenAt.Equal(before["keep"].FirstSeenAt) || rows["changed"].Fields["metadata"] != nil || rows["changed"].Fields["attributes"] != nil || rows["sibling"].Fields["metadata"] != nil {
		t.Fatalf("full publication lost enrichment, authoritative values or exact native membership: %+v", rows)
	}
}

func TestIncrementalInvalidatesMetadataWhenNativeHashChanges(t *testing.T) {
	ctx, _, db := activityDatabase(t)
	provider := metadataSource("incremental-metadata")
	seed := mirrorClaim(t, ctx, db, provider, model.ModeIncremental)
	unchanged, changed := coverageRecord("same"), coverageRecord("changed")
	for _, record := range []model.Record{unchanged, changed} {
		record.Fields["external_ids"] = []any{}
		record.Fields["metadata"] = map[string]any{"imdb": "tt123"}
		record.Fields["attributes"] = map[string]any{"imdbid": []any{"tt123"}}
	}
	seed, err := db.SavePage(ctx, seed, model.Page{Items: []model.Record{unchanged, changed}, Done: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	mirrorFinish(t, ctx, db, seed, model.StatusSucceeded)
	refresh := mirrorClaim(t, ctx, db, provider, model.ModeIncremental)
	unchanged, changed = coverageRecord("same"), coverageRecord("changed")
	unchanged.Fields["title"] = "Refreshed listing"
	changed.Fields["info_hash"] = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	refresh, err = db.SavePage(ctx, refresh, model.Page{Items: []model.Record{unchanged, changed}, Done: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	mirrorFinish(t, ctx, db, refresh, model.StatusSucceeded)
	rows := mirrorRows(t, ctx, db, provider.ID)
	if len(rows) != 2 || rows["same"].Fields["metadata"] == nil || rows["same"].Fields["title"] != "Refreshed listing" ||
		rows["changed"].Fields["metadata"] != nil || rows["changed"].Fields["external_ids"] != nil || rows["changed"].Fields["attributes"] != nil {
		t.Fatalf("incremental either erased same-hash metadata or transferred it to a different hash: %+v", rows)
	}
	metadata := mirrorClaim(t, ctx, db, provider, model.ModeMetadata)
	candidates, err := db.MetadataCandidates(ctx, metadata, "", 100)
	if err != nil || len(candidates) != 1 || candidates[0].SourceID != "changed" || candidates[0].InfoHash != changed.Fields["info_hash"] {
		t.Fatalf("replacement hash did not become eligible for its own metadata: %+v %v", candidates, err)
	}
}

func TestMetadataCandidatesFilterByCategoryAndIdentificationStatus(t *testing.T) {
	ctx, endpoint, db := scheduleDatabase(t)
	provider := metadataSource("metadata-filters")
	seed := mirrorClaim(t, ctx, db, provider, model.ModeIncremental)
	rec := func(id string, category any, categories []any) model.Record {
		r := coverageRecord(id)
		if category != nil {
			r.Fields["category"] = category
		}
		if categories != nil {
			r.Fields["categories"] = categories
		}
		return r
	}
	items := []model.Record{
		rec("01-video-matched", "2000", nil),
		rec("02-video-unmatched", "2000", nil),
		rec("03-series-ambiguous", nil, []any{"5000", "Séries"}),
		rec("04-audio-unmatched", "3000", nil),
		rec("05-video-pending-none", "2000", nil),
		rec("06-video-pending-queued", "2000", nil),
		rec("07-video-pending-stale-fp", "2000", nil),
		rec("08-video-pending-stale-rev", "2000", nil),
		rec("09-video-unmatched-complete", "2000", nil),
	}
	items[8].Fields["external_ids"], items[8].Fields["metadata"] = []any{}, false
	seed, err := db.SavePage(ctx, seed, model.Page{Items: items, Done: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	mirrorFinish(t, ctx, db, seed, model.StatusSucceeded)

	// Clear the trigger-populated match queue so we can establish exact statuses.
	if _, err := db.pool.Exec(ctx, `DELETE FROM aiosources.aio_match_queue WHERE provider_id=$1`, provider.ID); err != nil {
		t.Fatal(err)
	}
	var workID int64
	if err := db.pool.QueryRow(ctx, `INSERT INTO aiosources.aio_works(media_type,tmdb_id,years,revision) VALUES('movie','101',ARRAY[2024],2) RETURNING id`).Scan(&workID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
SELECT provider_id,source_id,
 CASE WHEN source_id='07-video-pending-stale-fp' THEN 'stale-fingerprint' ELSE fields_fingerprint END,
 CASE WHEN source_id IN ('01-video-matched','08-video-pending-stale-rev') THEN $2::bigint ELSE NULL END,
 CASE WHEN source_id='01-video-matched' THEN 2 WHEN source_id='08-video-pending-stale-rev' THEN 1 ELSE 0 END,
 CASE
  WHEN source_id IN ('01-video-matched','08-video-pending-stale-rev') THEN 'matched'
  WHEN source_id='03-series-ambiguous' THEN 'ambiguous'
  ELSE 'unmatched'
 END,
 'fixture'
FROM aiosources.torrents WHERE provider_id=$1 AND source_id<>'05-video-pending-none'`, provider.ID, workID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_match_queue(provider_id,source_id) VALUES($1,'06-video-pending-queued')`, provider.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `ANALYZE aiosources.torrents; ANALYZE aiosources.aio_matches; ANALYZE aiosources.aio_match_queue;`); err != nil {
		t.Fatal(err)
	}

	collectIDs := func(t *testing.T, filters *model.MetadataFilters) []string {
		t.Helper()
		created, err := db.Runs.CreateRun(ctx, model.Run{ProviderID: provider.ID, Config: provider, Mode: model.ModeMetadata, MetadataFilters: filters})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _, _ = db.Runs.RequestCancel(ctx, created.ID) }()
		candidates, err := db.MetadataCandidates(ctx, created, "", 100)
		if err != nil {
			t.Fatal(err)
		}
		ids := make([]string, len(candidates))
		for i, c := range candidates {
			ids[i] = c.SourceID
		}
		return ids
	}

	// Category filter (case-insensitive, Unicode-safe, scalar + array).
	if got := collectIDs(t, &model.MetadataFilters{Categories: []string{"séries", "3000"}}); !reflect.DeepEqual(got, []string{"03-series-ambiguous", "04-audio-unmatched"}) {
		t.Fatalf("category filter mismatch: got=%v", got)
	}

	// Unmatched + ambiguous (diagnostic covering index path), skipping complete, matched, and pending.
	if got := collectIDs(t, &model.MetadataFilters{IdentificationStatuses: []string{"unmatched", "ambiguous"}}); !reflect.DeepEqual(got, []string{"02-video-unmatched", "03-series-ambiguous", "04-audio-unmatched"}) {
		t.Fatalf("unmatched+ambiguous filter mismatch: got=%v", got)
	}

	// Limit the backfill to unmatched or ambiguous videos and series.
	if got := collectIDs(t, &model.MetadataFilters{
		Categories:             []string{"2000", "5000"},
		IdentificationStatuses: []string{"unmatched", "ambiguous"},
	}); !reflect.DeepEqual(got, []string{"02-video-unmatched", "03-series-ambiguous"}) {
		t.Fatalf("combined video + unresolved filter mismatch: got=%v", got)
	}

	// Pending includes uncomputed, queued, stale fingerprint, and stale matched revision.
	if got := collectIDs(t, &model.MetadataFilters{IdentificationStatuses: []string{"pending"}}); !reflect.DeepEqual(got, []string{"05-video-pending-none", "06-video-pending-queued", "07-video-pending-stale-fp", "08-video-pending-stale-rev"}) {
		t.Fatalf("pending filter mismatch: got=%v", got)
	}

	// Matched includes only current valid matches.
	if got := collectIDs(t, &model.MetadataFilters{IdentificationStatuses: []string{"matched"}}); !reflect.DeepEqual(got, []string{"01-video-matched"}) {
		t.Fatalf("matched filter mismatch: got=%v", got)
	}

	// Verify PostgreSQL uses the partial covering index aio_matches_diagnostic_status
	// for unmatched/ambiguous backfills.
	planRun := model.Run{
		ProviderID: provider.ID, Config: provider, Mode: model.ModeMetadata, CreatedAt: time.Now().Add(time.Minute),
		MetadataFilters: &model.MetadataFilters{IdentificationStatuses: []string{"unmatched", "ambiguous"}},
	}
	query, args := metadataCandidatesQuery(planRun, "", 1, nil, planRun.MetadataFilters.IdentificationStatuses)
	if _, err := db.pool.Exec(ctx, `SET enable_seqscan = off`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = db.pool.Exec(ctx, `SET enable_seqscan = on`) })
	rows, err := db.pool.Query(ctx, "EXPLAIN "+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	var planLines []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		planLines = append(planLines, line)
	}
	rows.Close()
	planText := strings.Join(planLines, "\n")
	if !strings.Contains(planText, "aio_matches_diagnostic_status") {
		t.Fatalf("expected unmatched/ambiguous candidate query to use aio_matches_diagnostic_status, plan:\n%s", planText)
	}
	_, _ = db.pool.Exec(ctx, `SET enable_seqscan = on`)

	// Invalid filters and non-metadata modes must be rejected.
	if _, err := db.Runs.CreateRun(ctx, model.Run{ProviderID: provider.ID, Config: provider, Mode: model.ModeFull, MetadataFilters: &model.MetadataFilters{Categories: []string{"2000"}}}); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("non-metadata mode accepted metadata filters: %v", err)
	}
	if _, err := db.Runs.CreateRun(ctx, model.Run{ProviderID: provider.ID, Config: provider, Mode: model.ModeMetadata, MetadataFilters: &model.MetadataFilters{IdentificationStatuses: []string{"bogus"}}}); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("invalid identification status accepted: %v", err)
	}

	// Filters must persist immutably across pause, reopen, and keyset resume.
	filtered, err := db.Runs.CreateRun(ctx, model.Run{
		ProviderID: provider.ID, Config: provider, Mode: model.ModeMetadata,
		MetadataFilters: &model.MetadataFilters{
			Categories:             []string{" 2000 ", "5000", "2000"},
			IdentificationStatuses: []string{"unmatched", "ambiguous", "unmatched"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	wantFilters := &model.MetadataFilters{Categories: []string{"2000", "5000"}, IdentificationStatuses: []string{"unmatched", "ambiguous"}}
	if !reflect.DeepEqual(filtered.MetadataFilters, wantFilters) {
		t.Fatalf("filters were not normalized on admission: %+v", filtered.MetadataFilters)
	}
	claimed, err := db.ClaimNext(ctx)
	if err != nil || claimed == nil || claimed.ID != filtered.ID || !reflect.DeepEqual(claimed.MetadataFilters, wantFilters) {
		t.Fatalf("claim lost metadata filters: %+v %v", claimed, err)
	}
	if _, err := db.FinishRun(ctx, claimed.ID, model.StatusPaused, "budget", model.PauseBudget); err != nil {
		t.Fatal(err)
	}
	db.Close()
	reopened, err := Open(ctx, endpoint)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reopened.Close)
	resumed, err := reopened.Runs.ResumeRun(ctx, filtered.ID)
	if err != nil || !reflect.DeepEqual(resumed.MetadataFilters, wantFilters) {
		t.Fatalf("resume lost metadata filters: %+v %v", resumed, err)
	}
	next, err := reopened.MetadataCandidates(ctx, resumed, "02-video-unmatched", 10)
	if err != nil || len(next) != 1 || next[0].SourceID != "03-series-ambiguous" {
		t.Fatalf("keyset continuation after reopen broke filter scope: %+v %v", next, err)
	}
	if _, err := reopened.Runs.RequestCancel(ctx, filtered.ID); err != nil {
		t.Fatal(err)
	}

	// Scheduled Metadata runs inherit and preserve schedule.metadata_filters across budget ticks.
	provider.Enabled = true
	provider.Schedule = model.Schedule{
		Every: "1m", Mode: model.ModeMetadata, MaxPages: 1,
		MetadataFilters: &model.MetadataFilters{Categories: []string{"2000", "5000"}, IdentificationStatuses: []string{"unmatched", "ambiguous"}},
	}
	plan, err := scheduling.Parse(provider.Schedule)
	if err != nil {
		t.Fatal(err)
	}
	source := scheduling.Source{ID: provider.ID, Revision: "sched-meta-1", Provider: provider, Valid: true, Plan: plan}
	start := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	if _, err := reopened.Runs.ReconcileSchedules(ctx, []scheduling.Source{source}, start); err != nil {
		t.Fatal(err)
	}
	_, schedRun, err := reopened.Runs.AttemptSchedule(ctx, source, start.Add(time.Minute), nil)
	if err != nil || schedRun == nil || schedRun.Mode != model.ModeMetadata || !reflect.DeepEqual(schedRun.MetadataFilters, wantFilters) {
		t.Fatalf("scheduled Metadata run lost configured filters: %+v %v", schedRun, err)
	}
	schedClaimed, err := reopened.ClaimNext(ctx)
	if err != nil || schedClaimed == nil || schedClaimed.ID != schedRun.ID {
		t.Fatalf("claim scheduled filtered Metadata: %+v %v", schedClaimed, err)
	}
	if _, err := reopened.FinishRun(ctx, schedClaimed.ID, model.StatusPaused, "budget", model.PauseBudget); err != nil {
		t.Fatal(err)
	}
	_, continued, err := reopened.Runs.AttemptSchedule(ctx, source, start.Add(2*time.Minute), nil)
	if err != nil || continued == nil || continued.ID != schedRun.ID || !reflect.DeepEqual(continued.MetadataFilters, wantFilters) {
		t.Fatalf("scheduled continuation lost metadata filters: %+v %v", continued, err)
	}
}
