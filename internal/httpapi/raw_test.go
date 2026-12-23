package httpapi

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestImportDiagnosticsProcessingFiltersCountsAndPagination(t *testing.T) {
	f, _, conn := addonAPI(t)
	var selectedRun string
	for _, provider := range []string{"one", "two"} {
		run, err := f.db.Runs.CreateRun(f.ctx, model.Run{ProviderID: provider, Config: model.Provider{ID: provider}, Mode: model.ModePreview})
		if err != nil {
			t.Fatal(err)
		}
		selectedRun = run.ID
		var pageID int64
		if err = conn.QueryRow(f.ctx, `INSERT INTO aiosources.pages(run_id,provider_id,page_index,content_type) VALUES($1,$2,0,'application/json') RETURNING id`, run.ID, provider).Scan(&pageID); err != nil {
			t.Fatal(err)
		}
		for _, item := range []struct {
			id, problem        string
			ignored, auxiliary bool
		}{
			{"accepted", "", false, false}, {"error", "Missing ID", false, false}, {"ignored", "", true, false}, {"enrichment", "", true, true}, {"priority-error", "Invalid fields", true, true},
		} {
			if _, err = conn.Exec(f.ctx, `INSERT INTO aiosources.raw_records(run_id,provider_id,source_id,page_id,page_index,content_type,fields,error,ignored,auxiliary) VALUES($1,$2,$3,$4,0,'application/json','{"title":"Literal %_ sample"}',$5,$6,$7)`, run.ID, provider, item.id, pageID, item.problem, item.ignored, item.auxiliary); err != nil {
				t.Fatal(err)
			}
		}
		for result, total := range map[string]int64{"": 5, "accepted": 1, "error": 2, "ignored": 1, "enrichment": 1} {
			response := f.request("GET", "/api/raw?provider="+provider+"&run="+run.ID+"&q=%25_&status="+result+"&limit=1", "", true, "")
			var list model.RawListing
			if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &list) != nil || list.Total != total || len(list.Items) != 1 {
				t.Fatalf("processing %q: %d %s", result, response.Code, response.Body.String())
			}
			if list.Counts != (model.RawProcessingCounts{Accepted: 1, Errors: 2, Ignored: 1, Enrichment: 1}) || list.Items[0].ProviderID != provider || list.Items[0].RunID != run.ID {
				t.Fatalf("counts or provenance incorrect: %+v", list)
			}
			item := list.Items[0]
			if result == "error" && item.Error == "" || result == "ignored" && (!item.Ignored || item.Auxiliary || item.Error != "") || result == "enrichment" && (!item.Auxiliary || item.Error != "") {
				t.Fatalf("processing precedence incorrect: %+v", item)
			}
			detail := f.request("GET", fmt.Sprintf("/api/raw/%d", item.ID), "", true, "")
			var record model.RawRecord
			if detail.Code != 200 || json.Unmarshal(detail.Body.Bytes(), &record) != nil || !reflect.DeepEqual(record, item) || record.Fields["title"] != "Literal %_ sample" {
				t.Fatalf("record detail differs from its list entry: %d %s", detail.Code, detail.Body.String())
			}
		}
	}
	response := f.request("GET", "/api/raw?run="+selectedRun+"&status=error&limit=1&offset=1", "", true, "")
	var list model.RawListing
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &list) != nil || list.Total != 2 || len(list.Items) != 1 || list.Counts.Errors != 2 || list.Counts.Accepted != 1 {
		t.Fatalf("paginated counts: %d %s", response.Code, response.Body.String())
	}
	if response := f.request("GET", "/api/raw?status=unknown", "", true, ""); response.Code != 400 {
		t.Fatal("invalid processing result accepted")
	}
}
