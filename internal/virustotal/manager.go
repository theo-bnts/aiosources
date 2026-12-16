// Package virustotal manages zero-disk, dual-stream VirusTotal API v3 file
// scanning, quota accounting, and background verdict polling.
package virustotal

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/theo-bnts/aiosources/internal/model"
)

const (
	DefaultBaseURL         = "https://www.virustotal.com/api/v3"
	DefaultMaxConcurrent   = 2
	DefaultWriteTimeout    = 45 * time.Second
	DefaultPollMaxDuration = 15 * time.Minute
	pendingScanTTL         = 2 * time.Minute
	finishedScanTTL        = 30 * time.Minute
	maxRetainedScans       = 128
	branchChunkSize        = 32 << 10 // 32 KiB
	branchQueueDepth       = 32       // <= 1 MiB buffered per active scan
	eicarSHA256            = "275a021bbfb6489e54d471899f7db9d1663fc695ec2fe2a2c4538aabf651fd0f"
)

var branchChunkPool = sync.Pool{
	New: func() any {
		buf := make([]byte, branchChunkSize)
		return &buf
	},
}

type Store interface {
	VirusTotalSettingsCached(ctx context.Context) (model.VirusTotalSettings, error)
	VirusTotalQuotaUsage(ctx context.Context, now time.Time) (dailyUsed, monthlyUsed int, cooldownUntil *time.Time, cooldownReason string, cachedCount int64, err error)
	IncrementVirusTotalQuota(ctx context.Context, now time.Time, delta int) error
	SetVirusTotalCooldown(ctx context.Context, until *time.Time, reason string) error
	LookupVirusTotalCacheByRelease(ctx context.Context, releaseKey string, maxAge time.Duration) (*model.VirusTotalReport, error)
	LookupVirusTotalCacheBySHA256(ctx context.Context, hash string, maxAge time.Duration) (*model.VirusTotalReport, error)
	SaveVirusTotalCache(ctx context.Context, report model.VirusTotalReport, releaseKey string) error
}

type TestResult struct {
	Valid             bool   `json:"valid"`
	Message           string `json:"message"`
	DurationMS        int64  `json:"duration_ms"`
	RemoteDailyUsed   *int   `json:"remote_daily_used,omitempty"`
	RemoteDailyLimit  *int   `json:"remote_daily_limit,omitempty"`
	RemoteMonthlyUsed *int   `json:"remote_monthly_used,omitempty"`
	RemoteMonthlyMax  *int   `json:"remote_monthly_limit,omitempty"`
	QuotaAPI          bool   `json:"quota_api"`
}

type scanEntry struct {
	ownerKey    string
	releaseKey  string
	forceRescan bool
	attached    bool
	scan        model.VirusTotalScan
}

type Manager struct {
	store   Store
	secrets model.SecretResolver
	client  *http.Client

	// Configurable overrides primarily for deterministic tests.
	BaseURL           string
	DirectUploadBytes int64
	WriteTimeout      time.Duration
	InitialPollDelay  time.Duration
	MinPollInterval   time.Duration
	MaxPollDuration   time.Duration
	Now               func() time.Time

	slots chan struct{}

	baseCtx    context.Context
	baseCancel context.CancelFunc
	wg         sync.WaitGroup

	mu            sync.Mutex
	scans         map[string]*scanEntry
	minuteStamps  []time.Time
	authError     bool
	allowHTTPBase bool
}

func NewManager(st Store, secrets model.SecretResolver, transport http.RoundTripper) *Manager {
	if transport == nil {
		transport = http.DefaultTransport
	}
	ctx, cancel := context.WithCancel(context.Background())
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 || req.URL.Scheme != "https" {
				return errors.New("VirusTotal redirect not permitted")
			}
			// Never forward the API key across host changes on redirects.
			if len(via) > 0 && !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
				req.Header.Del("x-apikey")
			}
			return nil
		},
	}
	return &Manager{
		store:             st,
		secrets:           secrets,
		client:            client,
		BaseURL:           DefaultBaseURL,
		DirectUploadBytes: model.VirusTotalDirectUploadBytes,
		WriteTimeout:      DefaultWriteTimeout,
		InitialPollDelay:  15 * time.Second,
		MinPollInterval:   20 * time.Second,
		MaxPollDuration:   DefaultPollMaxDuration,
		Now:               time.Now,
		slots:             make(chan struct{}, DefaultMaxConcurrent),
		baseCtx:           ctx,
		baseCancel:        cancel,
		scans:             make(map[string]*scanEntry),
	}
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now().UTC()
	}
	return time.Now().UTC()
}

func (m *Manager) baseURL() string {
	if m.BaseURL != "" {
		return strings.TrimRight(m.BaseURL, "/")
	}
	return DefaultBaseURL
}

func (m *Manager) directUploadLimit() int64 {
	if m.DirectUploadBytes > 0 {
		return m.DirectUploadBytes
	}
	return model.VirusTotalDirectUploadBytes
}

func (m *Manager) writeTimeout() time.Duration {
	if m.WriteTimeout > 0 {
		return m.WriteTimeout
	}
	return DefaultWriteTimeout
}

func (m *Manager) ClearAuthError() {
	m.mu.Lock()
	m.authError = false
	m.mu.Unlock()
}

