package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestAuthenticationPolicyControlsNewSessions(t *testing.T) {
	f := newSecurityFixture(t)
	policy, _ := f.db.Runtime.RuntimeSection(f.ctx, "security")
	policy.Values["session_hours"], policy.Values["session_limit"] = 1, 1
	if err := f.db.Runtime.UpdateRuntimeSection(f.ctx, "security", policy); err != nil {
		t.Fatal(err)
	}
	cookie := f.login(t, "")
	if cookie.MaxAge != 3600 || time.Until(cookie.Expires) < 3598*time.Second || time.Until(cookie.Expires) > time.Hour {
		t.Fatal("cookie duration ignores saved policy")
	}
	sessions, err := f.db.ListAdminSessions(f.ctx, "")
	if err != nil || len(sessions) != 1 || sessions[0].ExpiresAt.Sub(cookie.Expires) > time.Second {
		t.Fatal("session and cookie deadlines differ", err)
	}
	next := f.login(t, "")
	for value, want := range map[*http.Cookie]bool{cookie: false, next: true} {
		if response := f.request(http.MethodGet, "/api/session", nil, value); strings.Contains(response.Body.String(), `"authenticated":true`) != want {
			t.Fatal("a sign-in at the limit must close the session opened first", want, response.Body)
		}
	}
}

func TestConfiguredSignInLimitIsEnforcedBeforePasswordWork(t *testing.T) {
	f := newSecurityFixture(t)
	f.auth.clientAddress = func(*http.Request) string { return "192.0.2.1" }
	policy, _ := f.db.Runtime.RuntimeSection(f.ctx, "security")
	policy.Values["login_per_minute"] = 1
	if err := f.db.Runtime.UpdateRuntimeSection(f.ctx, "security", policy); err != nil {
		t.Fatal(err)
	}
	if response := f.request(http.MethodPost, "/api/login", map[string]string{"password": "incorrect-synthetic-password"}, nil); response.Code != http.StatusUnauthorized {
		t.Fatal(response.Code)
	}
	if response := f.request(http.MethodPost, "/api/login", map[string]string{"password": "synthetic-test-password"}, nil); response.Code != http.StatusTooManyRequests {
		t.Fatal("per-address limit ignored", response.Code)
	}
}

func TestGlobalSignInLimitIsSharedBetweenAuthenticationInstances(t *testing.T) {
	f := newSecurityFixture(t)
	policy, _ := f.db.Runtime.RuntimeSection(f.ctx, "security")
	policy.Values["login_per_minute"], policy.Values["login_global_per_minute"] = 1, 1
	if err := f.db.Runtime.UpdateRuntimeSection(f.ctx, "security", policy); err != nil {
		t.Fatal(err)
	}
	other, err := newAuthentication("synthetic-test-password", "https://admin.example.test", f.db)
	if err != nil {
		t.Fatal(err)
	}
	if response := f.request(http.MethodPost, "/api/login", map[string]string{"password": "incorrect-synthetic-password"}, nil); response.Code != 401 {
		t.Fatal(response.Code)
	}
	attempt := func(address string) int {
		r := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/login", strings.NewReader(`{"password":"incorrect-synthetic-password"}`)).WithContext(f.ctx)
		r.RemoteAddr = address
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		other.loginHandler(w, r)
		return w.Code
	}
	if code := attempt("198.51.100.2:1234"); code != http.StatusUnauthorized {
		t.Fatal("the total refused the first attempt of an address", code)
	}
	if code := attempt("198.51.100.2:1234"); code != http.StatusTooManyRequests {
		t.Fatal("another process bypassed the shared authentication limit", code)
	}
}

