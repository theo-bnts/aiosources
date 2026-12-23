// Package virustotal manages zero-disk, dual-stream VirusTotal API v3 file
// scanning, quota accounting, and background verdict polling.
package virustotal

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

const (
	DefaultBaseURL         = "https://www.virustotal.com/api/v3"
	DefaultMaxConcurrent   = 2
	DefaultWriteTimeout    = 45 * time.Second
	DefaultPollMaxDuration = 15 * time.Minute
	uploadAnswerTimeout    = 5 * time.Minute
	pendingScanTTL         = 2 * time.Minute
	finishedScanTTL        = 30 * time.Minute
	maxRetainedScans       = 128
	branchChunkSize        = 32 << 10 // 32 KiB
	branchQueueDepth       = 32       // <= 1 MiB buffered per active scan
)

type Store interface {
	VirusTotalSettingsCached(ctx context.Context) (model.VirusTotalSettings, error)
	VirusTotalQuotaUsage(ctx context.Context, now time.Time) (dailyUsed, monthlyUsed int, cooldownUntil *time.Time, cooldownReason string, cachedCount int64, err error)
	IncrementVirusTotalQuota(ctx context.Context, now time.Time, delta int) error
	SetVirusTotalCooldown(ctx context.Context, until *time.Time, reason string) error
	ResetVirusTotalQuota(ctx context.Context) error
	LookupVirusTotalCacheByRelease(ctx context.Context, releaseKey string, maxAge time.Duration) (*model.VirusTotalReport, error)
	LookupVirusTotalCacheBySHA256(ctx context.Context, hash string, maxAge time.Duration) (*model.VirusTotalReport, error)
	SaveVirusTotalCache(ctx context.Context, report model.VirusTotalReport, releaseKey string) error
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
	refusedUntil  time.Time // when requests should pass again after an unexplained refusal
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

// KeyChanged forgets the refusals and usage that described the previous API key.
func (m *Manager) KeyChanged(ctx context.Context) error {
	m.mu.Lock()
	m.authError, m.minuteStamps, m.refusedUntil = false, nil, time.Time{}
	m.mu.Unlock()
	return m.store.ResetVirusTotalQuota(ctx)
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
