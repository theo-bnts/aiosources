package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/virustotal"
)

func TestCatalogDownloadDualStreamVirusTotalAndClientDirect(t *testing.T) {
	f, addon, _ := addonAPI(t)
	if err := addon.Vault.PutAtRevision(f.ctx, "vt-api-key", "fake-vt-secret-key", 0); err != nil {
		t.Fatal(err)
	}
	vtCfg, err := f.db.Connections.VirusTotalSettings(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	vtCfg.Enabled = true
	vtCfg.APIKeySecret = "vt-api-key"
	vtCfg.RequestsPerMinute = 60
	if err := f.db.Connections.UpdateVirusTotalSettings(f.ctx, vtCfg); err != nil {
		t.Fatal(err)
	}
	// Secret referenced by VirusTotal must be protected against deletion.
	if err := addon.Vault.DeleteAtRevision(f.ctx, "vt-api-key", 1); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("expected ErrConflict deleting referenced VT secret, got %v", err)
	}

	payload := bytes.Repeat([]byte("dual-stream-payload-"), 2048) // 40 KiB
	sum := sha256.Sum256(payload)
	wantSHA := hex.EncodeToString(sum[:])

	var uploadMu sync.Mutex
	var uploaded []byte
	var uploadContentLen int64
	vtServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-apikey") != "fake-vt-secret-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/files":
			_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			raw, _ := io.ReadAll(r.Body)
			mr := multipart.NewReader(bytes.NewReader(raw), params["boundary"])
			part, err := mr.NextPart()
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			data, _ := io.ReadAll(part)
			uploadMu.Lock()
			uploadContentLen = r.ContentLength
			uploaded = data
			uploadMu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"id": "an-1"}})
		case "/analyses/an-1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"attributes": map[string]any{
						"status": "completed",
						"date":   time.Now().Unix(),
						"stats": map[string]any{
							"malicious":  0,
							"suspicious": 0,
							"undetected": 66,
							"harmless":   2,
							"timeout":    1,
						},
					},
				},
				"meta": map[string]any{"file_info": map[string]any{"sha256": wantSHA, "size": len(payload)}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer vtServer.Close()

	auth, err := newAuthentication("synthetic-admin-password", "https://addon.example", f.db)
	if err != nil {
		t.Fatal(err)
	}
	vtMgr := virustotal.NewManager(f.db.Connections, addon.Vault.Resolve, http.DefaultTransport)
	vtMgr.BaseURL = vtServer.URL
	vtMgr.InitialPollDelay = 15 * time.Millisecond
	vtMgr.MinPollInterval = 15 * time.Millisecond
	vtMgr.MaxPollDuration = 10 * time.Second
	t.Cleanup(func() { _ = vtMgr.Shutdown(context.Background()) })

	var upstreamHits atomic.Int32
	s := &server{
		options:    Options{Store: f.db, Vault: addon.Vault},
		auth:       auth,
		files:      make(chan struct{}, 2),
		virustotal: vtMgr,
		fileClient: &http.Client{Transport: catalogFileRoundTrip(func(r *http.Request) (*http.Response, error) {
			upstreamHits.Add(1)
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewReader(payload)),
				Header: http.Header{
					"Content-Length":      []string{strconv.Itoa(len(payload))},
					"Content-Disposition": []string{`attachment; filename="tool.zip"`},
				},
			}, nil
		})},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /issue", auth.protect(func(w http.ResponseWriter, r *http.Request) {
		s.writeCatalogDownload(w, r, model.CatalogDownload{
			Status:      "ready",
			Service:     "realdebrid",
			URL:         "https://cdn.example/tool.zip",
			Filename:    "tool.zip",
			Size:        int64(len(payload)),
			MediaType:   "software",
			ReleaseKey:  "deadbeef:tool.zip",
			OperationID: "op-1",
		}, nil)
	}))
	mux.HandleFunc("GET /api/catalog-downloads/{token}", auth.protect(s.catalogFile))
	s.registerVirusTotalRoutes(mux)
	f.handler = securityHeaders(mux)

	// 1. Issue ticket while routed through server relay -> eligible.
	issued := f.request("GET", "/issue", "", true, "")
	var dl model.CatalogDownload
	if issued.Code != 200 || json.Unmarshal(issued.Body.Bytes(), &dl) != nil {
		t.Fatalf("issue failed: %d %s", issued.Code, issued.Body.String())
	}
	if dl.Delivery != "relay" || dl.Scan == nil || !dl.Scan.Allowed || !dl.Scan.Available {
		t.Fatalf("expected relay & available scan, got delivery=%q scan=%+v", dl.Delivery, dl.Scan)
	}

	// 2. Start parallel scan -> get scan-bound download URL.
	started := f.request("POST", dl.URL+"/scan", `{}`, true, "")
	if started.Code != 200 {
		t.Fatalf("start scan failed: %d %s", started.Code, started.Body.String())
	}
	var startResp struct {
		Scan        model.VirusTotalScan `json:"scan"`
		DownloadURL string               `json:"download_url"`
		StatusURL   string               `json:"status_url"`
	}
	if err := json.Unmarshal(started.Body.Bytes(), &startResp); err != nil {
		t.Fatal(err)
	}

	// 3. Browser downloads file once -> simultaneous VirusTotal upload.
	fileResp := f.request("GET", startResp.DownloadURL, "", true, "")
	if fileResp.Code != 200 || !bytes.Equal(fileResp.Body.Bytes(), payload) {
		t.Fatalf("browser download mismatch: code=%d len=%d", fileResp.Code, fileResp.Body.Len())
	}
	if upstreamHits.Load() != 1 {
		t.Fatalf("expected single upstream fetch, got %d", upstreamHits.Load())
	}

	// 4. Poll scan status until completed.
	var finalScan model.VirusTotalScan
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		poll := f.request("GET", startResp.StatusURL, "", true, "")
		if poll.Code != 200 || json.Unmarshal(poll.Body.Bytes(), &finalScan) != nil {
			t.Fatalf("poll failed: %d %s", poll.Code, poll.Body.String())
		}
		if finalScan.Status == "completed" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if finalScan.Status != "completed" || finalScan.Report == nil || finalScan.Report.Verdict != "clean" || finalScan.Report.SHA256 != wantSHA {
		t.Fatalf("unexpected final scan: %+v", finalScan)
	}
	uploadMu.Lock()
	gotUploaded, gotContentLen := uploaded, uploadContentLen
	uploadMu.Unlock()
	if gotContentLen <= int64(len(payload)) || !bytes.Equal(gotUploaded, payload) {
		t.Fatalf("VT upload mismatch: len=%d header=%d", len(gotUploaded), gotContentLen)
	}

	// 5. Re-issuing returns the cached report immediately.
	reissued := f.request("GET", "/issue", "", true, "")
	var dl2 model.CatalogDownload
	if reissued.Code != 200 || json.Unmarshal(reissued.Body.Bytes(), &dl2) != nil || dl2.Scan == nil || dl2.Scan.CachedReport == nil || !dl2.Scan.CachedReport.Cached {
		t.Fatalf("expected cached report on reissue: %+v", dl2.Scan)
	}

	// 6. Switch admin downloads to client_direct -> scan unavailable & 307 redirect with zero upstream fetch.
	netCfg, err := f.db.Connections.NetworkSettings(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	netCfg.Overrides["download:realdebrid"] = model.NetworkClientDirect
	if err := f.db.Connections.UpdateNetworkSettings(f.ctx, netCfg); err != nil {
		t.Fatal(err)
	}
	directIssued := f.request("GET", "/issue", "", true, "")
	var dlDirect model.CatalogDownload
	if directIssued.Code != 200 || json.Unmarshal(directIssued.Body.Bytes(), &dlDirect) != nil {
		t.Fatal("direct issue failed")
	}
	if dlDirect.Delivery != "direct" || dlDirect.Scan == nil || dlDirect.Scan.Available || dlDirect.Scan.Code != "direct_download" {
		t.Fatalf("expected direct_download ineligibility, got delivery=%q scan=%+v", dlDirect.Delivery, dlDirect.Scan)
	}
	redir := f.request("GET", dlDirect.URL, "", true, "")
	if redir.Code != http.StatusTemporaryRedirect || redir.Header().Get("Location") != "https://cdn.example/tool.zip" || upstreamHits.Load() != 1 {
		t.Fatalf("expected 307 direct redirect without server relay, got code=%d loc=%q hits=%d", redir.Code, redir.Header().Get("Location"), upstreamHits.Load())
	}
	if conflict := f.request("POST", dlDirect.URL+"/scan", `{}`, true, ""); conflict.Code != http.StatusConflict {
		t.Fatalf("expected 409 starting scan on direct download, got %d", conflict.Code)
	}
}