func TestStrangersCannotLockAnyoneOutOfSigningIn(t *testing.T) {
	f, _, _ := addonAPI(t)
	if created := f.request("POST", "/api/trusted-users", `{"email":"reader@example.invalid","password":"synthetic trusted password","enabled":true,"search_enabled":true}`, true, ""); created.Code != http.StatusCreated {
		t.Fatal(created.Code, created.Body)
	}
	login := func(address, path, proof string) int {
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(proof)).WithContext(f.ctx)
		r.RemoteAddr = address
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, r)
		return w.Code
	}
	for section, limits := range map[string]map[string]int{
		"security":         {"login_per_minute": 2, "login_global_per_minute": 3},
		"trusted_security": {"login_per_minute": 2, "login_account_per_minute": 2, "login_global_per_minute": 3},
	} {
		policy, err := f.db.Runtime.RuntimeSection(f.ctx, section)
		if err != nil {
			t.Fatal(err)
		}
		maps.Copy(policy.Values, limits)
		if err := f.db.Runtime.UpdateRuntimeSection(f.ctx, section, policy); err != nil {
			t.Fatal(err)
		}
	}
	for path, proofs := range map[string][2]string{
		"/api/login":         {`{"password":"wrong"}`, `{"password":"synthetic-admin-password"}`},
		"/api/trusted/login": {`{"email":"reader@example.invalid","password":"wrong"}`, `{"email":"reader@example.invalid","password":"synthetic trusted password"}`},
	} {
		for host := range 4 {
			login(fmt.Sprintf("198.51.100.%d:4000", host+1), path, proofs[0])
		}
		for host, want := range []int{http.StatusUnauthorized, http.StatusTooManyRequests} {
			if code := login(fmt.Sprintf("[2001:db8:1:2::%x]:4000", host+1), path, proofs[0]); code != want {
				t.Fatal("one IPv6 network was not counted as one address", path, host, code)
			}
		}
		if code := login("203.0.113.7:4000", path, proofs[1]); code != http.StatusOK {
			t.Fatal("strangers blocked a valid sign-in", path, code)
		}
	}
}

