package httpapi

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/theo-bnts/aiosources/internal/connectors"
	"github.com/theo-bnts/aiosources/internal/jobs"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/providers"
)

func TestCollectionSettingsRejectUntrustedInvalidAndStaleWrites(t *testing.T) {
	fixture := newSecurityFixture(t)
	if err := fixture.db.Runs.InitializeCollectionSettings(fixture.ctx, model.DefaultCollectionWorkers); err != nil {
		t.Fatal(err)
	}
	registry, err := providers.New(t.TempDir(), connectors.Validate)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	fixture.handler, err = New(Options{Store: fixture.db, Providers: registry, Jobs: jobs.New(fixture.db, registry, nil, 1), Vault: fixture.vault,
		AdminPassword: "synthetic-test-password", PublicURL: "https://admin.example", Frontend: fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("panel")}}})
	if err != nil {
		t.Fatal(err)
	}
	const path = "/api/settings/collections"
	for _, protected := range []string{path, "/api/settings/runtime/debrid", "/api/settings/runtime/outgoing", "/api/settings/runtime/connections", "/api/settings/runtime/history"} {
		for _, method := range []string{http.MethodGet, http.MethodPut} {
			if response := fixture.request(method, protected, nil, nil); response.Code != http.StatusUnauthorized {
				t.Fatalf("unauthenticated %s %s: %d", method, protected, response.Code)
			}
		}
	}
	cookie := fixture.login(t, "")
	readOverview := func(t *testing.T) model.CollectionOverview {
		t.Helper()
		response := fixture.request(http.MethodGet, path, nil, cookie)
		var overview model.CollectionOverview
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &overview) != nil {
			t.Fatalf("read settings: %d %s", response.Code, response.Body.String())
		}
		return overview
	}
	initial := readOverview(t)
	desired := initial.Settings
	desired.Workers = 32
	encoded, err := json.Marshal(desired)
	if err != nil {
		t.Fatal(err)
	}
	validBody := string(encoded)
	withoutCSRF := httptest.NewRequest(http.MethodPut, "https://admin.example"+path, strings.NewReader(validBody)).WithContext(fixture.ctx)
	withoutCSRF.AddCookie(cookie)
	withoutCSRF.Header.Set("Content-Type", "application/json")
	withoutCSRF.Header.Set("Origin", "https://admin.example")
	response := httptest.NewRecorder()
	fixture.handler.ServeHTTP(response, withoutCSRF)
	if response.Code != http.StatusForbidden || readOverview(t) != initial {
		t.Fatalf("request without CSRF changed settings: %d", response.Code)
	}
	for _, test := range []struct {
		name   string
		field  string
		value  any
		remove bool
	}{
		{"missing workers", "workers", nil, true},
		{"null workers", "workers", nil, false},
		{"missing revision", "revision", nil, true},
		{"zero workers", "workers", 0, false},
		{"excess workers", "workers", 33, false},
		{"zero revision", "revision", 0, false},
		{"fractional workers", "workers", 1.5, false},
		{"string revision", "revision", "1", false},
		{"unknown field", "extra", true, false},
		{"excess retries", "max_quota_retries", 11, false},
		{"negative quota wait", "max_quota_wait_seconds", -1, false},
		{"invalid recovery value", "auto_resume_interrupted", "false", false},
		{"negative progress threshold", "no_progress_requests", -1, false},
		{"invalid progress action", "no_progress_action", "ignore", false},
		{"retired timeout default", "default_request_timeout_seconds", 90, false},
		{"retired preview default", "default_preview_pages", 5, false},
		{"retired page default", "default_max_pages", 5, false},
		{"retired duration default", "default_max_duration_seconds", 30, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var body map[string]any
			if err := json.Unmarshal(encoded, &body); err != nil {
				t.Fatal(err)
			}
			if test.remove {
				delete(body, test.field)
			} else {
				body[test.field] = test.value
			}
			response := fixture.request(http.MethodPut, path, body, cookie)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("invalid settings accepted: %d %s", response.Code, response.Body.String())
			}
			if got := readOverview(t); got != initial {
				t.Fatalf("invalid input changed collection state: %+v", got)
			}
		})
	}
	if _, err := fixture.db.Runs.CreateRun(fixture.ctx, model.Run{ProviderID: "settings-api", Config: model.Provider{ID: "settings-api"}, Mode: model.ModeFull}); err != nil {
		t.Fatal(err)
	}
	response = fixture.request(http.MethodPut, path, json.RawMessage(validBody), cookie)
	var saved model.CollectionOverview
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &saved) != nil {
		t.Fatalf("save settings: %d %s", response.Code, response.Body.String())
	}
	if saved.Settings.Workers != 32 || saved.Settings.Revision <= initial.Settings.Revision || saved.Running != 0 || saved.Queued != 1 {
		t.Fatalf("save did not return updated settings and current work: %+v", saved)
	}
	if got := readOverview(t); got != saved {
		t.Fatalf("saved settings were not durable: %+v", got)
	}
	stale := initial.Settings
	stale.Workers = 1
	response = fixture.request(http.MethodPut, path, stale, cookie)
	if response.Code != http.StatusConflict {
		t.Fatalf("stale settings accepted: %d %s", response.Code, response.Body.String())
	}
	if got := readOverview(t); got != saved {
		t.Fatalf("stale revision overwrote saved state: %+v", got)
	}
}

