package virustotal

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

type fakeStore struct {
	mu             sync.Mutex
	settings       model.VirusTotalSettings
	daily          int
	monthly        int
	cooldownUntil  *time.Time
	cooldownReason string
	cacheBySHA     map[string]model.VirusTotalReport
	cacheByRelease map[string]model.VirusTotalReport
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		settings: model.VirusTotalSettings{
			Revision: 1, Enabled: true, APIKeySecret: "vt-key", MaxFileMiB: model.VirusTotalMaxFileMiB,
			RequestsPerMinute: 60, DailyLimit: 500, MonthlyLimit: 15500, CacheHours: 168, AllowAdmin: true,
		},
		cacheBySHA:     map[string]model.VirusTotalReport{},
		cacheByRelease: map[string]model.VirusTotalReport{},
	}
}

func (f *fakeStore) VirusTotalSettingsCached(context.Context) (model.VirusTotalSettings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.settings, nil
}

func (f *fakeStore) VirusTotalQuotaUsage(_ context.Context, now time.Time) (int, int, *time.Time, string, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var until *time.Time
	reason := ""
	if f.cooldownUntil != nil && f.cooldownUntil.After(now) {
		cp := *f.cooldownUntil
		until = &cp
		reason = f.cooldownReason
	}
	return f.daily, f.monthly, until, reason, int64(len(f.cacheBySHA)), nil
}

func (f *fakeStore) IncrementVirusTotalQuota(_ context.Context, _ time.Time, delta int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.daily += delta
	f.monthly += delta
	return nil
}

func (f *fakeStore) SetVirusTotalCooldown(_ context.Context, until *time.Time, reason string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if until == nil {
		f.cooldownUntil = nil
		f.cooldownReason = ""
		return nil
	}
	cp := *until
	f.cooldownUntil = &cp
	f.cooldownReason = reason
	return nil
}

func (f *fakeStore) ResetVirusTotalQuota(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.daily, f.monthly, f.cooldownUntil, f.cooldownReason = 0, 0, nil, ""
	return nil
}

func (f *fakeStore) LookupVirusTotalCacheByRelease(_ context.Context, key string, maxAge time.Duration) (*model.VirusTotalReport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.cacheByRelease[key]
	if !ok || time.Since(r.ScannedAt) > maxAge {
		return nil, nil
	}
	r.Cached = true
	return &r, nil
}

func (f *fakeStore) LookupVirusTotalCacheBySHA256(_ context.Context, hash string, maxAge time.Duration) (*model.VirusTotalReport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.cacheBySHA[hash]
	if !ok || time.Since(r.ScannedAt) > maxAge {
		return nil, nil
	}
	r.Cached = true
	return &r, nil
}

func (f *fakeStore) SaveVirusTotalCache(_ context.Context, report model.VirusTotalReport, releaseKey string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cacheBySHA[report.SHA256] = report
	if releaseKey != "" {
		f.cacheByRelease[releaseKey] = report
	}
	return nil
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func newTestManager(st *fakeStore, baseURL string) *Manager {
	m := NewManager(st, func(context.Context, string) (string, error) { return "secret-vt-token", nil }, http.DefaultTransport)
	m.BaseURL = baseURL
	m.allowHTTPBase = true
	m.InitialPollDelay = 15 * time.Millisecond
	m.MinPollInterval = 15 * time.Millisecond
	m.MaxPollDuration = 10 * time.Second
	m.WriteTimeout = 500 * time.Millisecond
	return m
}

func waitForTerminalScan(t *testing.T, m *Manager, id, owner string) model.VirusTotalScan {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		scan, ok := m.Get(id, owner)
		if !ok {
			t.Fatalf("scan %s missing", id)
		}
		if scan.CompletedAt != nil {
			return scan
		}
		time.Sleep(15 * time.Millisecond)
	}
	scan, _ := m.Get(id, owner)
	t.Fatalf("timed out waiting for scan %s; last state=%+v", id, scan)
	return scan
}

func readMultipartFile(t *testing.T, r *http.Request) (filename string, content []byte) {
	t.Helper()
	if r.ContentLength <= 0 {
		t.Errorf("expected explicit Content-Length header, got %d (transfer encoding: %v)", r.ContentLength, r.TransferEncoding)
	}
	mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" {
		t.Fatalf("unexpected content-type %q: %v", r.Header.Get("Content-Type"), err)
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if int64(len(raw)) != r.ContentLength {
		t.Fatalf("Content-Length mismatch: header=%d actual=%d", r.ContentLength, len(raw))
	}
	mr := multipart.NewReader(bytes.NewReader(raw), params["boundary"])
	part, err := mr.NextPart()
	if err != nil {
		t.Fatalf("next part: %v", err)
	}
	data, err := io.ReadAll(part)
	if err != nil {
		t.Fatalf("read part: %v", err)
	}
	return part.FileName(), data
}

