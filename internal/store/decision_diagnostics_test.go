package store

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestIdentificationDiagnosticsExcludeStaleDecisionsAndProtectFields(t *testing.T) {
	ctx, db := sharingDatabase(t)
	for _, id := range []string{"matched", "ambiguous", "unmatched", "pending", "changed", "revision", "queued", "deleted-work"} {
		publishSharingRow(t, ctx, db, "one", id, `{"title":"Release `+id+`","download_url":"https://source.invalid/synthetic-credential","arbitrary":"private-field"}`, nil)
	}
	publishSharingRow(t, ctx, db, "two", "pending", `{"title":"Other %_ release"}`, nil)
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_works(media_type,tmdb_id,imdb_id,years,revision) VALUES('movie','1','tt1234567',ARRAY[2021],2);
INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
 SELECT provider_id,source_id,CASE WHEN source_id='changed' THEN 'old' ELSE md5(fields::text) END,
 CASE WHEN source_id IN ('matched','revision') THEN (SELECT id FROM aiosources.aio_works) ELSE NULL END,
 CASE WHEN source_id='matched' THEN 2 ELSE 1 END,
 CASE WHEN source_id IN ('ambiguous','queued') THEN 'ambiguous' WHEN source_id='unmatched' THEN 'unmatched' ELSE 'matched' END,
 'stored explanation' FROM aiosources.torrents WHERE provider_id='one' AND source_id<>'pending';
DELETE FROM aiosources.aio_match_queue WHERE source_id<>'queued'`); err != nil {
		t.Fatal(err)
	}
	status, err := db.AIOStatus(ctx)
	if err != nil || status.Matched != 1 || status.Ambiguous != 1 || status.Unmatched != 1 || status.MatchingPending != 6 {
		t.Fatalf("current counts: %+v %v", status, err)
	}
	counts, err := db.SourceTorrentStats(ctx, []string{"one", "two", "empty", "one"})
	if err != nil || len(counts.Items) != 3 {
		t.Fatalf("source counts: %+v %v", counts, err)
	}
	if counts.Totals.Imported != 9 || counts.Totals.AwaitingImport != 0 {
		t.Fatalf("global totals included pending imports or dropped published records: %+v", counts.Totals)
	}
	want := []model.SourceTorrentStats{
		{ProviderID: "empty"},
		{ProviderID: "one", Imported: 8, Matched: 1, Ambiguous: 1, Unmatched: 1, Pending: 5},
		{ProviderID: "two", Imported: 1, Pending: 1},
	}
	for i, item := range counts.Items {
		if item != want[i] || item.Imported != item.Matched+item.Ambiguous+item.Unmatched+item.Pending {
			t.Fatalf("source totals differ from current decisions: %+v, want %+v", counts, want)
		}
	}
	all, err := db.ListAIOMatchDiagnostics(ctx, model.ListOptions{Limit: 200})
	if err != nil || all.Total != 9 || len(all.Items) != 9 {
		t.Fatalf("all diagnostics: %+v %v", all, err)
	}
	for _, item := range all.Items {
		if item.Status == "pending" && (item.IMDb != "" || item.Reason != "awaiting identification" || item.UpdatedAt != nil) {
			t.Fatalf("obsolete decision exposed: %+v", item)
		}
		if !ValidOccurrenceID(item.OccurrenceID) {
			t.Fatalf("missing occurrence identity: %+v", item)
		}
	}
	encoded, err := json.Marshal(all)
	if err != nil || strings.Contains(string(encoded), "synthetic-credential") || strings.Contains(string(encoded), "private-field") || strings.Contains(string(encoded), "download_url") {
		t.Fatal("diagnostics exposed private fields", err)
	}
	for name, total := range map[string]int64{"matched": 1, "ambiguous": 1, "unmatched": 1, "pending": 6} {
		rows, err := db.ListAIOMatchDiagnostics(ctx, model.ListOptions{Status: name, Limit: 1})
		if err != nil || rows.Total != total || len(rows.Items) != 1 || rows.Items[0].Status != name {
			t.Fatalf("filter %s: %+v %v", name, rows, err)
		}
	}
	filtered, err := db.ListAIOMatchDiagnostics(ctx, model.ListOptions{ProviderID: "two", Status: "pending", Query: "%_"})
	if err != nil || filtered.Total != 1 || filtered.Items[0].ProviderID != "two" {
		t.Fatalf("literal provider search: %+v %v", filtered, err)
	}
	// Searching must apply the same freshness rules before counting and
	// paging, including when a page spans several selected statuses.
	for _, selection := range []string{"matched", "ambiguous", "unmatched", "pending", "matched,pending"} {
		statuses := model.SelectionValues(selection)
		var expected []model.AIOMatchDiagnostic
		for _, item := range all.Items {
			if item.ProviderID == "one" && slices.Contains(statuses, item.Status) {
				expected = append(expected, item)
			}
		}
		for offset := 0; offset < len(expected)+2; offset += 2 {
			options := model.ListOptions{ProviderID: "one", Query: "Release", Status: selection, Limit: 2, Offset: offset}
			got, err := db.ListAIOMatchDiagnostics(ctx, options)
			wantPage := expected[min(offset, len(expected)):min(offset+2, len(expected))]
			if err != nil || got.Total != int64(len(expected)) || !reflect.DeepEqual(got.Items, wantPage) {
				t.Fatalf("search %s offset %d: %+v, want %+v of %d, err %v", selection, offset, got, wantPage, len(expected), err)
			}
		}
	}
	combined, err := db.ListAIOMatchDiagnostics(ctx, model.ListOptions{ProviderID: "one,two", Status: "matched,pending", Limit: 100})
	if err != nil || combined.Total != 7 || len(combined.Items) != 7 {
		t.Fatal("combined source/status selections did not use union within each filter", combined.Total, err)
	}
	page, err := db.ListAIOMatchDiagnostics(ctx, model.ListOptions{Status: "pending", Limit: 2, Offset: 5})
	if err != nil || page.Total != 6 || len(page.Items) != 1 {
		t.Fatalf("pagination: %+v %v", page, err)
	}
	if _, err := db.ListAIOMatchDiagnostics(ctx, model.ListOptions{Status: "unknown"}); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("invalid status accepted: %v", err)
	}
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_match_queue(provider_id,source_id) VALUES('one','matched')`); err != nil {
		t.Fatal(err)
	}
	status, err = db.AIOStatus(ctx)
	if err != nil || status.Matched != 0 || status.MatchingPending != 7 {
		t.Fatalf("queued result remains identified: %+v %v", status, err)
	}
	counts, err = db.SourceTorrentStats(ctx, []string{"one"})
	if err != nil || len(counts.Items) != 1 || counts.Items[0].Matched != 0 || counts.Items[0].Pending != 6 || counts.Items[0].Imported != 8 {
		t.Fatalf("queued result remains identified in source counts: %+v %v", counts, err)
	}
	if counts.Totals.Imported != 9 {
		t.Fatalf("filtering source cards changed the global denominator: %+v", counts.Totals)
	}
}