func TestDownloadPolicyKeepsIssuedLinksAndControlsActualTransferDeadline(t *testing.T) {
	f, addon, _ := addonAPI(t)
	policy, _ := f.db.Runtime.RuntimeSection(f.ctx, "downloads")
	policy.Values["ticket_minutes"], policy.Values["duration_hours"] = 30, 1
	if err := f.db.Runtime.UpdateRuntimeSection(f.ctx, "downloads", policy); err != nil {
		t.Fatal(err)
	}
	s := &server{options: Options{Store: f.db, Vault: addon.Vault}, files: make(chan struct{}, 1)}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(f.ctx), 3*time.Hour)
	defer cancel()
	r := httptest.NewRequest(http.MethodGet, "/issue", nil).WithContext(context.WithValue(ctx, sessionContextKey{}, session{id: "synthetic-session"}))
	w := httptest.NewRecorder()
	s.writeCatalogDownload(w, r, model.CatalogDownload{Status: "ready", URL: "https://cdn.example/ready"}, nil)
	var result model.CatalogDownload
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil {
		t.Fatal("ticket issuance failed", w.Code)
	}
	sealed, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(result.URL, "/api/catalog-downloads/"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := addon.Vault.Open(catalogFilePurpose, sealed)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(data)
	var ticket catalogFileTicket
	if json.Unmarshal(data, &ticket) != nil || ticket.Expires-time.Now().Unix() < 1798 || ticket.Expires-time.Now().Unix() > 1800 {
		t.Fatal("ticket expiry ignores saved policy")
	}
	s.fileClient = &http.Client{Transport: catalogFileRoundTrip(func(request *http.Request) (*http.Response, error) {
		deadline, ok := request.Context().Deadline()
		if !ok || time.Until(deadline) < 3598*time.Second || time.Until(deadline) > time.Hour {
			t.Error("actual transfer deadline ignored")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Length": []string{"3"}}, Body: io.NopCloser(strings.NewReader("abc")), Request: request}, nil
	})}
	// A smaller validity applies to newly issued links. It must not invalidate
	// an authenticated, already-issued link whose fixed expiry is still valid.
	policy, _ = f.db.Runtime.RuntimeSection(f.ctx, "downloads")
	policy.Values["ticket_minutes"] = 1
	if err := f.db.Runtime.UpdateRuntimeSection(f.ctx, "downloads", policy); err != nil {
		t.Fatal(err)
	}
	r.SetPathValue("token", strings.TrimPrefix(result.URL, "/api/catalog-downloads/"))
	delivery := &publicDeadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	s.catalogFile(delivery, r)
	if delivery.Code != 200 || delivery.Body.String() != "abc" || time.Until(delivery.deadline) < 3598*time.Second || time.Until(delivery.deadline) > time.Hour {
		t.Fatal("issued link or transfer deadline changed", delivery.Code)
	}
}

func TestSourceDefinitionLimitDoesNotInvalidateSavedDefinitions(t *testing.T) {
	f, _, _ := addonAPI(t)
	definition := `{"version":1,"id":"size-test","name":"Size test","adapter":"json","url":"https://source.example.invalid/api","enabled":false,"http":{"items_path":"/items"},"mapping":{"id":"/id","fields":{"title":"/title"}},"options":{"note":"` + strings.Repeat("x", 17*1024) + `"}}`
	body, _ := json.Marshal(map[string]string{"json": definition})
	if response := f.request(http.MethodPut, "/api/providers/size-test", string(body), true, ""); response.Code != 200 {
		t.Fatal("could not save initial source", response.Code)
	}
	policy, _ := f.db.Runtime.RuntimeSection(f.ctx, "payloads")
	policy.Values["source_kib"] = 16
	if err := f.db.Runtime.UpdateRuntimeSection(f.ctx, "payloads", policy); err != nil {
		t.Fatal(err)
	}
	if response := f.request(http.MethodGet, "/api/providers/size-test", "", true, ""); response.Code != 200 {
		t.Fatal("saved definition became unreadable", response.Code)
	}
	for method, endpoint := range map[string]string{http.MethodPut: "/api/providers/size-test", http.MethodPost: "/api/providers/validate"} {
		if response := f.request(method, endpoint, string(body), true, ""); response.Code != 422 || !strings.Contains(response.Body.String(), "16 KiB") {
			t.Fatal("definition write limit ignored", response.Code)
		}
	}
}

// Queueing a large catalog again can outlast a proxy: the answer must not wait
// for it, and the work must finish without the request.
func TestSavedMatchingThresholdsAreAppliedAfterTheResponse(t *testing.T) {
	f, _, conn := addonAPI(t)
	if _, err := conn.Exec(f.ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('synthetic','1','{"title":"Example Film"}');
DELETE FROM aiosources.aio_match_queue`); err != nil {
		t.Fatal(err)
	}
	policy, err := f.db.Runtime.RuntimeSection(f.ctx, "matching")
	if err != nil {
		t.Fatal(err)
	}
	policy.Values["minimum_similarity"] = 100
	body, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	batch, err := conn.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = batch.Rollback(context.Background()) }()
	if _, err = batch.Exec(f.ctx, `SELECT 1 FROM aiosources.aio_state FOR SHARE`); err != nil {
		t.Fatal(err)
	}
	request, cancel := context.WithTimeout(f.ctx, 5*time.Second)
	f.ctx = request
	w := f.request(http.MethodPut, "/api/settings/runtime/matching", string(body), true, "")
	cancel()
	if w.Code != http.StatusOK {
		t.Fatal("saving waited for identification", w.Code, w.Body.String())
	}
	if err = batch.Rollback(context.Background()); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var queued int
		if err = conn.QueryRow(context.Background(), `SELECT count(*) FROM aiosources.aio_match_queue`).Scan(&queued); err != nil {
			t.Fatal(err)
		}
		if queued == 1 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("saved thresholds were never applied")
		}
	}
}