func TestDualStreamSmallAndLargeUploadWithExactContentLength(t *testing.T) {
	payload := bytes.Repeat([]byte("AIOSources-VT-Stream-Payload-"), 4096) // ~118 KiB
	sum := sha256.Sum256(payload)
	wantSHA := hex.EncodeToString(sum[:])

	var uploadURLRequested atomic.Int32
	var polls atomic.Int32
	var mu sync.Mutex
	var uploadedName string
	var uploadedData []byte
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-apikey") != "secret-vt-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/files/upload_url":
			uploadURLRequested.Add(1)
			mu.Lock()
			base := srvURL
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"data": base + "/gcs-upload"})
		case "/files", "/gcs-upload":
			name, data := readMultipartFile(t, r)
			mu.Lock()
			uploadedName, uploadedData = name, data
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"id": "analysis-123"}})
		case "/analyses/analysis-123":
			n := polls.Add(1)
			status := "in-progress"
			if n >= 2 {
				status = "completed"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"attributes": map[string]any{
						"status": status,
						"date":   time.Now().Unix(),
						"stats": map[string]any{
							"malicious":         0,
							"suspicious":        1,
							"undetected":        65,
							"harmless":          2,
							"timeout":           1,
							"confirmed-timeout": 0,
							"failure":           0,
							"type-unsupported":  3,
						},
					},
				},
				"meta": map[string]any{"file_info": map[string]any{"sha256": wantSHA, "size": len(payload)}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	mu.Lock()
	srvURL = srv.URL
	mu.Unlock()

	st := newFakeStore()
	m := newTestManager(st, srv.URL)
	// Force large-file upload_url path for our ~118 KiB payload.
	m.DirectUploadBytes = 64 << 10
	defer func() { _ = m.Shutdown(context.Background()) }()

	pending, err := m.CreatePending("admin:s1", "setup.exe", "abc:setup.exe", int64(len(payload)), false)
	if err != nil {
		t.Fatal(err)
	}
	branch := m.Attach(context.Background(), pending.ID, "admin:s1", "setup.exe", int64(len(payload)))
	if branch == nil {
		t.Fatal("expected attached branch")
	}
	var clientBuf bytes.Buffer
	for offset := 0; offset < len(payload); offset += 17000 {
		end := min(offset+17000, len(payload))
		chunk := payload[offset:end]
		clientBuf.Write(chunk)
		branch.Feed(chunk)
	}
	branch.Finish()

	if !bytes.Equal(clientBuf.Bytes(), payload) {
		t.Fatal("client bytes corrupted")
	}
	done := waitForTerminalScan(t, m, pending.ID, "admin:s1")
	if done.Status != "completed" || done.Report == nil {
		t.Fatalf("unexpected terminal scan: %+v", done)
	}
	if uploadURLRequested.Load() != 1 {
		t.Fatalf("expected /files/upload_url to be used once, got %d", uploadURLRequested.Load())
	}
	mu.Lock()
	gotName, gotData := uploadedName, uploadedData
	mu.Unlock()
	if gotName != "setup.exe" || !bytes.Equal(gotData, payload) {
		t.Fatal("uploaded multipart file mismatch")
	}
	if done.Report.Verdict != "suspicious" || done.Report.Stats.Clean() != 67 || done.Report.Stats.TypeUnsupported != 3 || done.Report.Stats.Timeout != 1 || done.Report.SHA256 != wantSHA {
		t.Fatalf("unexpected report: %+v", done.Report)
	}

	// Verify ownership isolation.
	if _, ok := m.Get(pending.ID, "admin:other"); ok {
		t.Fatal("another session read a private scan")
	}

	// Verify subsequent Evaluate surfaces the cached report.
	elig, err := m.Evaluate(context.Background(), model.NetworkActor{Role: model.NetworkAudienceAdmin}, "software", int64(len(payload)), "abc:setup.exe", false)
	if err != nil || !elig.Available || elig.CachedReport == nil || !elig.CachedReport.Cached || elig.CachedReport.SHA256 != wantSHA {
		t.Fatalf("expected cached report in eligibility: %+v err=%v", elig, err)
	}
}