func TestAmbiguousReviewFilterKeepsCurrentProofsAndPagination(t *testing.T) {
	ctx, db := sharingDatabase(t)
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_works(media_type,tmdb_id,years,revision) VALUES('movie','101',ARRAY[2024],2);
INSERT INTO aiosources.torrents(provider_id,source_id,fields)
SELECT 'example',id,jsonb_build_object('title','Example review '||id) FROM unnest(ARRAY['current-a','current-b','changed','queued']) id;
INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
SELECT provider_id,source_id,CASE WHEN source_id='changed' THEN 'old' ELSE fields_fingerprint END,
(SELECT id FROM aiosources.aio_works),1,'ambiguous','multiple plausible works' FROM aiosources.torrents;
DELETE FROM aiosources.aio_match_queue WHERE source_id<>'queued';`); err != nil {
		t.Fatal(err)
	}
	all, err := db.ListAIOMatchDiagnostics(ctx, model.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var expected []model.AIOMatchDiagnostic
	for _, item := range all.Items {
		if item.Status == "ambiguous" {
			expected = append(expected, item)
		}
	}
	if len(expected) != 2 {
		t.Fatal("fixture did not keep exactly the two current ambiguous decisions", all)
	}
	for offset := 0; offset <= 2; offset++ {
		page, err := db.ListAIOMatchDiagnostics(ctx, model.ListOptions{Status: "ambiguous", ProviderID: "example", Query: "Example review", Limit: 1, Offset: offset})
		if err != nil || page.Total != 2 {
			t.Fatal("review filter changed its current count", page, err)
		}
		if offset < 2 && (len(page.Items) != 1 || !reflect.DeepEqual(page.Items[0], expected[offset])) || offset == 2 && len(page.Items) != 0 {
			t.Fatal("review pagination diverged from unfiltered decisions", page)
		}
	}
}

func TestIdentificationResultsNameTheChosenTitle(t *testing.T) {
	ctx, db := sharingDatabase(t)
	publishSharingRow(t, ctx, db, "books", "matched", `{"title":"Le.Verger.Ambre.EPUB"}`, nil)
	publishSharingRow(t, ctx, db, "books", "unknown", `{"title":"Something else"}`, nil)
	if _, err := db.pool.Exec(ctx, `INSERT INTO aiosources.aio_works(media_type,openlibrary_id,display_title,years) VALUES('book','OL100W','The Amber Orchard','{}');
INSERT INTO aiosources.ol_editions(id,work_keys,title,normalized,languages,year) VALUES('OL300M','{OL100W}','Le Verger Ambré','le verger ambre','{fr}',2024);
INSERT INTO aiosources.aio_matches(provider_id,source_id,status,reason,work_id,revision,fingerprint)
 SELECT t.provider_id,t.source_id,CASE t.source_id WHEN 'matched' THEN 'matched' ELSE 'unmatched' END,'fixture',CASE t.source_id WHEN 'matched' THEN w.id END,w.revision,t.fields_fingerprint
 FROM aiosources.torrents t CROSS JOIN aiosources.aio_works w;
DELETE FROM aiosources.aio_match_queue`); err != nil {
		t.Fatal(err)
	}
	// Each filter reads its page through another query.
	for _, opts := range []model.ListOptions{{}, {Status: "matched"}, {Status: "matched", Query: "verger"}, {Status: "matched,unmatched"}} {
		opts.Limit = 10
		page, err := db.ListAIOMatchDiagnostics(ctx, opts, "fr")
		if err != nil || len(page.Items) == 0 {
			t.Fatal(opts, page, err)
		}
		item := page.Items[0]
		if item.WorkType != "book" || item.WorkTitle != "Le Verger Ambré" || !slices.Equal(item.WorkYears, []int{2024}) {
			t.Errorf("%+v: %+v", opts, item)
		}
		for _, other := range page.Items[1:] {
			if other.WorkTitle != "" || other.WorkType != "" {
				t.Errorf("%+v: title on an unidentified row: %+v", opts, other)
			}
		}
	}
}