// requireCompleteForm checks that a saved form is refused without any one of its
// options, then accepted whole. Its revision proves that no refusal saved anything.
func (f sharingAPIFixture) requireCompleteForm(t *testing.T, path string, form map[string]any, nested ...string) {
	t.Helper()
	save := func(fields map[string]any) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		return f.request(http.MethodPut, path, string(body), true, "")
	}
	refused := func(name string, fields map[string]any) {
		t.Helper()
		if response := save(fields); response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "Reload the page") {
			t.Fatalf("form without %s: %d %s", name, response.Code, response.Body)
		}
	}
	withoutEach := func(prefix string, fields map[string]any, wrap func(map[string]any) map[string]any) {
		t.Helper()
		if len(fields) == 0 {
			t.Fatalf("no option to remove in %q", prefix)
		}
		for name, value := range fields {
			partial := maps.Clone(fields)
			delete(partial, name)
			refused(prefix+name, wrap(partial))
			if _, ok := value.(bool); ok {
				partial[name] = nil
				refused("a value for "+prefix+name, wrap(partial))
			}
		}
	}
	withoutEach("", form, func(fields map[string]any) map[string]any { return fields })
	for _, group := range nested {
		options, _ := form[group].(map[string]any)
		withoutEach(group+".", options, func(fields map[string]any) map[string]any {
			whole := maps.Clone(form)
			whole[group] = fields
			return whole
		})
	}
	if response := save(form); response.Code >= 300 {
		t.Fatalf("complete form refused: %d %s", response.Code, response.Body)
	}
}

func TestSettingsRefuseAnyMissingField(t *testing.T) {
	f, _, _ := addonAPI(t)
	if err := f.db.Runs.InitializeCollectionSettings(f.ctx, model.DefaultCollectionWorkers); err != nil {
		t.Fatal(err)
	}
	for _, form := range []struct {
		write, read, key string
		nested           []string
	}{
		{write: "/api/public-access"},
		{write: "/api/settings/collections", key: "settings"},
		{write: "/api/aiosources/config", read: "/api/aiosources/controls", key: "config"},
		{write: "/api/settings/network", nested: []string{"incoming", "public_limits"}},
		{write: "/api/settings/security/virustotal", key: "settings"},
		{write: "/api/public-catalog", key: "policy"},
		{write: "/api/trusted-catalog", key: "policy"},
		{write: "/api/settings/storage", key: "settings", nested: []string{"options"}},
		{write: "/api/settings/storage/indexes", nested: []string{"values"}},
		{write: "/api/settings/storage/retention", nested: []string{"days"}},
		{write: "/api/settings/runtime/debrid", nested: []string{"values"}},
	} {
		t.Run(form.write, func(t *testing.T) {
			if form.read == "" {
				form.read = form.write
			}
			response := f.request(http.MethodGet, form.read, "", true, "")
			var saved map[string]any
			if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &saved) != nil {
				t.Fatalf("read settings: %d %s", response.Code, response.Body)
			}
			if form.key != "" {
				saved, _ = saved[form.key].(map[string]any)
			}
			delete(saved, "status") // Reported with the indexes, never saved.
			f.requireCompleteForm(t, form.write, saved, form.nested...)
		})
	}
}

