package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/virustotal"
)

func TestSanitizeArchivePathsPreventsTraversalAndCollisions(t *testing.T) {
	entries := []model.CatalogArchiveEntry{
		{Path: `../../etc/passwd`},
		{Path: `C:\Folder\Sub\..\Setup.exe`},
		{Path: `folder/setup.exe`},
		{Path: `folder/file` + "\x00\r\n" + `.bin`},
		{Path: `///...`},
		{Path: `..`},
		{Path: `dir`},
		{Path: `dir/child.txt`},
		{Path: `deep/` + strings.Repeat("é", 150) + `.bin`},
	}
	got := sanitizeArchivePaths(entries)
	expected := []string{
		"etc/passwd",
		"Folder/Setup.exe",
		"folder/setup (2).exe",
		"folder/file.bin",
		"...",
		"file",
		"dir (2)",
		"dir/child.txt",
	}
	for i, want := range expected {
		if got[i] != want {
			t.Errorf("entry %d: got %q, want %q", i, got[i], want)
		}
	}
	lastBase := got[len(got)-1][len("deep/"):]
	if !strings.HasSuffix(lastBase, ".bin") || len(lastBase) > 240 || !utf8.ValidString(lastBase) {
		t.Fatalf("truncated segment invalid: len=%d valid=%t %q", len(lastBase), utf8.ValidString(lastBase), lastBase)
	}
	for i, p := range got {
		if strings.HasPrefix(p, "/") || strings.Contains(p, `\`) || strings.Contains(p, "..") && p != "..." {
			t.Fatalf("unsafe archive entry path at %d: %q", i, p)
		}
	}
}

func TestArchiveBundleStoreEvictionOwnerBindingAndWipe(t *testing.T) {
	var st archiveBundleStore
	now := int64(1000)
	secret := []byte("sealed-visitor-secret")
	id, err := st.put(archiveBundle{
		Owner:     "admin:sess-a",
		Service:   "alldebrid",
		Filename:  "App.zip",
		Entries:   []model.CatalogArchiveEntry{{Path: "a.bin", Size: 1, Link: "https://cdn.example/a"}},
		SealedKey: secret,
		Expires:   now + 60,
	}, now)
	if err != nil || !validBundleID(id) {
		t.Fatalf("put failed: id=%q err=%v", id, err)
	}
	if _, ok := st.get(id, "admin:sess-b", "alldebrid", now); ok {
		t.Fatal("wrong owner read archive bundle")
	}
	if _, ok := st.get(id, "admin:sess-a", "torbox", now); ok {
		t.Fatal("wrong service read archive bundle")
	}
	if _, ok := st.get(id, "admin:sess-a", "alldebrid", now+60); ok {
		t.Fatal("expired bundle returned")
	}
	// Fill past maxArchiveBundles and ensure oldest expires first.
	for i := 0; i < maxArchiveBundles+5; i++ {
		if _, err := st.put(archiveBundle{
			Owner:    "admin:sess-a",
			Service:  "alldebrid",
			Filename: "App.zip",
			Entries:  []model.CatalogArchiveEntry{{Path: "a.bin"}},
			Expires:  now + 100 + int64(i),
		}, now); err != nil {
			t.Fatal(err)
		}
	}
	st.mu.Lock()
	count := len(st.items)
	st.mu.Unlock()
	if count != maxArchiveBundles {
		t.Fatalf("expected bounded %d bundles, got %d", maxArchiveBundles, count)
	}
	st.clearAll()
	st.mu.Lock()
	after := len(st.items)
	st.mu.Unlock()
	if after != 0 {
		t.Fatalf("clearAll left %d bundles", after)
	}
}

func TestArchiveScanSize(t *testing.T) {
	entries := []model.CatalogArchiveEntry{
		{Path: "empty.txt"},
		{Path: "../Données/app.exe", Size: 42, Link: "a"},
		{Path: "Données/App.exe", Size: 17, Link: "b"},
	}
	for len(entries) < model.MaxCatalogArchiveFiles {
		entries = append(entries, model.CatalogArchiveEntry{Path: fmt.Sprintf("files/%d", len(entries)), Size: 3, Link: "c"})
	}
	var actual bytes.Buffer
	zw := zip.NewWriter(&actual)
	for i, name := range sanitizeArchivePaths(entries) {
		dst, err := zw.CreateHeader(archiveHeader(name, time.Now().UTC()))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := dst.Write(make([]byte, entries[i].Size)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if got := archiveScanSize(entries); got != int64(actual.Len()) {
		t.Fatalf("predicted %d bytes, wrote %d", got, actual.Len())
	}
	for _, invalid := range [][]model.CatalogArchiveEntry{
		nil, {{Link: "unknown"}}, {{Link: "negative", Size: -1}}, {{Size: 1}},
		{{Link: "a", Size: math.MaxInt64}, {Link: "b", Size: 1}},
	} {
		if got := archiveScanSize(invalid); got != 0 {
			t.Fatalf("expected unknown size for %+v, got %d", invalid, got)
		}
	}
}

type archiveScanResponse struct {
	Scan        model.VirusTotalScan `json:"scan"`
	DownloadURL string               `json:"download_url"`
	StatusURL   string               `json:"status_url"`
}

func enableArchiveScanner(t *testing.T, s *server, public bool) <-chan []byte {
	t.Helper()
	ctx := t.Context()
	if err := s.options.Vault.Put(ctx, "vt_key", "synthetic-vt-key"); err != nil {
		t.Fatal(err)
	}
	settings := model.DefaultVirusTotalSettings()
	settings.Enabled = true
	settings.AllowPublic = public
	settings.APIKeySecret = "vt_key"
	settings.Categories = []string{"software"}
	settings.RequestsPerMinute = 60
	settings.MaxFileMiB = 1
	if err := s.options.Store.Connections.UpdateVirusTotalSettings(ctx, settings); err != nil {
		t.Fatal(err)
	}
	uploads := make(chan []byte, 8)
	vt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/files":
			reader, err := r.MultipartReader()
			if err != nil {
				http.Error(w, "bad multipart", 400)
				return
			}
			part, err := reader.NextPart()
			if err != nil {
				http.Error(w, "no file", 400)
				return
			}
			data, err := io.ReadAll(part)
			if err != nil || r.ContentLength <= int64(len(data)) || !strings.HasSuffix(part.FileName(), ".zip") {
				http.Error(w, "invalid upload", 400)
				return
			}
			uploads <- data
			fmt.Fprint(w, `{"data":{"id":"archive"}}`)
		case "/analyses/archive":
			fmt.Fprint(w, `{"data":{"attributes":{"status":"completed","stats":{"undetected":10}}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(vt.Close)
	s.virustotal = virustotal.NewManager(s.options.Store.Connections, s.options.Vault.Resolve, http.DefaultTransport)
	s.virustotal.BaseURL = vt.URL
	s.virustotal.InitialPollDelay = 10 * time.Millisecond
	t.Cleanup(func() { _ = s.virustotal.Shutdown(context.Background()) })
	return uploads
}

func checkArchiveScan(t *testing.T, uploads <-chan []byte, browser []byte, poll func() *httptest.ResponseRecorder) {
	t.Helper()
	select {
	case uploaded := <-uploads:
		if !bytes.Equal(uploaded, browser) {
			t.Fatalf("VirusTotal received a different ZIP (%d vs %d bytes)", len(uploaded), len(browser))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no ZIP uploaded")
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		rec := poll()
		var scan model.VirusTotalScan
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &scan) != nil {
			t.Fatalf("poll failed: %d %s", rec.Code, rec.Body.String())
		}
		if scan.CompletedAt != nil {
			if scan.Status != "completed" || scan.Report == nil || scan.Report.SHA256 != fmt.Sprintf("%x", sha256.Sum256(browser)) {
				t.Fatalf("unexpected archive scan: %+v", scan)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("scan did not finish")
}

func TestCatalogArchiveStreamsZipWithLazyUnlockAndSecurityGuards(t *testing.T) {
	f, addon, _ := addonAPI(t)
	auth, err := newAuthentication("synthetic-admin-password", "https://addon.example", f.db)
	if err != nil {
		t.Fatal(err)
	}
	if err := addon.Vault.Put(f.ctx, "ad_archive_key", "synthetic-ad-key"); err != nil {
		t.Fatal(err)
	}
	cfg, _ := f.db.AIOConfig(f.ctx)
	cfg.AllDebridSecret = "ad_archive_key"
	if err := addon.SaveConfig(f.ctx, cfg); err != nil {
		t.Fatal(err)
	}
	var unlockCalls atomic.Int32
	providerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v4/link/unlock" || r.Header.Get("Authorization") != "Bearer synthetic-ad-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		unlockCalls.Add(1)
		_ = r.ParseForm()
		switch r.Form.Get("link") {
		case "https://ad.example/link-1":
			fmt.Fprint(w, `{"status":"success","data":{"link":"https://cdn.example/files/setup.exe"}}`)
		case "https://ad.example/link-2":
			fmt.Fprint(w, `{"status":"success","data":{"link":"https://cdn.example/files/data.bin"}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer providerSrv.Close()
	addon.Providers.ADBase = providerSrv.URL

	var cdnCalls atomic.Int32
	var failSecond atomic.Bool
	s := &server{
		options: Options{Store: f.db, Vault: addon.Vault, AIOSources: addon},
		auth:    auth,
		files:   make(chan struct{}, 2),
		fileClient: &http.Client{Transport: catalogFileRoundTrip(func(r *http.Request) (*http.Response, error) {
			cdnCalls.Add(1)
			if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Referer") != "" || r.Header.Get("Range") != "" {
				t.Errorf("unsafe upstream headers: %v", r.Header)
			}
			switch r.URL.String() {
			case "https://cdn.example/files/setup.exe":
				body := "SETUP-BINARY-PAYLOAD"
				return &http.Response{
					StatusCode:    http.StatusOK,
					ContentLength: int64(len(body)),
					Body:          io.NopCloser(strings.NewReader(body)),
					Header:        http.Header{"Content-Length": {fmt.Sprint(len(body))}},
				}, nil
			case "https://cdn.example/files/data.bin":
				if failSecond.Load() {
					return &http.Response{StatusCode: http.StatusBadGateway, Body: io.NopCloser(strings.NewReader(""))}, nil
				}
				body := "DATA-ARCHIVE-PAYLOAD-12345"
				return &http.Response{
					StatusCode:    http.StatusOK,
					ContentLength: int64(len(body)),
					Body:          io.NopCloser(strings.NewReader(body)),
					Header:        http.Header{"Content-Length": {fmt.Sprint(len(body))}},
				}, nil
			default:
				return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader(""))}, nil
			}
		})},
	}
	uploads := enableArchiveScanner(t, s, false)
	setupSize, dataSize := int64(20), int64(26)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /issue", auth.protect(func(w http.ResponseWriter, r *http.Request) {
		s.writeCatalogDownload(w, r, model.CatalogDownload{
			Status:      "ready",
			Service:     "alldebrid",
			Archive:     true,
			FileCount:   3,
			Filename:    "Example.Studio.2026.zip",
			Size:        46,
			MediaType:   "software",
			ReleaseKey:  strings.Repeat("a", 40) + ":archive",
			OperationID: "op-archive",
			ArchiveEntries: []model.CatalogArchiveEntry{
				{Path: "ExampleStudio/empty.cfg", Size: 0, Link: "", NeedsUnlock: false},
				{Path: "../ExampleStudio/setup.exe", Size: setupSize, Link: "https://ad.example/link-1", NeedsUnlock: true},
				{Path: "ExampleStudio/data.bin", Size: dataSize, Link: "https://ad.example/link-2", NeedsUnlock: true},
			},
		}, nil)
	}))
	mux.HandleFunc("GET /api/catalog-downloads/{token}", auth.protect(s.catalogFile))
	s.registerVirusTotalRoutes(mux)
	f.handler = securityHeaders(mux)

	issued := f.request("GET", "/issue", "", true, "")
	if issued.Code != http.StatusOK {
		t.Fatalf("issue failed: %d %s", issued.Code, issued.Body.String())
	}
	rawJSON := issued.Body.String()
	if strings.Contains(rawJSON, "ad.example") || strings.Contains(rawJSON, "cdn.example") || strings.Contains(rawJSON, "synthetic-ad-key") {
		t.Fatalf("response leaked internal URL or credential: %s", rawJSON)
	}
	var result model.CatalogDownload
	if err := json.Unmarshal(issued.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !result.Archive || result.FileCount != 3 || result.Delivery != "relay" || !strings.HasPrefix(result.URL, "/api/catalog-downloads/") || len(result.URL) > 600 {
		t.Fatalf("unexpected archive ticket response: %+v (url len=%d)", result, len(result.URL))
	}
	if result.Scan == nil || !result.Scan.Allowed || !result.Scan.Available || result.Size <= 46 {
		t.Fatalf("expected an eligible ZIP including metadata, got %+v", result)
	}
	startScan := func(url string) archiveScanResponse {
		t.Helper()
		rec := f.request("POST", url+"/scan", `{}`, true, "")
		var started archiveScanResponse
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &started) != nil || started.DownloadURL == "" {
			t.Fatalf("start scan failed: %d %s", rec.Code, rec.Body.String())
		}
		return started
	}
	started := startScan(result.URL)
	if started.Scan.FileSize != result.Size || unlockCalls.Load() != 0 || cdnCalls.Load() != 0 {
		t.Fatal("unexpected scan size or premature file fetch")
	}

	// Unauthenticated request rejected.
	if unauth := f.request("GET", result.URL, "", false, ""); unauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d", unauth.Code)
	}

	// HEAD returns attachment headers without unlocking or fetching upstream.
	headResp := f.request("HEAD", started.DownloadURL, "", true, "")
	if headResp.Code != http.StatusOK || headResp.Header().Get("Content-Type") != "application/zip" || !strings.Contains(headResp.Header().Get("Content-Disposition"), "Example.Studio.2026.zip") {
		t.Fatalf("unexpected HEAD response: %d %v", headResp.Code, headResp.Header())
	}
	if unlockCalls.Load() != 0 || cdnCalls.Load() != 0 {
		t.Fatal("HEAD triggered upstream unlock or fetch")
	}

	// GET streams a valid uncompressed ZIP containing all 3 files (0-byte skipped unlock).
	getResp := f.request("GET", started.DownloadURL, "", true, "")
	if getResp.Code != http.StatusOK || getResp.Header().Get("Content-Type") != "application/zip" || getResp.Header().Get("Cache-Control") != "no-store" || getResp.Header().Get("X-Frame-Options") != "SAMEORIGIN" {
		t.Fatalf("unexpected GET headers: %d %v", getResp.Code, getResp.Header())
	}
	if unlockCalls.Load() != 2 || cdnCalls.Load() != 2 {
		t.Fatalf("expected 2 lazy unlocks and 2 CDN fetches, got unlocks=%d cdn=%d", unlockCalls.Load(), cdnCalls.Load())
	}
	zr, err := zip.NewReader(bytes.NewReader(getResp.Body.Bytes()), int64(getResp.Body.Len()))
	if err != nil {
		t.Fatalf("invalid ZIP archive: %v", err)
	}
	gotFiles := map[string]string{}
	for _, zf := range zr.File {
		if zf.Method != zip.Store {
			t.Errorf("entry %s method=%d want zip.Store", zf.Name, zf.Method)
		}
		rc, err := zf.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		gotFiles[zf.Name] = string(data)
	}
	if len(gotFiles) != 3 || gotFiles["ExampleStudio/empty.cfg"] != "" || gotFiles["ExampleStudio/setup.exe"] != "SETUP-BINARY-PAYLOAD" || gotFiles["ExampleStudio/data.bin"] != "DATA-ARCHIVE-PAYLOAD-12345" {
		t.Fatalf("unexpected ZIP contents: %+v", gotFiles)
	}

	if int64(getResp.Body.Len()) != result.Size {
		t.Fatalf("expected %d ZIP bytes, got %d", result.Size, getResp.Body.Len())
	}
	checkArchiveScan(t, uploads, getResp.Body.Bytes(), func() *httptest.ResponseRecorder {
		return f.request("GET", started.StatusURL, "", true, "")
	})

	// Unknown and oversized archives are still downloadable, but cannot be
	// scanned, even when /scan is called directly. Include ZIP overhead.
	for _, tc := range []struct {
		size int64
		code string
	}{{0, streamedArchiveScanCode}, {1<<20 - 26, "file_too_large"}} {
		setupSize = tc.size
		var dl model.CatalogDownload
		issued := f.request("GET", "/issue", "", true, "")
		if json.Unmarshal(issued.Body.Bytes(), &dl) != nil || dl.Scan == nil || dl.Scan.Available || dl.Scan.Code != tc.code || !strings.HasPrefix(dl.Scan.Reason, "Antivirus") {
			t.Fatalf("unexpected scan eligibility: %s", issued.Body.String())
		}
		if rec := f.request("POST", dl.URL+"/scan", `{}`, true, ""); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), tc.code) {
			t.Fatalf("unexpected scan response: %d %s", rec.Code, rec.Body.String())
		}
		if rec := f.request("GET", dl.URL, "", true, ""); rec.Code != http.StatusOK || rec.Body.Len() != getResp.Body.Len() {
			t.Fatal("unavailable scan affected the download")
		}
	}

	// A stale provider size must only stop scanning, never truncate the browser ZIP.
	for _, sizes := range [][2]int64{{19, 26}, {20, 27}} {
		setupSize, dataSize = sizes[0], sizes[1]
		var stale model.CatalogDownload
		if err := json.Unmarshal(f.request("GET", "/issue", "", true, "").Body.Bytes(), &stale); err != nil {
			t.Fatal(err)
		}
		mismatch := startScan(stale.URL)
		downloaded := f.request("GET", mismatch.DownloadURL, "", true, "")
		if downloaded.Code != http.StatusOK || downloaded.Body.Len() != getResp.Body.Len() {
			t.Fatal("unexpected ZIP length after scan failure")
		}
		var failed model.VirusTotalScan
		if err := json.Unmarshal(f.request("GET", mismatch.StatusURL, "", true, "").Body.Bytes(), &failed); err != nil || failed.Code != "size_mismatch" || failed.Report != nil {
			t.Fatalf("expected failed scan without a verdict, got %+v", failed)
		}
	}
	setupSize, dataSize = 20, 26

	// Mid-stream failure aborts the HTTP response instead of finalizing a truncated ZIP.
	failSecond.Store(true)
	interrupted := startScan(result.URL)
	aborted := false
	func() {
		defer func() {
			if rec := recover(); rec == http.ErrAbortHandler {
				aborted = true
			} else if rec != nil {
				panic(rec)
			}
		}()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, interrupted.DownloadURL, nil).WithContext(f.ctx)
		req.AddCookie(f.cookie)
		f.handler.ServeHTTP(rec, req)
		if _, zErr := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len())); zErr == nil {
			t.Error("aborted archive unexpectedly had a valid ZIP central directory")
		}
	}()
	if !aborted {
		t.Fatal("expected http.ErrAbortHandler on mid-stream file failure")
	}

	// Switching download route to client_direct refuses relaying the archive.
	failSecond.Store(false)
	netCfg, err := f.db.Connections.NetworkSettings(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if netCfg.Overrides == nil {
		netCfg.Overrides = map[string]string{}
	}
	netCfg.Overrides["download:alldebrid"] = model.NetworkClientDirect
	if err := f.db.Connections.UpdateNetworkSettings(f.ctx, netCfg); err != nil {
		t.Fatal(err)
	}
	if rec := f.request("POST", result.URL+"/scan", `{}`, true, ""); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "direct_download") {
		t.Fatalf("scan bypassed direct routing: %d %s", rec.Code, rec.Body.String())
	}
	directResp := f.request("GET", result.URL, "", true, "")
	if directResp.Code != http.StatusConflict || !strings.Contains(directResp.Body.String(), "direct_download") {
		t.Fatalf("expected 409 direct_download when switched to client_direct, got %d %s", directResp.Code, directResp.Body.String())
	}
	reissue := f.request("GET", "/issue", "", true, "")
	if reissue.Code != http.StatusConflict || !strings.Contains(reissue.Body.String(), "direct_download") {
		t.Fatalf("expected 409 direct_download on reissue, got %d %s", reissue.Code, reissue.Body.String())
	}
}

func TestArchiveSupportHonorsRoutingAndTorBoxNativeZip(t *testing.T) {
	f, addon, _ := addonAPI(t)
	s := &server{options: Options{Store: f.db, Vault: addon.Vault}}
	admin := model.NetworkActor{Role: model.NetworkAudienceAdmin}
	public := model.NetworkActor{Role: model.NetworkAudiencePublic}

	// Admin defaults to relay: both AllDebrid and TorBox support archives.
	if ok, _ := s.archiveSupport(f.ctx, admin, "alldebrid", 10); !ok {
		t.Fatal("expected admin alldebrid archive support in relay mode")
	}
	if ok, reason := s.archiveSupport(f.ctx, admin, "alldebrid", model.MaxCatalogArchiveFiles+1); ok || reason == "" {
		t.Fatal("expected admin alldebrid oversized release rejected with reason")
	}
	if ok, _ := s.archiveSupport(f.ctx, admin, "torbox", model.MaxCatalogArchiveFiles+50); !ok {
		t.Fatal("expected torbox native zip to support > MaxCatalogArchiveFiles")
	}

	// Public defaults to client_direct: TorBox native zip still works, AllDebrid reports clear reason.
	if ok, _ := s.archiveSupport(f.ctx, public, "torbox", 10); !ok {
		t.Fatal("expected public torbox native archive support in direct mode")
	}
	if ok, reason := s.archiveSupport(f.ctx, public, "alldebrid", 10); ok || !strings.Contains(reason, "direct browser downloads") {
		t.Fatalf("expected public alldebrid direct mode reason, got ok=%t reason=%q", ok, reason)
	}

	// Enabling relay routing for public visitors enables AllDebrid archive streaming.
	netCfg, err := f.db.Connections.NetworkSettings(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if netCfg.RoleRouting == nil {
		netCfg.RoleRouting = map[string]map[string]string{}
	}
	netCfg.RoleRouting[model.NetworkAudiencePublic] = map[string]string{"download:alldebrid": model.NetworkSystem}
	if err := f.db.Connections.UpdateNetworkSettings(f.ctx, netCfg); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.archiveSupport(f.ctx, public, "alldebrid", 10); !ok {
		t.Fatal("expected public alldebrid archive support when routed via server")
	}
	if ok, _ := s.archiveSupport(f.ctx, admin, "alldebrid", 1); ok {
		t.Fatal("single-file release should not advertise archive support")
	}
}

func TestPublicVisitorArchiveDownloadRespectsRevocationAndSealsKey(t *testing.T) {
	f, addon, _ := addonAPI(t)
	auth, err := newAuthentication("synthetic-admin-password", "https://addon.example", f.db)
	if err != nil {
		t.Fatal(err)
	}
	access, err := f.db.PublicAccess(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	access.Enabled = true
	access.SearchEnabled = true
	if err := f.db.SetPublicAccess(f.ctx, access); err != nil {
		t.Fatal(err)
	}
	netCfg, err := f.db.Connections.NetworkSettings(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	netCfg.RoleRouting = map[string]map[string]string{
		model.NetworkAudiencePublic: {"download:alldebrid": model.NetworkSystem},
	}
	if err := f.db.Connections.UpdateNetworkSettings(f.ctx, netCfg); err != nil {
		t.Fatal(err)
	}
	var unlockCount atomic.Int32
	providerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer synthetic-visitor-ad-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		unlockCount.Add(1)
		_ = r.ParseForm()
		fmt.Fprintf(w, `{"status":"success","data":{"link":"https://cdn.example/%s"}}`, strings.TrimPrefix(r.Form.Get("link"), "https://ad.example/"))
	}))
	defer providerSrv.Close()
	addon.Providers.ADBase = providerSrv.URL

	s := &server{
		public:  &publicAdmission{},
		auth:    auth,
		options: Options{Store: f.db, AIOSources: addon, Vault: addon.Vault},
		files:   make(chan struct{}, 2),
		fileClient: &http.Client{Transport: catalogFileRoundTrip(func(r *http.Request) (*http.Response, error) {
			content := "body:" + strings.TrimPrefix(r.URL.Path, "/")
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: int64(len(content)),
				Body:          io.NopCloser(strings.NewReader(content)),
			}, nil
		})},
	}
	uploads := enableArchiveScanner(t, s, true)
	latestAccess, _ := f.db.PublicAccess(f.ctx)
	owner := visitorArchiveOwner(nil, "", auth.origin, latestAccess.Generation)
	expires := time.Now().Add(5 * time.Minute).Unix()
	item := model.CatalogDownload{
		Service:   "alldebrid",
		Filename:  "Bundle.zip",
		MediaType: "software",
		ArchiveEntries: []model.CatalogArchiveEntry{
			{Path: "one.txt", Size: 8, Link: "https://ad.example/one", NeedsUnlock: true},
			{Path: "two.txt", Size: 8, Link: "https://ad.example/two", NeedsUnlock: true},
		},
	}
	s.evaluateArchiveDownloadScan(f.ctx, model.NetworkActor{Role: model.NetworkAudiencePublic}, &item)
	if item.Scan == nil || !item.Scan.Available {
		t.Fatalf("visitor could not scan ZIP: %+v", item.Scan)
	}
	bundleID, err := s.storeArchiveBundle(owner, &item, "synthetic-visitor-ad-key", true, expires)
	if err != nil {
		t.Fatal(err)
	}
	// Stored key in memory must be sealed ciphertext, never plaintext.
	s.bundles.mu.Lock()
	sealed := string(s.bundles.items[bundleID].SealedKey)
	s.bundles.mu.Unlock()
	if strings.Contains(sealed, "synthetic-visitor-ad-key") {
		t.Fatal("visitor API key stored in plaintext inside archive bundle")
	}
	ticketURL, _, err := s.sealDownloadTicket("public-catalog-file-v1", "/api/public/catalog-downloads/", expires, publicCatalogFileTicket{
		Feature:    "browse",
		Service:    "alldebrid",
		BundleID:   bundleID,
		Filename:   item.Filename,
		Size:       item.Size,
		MediaType:  item.MediaType,
		Audience:   auth.origin,
		Generation: latestAccess.Generation,
		Expires:    expires,
	})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/public/catalog-downloads/{token}", s.publicCatalogFile)

	s.registerVirusTotalRoutes(mux)
	request := func(method, url string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, url, nil).WithContext(f.ctx)
		req.Header.Set("Origin", auth.origin)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	start := request(http.MethodPost, ticketURL+"/scan")
	var started archiveScanResponse
	if start.Code != http.StatusOK || json.Unmarshal(start.Body.Bytes(), &started) != nil || started.DownloadURL == "" {
		t.Fatalf("visitor scan failed: %d %s", start.Code, start.Body.String())
	}
	rec := request(http.MethodGet, started.DownloadURL)
	if rec.Code != http.StatusOK || unlockCount.Load() != 2 {
		t.Fatalf("visitor archive download failed: code=%d unlocks=%d body=%s", rec.Code, unlockCount.Load(), rec.Body.String())
	}
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil || len(zr.File) != 2 {
		t.Fatalf("invalid visitor ZIP: len=%d err=%v", len(zr.File), err)
	}

	checkArchiveScan(t, uploads, rec.Body.Bytes(), func() *httptest.ResponseRecorder {
		return request(http.MethodGet, started.StatusURL)
	})

	// Disabling public access revokes the archive ticket immediately.
	latestAccess.Enabled = false
	if err := f.db.SetPublicAccess(f.ctx, latestAccess); err != nil {
		t.Fatal(err)
	}
	if request(http.MethodPost, ticketURL+"/scan").Code != http.StatusNotFound || request(http.MethodGet, started.StatusURL).Code != http.StatusNotFound {
		t.Fatal("visitor could still start or read scans after revocation")
	}
	revoked := httptest.NewRecorder()
	mux.ServeHTTP(revoked, httptest.NewRequest(http.MethodGet, ticketURL, nil).WithContext(f.ctx))
	if revoked.Code != http.StatusNotFound {
		t.Fatalf("expected 404 after revoking public access, got %d", revoked.Code)
	}
}