func (m *Manager) Shutdown(ctx context.Context) error {
	if m == nil {
		return nil
	}
	m.baseCancel()
	done := make(chan struct{})
	go func() {
		m.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func nextUTCDay(now time.Time) time.Time {
	u := now.UTC()
	return time.Date(u.Year(), u.Month(), u.Day()+1, 0, 0, 0, 0, time.UTC)
}

func nextUTCMonth(now time.Time) time.Time {
	u := now.UTC()
	return time.Date(u.Year(), u.Month()+1, 1, 0, 0, 0, 0, time.UTC)
}

func (m *Manager) pruneMinuteStampsLocked(now time.Time) {
	cutoff := now.Add(-time.Minute)
	keep := m.minuteStamps[:0]
	for _, ts := range m.minuteStamps {
		if ts.After(cutoff) {
			keep = append(keep, ts)
		}
	}
	m.minuteStamps = keep
}

func (m *Manager) minuteWindowState(now time.Time, rpm int) (used, resetSeconds int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneMinuteStampsLocked(now)
	used = len(m.minuteStamps)
	if rpm > 0 && used >= rpm && len(m.minuteStamps) > 0 {
		wait := m.minuteStamps[0].Add(time.Minute).Sub(now)
		if wait > 0 {
			resetSeconds = int((wait + time.Second - 1) / time.Second)
		}
	}
	return used, resetSeconds
}

func (m *Manager) reserveMinuteSlot(now time.Time, rpm int) (ok bool, wait time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneMinuteStampsLocked(now)
	if rpm > 0 && len(m.minuteStamps) >= rpm {
		w := m.minuteStamps[0].Add(time.Minute).Sub(now)
		if w < 100*time.Millisecond {
			w = 100 * time.Millisecond
		}
		return false, w
	}
	m.minuteStamps = append(m.minuteStamps, now)
	return true, 0
}

func (m *Manager) waitMinuteSlot(ctx context.Context, rpm int) error {
	for {
		ok, wait := m.reserveMinuteSlot(m.now(), rpm)
		if ok {
			return nil
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (m *Manager) recordAPIRequest(ctx context.Context) {
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = m.store.IncrementVirusTotalQuota(saveCtx, m.now(), 1)
}

func (m *Manager) QuotaStatus(ctx context.Context) (model.VirusTotalQuotaStatus, error) {
	settings, err := m.store.VirusTotalSettingsCached(ctx)
	if err != nil {
		return model.VirusTotalQuotaStatus{}, err
	}
	now := m.now()
	daily, monthly, cooldownUntil, cooldownReason, cachedCount, err := m.store.VirusTotalQuotaUsage(ctx, now)
	if err != nil {
		return model.VirusTotalQuotaStatus{}, err
	}
	minUsed, minReset := m.minuteWindowState(now, settings.RequestsPerMinute)
	m.mu.Lock()
	authErr := m.authError
	m.mu.Unlock()
	return model.VirusTotalQuotaStatus{
		MinuteUsed:         minUsed,
		MinuteLimit:        settings.RequestsPerMinute,
		MinuteResetSeconds: minReset,
		DailyUsed:          daily,
		DailyLimit:         settings.DailyLimit,
		DailyResetAt:       nextUTCDay(now),
		MonthlyUsed:        monthly,
		MonthlyLimit:       settings.MonthlyLimit,
		MonthlyResetAt:     nextUTCMonth(now),
		CooldownUntil:      cooldownUntil,
		CooldownReason:     cooldownReason,
		AuthError:          authErr,
		ActiveScans:        len(m.slots),
		MaxConcurrentScans: cap(m.slots),
		CachedVerdicts:     cachedCount,
	}, nil
}

func requiredRequestsForSize(size, directLimit int64) int {
	if size > directLimit {
		return 3 // upload_url + upload + at least 1 analysis poll
	}
	return 2 // upload + at least 1 analysis poll
}

// Evaluate computes whether VirusTotal scanning should be offered for a download.
// When Enabled is false or Allowed is false for the caller, the UI skips the prompt completely.
func (m *Manager) Evaluate(ctx context.Context, actor model.NetworkActor, mediaType string, size int64, releaseKey string, directDownload bool) (model.VirusTotalEligibility, error) {
	if m == nil || m.store == nil {
		return model.VirusTotalEligibility{}, nil
	}
	settings, err := m.store.VirusTotalSettingsCached(ctx)
	if err != nil {
		return model.VirusTotalEligibility{}, err
	}
	if !settings.Enabled {
		return model.VirusTotalEligibility{Enabled: false, Allowed: false, Code: "disabled"}, nil
	}
	if !settings.AllowsActor(actor) {
		return model.VirusTotalEligibility{Enabled: true, Allowed: false, Code: "not_allowed"}, nil
	}
	if !settings.AllowsCategory(mediaType) {
		return model.VirusTotalEligibility{Enabled: true, Allowed: false, Code: "category_excluded"}, nil
	}
	maxBytes := settings.MaxFileBytes()
	out := model.VirusTotalEligibility{
		Enabled:  true,
		Allowed:  true,
		MaxBytes: maxBytes,
	}
	if settings.CacheHours > 0 && releaseKey != "" {
		if cached, cacheErr := m.store.LookupVirusTotalCacheByRelease(ctx, releaseKey, time.Duration(settings.CacheHours)*time.Hour); cacheErr == nil && cached != nil {
			out.CachedReport = cached
		}
	}
	if settings.APIKeySecret == "" {
		out.Code = "no_api_key"
		out.Reason = "VirusTotal API key is not configured."
		return out, nil
	}
	admin := actor.Role == model.NetworkAudienceAdmin || actor.Role == ""
	if directDownload {
		out.Code = "direct_download"
		out.Reason = "Unavailable for direct browser downloads."
		if admin {
			out.Reason = "Unavailable for direct browser downloads. Route this service’s downloads through the server to enable antivirus scanning."
		}
		return out, nil
	}
	if size > 0 && size > maxBytes {
		out.Code = "file_too_large"
		out.Reason = fmt.Sprintf("File exceeds the %d MB VirusTotal limit.", settings.MaxFileMiB)
		return out, nil
	}
	m.mu.Lock()
	authErr := m.authError
	m.mu.Unlock()
	if authErr {
		out.Code = "api_auth_error"
		out.Reason = "Antivirus scanning is temporarily unavailable."
		if admin {
			out.Reason = "The configured VirusTotal API key was rejected. Check Security settings."
		}
		return out, nil
	}
	now := m.now()
	daily, monthly, cooldownUntil, cooldownReason, _, err := m.store.VirusTotalQuotaUsage(ctx, now)
	if err != nil {
		return model.VirusTotalEligibility{}, err
	}
	if cooldownUntil != nil && cooldownUntil.After(now) {
		secs := int((cooldownUntil.Sub(now) + time.Second - 1) / time.Second)
		out.RetryAfterSeconds = secs
		if secs <= 120 {
			out.Code = "rate_limited"
			out.Reason = fmt.Sprintf("VirusTotal rate limit active. Try again in %ds.", secs)
		} else {
			out.Code = "quota_exceeded"
			if cooldownReason != "" {
				out.Reason = cooldownReason
			} else {
				out.Reason = "VirusTotal API quota exceeded. Scanning will resume automatically after reset."
			}
		}
		return out, nil
	}
	needed := requiredRequestsForSize(size, m.directUploadLimit())
	if settings.DailyLimit > 0 && daily+needed > settings.DailyLimit {
		out.Code = "quota_exceeded"
		out.Reason = fmt.Sprintf("Daily VirusTotal quota reached (%d / %d requests).", daily, settings.DailyLimit)
		return out, nil
	}
	if settings.MonthlyLimit > 0 && monthly+needed > settings.MonthlyLimit {
		out.Code = "quota_exceeded"
		out.Reason = fmt.Sprintf("Monthly VirusTotal quota reached (%d / %d requests).", monthly, settings.MonthlyLimit)
		return out, nil
	}
	minUsed, minReset := m.minuteWindowState(now, settings.RequestsPerMinute)
	if settings.RequestsPerMinute > 0 && minUsed >= settings.RequestsPerMinute {
		out.Code = "rate_limited"
		out.RetryAfterSeconds = max(1, minReset)
		out.Reason = fmt.Sprintf("Per-minute VirusTotal limit reached (%d / %d). Available in %ds.", minUsed, settings.RequestsPerMinute, out.RetryAfterSeconds)
		return out, nil
	}
	if len(m.slots) >= cap(m.slots) {
		out.Code = "busy"
		out.Reason = fmt.Sprintf("Maximum concurrent scans in progress (%d / %d). Try again shortly.", len(m.slots), cap(m.slots))
		return out, nil
	}
	out.Available = true
	return out, nil
}

func newScanID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

func (m *Manager) sweepScansLocked(now time.Time) {
	for id, entry := range m.scans {
		st := entry.scan.Status
		if st == "pending" && !entry.attached && now.Sub(entry.scan.StartedAt) > pendingScanTTL {
			entry.scan.Status = "failed"
			entry.scan.Code = "expired"
			entry.scan.Message = "Download did not start in time for scanning."
			entry.scan.UpdatedAt = now
			done := now
			entry.scan.CompletedAt = &done
		}
		if entry.scan.CompletedAt != nil && now.Sub(*entry.scan.CompletedAt) > finishedScanTTL {
			delete(m.scans, id)
		}
	}
	if len(m.scans) <= maxRetainedScans {
		return
	}
	type pair struct {
		id string
		at time.Time
	}
	finished := make([]pair, 0, len(m.scans))
	for id, entry := range m.scans {
		if entry.scan.CompletedAt != nil {
			finished = append(finished, pair{id: id, at: *entry.scan.CompletedAt})
		}
	}
	slices.SortFunc(finished, func(a, b pair) int {
		if a.at.Before(b.at) {
			return -1
		}
		if a.at.After(b.at) {
			return 1
		}
		return 0
	})
	for _, p := range finished {
		if len(m.scans) <= maxRetainedScans {
			break
		}
		delete(m.scans, p.id)
	}
}

func cloneScan(s model.VirusTotalScan) model.VirusTotalScan {
	if s.Report != nil {
		cp := *s.Report
		s.Report = &cp
	}
	if s.CompletedAt != nil {
		cp := *s.CompletedAt
		s.CompletedAt = &cp
	}
	return s
}

func (m *Manager) CreatePending(ownerKey, filename, releaseKey string, size int64, forceRescan bool) (model.VirusTotalScan, error) {
	id, err := newScanID()
	if err != nil {
		return model.VirusTotalScan{}, err
	}
	now := m.now()
	scan := model.VirusTotalScan{
		ID:        id,
		Status:    "pending",
		Filename:  sanitizeScanFilename(filename),
		FileSize:  max(int64(0), size),
		StartedAt: now,
		UpdatedAt: now,
	}
	m.mu.Lock()
	m.sweepScansLocked(now)
	m.scans[id] = &scanEntry{
		ownerKey:    ownerKey,
		releaseKey:  releaseKey,
		forceRescan: forceRescan,
		scan:        scan,
	}
	m.mu.Unlock()
	return scan, nil
}

func (m *Manager) Get(scanID, ownerKey string) (model.VirusTotalScan, bool) {
	if scanID == "" || ownerKey == "" {
		return model.VirusTotalScan{}, false
	}
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sweepScansLocked(now)
	entry, ok := m.scans[scanID]
	if !ok || entry.ownerKey != ownerKey {
		return model.VirusTotalScan{}, false
	}
	return cloneScan(entry.scan), true
}

func (m *Manager) ListForOwner(ownerKey string) []model.VirusTotalScan {
	if ownerKey == "" {
		return []model.VirusTotalScan{}
	}
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sweepScansLocked(now)
	items := make([]model.VirusTotalScan, 0, 4)
	for _, entry := range m.scans {
		if entry.ownerKey == ownerKey {
			items = append(items, cloneScan(entry.scan))
		}
	}
	slices.SortFunc(items, func(a, b model.VirusTotalScan) int {
		if a.StartedAt.After(b.StartedAt) {
			return -1
		}
		if a.StartedAt.Before(b.StartedAt) {
			return 1
		}
		return 0
	})
	return items
}

func (m *Manager) MarkUnavailable(scanID, ownerKey, code, message string) {
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.scans[scanID]
	if !ok || (ownerKey != "" && entry.ownerKey != ownerKey) || entry.attached || entry.scan.CompletedAt != nil {
		return
	}
	entry.attached = true
	entry.scan.Status = "unavailable"
	entry.scan.Code = code
	entry.scan.Message = message
	entry.scan.UpdatedAt = now
	done := now
	entry.scan.CompletedAt = &done
}

func (m *Manager) updateScan(scanID string, fn func(*model.VirusTotalScan)) {
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.scans[scanID]
	if !ok {
		return
	}
	fn(&entry.scan)
	entry.scan.UpdatedAt = now
}

func (m *Manager) finishScan(scanID, status, code, message string, report *model.VirusTotalReport) {
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.scans[scanID]
	if !ok || entry.scan.CompletedAt != nil {
		return
	}
	entry.scan.Status = status
	entry.scan.Code = code
	entry.scan.Message = message
	if report != nil {
		cp := *report
		entry.scan.Report = &cp
		if entry.scan.SHA256 == "" {
			entry.scan.SHA256 = cp.SHA256
		}
	}
	entry.scan.UpdatedAt = now
	done := now
	entry.scan.CompletedAt = &done
}

type queuedChunk struct {
	bufPtr *[]byte
	n      int
}

// StreamBranch accepts file bytes concurrently with the browser download.
// Errors or slowness inside VirusTotal strictly detach the branch and never
// surface as errors to the download stream.
type StreamBranch struct {
	ch        chan queuedChunk
	dead      chan struct{}
	deadOnce  sync.Once
	closeOnce sync.Once
	timeout   time.Duration
	expected  int64
	fed       int64
	abortErr  atomic.Value
	onAbort   func(error)
	onTimeout func()
}

type errBox struct{ err error }

func (b *StreamBranch) kill(err error) {
	if err != nil {
		b.abortErr.CompareAndSwap(nil, errBox{err: err})
	}
	b.deadOnce.Do(func() {
		close(b.dead)
	})
}

func (b *StreamBranch) loadAbortErr() error {
	if stored := b.abortErr.Load(); stored != nil {
		return stored.(errBox).err
	}
	return nil
}

func (b *StreamBranch) isDead() bool {
	select {
	case <-b.dead:
		return true
	default:
		return false
	}
}

// Feed copies bytes into the bounded async queue for VirusTotal.
func (b *StreamBranch) Feed(p []byte) {
	if b == nil || len(p) == 0 || b.isDead() {
		return
	}
	if int64(len(p)) > b.expected-b.fed {
		b.Abort(io.ErrUnexpectedEOF)
		return
	}
	b.fed += int64(len(p))
	for len(p) > 0 {
		if b.isDead() {
			return
		}
		ptr := branchChunkPool.Get().(*[]byte)
		buf := *ptr
		n := copy(buf, p)
		p = p[n:]
		select {
		case b.ch <- queuedChunk{bufPtr: ptr, n: n}:
		case <-b.dead:
			branchChunkPool.Put(ptr)
			return
		default:
			timer := time.NewTimer(b.timeout)
			select {
			case b.ch <- queuedChunk{bufPtr: ptr, n: n}:
				timer.Stop()
			case <-b.dead:
				timer.Stop()
				branchChunkPool.Put(ptr)
				return
			case <-timer.C:
				branchChunkPool.Put(ptr)
				b.kill(errors.New("VirusTotal upload timed out"))
				if b.onTimeout != nil {
					b.onTimeout()
				}
				return
			}
		}
	}
}

// Finish closes the stream after the browser download finishes delivering all bytes.
func (b *StreamBranch) Finish() {
	if b == nil {
		return
	}
	b.closeOnce.Do(func() {
		if b.fed != b.expected {
			b.kill(io.ErrUnexpectedEOF)
			if b.onAbort != nil {
				b.onAbort(io.ErrUnexpectedEOF)
			}
		}
		close(b.ch)
	})
}

// Abort terminates the VirusTotal upload early (for example, if the browser disconnects).
func (b *StreamBranch) Abort(err error) {
	if b == nil {
		return
	}
	if err == nil {
		err = context.Canceled
	}
	b.closeOnce.Do(func() {
		b.kill(err)
		if b.onAbort != nil {
			b.onAbort(err)
		}
		close(b.ch)
	})
}

// Attach connects a pending scan to a live HTTP 200 GET download stream.
// Returning nil means the browser download should continue normally without teeing.
func (m *Manager) Attach(reqCtx context.Context, scanID, ownerKey, filename string, contentLength int64) *StreamBranch {
	if m == nil || scanID == "" {
		return nil
	}
	safeName := sanitizeScanFilename(filename)
	m.mu.Lock()
	entry, ok := m.scans[scanID]
	if !ok || (ownerKey != "" && entry.ownerKey != ownerKey) || entry.attached || entry.scan.Status != "pending" {
		m.mu.Unlock()
		return nil
	}
	entry.attached = true
	if safeName != "" {
		entry.scan.Filename = safeName
	}
	if contentLength > 0 {
		entry.scan.FileSize = contentLength
	}
	releaseKey := entry.releaseKey
	forceRescan := entry.forceRescan
	m.mu.Unlock()

	settings, err := m.store.VirusTotalSettingsCached(reqCtx)
	if err != nil || !settings.Enabled || settings.APIKeySecret == "" {
		m.finishScan(scanID, "unavailable", "disabled", "VirusTotal scanning is not currently configured.", nil)
		return nil
	}
	if contentLength <= 0 {
		m.finishScan(scanID, "unavailable", "unknown_size", "File size was not reported by the upstream host.", nil)
		return nil
	}
	if contentLength > settings.MaxFileBytes() {
		m.finishScan(scanID, "unavailable", "file_too_large", fmt.Sprintf("File exceeds the %d MB VirusTotal limit.", settings.MaxFileMiB), nil)
		return nil
	}
	apiKey, err := m.secrets(reqCtx, settings.APIKeySecret)
	if err != nil || strings.TrimSpace(apiKey) == "" {
		m.finishScan(scanID, "failed", "no_api_key", "Could not read the VirusTotal API key secret.", nil)
		return nil
	}
	apiKey = strings.TrimSpace(apiKey)

	select {
	case m.slots <- struct{}{}:
	default:
		m.finishScan(scanID, "unavailable", "busy", "Maximum concurrent VirusTotal scans reached.", nil)
		return nil
	}
	releaseSlot := func() { <-m.slots }

	// Re-check persisted quota right before committing upstream calls.
	now := m.now()
	daily, monthly, cooldownUntil, cooldownReason, _, err := m.store.VirusTotalQuotaUsage(reqCtx, now)
	if err != nil {
		releaseSlot()
		m.finishScan(scanID, "failed", "storage_error", "Could not check VirusTotal quota.", nil)
		return nil
	}
	if cooldownUntil != nil && cooldownUntil.After(now) {
		releaseSlot()
		msg := cooldownReason
		if msg == "" {
			msg = "VirusTotal rate limit is active."
		}
		m.finishScan(scanID, "unavailable", "rate_limited", msg, nil)
		return nil
	}
	needed := requiredRequestsForSize(contentLength, m.directUploadLimit())
	if (settings.DailyLimit > 0 && daily+needed > settings.DailyLimit) || (settings.MonthlyLimit > 0 && monthly+needed > settings.MonthlyLimit) {
		releaseSlot()
		m.finishScan(scanID, "unavailable", "quota_exceeded", "VirusTotal API quota reached.", nil)
		return nil
	}

	uploadURL := m.baseURL() + "/files"
	if contentLength > m.directUploadLimit() {
		if ok, wait := m.reserveMinuteSlot(m.now(), settings.RequestsPerMinute); !ok {
			releaseSlot()
			m.finishScan(scanID, "unavailable", "rate_limited", fmt.Sprintf("Per-minute VirusTotal limit reached. Try again in %ds.", int((wait+time.Second-1)/time.Second)), nil)
			return nil
		}
		urlCtx, cancel := context.WithTimeout(reqCtx, 15*time.Second)
		largeURL, code, msg := m.fetchUploadURL(urlCtx, apiKey)
		cancel()
		if largeURL == "" {
			releaseSlot()
			status := "failed"
			if code == "rate_limited" || code == "quota_exceeded" {
				status = "unavailable"
			}
			m.finishScan(scanID, status, code, msg, nil)
			return nil
		}
		uploadURL = largeURL
	}

	// Reserve minute slot for the upload POST itself.
	if ok, wait := m.reserveMinuteSlot(m.now(), settings.RequestsPerMinute); !ok {
		releaseSlot()
		m.finishScan(scanID, "unavailable", "rate_limited", fmt.Sprintf("Per-minute VirusTotal limit reached. Try again in %ds.", int((wait+time.Second-1)/time.Second)), nil)
		return nil
	}

	headerBytes, footerBytes, contentType, err := buildMultipartEnvelope(safeName)
	if err != nil {
		releaseSlot()
		m.finishScan(scanID, "failed", "upload_error", "Could not prepare file upload.", nil)
		return nil
	}
	totalContentLength := int64(len(headerBytes)) + contentLength + int64(len(footerBytes))

	uploadCtx, uploadCancel := context.WithTimeout(m.baseCtx, 30*time.Minute)
	pipeReader, pipeWriter := io.Pipe()
	shaCh := make(chan string, 1)
	branch := &StreamBranch{
		ch:       make(chan queuedChunk, branchQueueDepth),
		dead:     make(chan struct{}),
		timeout:  m.writeTimeout(),
		expected: contentLength,
		onAbort: func(abortErr error) {
			if errors.Is(abortErr, io.ErrUnexpectedEOF) {
				m.finishScan(scanID, "failed", "size_mismatch", "Antivirus scanning stopped because the file size differed from the expected size.", nil)
			}
			uploadCancel()
			_ = pipeWriter.CloseWithError(abortErr)
		},
		onTimeout: func() {
			m.finishScan(scanID, "failed", "upload_timeout", "VirusTotal upload stalled; your download continued unaffected.", nil)
			uploadCancel()
			_ = pipeWriter.CloseWithError(errors.New("VirusTotal upload timed out"))
		},
	}

	m.updateScan(scanID, func(s *model.VirusTotalScan) {
		s.Status = "uploading"
		s.FileSize = contentLength
		s.BytesUploaded = 0
	})

	m.wg.Add(2)

	// Goroutine 1: drain bounded channel into multipart io.Pipe and hash bytes in-flight.
	go func() {
		defer m.wg.Done()
		var pipeErr error
		sumHex := ""
		defer func() {
			shaCh <- sumHex
			close(shaCh)
			if pipeErr != nil {
				_ = pipeWriter.CloseWithError(pipeErr)
			} else {
				_ = pipeWriter.Close()
			}
			// Drain any remaining chunks back into the pool.
			for chunk := range branch.ch {
				branchChunkPool.Put(chunk.bufPtr)
			}
		}()

		if _, err := pipeWriter.Write(headerBytes); err != nil {
			pipeErr = err
			branch.kill(err)
			return
		}
		hasher := sha256.New()
		var sent int64
		var lastReport time.Time
		for chunk := range branch.ch {
			data := (*chunk.bufPtr)[:chunk.n]
			_, _ = hasher.Write(data)
			_, err := pipeWriter.Write(data)
			branchChunkPool.Put(chunk.bufPtr)
			if err != nil {
				pipeErr = err
				branch.kill(err)
				return
			}
			sent += int64(chunk.n)
			now := m.now()
			if sent == contentLength || now.Sub(lastReport) >= 250*time.Millisecond {
				lastReport = now
				current := sent
				m.updateScan(scanID, func(s *model.VirusTotalScan) {
					if s.Status == "uploading" {
						s.BytesUploaded = current
					}
				})
			}
		}
		if stored := branch.loadAbortErr(); stored != nil {
			pipeErr = stored
			return
		}
		if sent != contentLength {
			pipeErr = io.ErrUnexpectedEOF
			branch.kill(pipeErr)
			return
		}
		if _, err := pipeWriter.Write(footerBytes); err != nil {
			pipeErr = err
			branch.kill(err)
			return
		}
		sumHex = hex.EncodeToString(hasher.Sum(nil))
	}()

	// Goroutine 2: execute streaming POST to VirusTotal, then poll analysis verdict.
	go func() {
		defer m.wg.Done()
		defer uploadCancel()
		defer releaseSlot()

		req, err := http.NewRequestWithContext(uploadCtx, http.MethodPost, uploadURL, pipeReader)
		if err != nil {
			branch.kill(err)
			_ = pipeReader.CloseWithError(err)
			m.finishScan(scanID, "failed", "upload_error", "Could not build VirusTotal upload request.", nil)
			return
		}
		req.Header.Set("x-apikey", apiKey)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Content-Type", contentType)
		req.ContentLength = totalContentLength

		m.recordAPIRequest(uploadCtx)
		resp, err := m.client.Do(req)
		if err != nil {
			branch.kill(err)
			_ = pipeReader.CloseWithError(err)
			if errors.Is(err, context.Canceled) {
				m.finishScan(scanID, "canceled", "canceled", "Scan stopped because the download was canceled.", nil)
				return
			}
			if stored := branch.loadAbortErr(); errors.Is(stored, context.Canceled) {
				m.finishScan(scanID, "canceled", "canceled", "Scan stopped because the download was canceled.", nil)
				return
			}
			m.finishScan(scanID, "failed", "upload_failed", "Could not upload file to VirusTotal; your download was not affected.", nil)
			return
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 || readErr != nil {
			branch.kill(fmt.Errorf("HTTP %d", resp.StatusCode))
			_ = pipeReader.CloseWithError(fmt.Errorf("HTTP %d", resp.StatusCode))
			code, msg := m.classifyHTTPError(uploadCtx, resp.StatusCode, resp.Header.Get("Retry-After"), body)
			status := "failed"
			if code == "rate_limited" || code == "quota_exceeded" {
				status = "unavailable"
			}
			m.finishScan(scanID, status, code, msg, nil)
			return
		}

		var envelope struct {
			Data struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if json.Unmarshal(body, &envelope) != nil || envelope.Data.ID == "" {
			m.finishScan(scanID, "failed", "invalid_response", "VirusTotal returned an unexpected upload response.", nil)
			return
		}

		// Never accept a verdict for an incomplete stream, even if the
		// remote server returned a successful response early.
		_ = pipeReader.Close()
		computedSHA := <-shaCh
		if computedSHA == "" {
			m.finishScan(scanID, "failed", "upload_failed", "The antivirus upload was incomplete.", nil)
			return
		}
		m.updateScan(scanID, func(s *model.VirusTotalScan) {
			s.Status = "queued"
			s.BytesUploaded = contentLength
			s.SHA256 = computedSHA
		})

		// If the exact SHA-256 is already cached locally and caller did not ask for a rescan,
		// avoid spending extra polling calls.
		if !forceRescan && settings.CacheHours > 0 && len(computedSHA) == 64 {
			if cached, cacheErr := m.store.LookupVirusTotalCacheBySHA256(uploadCtx, computedSHA, time.Duration(settings.CacheHours)*time.Hour); cacheErr == nil && cached != nil {
				m.finishScan(scanID, "completed", "", "", cached)
				return
			}
		}

		m.pollAnalysis(uploadCtx, scanID, apiKey, envelope.Data.ID, safeName, contentLength, computedSHA, releaseKey, settings)
	}()

	return branch
}

func (m *Manager) fetchUploadURL(ctx context.Context, apiKey string) (uploadURL, code, msg string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.baseURL()+"/files/upload_url", nil)
	if err != nil {
		return "", "upload_error", "Could not prepare VirusTotal upload URL request."
	}
	req.Header.Set("x-apikey", apiKey)
	req.Header.Set("Accept", "application/json")
	m.recordAPIRequest(ctx)
	resp, err := m.client.Do(req)
	if err != nil {
		return "", "upload_failed", "Could not contact VirusTotal for a large-file upload URL."
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || readErr != nil {
		c, message := m.classifyHTTPError(ctx, resp.StatusCode, resp.Header.Get("Retry-After"), body)
		return "", c, message
	}
	var envelope struct {
		Data string `json:"data"`
	}
	if json.Unmarshal(body, &envelope) != nil || !m.validUploadURL(envelope.Data) {
		return "", "invalid_response", "VirusTotal returned an invalid upload URL."
	}
	return envelope.Data, "", ""
}

func (m *Manager) validUploadURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 8192 || u.Hostname() == "" || u.User != nil {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	if m.allowHTTPBase && u.Scheme == "http" {
		base, bErr := url.Parse(m.baseURL())
		return bErr == nil && strings.EqualFold(base.Host, u.Host)
	}
	return false
}

func (m *Manager) pollAnalysis(ctx context.Context, scanID, apiKey, analysisID, filename string, fileSize int64, computedSHA, releaseKey string, initialSettings model.VirusTotalSettings) {
	maxDur := m.MaxPollDuration
	if maxDur <= 0 {
		maxDur = DefaultPollMaxDuration
	}
	pollCtx, cancel := context.WithTimeout(ctx, maxDur)
	defer cancel()

	started := m.now()
	delay := m.InitialPollDelay
	if delay <= 0 {
		delay = 15 * time.Second
	}
	endpoint := m.baseURL() + "/analyses/" + url.PathEscape(analysisID)

	for {
		timer := time.NewTimer(delay)
		select {
		case <-pollCtx.Done():
			timer.Stop()
			if errors.Is(ctx.Err(), context.Canceled) {
				m.finishScan(scanID, "canceled", "canceled", "Scan interrupted while shutting down.", nil)
			} else {
				m.finishScan(scanID, "failed", "analysis_timeout", "VirusTotal analysis is still queued after waiting. Check the report link directly.", buildPendingFallbackReport(computedSHA, filename, fileSize, m.now()))
			}
			return
		case <-timer.C:
		}

		settings, err := m.store.VirusTotalSettingsCached(pollCtx)
		if err != nil {
			settings = initialSettings
		}
		daily, monthly, cooldownUntil, cooldownReason, _, qErr := m.store.VirusTotalQuotaUsage(pollCtx, m.now())
		if qErr == nil {
			if cooldownUntil != nil && cooldownUntil.After(m.now()) {
				wait := cooldownUntil.Sub(m.now())
				if wait > 2*time.Minute {
					msg := cooldownReason
					if msg == "" {
						msg = "VirusTotal API quota exceeded while waiting for analysis results."
					}
					m.finishScan(scanID, "unavailable", "quota_exceeded", msg, nil)
					return
				}
				delay = wait
				continue
			}
			if (settings.DailyLimit > 0 && daily >= settings.DailyLimit) || (settings.MonthlyLimit > 0 && monthly >= settings.MonthlyLimit) {
				m.finishScan(scanID, "unavailable", "quota_exceeded", "VirusTotal API quota reached before results finished.", nil)
				return
			}
		}

		if err := m.waitMinuteSlot(pollCtx, settings.RequestsPerMinute); err != nil {
			m.finishScan(scanID, "failed", "analysis_timeout", "Timed out waiting for a VirusTotal rate-limit slot.", nil)
			return
		}

		reqCtx, reqCancel := context.WithTimeout(pollCtx, 20*time.Second)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
		if err != nil {
			reqCancel()
			m.finishScan(scanID, "failed", "poll_error", "Could not query VirusTotal analysis status.", nil)
			return
		}
		req.Header.Set("x-apikey", apiKey)
		req.Header.Set("Accept", "application/json")
		m.recordAPIRequest(reqCtx)
		resp, err := m.client.Do(req)
		if err != nil {
			reqCancel()
			delay = m.nextPollDelay(started, settings.RequestsPerMinute)
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		reqCancel()

		if resp.StatusCode == http.StatusTooManyRequests {
			code, msg := m.classifyHTTPError(pollCtx, resp.StatusCode, resp.Header.Get("Retry-After"), body)
			if code == "quota_exceeded" {
				m.finishScan(scanID, "unavailable", code, msg, nil)
				return
			}
			delay = max(30*time.Second, m.nextPollDelay(started, settings.RequestsPerMinute))
			continue
		}
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			code, msg := m.classifyHTTPError(pollCtx, resp.StatusCode, "", body)
			m.finishScan(scanID, "failed", code, msg, nil)
			return
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 || readErr != nil {
			delay = m.nextPollDelay(started, settings.RequestsPerMinute)
			continue
		}

		var payload struct {
			Data struct {
				Attributes struct {
					Status string `json:"status"`
					Date   int64  `json:"date"`
					Stats  struct {
						Malicious        int `json:"malicious"`
						Suspicious       int `json:"suspicious"`
						Undetected       int `json:"undetected"`
						Harmless         int `json:"harmless"`
						Timeout          int `json:"timeout"`
						ConfirmedTimeout int `json:"confirmed-timeout"`
						Failure          int `json:"failure"`
						TypeUnsupported  int `json:"type-unsupported"`
					} `json:"stats"`
				} `json:"attributes"`
			} `json:"data"`
			Meta struct {
				FileInfo struct {
					SHA256 string `json:"sha256"`
					Size   int64  `json:"size"`
				} `json:"file_info"`
			} `json:"meta"`
		}
		if json.Unmarshal(body, &payload) != nil {
			delay = m.nextPollDelay(started, settings.RequestsPerMinute)
			continue
		}
		status := payload.Data.Attributes.Status
		if status != "completed" {
			nextState := "queued"
			if status == "in-progress" {
				nextState = "analyzing"
			}
			m.updateScan(scanID, func(s *model.VirusTotalScan) {
				s.Status = nextState
			})
			delay = m.nextPollDelay(started, settings.RequestsPerMinute)
			continue
		}

		hashHex := strings.ToLower(strings.TrimSpace(payload.Meta.FileInfo.SHA256))
		if len(hashHex) != 64 {
			hashHex = computedSHA
		}
		finalSize := fileSize
		if finalSize <= 0 && payload.Meta.FileInfo.Size > 0 {
			finalSize = payload.Meta.FileInfo.Size
		}
		rawStats := payload.Data.Attributes.Stats
		stats := model.VirusTotalStats{
			Malicious:        rawStats.Malicious,
			Suspicious:       rawStats.Suspicious,
			Undetected:       rawStats.Undetected,
			Harmless:         rawStats.Harmless,
			Timeout:          rawStats.Timeout,
			ConfirmedTimeout: rawStats.ConfirmedTimeout,
			Failure:          rawStats.Failure,
			TypeUnsupported:  rawStats.TypeUnsupported,
		}
		scannedAt := m.now()
		if payload.Data.Attributes.Date > 0 {
			scannedAt = time.Unix(payload.Data.Attributes.Date, 0).UTC()
		}
		report := model.VirusTotalReport{
			SHA256:    hashHex,
			Filename:  filename,
			FileSize:  finalSize,
			Verdict:   stats.Verdict(),
			Stats:     stats,
			ScannedAt: scannedAt,
		}
		if len(hashHex) == 64 {
			report.ReportURL = "https://www.virustotal.com/gui/file/" + hashHex
			if settings.CacheHours > 0 {
				saveCtx, saveCancel := context.WithTimeout(context.WithoutCancel(pollCtx), 5*time.Second)
				_ = m.store.SaveVirusTotalCache(saveCtx, report, releaseKey)
				saveCancel()
			}
		}
		m.finishScan(scanID, "completed", "", "", &report)
		return
	}
}

func buildPendingFallbackReport(sha256Hex, filename string, fileSize int64, now time.Time) *model.VirusTotalReport {
	if len(sha256Hex) != 64 {
		return nil
	}
	return &model.VirusTotalReport{
		SHA256:    sha256Hex,
		Filename:  filename,
		FileSize:  fileSize,
		Verdict:   "inconclusive",
		ReportURL: "https://www.virustotal.com/gui/file/" + sha256Hex,
		ScannedAt: now,
	}
}

func (m *Manager) nextPollDelay(started time.Time, rpm int) time.Duration {
	base := m.MinPollInterval
	if base <= 0 {
		base = 20 * time.Second
	}
	if rpm > 0 && base >= time.Second {
		paced := time.Duration((60+rpm-1)/rpm+5) * time.Second
		if paced > base {
			base = paced
		}
	}
	elapsed := m.now().Sub(started)
	if base >= time.Second {
		if elapsed > 5*time.Minute && base < 45*time.Second {
			return 45 * time.Second
		}
		if elapsed > 2*time.Minute && base < 30*time.Second {
			return 30 * time.Second
		}
	}
	return base
}

func (m *Manager) classifyHTTPError(ctx context.Context, status int, retryAfter string, body []byte) (code, message string) {
	var vtErr struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &vtErr)
	lower := strings.ToLower(vtErr.Error.Code + " " + vtErr.Error.Message)

	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		if strings.Contains(lower, "credential") || strings.Contains(lower, "auth") || status == http.StatusUnauthorized {
			m.mu.Lock()
			m.authError = true
			m.mu.Unlock()
			return "api_auth_error", "VirusTotal rejected the configured API key."
		}
		return "forbidden", "VirusTotal denied this request for the configured API key."
	case http.StatusRequestEntityTooLarge:
		return "file_too_large", "File exceeds VirusTotal's maximum upload size (650 MB)."
	case http.StatusTooManyRequests:
		now := m.now()
		until := now.Add(65 * time.Second)
		code = "rate_limited"
		message = "VirusTotal rate limit reached. Try again shortly."
		if secs, err := strconv.Atoi(strings.TrimSpace(retryAfter)); err == nil && secs > 0 {
			until = now.Add(time.Duration(min(secs, 86400)) * time.Second)
		}
		if strings.Contains(lower, "month") {
			until = nextUTCMonth(now)
			code = "quota_exceeded"
			message = "Monthly VirusTotal API quota exceeded."
		} else if strings.Contains(lower, "day") || strings.Contains(lower, "daily") || strings.Contains(lower, "quotaexceeded") {
			if !strings.Contains(lower, "minute") && !strings.Contains(lower, "hour") {
				until = nextUTCDay(now)
				code = "quota_exceeded"
				message = "Daily VirusTotal API quota exceeded."
			} else if strings.Contains(lower, "hour") {
				until = now.Add(15 * time.Minute)
				code = "quota_exceeded"
				message = "Hourly VirusTotal API quota exceeded."
			}
		}
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		_ = m.store.SetVirusTotalCooldown(saveCtx, &until, message)
		cancel()
		return code, message
	default:
		return "upload_failed", fmt.Sprintf("VirusTotal returned HTTP %d.", status)
	}
}

// TestAPIKey validates a stored VirusTotal secret using a lightweight EICAR hash
// lookup (works on both free and paid tiers) and opportunistically inspects
// overall_quotas when supported by the account tier.
func (m *Manager) TestAPIKey(ctx context.Context, secretRef string) (TestResult, error) {
	if strings.TrimSpace(secretRef) == "" {
		return TestResult{}, errors.New("Select a VirusTotal API key from Secrets first")
	}
	apiKey, err := m.secrets(ctx, secretRef)
	if err != nil || strings.TrimSpace(apiKey) == "" {
		return TestResult{}, errors.New("The selected VirusTotal secret could not be resolved")
	}
	apiKey = strings.TrimSpace(apiKey)

	started := time.Now()
	testCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(testCtx, http.MethodGet, m.baseURL()+"/files/"+eicarSHA256, nil)
	if err != nil {
		return TestResult{}, errors.New("Could not prepare VirusTotal verification request")
	}
	req.Header.Set("x-apikey", apiKey)
	req.Header.Set("Accept", "application/json")

	m.recordAPIRequest(testCtx)
	resp, err := m.client.Do(req)
	if err != nil {
		return TestResult{}, errors.New("Could not reach VirusTotal. Check your network and proxy routing.")
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	resp.Body.Close()

	durationMS := time.Since(started).Milliseconds()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return TestResult{Valid: false, Message: "VirusTotal rejected this API key.", DurationMS: durationMS}, errors.New("VirusTotal rejected this API key")
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		_, msg := m.classifyHTTPError(testCtx, resp.StatusCode, resp.Header.Get("Retry-After"), body)
		return TestResult{Valid: false, Message: msg, DurationMS: durationMS}, errors.New(msg)
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotFound {
		return TestResult{Valid: false, Message: fmt.Sprintf("VirusTotal returned HTTP %d.", resp.StatusCode), DurationMS: durationMS}, fmt.Errorf("VirusTotal returned HTTP %d", resp.StatusCode)
	}

	m.ClearAuthError()
	result := TestResult{
		Valid:      true,
		Message:    "VirusTotal API key verified.",
		DurationMS: durationMS,
	}

	// Best-effort quota inspection: paid keys return 200; free public keys return 403.
	qReq, qErr := http.NewRequestWithContext(testCtx, http.MethodGet, m.baseURL()+"/users/"+url.PathEscape(apiKey)+"/overall_quotas", nil)
	if qErr == nil {
		qReq.Header.Set("x-apikey", apiKey)
		qReq.Header.Set("Accept", "application/json")
		if qResp, doErr := m.client.Do(qReq); doErr == nil {
			qBody, _ := io.ReadAll(io.LimitReader(qResp.Body, 256<<10))
			qResp.Body.Close()
			if qResp.StatusCode == http.StatusOK {
				var qPayload struct {
					Data struct {
						Daily struct {
							User struct {
								Allowed int `json:"allowed"`
								Used    int `json:"used"`
							} `json:"user"`
						} `json:"api_requests_daily"`
						Monthly struct {
							User struct {
								Allowed int `json:"allowed"`
								Used    int `json:"used"`
							} `json:"user"`
						} `json:"api_requests_monthly"`
					} `json:"data"`
				}
				if json.Unmarshal(qBody, &qPayload) == nil && (qPayload.Data.Daily.User.Allowed > 0 || qPayload.Data.Monthly.User.Allowed > 0) {
					du, dl := qPayload.Data.Daily.User.Used, qPayload.Data.Daily.User.Allowed
					mu, ml := qPayload.Data.Monthly.User.Used, qPayload.Data.Monthly.User.Allowed
					result.QuotaAPI = true
					result.RemoteDailyUsed = &du
					result.RemoteDailyLimit = &dl
					result.RemoteMonthlyUsed = &mu
					result.RemoteMonthlyMax = &ml
					result.Message = fmt.Sprintf("VirusTotal API key verified (daily: %d/%d, monthly: %d/%d).", du, dl, mu, ml)
				}
			}
		}
	}
	return result, nil
}

func buildMultipartEnvelope(filename string) (header, footer []byte, contentType string, err error) {
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	if _, err = writer.CreateFormFile("file", sanitizeScanFilename(filename)); err != nil {
		return nil, nil, "", err
	}
	headerLen := buf.Len()
	header = bytes.Clone(buf.Bytes()[:headerLen])
	if err = writer.Close(); err != nil {
		return nil, nil, "", err
	}
	footer = bytes.Clone(buf.Bytes()[headerLen:])
	return header, footer, writer.FormDataContentType(), nil
}

func sanitizeScanFilename(name string) string {
	cleaned := path.Base(strings.ReplaceAll(strings.TrimSpace(name), "\\", "/"))
	if !utf8.ValidString(cleaned) {
		return "download"
	}
	cleaned = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '"' {
			return -1
		}
		return r
	}, cleaned)
	if cleaned == "" || cleaned == "." || cleaned == "/" {
		return "download"
	}
	if len(cleaned) > 255 {
		cleaned = cleaned[:255]
	}
	return cleaned
}