func TestCompleteFormCoversListsAndNamedEntries(t *testing.T) {
	type form struct {
		Trackers map[string]model.AIOTracker `json:"trackers"`
		Proxies  []model.NetworkProxy        `json:"proxies"`
	}
	const tracker, proxy = `"private":true,"announce_secret":"example"`, `"id":"relay","name":"Relay","url":"http://127.0.0.1:9"`
	for _, test := range []struct {
		name, tracker, proxy string
		want                 bool
	}{
		{"complete", tracker, proxy + `,"enabled":false`, true},
		{"announce secret missing", `"private":true`, proxy + `,"enabled":false`, false},
		{"proxy state missing", tracker, proxy, false},
		{"proxy state without a value", tracker, proxy + `,"enabled":null`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			data := []byte(fmt.Sprintf(`{"trackers":{"source":{%s}},"proxies":[{%s}]}`, test.tracker, test.proxy))
			var decoded form
			if err := json.Unmarshal(data, &decoded); err != nil {
				t.Fatal(err)
			}
			if got := completeJSON(data, &decoded); got != test.want {
				t.Fatalf("complete: %t", got)
			}
		})
	}
}

func TestSavedItemsRefuseAnyMissingField(t *testing.T) {
	f, _, conn := addonAPI(t)
	if response := f.request(http.MethodPut, "/api/secrets/hook", `{"value":"https://alerts.example/hook","revision":0}`, true, ""); response.Code != http.StatusNoContent {
		t.Fatalf("save secret: %d %s", response.Code, response.Body)
	}
	create := func(t *testing.T, path, body string) (id string, form map[string]any) {
		t.Helper()
		response := f.request(http.MethodPost, path, body, true, "")
		var created map[string]any
		if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &created) != nil || json.Unmarshal([]byte(body), &form) != nil {
			t.Fatalf("create: %d %s", response.Code, response.Body)
		}
		if share, ok := created["share"].(map[string]any); ok {
			created = share
		}
		form["revision"] = created["revision"]
		return created["id"].(string), form
	}
	for _, item := range []struct{ path, body string }{
		{"/api/trusted-users", `{"email":"reader@mail.example","enabled":false,"trending_enabled":true,"seeders_enabled":true,"search_enabled":true,"stremio_enabled":true,"torznab_enabled":true,"catalog_enabled":true,"alerts_enabled":true,"use_instance_debrid":true,"use_instance_announces":true,"password":"synthetic trusted password"}`},
		{"/api/notifications/channels", `{"name":"Example","type":"webhook","enabled":true,"is_default":true,"allow_trusted":false,"config":{},"secret_ref":"hook","header_secret_ref":""}`},
		{"/api/shares", `{"catalog_entities":{"metadata":true},"torznab_preferences":null,"stream_preferences":null,"media_types":[],"name":"Example","enabled":true,"scope":"all","source_ids":[],"fields":["title"],"expires_at":null,"requests_per_minute":60,"max_concurrent_downloads":2}`},
		{"/api/torznab/endpoints", `{"catalog_entities":{},"torznab_preferences":{"cached_only":true},"stream_preferences":null,"media_types":["movie"],"name":"Example","enabled":true,"scope":"all","source_ids":[],"fields":[],"expires_at":null,"requests_per_minute":60,"max_concurrent_downloads":2}`},
		{"/api/stremio/connections", `{"catalog_entities":{},"torznab_preferences":null,"stream_preferences":{"language":"","mode":"all"},"media_types":[],"name":"Example","enabled":true,"scope":"all","source_ids":[],"fields":[],"expires_at":null,"requests_per_minute":60,"max_concurrent_downloads":2}`},
	} {
		t.Run(item.path, func(t *testing.T) {
			id, form := create(t, item.path, item.body)
			delete(form, "password") // Left empty to keep the saved one.
			f.requireCompleteForm(t, item.path+"/"+id, form)
		})
	}
	channel, _ := create(t, "/api/notifications/channels", `{"name":"Alerts","type":"webhook","config":{},"secret_ref":"hook"}`)
	movie := insertTestWork(t, f, conn, "movie", "90001", "Example Voyage", 2028)
	alert, form := create(t, "/api/alerts", fmt.Sprintf(`{"work_id":%d,"channel_id":%q,"filters":{"language":"fr"}}`, movie, channel))
	delete(form, "work_id") // An alert keeps its title.
	f.requireCompleteForm(t, "/api/alerts/"+alert, form)
}