func TestVirusTotalFailureAndStallNeverBlockBrowserDownload(t *testing.T) {
	// Use a blocking RoundTripper instead of loopback TCP so kernel socket buffers
	// (which autotune above 2 MiB on Linux) cannot absorb the stalled upload body.
	unblock := make(chan struct{})
	defer close(unblock)

	st := newFakeStore()
	m := NewManager(
		st,
		func(context.Context, string) (string, error) { return "secret-vt-token", nil },
		roundTripFunc(func(r *http.Request) (*http.Response, error) {
			select {
			case <-r.Context().Done():
				return nil, r.Context().Err()
			case <-unblock:
				return nil, io.ErrUnexpectedEOF
			}
		}),
	)
	m.BaseURL = "https://virustotal.invalid/api/v3"
	m.WriteTimeout = 60 * time.Millisecond
	defer func() { _ = m.Shutdown(context.Background()) }()

	// Exceed the 1 MiB queue so Feed hits backpressure and detaches after 60ms.
	payload := bytes.Repeat([]byte("X"), 2<<20)
	pending, err := m.CreatePending("admin:s1", "big.bin", "", int64(len(payload)), false)
	if err != nil {
		t.Fatal(err)
	}
	branch := m.Attach(context.Background(), pending.ID, "admin:s1", "big.bin", int64(len(payload)))
	if branch == nil {
		t.Fatal("expected branch")
	}
	var delivered int64
	for offset := 0; offset < len(payload); offset += 32 << 10 {
		end := min(offset+(32<<10), len(payload))
		chunk := payload[offset:end]
		delivered += int64(len(chunk))
		branch.Feed(chunk)
	}
	branch.Finish()
	if delivered != int64(len(payload)) {
		t.Fatalf("browser delivery incomplete: %d != %d", delivered, len(payload))
	}
	done := waitForTerminalScan(t, m, pending.ID, "admin:s1")
	if done.Status != "failed" || done.Code != "upload_timeout" {
		t.Fatalf("expected upload_timeout failure, got %+v", done)
	}
}

func TestEligibilityGuardsAndCooldown(t *testing.T) {
	st := newFakeStore()
	m := newTestManager(st, "http://127.0.0.1:1")
	defer func() { _ = m.Shutdown(context.Background()) }()

	admin := model.NetworkActor{Role: model.NetworkAudienceAdmin}
	elig, err := m.Evaluate(context.Background(), admin, "software", 1024, "", true)
	if err != nil || elig.Available || elig.Code != "direct_download" {
		t.Fatalf("expected direct_download, got %+v err=%v", elig, err)
	}
	elig, err = m.Evaluate(context.Background(), admin, "software", model.VirusTotalMaxFileBytes+1, "", false)
	if err != nil || elig.Available || elig.Code != "file_too_large" {
		t.Fatalf("expected file_too_large, got %+v err=%v", elig, err)
	}
	st.daily = 499
	elig, err = m.Evaluate(context.Background(), admin, "software", 1024, "", false)
	if err != nil || elig.Available || elig.Code != "quota_exceeded" {
		t.Fatalf("expected quota_exceeded, got %+v err=%v", elig, err)
	}
	st.daily = 0
	st.settings.RequestsPerMinute = 1
	if wait := m.reserveMinuteSlots(m.now(), 1, 1); wait != 0 {
		t.Fatal("failed to reserve minute slot")
	}
	elig, err = m.Evaluate(context.Background(), admin, "software", 1024, "", false)
	if err != nil || elig.Available || elig.Code != "rate_limited" || elig.RetryAfterSeconds <= 0 {
		t.Fatalf("expected rate_limited with retry_after_seconds, got %+v err=%v", elig, err)
	}

	// Unknown or oversized upstream Content-Length marks scan unavailable cleanly.
	st.settings.RequestsPerMinute = 60
	p, _ := m.CreatePending("admin:s1", "stream.bin", "", 0, false)
	if branch := m.Attach(context.Background(), p.ID, "admin:s1", "stream.bin", -1); branch != nil {
		t.Fatal("expected nil branch for unknown content-length")
	}
	scan, _ := m.Get(p.ID, "admin:s1")
	if scan.Status != "unavailable" || scan.Code != "unknown_size" {
		t.Fatalf("expected unknown_size, got %+v", scan)
	}
}

