package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestIdentificationDiagnosticsRequireAdministratorSessionAndValidateFilters(t *testing.T) {
	f, _, _ := addonAPI(t)
	if response := f.request("GET", "/api/aiosources/matches", "", false, ""); response.Code != 401 {
		t.Fatal("identification diagnostics are public")
	}
	for _, query := range []string{"status=unknown", "limit=0", "offset=-1", "provider=" + strings.Repeat("x", 129)} {
		if response := f.request("GET", "/api/aiosources/matches?"+query, "", true, ""); response.Code != 400 {
			t.Fatalf("invalid filter %s: %d", query, response.Code)
		}
	}
	response := f.request("GET", "/api/aiosources/matches?status=pending", "", true, "")
	var list model.List[model.AIOMatchDiagnostic]
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &list) != nil || list.Total != 0 || list.Items == nil {
		t.Fatalf("empty diagnostics: %d %s", response.Code, response.Body.String())
	}
}

func TestTMDBRateConfigurationIsBoundedAndLegacyRequestsStillWork(t *testing.T) {
	f, _, _ := addonAPI(t)
	c, err := f.db.AIOConfig(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(c)
	var legacy map[string]any
	if err := json.Unmarshal(body, &legacy); err != nil {
		t.Fatal(err)
	}
	delete(legacy, "tmdb_requests_per_second")
	delete(legacy, "match_seconds")
	delete(legacy, "openlibrary_relevant_only")
	delete(legacy, "openlibrary_languages")
	body, _ = json.Marshal(legacy)
	if response := f.request("PUT", "/api/aiosources/config", string(body), true, ""); response.Code != 204 {
		t.Fatalf("previous client could not save its configuration: %d", response.Code)
	}
	c, _ = f.db.AIOConfig(f.ctx)
	if c.TMDBRequestsPerSecond != 35 {
		t.Fatal("previous client did not receive the v1 request limit", c.TMDBRequestsPerSecond)
	}
	if c.MatchSeconds != 30 {
		t.Fatal("previous client did not receive the identification interval", c.MatchSeconds)
	}
	if !c.OpenLibraryRelevantOnly || len(c.OpenLibraryLanguages) != 0 {
		t.Fatal("previous client did not receive the book selection defaults", c.OpenLibraryRelevantOnly, c.OpenLibraryLanguages)
	}
	for _, rate := range []int{-1, 0, 41} {
		c.TMDBRequestsPerSecond = rate
		body, _ = json.Marshal(c)
		if response := f.request("PUT", "/api/aiosources/config", string(body), true, ""); response.Code != 422 {
			t.Fatalf("out-of-range request limit %d accepted: %d", rate, response.Code)
		}
	}
	c.TMDBRequestsPerSecond = 1
	body, _ = json.Marshal(c)
	if response := f.request("PUT", "/api/aiosources/config", string(body), true, ""); response.Code != 204 {
		t.Fatalf("the minimum request rate could not be saved: %d", response.Code)
	}
	if saved, err := f.db.AIOConfig(f.ctx); err != nil || saved.TMDBRequestsPerSecond != 1 {
		t.Fatal("the minimum request rate was not applied", err)
	}
	if response := f.request("PUT", "/api/aiosources/config", `{}`, true, ""); response.Code != 422 {
		t.Fatal("defaulting the new field made an empty configuration valid", response.Code)
	}
}

func TestIdentificationIntervalValidationAndLightweightControls(t *testing.T) {
	f, _, conn := addonAPI(t)
	for _, path := range []string{"/api/aiosources/controls", "/api/aiosources/information/schedule", "/api/aiosources/information/videos"} {
		if response := f.request("GET", path, "", false, ""); response.Code != 401 {
			t.Fatal("status projection lacks authentication", path, response.Code)
		}
	}
	c, _ := f.db.AIOConfig(f.ctx)
	for _, seconds := range []int{0, 4, 86401} {
		c.MatchSeconds = seconds
		body, _ := json.Marshal(c)
		if response := f.request("PUT", "/api/aiosources/config", string(body), true, ""); response.Code != 422 {
			t.Fatalf("invalid identification interval %d: %d", seconds, response.Code)
		}
	}
	for _, seconds := range []int{5, 86400} {
		c.MatchSeconds = seconds
		body, _ := json.Marshal(c)
		if response := f.request("PUT", "/api/aiosources/config", string(body), true, ""); response.Code != 204 {
			t.Fatalf("valid identification interval %d: %d", seconds, response.Code)
		}
		c, _ = f.db.AIOConfig(f.ctx)
		if c.MatchSeconds != seconds {
			t.Fatal("interval was not saved", c.MatchSeconds)
		}
	}
	if _, err := conn.Exec(f.ctx, `INSERT INTO aiosources.aio_works(media_type,tmdb_id,years) VALUES('movie','1',ARRAY[2021]);
INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('source','one','{"title":"Example Film"}');`); err != nil {
		t.Fatal(err)
	}
	full := f.request("GET", "/api/aiosources", "", true, "")
	light := f.request("GET", "/api/aiosources/controls", "", true, "")
	var a, b map[string]json.RawMessage
	if full.Code != 200 || light.Code != 200 || json.Unmarshal(full.Body.Bytes(), &a) != nil || json.Unmarshal(light.Body.Bytes(), &b) != nil {
		t.Fatalf("status projections %d / %d", full.Code, light.Code)
	}
	for _, key := range []string{"config", "automation", "syncing", "matching", "error", "recovery_required"} {
		if string(a[key]) != string(b[key]) {
			t.Fatal("controls diverge from status", key)
		}
	}
	var flags map[string]any
	if json.Unmarshal(b["status"], &flags) != nil || flags["has_information"] != true || flags["works"] != nil || flags["matching_pending"] != nil {
		t.Fatal("controls exposed substitute catalog counts", string(b["status"]))
	}
	var fullCounts, fullAutomation map[string]json.RawMessage
	if json.Unmarshal(a["status"], &fullCounts) != nil || json.Unmarshal(a["automation"], &fullAutomation) != nil {
		t.Fatal("invalid status counters")
	}
	videos := f.request("GET", "/api/aiosources/information/videos", "", true, "")
	var videoCounts map[string]json.RawMessage
	if videos.Code != 200 || json.Unmarshal(videos.Body.Bytes(), &videoCounts) != nil || len(videoCounts) != 2 {
		t.Fatal("invalid video breakdown", videos.Code)
	}
	for key, want := range map[string]string{"movies": "1", "series": "0"} {
		if string(videoCounts[key]) != want || fullCounts[key] != nil || flags[key] != nil {
			t.Fatal("unexpected video breakdown in status projections", key)
		}
	}
	schedule := f.request("GET", "/api/aiosources/information/schedule", "", true, "")
	var videoSchedule, checkpoints map[string]json.RawMessage
	if schedule.Code != 200 || json.Unmarshal(schedule.Body.Bytes(), &videoSchedule) != nil ||
		json.Unmarshal(videoSchedule["status"], &checkpoints) != nil || checkpoints["video_works"] != nil ||
		videoSchedule["books"] != nil || string(videoSchedule["next_update"]) != string(fullAutomation["next_update"]) {
		t.Fatal("invalid video schedule", schedule.Code)
	}
	for key, value := range checkpoints {
		if string(value) != string(fullCounts[key]) {
			t.Fatal("video schedule changed", key)
		}
	}
}

func TestIndependentIdentificationStatistics(t *testing.T) {
	f, _, conn := addonAPI(t)
	const summary = "/api/aiosources/identification"
	const coverage = summary + "/coverage"
	for _, path := range []string{summary, coverage} {
		if response := f.request("GET", path, "", false, ""); response.Code != http.StatusUnauthorized {
			t.Fatal("identification statistics are public", path)
		}
	}
	if _, err := conn.Exec(f.ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields)
 VALUES('alpha','one','{"title":"Test"}'),('beta','two','{"title":"Test"}');
 INSERT INTO aiosources.aio_release_groups(scope,scope_key,match_rule,match_key,confidence,member_count,provider_count,enriched_count)
 VALUES('hash','example','exact_info_hash','key','exact',2,2,1)`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path string
		want map[string]string
	}{
		{summary, map[string]string{"identification": `"disabled"`, "matching": "false", "correspondence_groups": "1", "correspondence_members": "2", "correspondence_enriched": "1", "last_match": "null"}},
		{coverage, map[string]string{"matched": "0", "ambiguous": "0", "unmatched": "0", "matching_pending": "2"}},
	} {
		response := f.request("GET", tc.path, "", true, "")
		var result map[string]json.RawMessage
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &result) != nil {
			t.Fatal(tc.path, response.Code)
		}
		for key, want := range tc.want {
			if string(result[key]) != want {
				t.Errorf("%s %s = %s, want %s", tc.path, key, result[key], want)
			}
		}
		if result["config"] != nil || result["books"] != nil || (result["matched_by_type"] != nil) != (tc.path == coverage) || (result["correspondences_pending"] != nil) != (tc.path == summary) {
			t.Errorf("%s returned unrelated or incomplete statistics: %s", tc.path, response.Body.String())
		}
	}
}

func TestScopedCatalogInformationAndDebridControlsEndpoints(t *testing.T) {
	f, _, conn := addonAPI(t)
	endpoints := []string{
		"/api/aiosources/information/games",
		"/api/aiosources/information/software",
		"/api/aiosources/information/music",
		"/api/aiosources/information/books",
		"/api/debrid/controls",
	}
	for _, path := range endpoints {
		if resp := f.request("GET", path, "", false, ""); resp.Code != http.StatusUnauthorized {
			t.Fatalf("%s accessible without auth: %d", path, resp.Code)
		}
	}

	tx, err := conn.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	if _, err := tx.Exec(f.ctx, `LOCK TABLE aiosources.torrents,aiosources.aio_matches,aiosources.aio_works IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		path string
		want string
		deny []string
	}{
		{"/api/aiosources/information/games", "games", []string{"books", "software", "music", "status"}},
		{"/api/aiosources/information/software", "software", []string{"books", "games", "music", "status"}},
		{"/api/aiosources/information/music", "music", []string{"books", "games", "software", "status"}},
		{"/api/aiosources/information/books", "books", []string{"games", "software", "music", "status"}},
		{"/api/debrid/controls", "cleanup", []string{"books", "games", "software", "music", "status"}},
	} {
		resp := f.request("GET", tc.path, "", true, "")
		var payload map[string]json.RawMessage
		if resp.Code != http.StatusOK || json.Unmarshal(resp.Body.Bytes(), &payload) != nil {
			t.Fatalf("%s failed: %d %s", tc.path, resp.Code, resp.Body.String())
		}
		if payload[tc.want] == nil {
			t.Fatalf("%s omitted %q: %s", tc.path, tc.want, resp.Body.String())
		}
		for _, forbidden := range tc.deny {
			if payload[forbidden] != nil {
				t.Errorf("%s leaked unrelated section %q", tc.path, forbidden)
			}
		}
	}
}
