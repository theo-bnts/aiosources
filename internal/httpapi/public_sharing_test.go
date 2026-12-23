package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestPublicSharingRoutesRequireTheirOwnCredentialAndPreservePrivateData(t *testing.T) {
	f, _, conn := addonAPI(t)
	for _, route := range []string{"/api/public-catalog", "/api/providers", "/api/secrets"} {
		if response := f.request("GET", route, "", false, ""); response.Code != 401 {
			t.Fatal("public administration route", route, response.Code)
		}
	}
	install := func(origin, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/public/catalogs/install", strings.NewReader(body)).WithContext(f.ctx)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, r)
		return w
	}
	if response := install("https://addon.example", `{}`); response.Code != 404 {
		t.Fatal("disabled catalog setup", response.Code)
	}
	access, _ := f.db.PublicAccess(f.ctx)
	access.Enabled, access.CatalogEnabled = true, false
	if err := f.db.SetPublicAccess(f.ctx, access); err != nil {
		t.Fatal(err)
	}
	response := f.request("GET", "/api/public/config", "", false, "")
	if strings.Contains(response.Body.String(), `"catalog_enabled":true`) || strings.Contains(response.Body.String(), `"catalog_fields"`) {
		t.Fatal("disabled catalog permission was ignored")
	}
	access, _ = f.db.PublicAccess(f.ctx)
	access.CatalogEnabled = true
	if err := f.db.SetPublicAccess(f.ctx, access); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(f.ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('alpha','https://private.invalid/?apikey=private-native-secret','{"title":"Example Alpha","size":10,"info_hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","download_url":"https://private.invalid/admin-download","magnet":"magnet:?tr=https://admin.invalid/passkey/announce"}'),('beta','two','{"title":"Example Beta","size":20}')`); err != nil {
		t.Fatal(err)
	}
	for _, origin := range []string{"", "https://untrusted.example"} {
		if response := install(origin, `{}`); response.Code != 403 {
			t.Fatal("setup origin bypassed", response.Code)
		}
	}
	for _, body := range []string{`{"announces":{"alpha":"https://secret.invalid/announce"}}`, `{"fields":["download_url"]}`, `{"services":{"torbox":"never-store"}}`} {
		if response := install("https://addon.example", body); response.Code < 400 {
			t.Fatal("unsafe catalog setup accepted")
		}
	}
	response = install("https://addon.example", `{"fields":["title","size"]}`)
	var connection struct {
		URL      string `json:"url"`
		Password string `json:"password"`
	}
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &connection) != nil || connection.Password == "" {
		t.Fatal("catalog setup failed", response.Code)
	}
	endpoint, err := url.Parse(connection.URL)
	if err != nil {
		t.Fatal(err)
	}
	if endpoint.RawQuery != "" || endpoint.Scheme != "https" || !strings.HasPrefix(endpoint.Path, "/public/catalogs/") {
		t.Fatal("generated connection is incompatible with remote catalogs")
	}
	if response = f.request("GET", endpoint.Path, "", true, ""); response.Code != 401 {
		t.Fatal("admin session replaced export credential", response.Code)
	}
	if response = f.request("GET", endpoint.Path, "", false, "wrong"); response.Code != 401 {
		t.Fatal("invalid password exported catalog", response.Code)
	}
	for _, method := range []string{"POST", "PUT", "DELETE"} {
		if response = f.request(method, endpoint.Path, "", false, connection.Password); response.Code != 405 {
			t.Fatal("catalog was not read-only", method, response.Code)
		}
	}
	response = f.request("GET", endpoint.Path+"?limit=1", "", false, connection.Password)
	var first, second model.CatalogEnvelope
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &first) != nil || len(first.Items) != 1 || first.NextCursor == "" || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("catalog first page", response.Code)
	}
	response = f.request("GET", endpoint.Path+"?cursor="+url.QueryEscape(first.NextCursor), "", false, connection.Password)
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &second) != nil || len(second.Items) != 1 || second.Checkpoint == "" || second.Items[0].ID == first.Items[0].ID {
		t.Fatal("catalog continuation", response.Code)
	}
	exported, _ := json.Marshal([]model.CatalogEnvelope{first, second})
	for _, private := range []string{"private-native-secret", "admin-download", "passkey", "magnet:", "info_hash"} {
		if strings.Contains(string(exported), private) {
			t.Fatal("catalog disclosed unselected or private data")
		}
	}
	if response = f.request("HEAD", endpoint.Path, "", false, connection.Password); response.Code != 200 || response.Body.Len() != 0 {
		t.Fatal("catalog HEAD did not remain read-only and bodyless", response.Code)
	}
	for _, query := range []string{"?fields=download_url", "?cursor=invalid", "?limit=0", "?limit=1&limit=2"} {
		if response = f.request("GET", endpoint.Path+query, "", false, connection.Password); response.Code != 400 {
			t.Fatal("invalid traversal accepted", query, response.Code)
		}
	}
	for _, route := range []string{"/api/public-catalog", "/api/shares", "/api/secrets"} {
		if response = f.request("GET", route, "", false, connection.Password); response.Code != 401 {
			t.Fatal("catalog password opened administration")
		}
	}
	for _, table := range []string{"shares", "share_requests", "secrets"} {
		var count int
		if err := conn.QueryRow(f.ctx, "SELECT count(*) FROM aiosources."+table).Scan(&count); err != nil || count != 0 {
			t.Fatal("visitor state was saved", table, err)
		}
	}
	var logs string
	if err := conn.QueryRow(f.ctx, `SELECT COALESCE(jsonb_agg(to_jsonb(l))::text,'[]') FROM aiosources.activity_logs l`).Scan(&logs); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs, "catalog.public_exported") || !strings.Contains(logs, "Public catalog page exported") || strings.Contains(logs, connection.Password) || strings.Contains(logs, endpoint.Path) || strings.Contains(logs, "private-native-secret") {
		t.Fatal("safe catalog diagnostics missing or leaking configuration")
	}
	access, _ = f.db.PublicAccess(f.ctx)
	access.CatalogEnabled = false
	if err := f.db.SetPublicAccess(f.ctx, access); err != nil {
		t.Fatal(err)
	}
	if response = f.request("GET", endpoint.Path, "", false, connection.Password); response.Code != 401 {
		t.Fatal("catalog permission revocation did not block issued links", response.Code)
	}
}

func TestPublicSharingAdminPolicyUsesRevisionAndCSRF(t *testing.T) {
	f, _, _ := addonAPI(t)
	response := f.request("GET", "/api/public-catalog", "", true, "")
	var data struct {
		Policy model.PublicCatalogPolicy `json:"policy"`
	}
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &data) != nil {
		t.Fatal("policy read", response.Code)
	}
	data.Policy.Fields = []string{"title"}
	data.Policy.CatalogEntities = model.CatalogEntities{Languages: true}
	body, _ := json.Marshal(data.Policy)
	r := httptest.NewRequest("PUT", "/api/public-catalog", strings.NewReader(string(body))).WithContext(f.ctx)
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(f.cookie)
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("policy update bypassed CSRF", w.Code)
	}
	if response = f.request("PUT", "/api/public-catalog", string(body), true, ""); response.Code != 204 {
		t.Fatal("policy update", response.Code)
	}
	if response = f.request("PUT", "/api/public-catalog", string(body), true, ""); response.Code != 409 {
		t.Fatal("stale policy overwrote newer choices", response.Code)
	}
	data.Policy.Revision++
	data.Policy.Sources = []string{"not-configured"}
	body, _ = json.Marshal(data.Policy)
	if response = f.request("PUT", "/api/public-catalog", string(body), true, ""); response.Code != 422 {
		t.Fatal("unknown selected source accepted", response.Code)
	}
}

func TestTrustedCatalogPolicyAndPublicCacheOnlyV4Feed(t *testing.T) {
	f, _, conn := addonAPI(t)
	if response := f.request("GET", "/api/trusted-catalog", "", false, ""); response.Code != 401 {
		t.Fatal("trusted policy route lacked auth", response.Code)
	}
	response := f.request("GET", "/api/trusted-catalog", "", true, "")
	var data struct {
		Policy model.PublicCatalogPolicy `json:"policy"`
	}
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &data) != nil {
		t.Fatal("trusted policy read", response.Code)
	}
	data.Policy.CatalogEntities = model.CatalogEntities{Metadata: true}
	data.Policy.Fields = []string{"title"}
	body, _ := json.Marshal(data.Policy)
	r := httptest.NewRequest("PUT", "/api/trusted-catalog", strings.NewReader(string(body))).WithContext(f.ctx)
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(f.cookie)
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("trusted policy bypassed CSRF", w.Code)
	}
	if response = f.request("PUT", "/api/trusted-catalog", string(body), true, ""); response.Code != 204 {
		t.Fatal("trusted policy update", response.Code)
	}
	if response = f.request("PUT", "/api/trusted-catalog", string(body), true, ""); response.Code != 409 {
		t.Fatal("stale trusted policy overwrote newer choices", response.Code)
	}

	// Configure public policy to cache-only for TorBox only.
	pubResp := f.request("GET", "/api/public-catalog", "", true, "")
	var pubData struct {
		Policy model.PublicCatalogPolicy `json:"policy"`
	}
	if pubResp.Code != 200 || json.Unmarshal(pubResp.Body.Bytes(), &pubData) != nil {
		t.Fatal("public policy read", pubResp.Code)
	}
	pubData.Policy.Fields = nil
	pubData.Policy.CatalogEntities = model.CatalogEntities{Torrents: model.CatalogTorrentsPtr(false), Availability: true, AvailabilityServices: []string{"torbox"}}
	pubBody, _ := json.Marshal(pubData.Policy)
	if response = f.request("PUT", "/api/public-catalog", string(pubBody), true, ""); response.Code != 204 {
		t.Fatal("public cache-only policy update", response.Code)
	}
	access, _ := f.db.PublicAccess(f.ctx)
	access.Enabled, access.CatalogEnabled = true, true
	if err := f.db.SetPublicAccess(f.ctx, access); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(f.ctx, `INSERT INTO aiosources.aio_shared_availability(service,hash,cached,checked_at,files) VALUES
 ('torbox','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',true,now(),'[{"path":"Example.mkv","size":100}]'),
 ('alldebrid','bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb',true,now(),'[{"path":"Other.mkv","size":100}]')`); err != nil {
		t.Fatal(err)
	}
	install := httptest.NewRequest("POST", "/api/public/catalogs/install", strings.NewReader(`{"catalog_entities":{"torrents":false,"availability":true,"availability_services":["torbox"]}}`)).WithContext(f.ctx)
	install.Header.Set("Content-Type", "application/json")
	install.Header.Set("Origin", "https://addon.example")
	iw := httptest.NewRecorder()
	f.handler.ServeHTTP(iw, install)
	var connection struct {
		URL      string `json:"url"`
		Password string `json:"password"`
	}
	if iw.Code != 200 || json.Unmarshal(iw.Body.Bytes(), &connection) != nil {
		t.Fatal("cache-only install failed", iw.Code, iw.Body.String())
	}
	endpoint, _ := url.Parse(connection.URL)
	// A valid password with no common data is a selection problem. Keep the
	// access challenge for invalid credentials even with the same selection.
	mismatch := f.request("GET", endpoint.Path, "", false, connection.Password)
	var failure errorResponse
	if mismatch.Code != 422 || mismatch.Header().Get("WWW-Authenticate") != "" || json.Unmarshal(mismatch.Body.Bytes(), &failure) != nil || failure.Code != "catalog_selection_mismatch" {
		t.Fatalf("torrent-only request to a cache-only share returned %d (%q)", mismatch.Code, failure.Code)
	}
	denied := f.request("GET", endpoint.Path, "", false, "invalid-password")
	if denied.Code != 401 || denied.Header().Get("WWW-Authenticate") == "" || strings.Contains(denied.Body.String(), failure.Code) {
		t.Fatalf("invalid credentials returned %d", denied.Code)
	}
	req := httptest.NewRequest("GET", endpoint.Path, nil).WithContext(f.ctx)
	req.Header.Set("Authorization", "Bearer "+connection.Password)
	req.Header.Set(model.CatalogEntitiesHeader, "no_torrents,availability")
	req.Header.Set(model.CatalogAvailabilityServicesHeader, "torbox")
	fw := httptest.NewRecorder()
	f.handler.ServeHTTP(fw, req)
	var env model.CatalogEnvelope
	if fw.Code != 200 || json.Unmarshal(fw.Body.Bytes(), &env) != nil || env.Version != 4 || len(env.Items) != 0 || len(env.Supplement.Availability) != 1 || env.Supplement.Availability[0].Service != "torbox" {
		t.Fatalf("unexpected v4 cache-only feed response: code=%d body=%s", fw.Code, fw.Body.String())
	}
	if vary := fw.Header().Get("Vary"); !strings.Contains(vary, model.CatalogAvailabilityServicesHeader) || !strings.Contains(vary, model.CatalogProtocolHeader) {
		t.Fatalf("Vary header misses a negotiation header: %q", vary)
	}
	// Invalid service header is rejected with 400.
	bad := httptest.NewRequest("GET", endpoint.Path, nil).WithContext(f.ctx)
	bad.Header.Set("Authorization", "Bearer "+connection.Password)
	bad.Header.Set(model.CatalogEntitiesHeader, "no_torrents,availability")
	bad.Header.Set(model.CatalogAvailabilityServicesHeader, "realdebrid")
	bw := httptest.NewRecorder()
	f.handler.ServeHTTP(bw, bad)
	if bw.Code != 400 {
		t.Fatalf("invalid availability service header returned %d", bw.Code)
	}
	// Trusted user config receives trusted_catalog_policy (title + metadata), not public cache-only policy.
	password := "synthetic-trusted-password-1234"
	hash, err := hashTrustedPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.SaveTrustedUser(f.ctx, model.TrustedUser{Email: "trusted@example.invalid", Enabled: true, TrustedPermissions: model.TrustedPermissions{CatalogEnabled: true}}, hash); err != nil {
		t.Fatal(err)
	}
	login := httptest.NewRequest("POST", "/api/trusted/login", strings.NewReader(`{"email":"trusted@example.invalid","password":"`+password+`"}`)).WithContext(f.ctx)
	login.Header.Set("Content-Type", "application/json")
	login.Header.Set("Origin", "https://addon.example")
	lw := httptest.NewRecorder()
	f.handler.ServeHTTP(lw, login)
	if lw.Code != 200 {
		t.Fatal("trusted login failed", lw.Code, lw.Body.String())
	}
	cfgReq := httptest.NewRequest("GET", "/api/trusted/config", nil).WithContext(f.ctx)
	for _, c := range lw.Result().Cookies() {
		cfgReq.AddCookie(c)
	}
	cw := httptest.NewRecorder()
	f.handler.ServeHTTP(cw, cfgReq)
	if cw.Code != 200 || !strings.Contains(cw.Body.String(), `"metadata":true`) || strings.Contains(cw.Body.String(), `"torrents":false`) {
		t.Fatalf("trusted config did not return trusted_catalog_policy: code=%d body=%s", cw.Code, cw.Body.String())
	}
}