func TestLargeFilesNeedTwoRequestsAtOnce(t *testing.T) {
	st := newFakeStore()
	st.settings.RequestsPerMinute = 4
	m := NewManager(st,
		func(context.Context, string) (string, error) { return "synthetic-token", nil },
		roundTripFunc(func(r *http.Request) (*http.Response, error) {
			t.Errorf("unexpected request to %s", r.URL.Path)
			return nil, io.ErrUnexpectedEOF
		}),
	)
	defer func() { _ = m.Shutdown(context.Background()) }()
	now := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
	m.Now = func() time.Time { return now }
	m.minuteStamps = []time.Time{now.Add(-50 * time.Second), now.Add(-30 * time.Second), now.Add(-10 * time.Second)}
	admin := model.NetworkActor{Role: model.NetworkAudienceAdmin}

	small, err := m.Evaluate(context.Background(), admin, "software", 10<<20, "", false)
	if err != nil || !small.Available {
		t.Fatalf("10 MB file refused with one request left: %+v %v", small, err)
	}
	large, err := m.Evaluate(context.Background(), admin, "software", 40<<20, "", false)
	if err != nil || large.Available || large.Code != "rate_limited" || large.RetryAfterSeconds != 10 {
		t.Fatalf("40 MB file: %+v %v", large, err)
	}
	scan, err := m.CreatePending("owner", "large.bin", "", 40<<20, false)
	if err != nil {
		t.Fatal(err)
	}
	if m.Attach(context.Background(), scan.ID, "owner", "large.bin", 40<<20) != nil {
		t.Fatal("large file attached without enough requests")
	}
	if got, _ := m.Get(scan.ID, "owner"); got.Code != "rate_limited" || len(m.minuteStamps) != 3 || st.daily != 0 {
		t.Fatalf("refused scan spent requests: %+v, %d, %d", got, len(m.minuteStamps), st.daily)
	}

	st.settings.RequestsPerMinute = 1
	m.minuteStamps = nil
	if large, err = m.Evaluate(context.Background(), admin, "software", 40<<20, "", false); err != nil || large.Available || large.Code != "quota_exceeded" || large.RetryAfterSeconds != 0 {
		t.Fatalf("40 MB file with one request per minute: %+v %v", large, err)
	}
}

func TestSlowUploadKeepsGoingWhileItAdvances(t *testing.T) {
	const chunk = 32 << 10
	payload := bytes.Repeat([]byte("Y"), 12*chunk)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/files" {
			readMultipartFile(t, r)
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"id": "analysis-slow"}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"attributes": map[string]any{"status": "completed", "stats": map[string]any{"undetected": 70}}}})
	}))
	defer srv.Close()
	m := newTestManager(newFakeStore(), srv.URL)
	m.WriteTimeout = 150 * time.Millisecond
	defer func() { _ = m.Shutdown(context.Background()) }()
	scan, err := m.CreatePending("owner", "slow.bin", "", int64(len(payload)), false)
	if err != nil {
		t.Fatal(err)
	}
	branch := m.Attach(context.Background(), scan.ID, "owner", "slow.bin", int64(len(payload)))
	if branch == nil {
		t.Fatal("expected branch")
	}
	for offset := 0; offset < len(payload); offset += chunk {
		time.Sleep(30 * time.Millisecond)
		if offset == 4*chunk {
			time.Sleep(2 * m.WriteTimeout) // a paused download is not a stalled upload
		}
		branch.Feed(payload[offset : offset+chunk])
	}
	branch.Finish()
	if done := waitForTerminalScan(t, m, scan.ID, "owner"); done.Status != "completed" || done.Report == nil || done.Report.Verdict != "clean" {
		t.Fatalf("slow upload: %+v", done)
	}
}

func TestReportLinkSurvivesAQuotaReachedAfterUpload(t *testing.T) {
	st := newFakeStore()
	payload := []byte("synthetic file")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/files" {
			t.Errorf("unexpected request to %s", r.URL.Path)
			return
		}
		readMultipartFile(t, r)
		st.mu.Lock()
		st.daily = st.settings.DailyLimit
		st.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"id": "analysis-quota"}})
	}))
	defer srv.Close()
	m := newTestManager(st, srv.URL)
	defer func() { _ = m.Shutdown(context.Background()) }()
	scan, err := m.CreatePending("owner", "file.bin", "", int64(len(payload)), false)
	if err != nil {
		t.Fatal(err)
	}
	branch := m.Attach(context.Background(), scan.ID, "owner", "file.bin", int64(len(payload)))
	branch.Feed(payload)
	branch.Finish()
	sum := sha256.Sum256(payload)
	done := waitForTerminalScan(t, m, scan.ID, "owner")
	if done.Status != "unavailable" || done.Code != "quota_exceeded" || done.Report == nil || !strings.HasSuffix(done.Report.ReportURL, hex.EncodeToString(sum[:])) {
		t.Fatalf("unexpected scan: %+v", done)
	}
}

