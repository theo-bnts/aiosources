package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestPublicStremioRevocationIsIndependentOfSearchAndBrowserCredentials(t *testing.T) {
	f, addon, _ := addonAPI(t)
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, `{"success":true,"data":{"id":1}}`)
	}))
	t.Cleanup(upstream.Close)
	addon.Providers.TBBase = upstream.URL
	access, err := f.db.PublicAccess(f.ctx)
	if err != nil || !access.StremioEnabled || access.StremioGeneration != 1 {
		t.Fatal("migration changed the existing Stremio policy", err)
	}
	access.Enabled, access.SearchEnabled, access.TorznabEnabled = true, true, true
	if err := f.db.SetPublicAccess(f.ctx, access); err != nil {
		t.Fatal(err)
	}
	send := func(path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", path, strings.NewReader(body)).WithContext(f.ctx)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "https://addon.example")
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, r)
		return w
	}
	body := `{"services":{"torbox":"synthetic-visitor-key"}}`
	response := send("/api/public/install", body)
	var original struct{ Credential, ManifestURL string }
	var payload struct {
		Credential  string `json:"credential"`
		ManifestURL string `json:"manifest_url"`
	}
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &payload) != nil {
		t.Fatal("initial installation failed", response.Code)
	}
	original.Credential, original.ManifestURL = payload.Credential, payload.ManifestURL
	manifestPath := strings.TrimPrefix(original.ManifestURL, "https://addon.example")
	if response := f.request("GET", manifestPath, "", false, ""); response.Code != 200 {
		t.Fatal("initial manifest failed", response.Code)
	}
	access, _ = f.db.PublicAccess(f.ctx)
	access.StremioEnabled = false
	if err := f.db.SetPublicAccess(f.ctx, access); err != nil {
		t.Fatal(err)
	}
	before := calls.Load()
	if response := send("/api/public/install", body); response.Code != 404 || calls.Load() != before {
		t.Fatal("disabled Stremio contacted the provider or created a link", response.Code)
	}
	if response := f.request("GET", manifestPath, "", false, ""); response.Code != 401 {
		t.Fatal("old manifest survived disabling", response.Code)
	}
	requestBody := fmt.Sprintf(`{"credential":%q}`, original.Credential)
	response = send("/api/public/credentials", requestBody)
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &payload) != nil || payload.ManifestURL != "" || payload.Credential == "" {
		t.Fatal("Search cannot reuse credentials independently", response.Code)
	}
	searchProfile, err := addon.Access.OpenPublicInstallation(f.ctx, "https://addon.example", payload.Credential)
	if err != nil {
		t.Fatal("browser credentials were revoked", err)
	}
	clear(searchProfile.Services)
	clear(searchProfile.Announces)
	// A caller cannot turn the Search credential endpoint into a Stremio bypass.
	if response := f.request("GET", "/public/stremio/"+payload.Credential+"/manifest.json", "", false, ""); response.Code != 401 {
		t.Fatal("Search credential bypassed disabled Stremio", response.Code)
	}
	access, _ = f.db.PublicAccess(f.ctx)
	access.StremioEnabled = true
	if err := f.db.SetPublicAccess(f.ctx, access); err != nil {
		t.Fatal(err)
	}
	if response := f.request("GET", manifestPath, "", false, ""); response.Code != 401 {
		t.Fatal("revoked manifest resurrected after re-enabling", response.Code)
	}
	response = send("/api/public/install", requestBody)
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &payload) != nil || payload.ManifestURL == original.ManifestURL {
		t.Fatal("new Stremio installation failed", response.Code)
	}
	if response := f.request("GET", strings.TrimPrefix(payload.ManifestURL, "https://addon.example"), "", false, ""); response.Code != 200 {
		t.Fatal("new manifest rejected", response.Code)
	}
	latest, err := f.db.PublicAccess(f.ctx)
	if err != nil || !latest.SearchEnabled || !latest.TorznabEnabled || latest.Generation != searchProfile.Generation {
		t.Fatal("Stremio changes affected other public connections", err)
	}
}

