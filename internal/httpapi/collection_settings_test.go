package httpapi

import (
	"encoding/json"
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

func TestSettingsRefuseAnyMissingField(t *testing.T) {
	f, _, _ := addonAPI(t)
	if err := f.db.Runs.InitializeCollectionSettings(f.ctx, model.DefaultCollectionWorkers); err != nil {
		t.Fatal(err)
	}
	for _, form := range []struct{ write, read, key, toggle string }{
		{"/api/public-access", "/api/public-access", "", "use_instance_debrid"},
		{"/api/settings/collections", "/api/settings/collections", "settings", "auto_resume_interrupted"},
		{"/api/aiosources/config", "/api/aiosources/controls", "config", "auto_seeders"},
	} {
		t.Run(form.write, func(t *testing.T) {
			read := func() map[string]json.RawMessage {
				t.Helper()
				response := f.request(http.MethodGet, form.read, "", true, "")
				var fields map[string]json.RawMessage
				if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &fields) != nil {
					t.Fatalf("read settings: %d %s", response.Code, response.Body)
				}
				if form.key == "" {
					return fields
				}
				var nested map[string]json.RawMessage
				if err := json.Unmarshal(fields[form.key], &nested); err != nil {
					t.Fatal(err)
				}
				return nested
			}
			save := func(fields map[string]json.RawMessage) *httptest.ResponseRecorder {
				t.Helper()
				body, err := json.Marshal(fields)
				if err != nil {
					t.Fatal(err)
				}
				return f.request(http.MethodPut, form.write, string(body), true, "")
			}
			saved := read()
			if _, ok := saved[form.toggle]; !ok {
				t.Fatalf("%s is not read back", form.toggle)
			}
			for name := range saved {
				partial := maps.Clone(saved)
				delete(partial, name)
				if response := save(partial); response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "Reload the page") {
					t.Fatalf("form without %s: %d %s", name, response.Code, response.Body)
				}
			}
			empty := maps.Clone(saved)
			empty[form.toggle] = json.RawMessage("null")
			if response := save(empty); response.Code != http.StatusBadRequest {
				t.Fatalf("null %s: %d %s", form.toggle, response.Code, response.Body)
			}
			if got := read(); !maps.EqualFunc(got, saved, func(a, b json.RawMessage) bool { return string(a) == string(b) }) {
				t.Fatalf("a refused form changed the settings: %s", got)
			}
			if response := save(saved); response.Code >= 300 {
				t.Fatalf("complete form refused: %d %s", response.Code, response.Body)
			}
		})
	}
}