func TestRefusalsOnlyPauseForTheExhaustedPeriod(t *testing.T) {
	const documented = `{"error":{"code":"QuotaExceededError","message":"You have exceeded one of your quotas (minute, daily or monthly)."}}`
	const plain = `{"error":{"code":"QuotaExceededError","message":"Quota exceeded"}}`
	start := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
	midnight := time.Date(2026, 6, 11, 0, 0, 0, 0, time.UTC)
	nextMonth := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		body           string
		daily, monthly int
		until          time.Time
		code           string
	}{
		"documented message":   {documented, 4, 4, start.Add(65 * time.Second), "rate_limited"},
		"plain message":        {plain, 4, 4, start.Add(65 * time.Second), "rate_limited"},
		"full daily counter":   {plain, 500, 500, midnight, "quota_exceeded"},
		"full monthly counter": {plain, 500, 15500, nextMonth, "quota_exceeded"},
		"named daily quota":    {`{"error":{"message":"Daily quota exceeded"}}`, 4, 4, midnight, "quota_exceeded"},
	} {
		t.Run(name, func(t *testing.T) {
			st := newFakeStore()
			st.daily, st.monthly = tc.daily, tc.monthly
			m := newTestManager(st, "http://unused.invalid")
			defer func() { _ = m.Shutdown(context.Background()) }()
			m.Now = func() time.Time { return start }
			code, _ := m.classifyHTTPError(context.Background(), http.StatusTooManyRequests, "", []byte(tc.body))
			if code != tc.code || st.cooldownUntil == nil || !st.cooldownUntil.Equal(tc.until) {
				t.Fatalf("%s until %v, want %s until %v", code, st.cooldownUntil, tc.code, tc.until)
			}
		})
	}

	st := newFakeStore()
	now := start
	status := http.StatusTooManyRequests
	m := newTestManager(st, "http://unused.invalid")
	defer func() { _ = m.Shutdown(context.Background()) }()
	m.Now = func() time.Time { return now }
	m.client.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(plain))}, nil
	})
	for i, step := range []struct {
		after  time.Duration
		status int
		code   string
	}{
		{0, http.StatusTooManyRequests, "rate_limited"},
		{time.Second, http.StatusTooManyRequests, "rate_limited"}, // another scan refused in the same minute
		{70 * time.Second, http.StatusOK, "invalid_response"},
		{time.Second, http.StatusTooManyRequests, "rate_limited"},
		{70 * time.Second, http.StatusTooManyRequests, "quota_exceeded"},
	} {
		now, status = now.Add(step.after), step.status
		if _, code, _ := m.fetchUploadURL(context.Background(), "synthetic-token"); code != step.code {
			t.Fatalf("step %d: %q, want %q", i, code, step.code)
		}
	}
	if st.cooldownUntil == nil || !st.cooldownUntil.Equal(midnight) {
		t.Fatalf("second refusal in a row: paused until %v", st.cooldownUntil)
	}
	if err := m.KeyChanged(context.Background()); err != nil || st.cooldownUntil != nil || st.daily != 0 || !m.refusedUntil.IsZero() || len(m.minuteStamps) != 0 {
		t.Fatalf("new key keeps the old limits: %v %v %d", err, st.cooldownUntil, st.daily)
	}
}

func TestStreamBranchRejectsWrongSize(t *testing.T) {
	m := NewManager(newFakeStore(),
		func(context.Context, string) (string, error) { return "synthetic-token", nil },
		roundTripFunc(func(r *http.Request) (*http.Response, error) {
			defer r.Body.Close()
			_, err := io.Copy(io.Discard, r.Body)
			if err == nil {
				t.Error("unexpected complete multipart upload")
			}
			return nil, io.ErrUnexpectedEOF
		}),
	)
	defer m.Shutdown(context.Background())
	for _, payload := range []string{"abc", "abcde"} {
		scan, err := m.CreatePending("owner", "archive.zip", "", 4, false)
		if err != nil {
			t.Fatal(err)
		}
		branch := m.Attach(t.Context(), scan.ID, "owner", "archive.zip", 4)
		if branch == nil {
			t.Fatal("expected attached branch")
		}
		branch.Feed([]byte(payload))
		branch.Finish()
		done := waitForTerminalScan(t, m, scan.ID, "owner")
		if done.Status != "failed" || done.Code != "size_mismatch" || done.Report != nil {
			t.Fatalf("unexpected result for %d bytes: %+v", len(payload), done)
		}
	}
}