func TestDeletingTrustedUserPrunesRoutingAndVirusTotalOverrides(t *testing.T) {
	f, _, _ := addonAPI(t)
	created, err := f.db.SaveTrustedUser(f.ctx, model.TrustedUser{
		Email:   "alice@mail.example",
		Enabled: true,
		TrustedPermissions: model.TrustedPermissions{
			SearchEnabled: true,
		},
	}, "fake-hash")
	if err != nil {
		t.Fatal(err)
	}
	netCfg, err := f.db.Connections.NetworkSettings(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	netCfg.UserRouting = map[string]map[string]string{
		created.ID: {"download:torbox": model.NetworkClientDirect},
	}
	if err := f.db.Connections.UpdateNetworkSettings(f.ctx, netCfg); err != nil {
		t.Fatal(err)
	}
	vtCfg, err := f.db.Connections.VirusTotalSettings(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	vtCfg.UserOverrides = map[string]string{created.ID: "allow"}
	if err := f.db.Connections.UpdateVirusTotalSettings(f.ctx, vtCfg); err != nil {
		t.Fatal(err)
	}
	if err := f.db.DeleteTrustedUser(f.ctx, created.ID, created.Revision); err != nil {
		t.Fatal(err)
	}
	netAfter, err := f.db.Connections.NetworkSettings(f.ctx)
	if err != nil || len(netAfter.UserRouting[created.ID]) != 0 {
		t.Fatalf("expected user_routing pruned, got %+v err=%v", netAfter.UserRouting, err)
	}
	vtAfter, err := f.db.Connections.VirusTotalSettings(f.ctx)
	if err != nil || vtAfter.UserOverrides[created.ID] != "" {
		t.Fatalf("expected virustotal user_overrides pruned, got %+v err=%v", vtAfter.UserOverrides, err)
	}
}

func TestReplacingTheVirusTotalKeyLiftsItsPause(t *testing.T) {
	f, _, _ := addonAPI(t)
	putSecret := func(name, value string) {
		t.Helper()
		secrets, err := f.db.ListSecrets(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		revision := int64(0)
		for _, secret := range secrets {
			if secret.Name == name {
				revision = secret.Revision
			}
		}
		body, _ := json.Marshal(map[string]any{"value": value, "revision": revision})
		if response := f.request("PUT", "/api/secrets/"+name, string(body), true, ""); response.Code != http.StatusNoContent {
			t.Fatal(name, response.Code, response.Body.String())
		}
	}
	saveSettings := func(change func(*model.VirusTotalSettings)) {
		t.Helper()
		settings, err := f.db.Connections.VirusTotalSettings(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		change(&settings)
		body, _ := json.Marshal(settings)
		if response := f.request("PUT", "/api/settings/security/virustotal", string(body), true, ""); response.Code != http.StatusOK {
			t.Fatal(response.Code, response.Body.String())
		}
	}
	for _, name := range []string{"vt-first", "vt-second", "unrelated"} {
		putSecret(name, "synthetic-key")
	}
	saveSettings(func(s *model.VirusTotalSettings) { s.APIKeySecret = "vt-first" })
	now := time.Now()
	until := now.Add(24 * time.Hour)
	for _, step := range []struct {
		name   string
		change func()
		lifted bool
	}{
		{"another secret", func() { putSecret("unrelated", "new-value") }, false},
		{"another setting", func() { saveSettings(func(s *model.VirusTotalSettings) { s.CacheHours++ }) }, false},
		{"new key value", func() { putSecret("vt-first", "new-value") }, true},
		{"another key", func() { saveSettings(func(s *model.VirusTotalSettings) { s.APIKeySecret = "vt-second" }) }, true},
	} {
		if err := f.db.Connections.SetVirusTotalCooldown(f.ctx, &until, "Monthly VirusTotal API quota exceeded."); err != nil {
			t.Fatal(err)
		}
		if err := f.db.Connections.IncrementVirusTotalQuota(f.ctx, now, 7); err != nil {
			t.Fatal(err)
		}
		step.change()
		daily, monthly, cooldown, _, _, err := f.db.Connections.VirusTotalQuotaUsage(f.ctx, now)
		if err != nil || (cooldown == nil) != step.lifted || (daily == 0) != step.lifted || (monthly == 0) != step.lifted {
			t.Fatalf("%s: %d, %d, %v, %v", step.name, daily, monthly, cooldown, err)
		}
	}
}