func TestPublicCredentialsWorkForStremioOnlyAccess(t *testing.T) {
	f, addon, _ := addonAPI(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"success":true,"data":{"id":1}}`)
	}))
	t.Cleanup(upstream.Close)
	addon.Providers.TBBase = upstream.URL
	access, err := f.db.PublicAccess(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	access.Enabled, access.StremioEnabled, access.SearchEnabled, access.TrendingEnabled, access.TorznabEnabled = true, true, false, false, false
	if err := f.db.SetPublicAccess(f.ctx, access); err != nil {
		t.Fatal(err)
	}
	send := func(path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", path, strings.NewReader(body)).WithContext(f.ctx)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "https://addon.example")
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, r)
		return w
	}
	res := send("/api/public/credentials", `{"services":{"torbox":"synthetic-visitor-key"}}`)
	var payload struct {
		Credential  string   `json:"credential"`
		Services    []string `json:"services"`
		ManifestURL string   `json:"manifest_url"`
	}
	if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &payload) != nil || payload.Credential == "" || payload.ManifestURL != "" {
		t.Fatalf("expected 200 credential save for Stremio-only public access, got %d %s", res.Code, res.Body.String())
	}
	install := send("/api/public/install", fmt.Sprintf(`{"credential":%q}`, payload.Credential))
	if install.Code != 200 || json.Unmarshal(install.Body.Bytes(), &payload) != nil || payload.ManifestURL == "" {
		t.Fatalf("expected saved credential to create Stremio link, got %d %s", install.Code, install.Body.String())
	}
}

func TestExistingPublicSettingsFormPreservesStremioUnlessExplicitlyChanged(t *testing.T) {
	f, _, _ := addonAPI(t)
	for _, stremio := range []bool{true, false} {
		access, err := f.db.PublicAccess(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		access.StremioEnabled = stremio
		if err := f.db.SetPublicAccess(f.ctx, access); err != nil {
			t.Fatal(err)
		}
		access, _ = f.db.PublicAccess(f.ctx)
		response := f.request("PUT", "/api/public-access", fmt.Sprintf(`{"revision":%d,"enabled":true}`, access.Revision), true, "")
		latest, err := f.db.PublicAccess(f.ctx)
		if response.Code != 204 || err != nil || latest.StremioEnabled != stremio || latest.StremioGeneration != access.StremioGeneration {
			t.Fatal("an older open form changed the Stremio policy", response.Code, err)
		}
	}
}

func TestPublicStremioDiscoveryManifestAndConfigure(t *testing.T) {
	f, _, _ := addonAPI(t)
	discoveryPaths := []string{"/manifest.json", "/configure"}
	expectNotFound := func(label string) {
		t.Helper()
		for _, path := range discoveryPaths {
			res := f.request(http.MethodGet, path, "", false, "")
			if res.Code != http.StatusNotFound || res.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("%s: expected 404 no-store for %s, got %d (%q)", label, path, res.Code, res.Header().Get("Cache-Control"))
			}
		}
	}

	expectNotFound("public access disabled")

	access, err := f.db.PublicAccess(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	access.Enabled = true
	access.StremioEnabled = false
	if err := f.db.SetPublicAccess(f.ctx, access); err != nil {
		t.Fatal(err)
	}
	expectNotFound("stremio disabled")

	access, _ = f.db.PublicAccess(f.ctx)
	access.StremioEnabled = true
	if err := f.db.SetPublicAccess(f.ctx, access); err != nil {
		t.Fatal(err)
	}

	preflight := f.request(http.MethodOptions, "/manifest.json", "", false, "")
	if preflight.Code != http.StatusNoContent || preflight.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("unexpected CORS preflight for /manifest.json: %d %q", preflight.Code, preflight.Header().Get("Access-Control-Allow-Origin"))
	}
	res := f.request(http.MethodGet, "/manifest.json", "", false, "")
	if res.Code != http.StatusOK || res.Header().Get("Access-Control-Allow-Origin") != "*" || res.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected manifest response: %d", res.Code)
	}
	var manifest struct {
		ID            string          `json:"id"`
		Name          string          `json:"name"`
		Description   string          `json:"description"`
		BehaviorHints map[string]bool `json:"behaviorHints"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &manifest); err != nil {
		t.Fatalf("invalid manifest JSON: %v", err)
	}
	const wantDescription = "Turn your online indexers into one self-hosted, offline-first local indexer for movies, series, games, software, music & books, with debrid and app connectors."
	if manifest.ID != "org.aiosources.v2" || manifest.Name != "AIOSources" || manifest.Description != wantDescription ||
		!manifest.BehaviorHints["configurable"] || !manifest.BehaviorHints["configurationRequired"] {
		t.Fatalf("unexpected discovery manifest: %#v", manifest)
	}

	redirect := f.request(http.MethodGet, "/configure", "", false, "")
	if redirect.Code != http.StatusSeeOther || redirect.Header().Get("Location") != "/public/connections/stremio" {
		t.Fatalf("unexpected configure redirect: %d %q", redirect.Code, redirect.Header().Get("Location"))
	}

	for _, removed := range []string{"/public/stremio/manifest.json", "/public/stremio/configure"} {
		res := f.request(http.MethodGet, removed, "", false, "")
		if res.Code != http.StatusNotFound {
			t.Fatalf("expected 404 for removed route %s, got %d", removed, res.Code)
		}
	}

	access, _ = f.db.PublicAccess(f.ctx)
	access.StremioEnabled = false
	if err := f.db.SetPublicAccess(f.ctx, access); err != nil {
		t.Fatal(err)
	}
	expectNotFound("stremio disabled again")
}