func TestEvaluateScopesAdminGuidanceFromNonAdmin(t *testing.T) {
	st := newFakeStore()
	st.settings.AllowPublic = true
	st.settings.AllowTrusted = true
	m := newTestManager(st, "http://unused.invalid")
	defer func() { _ = m.Shutdown(context.Background()) }()
	admin := model.NetworkActor{Role: model.NetworkAudienceAdmin}
	public := model.NetworkActor{Role: model.NetworkAudiencePublic}
	trusted := model.NetworkActor{Role: model.NetworkAudienceTrusted, UserID: "u1"}

	eligAdmin, err := m.Evaluate(context.Background(), admin, "software", 1024, "", true)
	if err != nil || eligAdmin.Code != "direct_download" || !strings.Contains(eligAdmin.Reason, "Route this service") {
		t.Fatalf("expected admin guidance for direct_download, got %+v err=%v", eligAdmin, err)
	}
	for _, nonAdmin := range []model.NetworkActor{public, trusted} {
		elig, err := m.Evaluate(context.Background(), nonAdmin, "software", 1024, "", true)
		if err != nil || elig.Code != "direct_download" || strings.Contains(elig.Reason, "Network settings") || strings.Contains(elig.Reason, "Route this service") {
			t.Fatalf("non-admin %+v saw admin instructions for direct_download: %+v err=%v", nonAdmin, elig, err)
		}
	}

	m.mu.Lock()
	m.authError = true
	m.mu.Unlock()
	eligAdmin, err = m.Evaluate(context.Background(), admin, "software", 1024, "", false)
	if err != nil || eligAdmin.Code != "api_auth_error" || !strings.Contains(eligAdmin.Reason, "Security settings") {
		t.Fatalf("expected admin guidance for api_auth_error, got %+v err=%v", eligAdmin, err)
	}
	for _, nonAdmin := range []model.NetworkActor{public, trusted} {
		elig, err := m.Evaluate(context.Background(), nonAdmin, "software", 1024, "", false)
		if err != nil || elig.Code != "api_auth_error" || strings.Contains(elig.Reason, "Security settings") || strings.Contains(elig.Reason, "API key") {
			t.Fatalf("non-admin %+v saw admin key instructions for api_auth_error: %+v err=%v", nonAdmin, elig, err)
		}
	}
}

func TestErrorClassificationAndCancellation(t *testing.T) {
	t.Run("http_200_read_error_not_reported_as_http_200", func(t *testing.T) {
		m := NewManager(newFakeStore(),
			func(context.Context, string) (string, error) { return "synthetic-token", nil },
			roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(errReader{err: io.ErrUnexpectedEOF}),
				}, nil
			}),
		)
		defer func() { _ = m.Shutdown(context.Background()) }()
		_, code, msg := m.fetchUploadURL(context.Background(), "synthetic-token")
		if code != "invalid_response" || strings.Contains(msg, "HTTP 200") {
			t.Fatalf("unexpected fetchUploadURL read error: code=%q msg=%q", code, msg)
		}
	})

	t.Run("wait_minute_slot_cancel_marks_scan_canceled", func(t *testing.T) {
		st := newFakeStore()
		st.settings.RequestsPerMinute = 1
		m := newTestManager(st, "http://unused.invalid")
		defer func() { _ = m.Shutdown(context.Background()) }()
		m.InitialPollDelay = time.Millisecond
		m.minuteStamps = []time.Time{m.now()}
		scan, err := m.CreatePending("owner", "archive.zip", "", 4, false)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			m.pollAnalysis(ctx, scan.ID, "synthetic-token", "analysis-1", "archive.zip", 4, "", "", st.settings)
		}()
		time.Sleep(15 * time.Millisecond)
		cancel()
		<-done
		got, ok := m.Get(scan.ID, "owner")
		if !ok || got.Status != "canceled" || got.Code != "canceled" {
			t.Fatalf("expected canceled scan on shutdown cancel, got ok=%v scan=%+v", ok, got)
		}
	})
}

type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }
