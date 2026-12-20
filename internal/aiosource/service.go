// Package aiosource coordinates metadata imports, identification and playback.
package aiosource

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/notifications"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/providers"
	"github.com/theo-bnts/aiosources/internal/store"
	"github.com/theo-bnts/aiosources/internal/trackers"
	"github.com/theo-bnts/aiosources/internal/vault"
)

type Service struct {
	sources                *providers.Registry
	DB                     *store.Store
	Vault                  *vault.Vault
	Providers              *debrid.Client
	TMDBBase, ExportBase   string
	MetadataHTTP           *http.Client
	GameHTTP               *http.Client
	IGDBBase, IGDBTokenURL string
	gameRate               metadataRequestLimiter
	gameTokenMu            sync.Mutex
	gameToken              igdbToken

	SoftwareHTTP             *http.Client
	SoftwareNVDMetaURL       string
	SoftwareNVDDumpURL       string
	SoftwareNVDAPIBase       string
	SoftwareWinGetURL        string
	SoftwareWinGetIndexURL   string
	SoftwareWinGetCacheBase  string
	SoftwareHomebrewURL      string
	SoftwareCaskFlowIconsURL string

	BookHTTP      *http.Client
	BookExportURL string
	BookAPIURL    string
	bookRate      metadataRequestLimiter

	MusicHTTP            *http.Client
	MusicExportBase      string
	MusicReplicationBase string
	musicRate            metadataRequestLimiter

	Network          *outbound.Router
	publicURL        string
	NotificationHTTP *http.Client
	TrackerHTTP      *http.Client
	PublicTrackers   []string
	trackerAllowIP   func(netip.Addr) bool
	notificationOpts notifications.Options
	alertsMu         sync.Mutex
	metadataRate     metadataRequestLimiter
	ctx              context.Context
	cancel           context.CancelFunc
	mu               sync.Mutex
	bgWork           sync.RWMutex
	wg               sync.WaitGroup
	closed           bool
	dbMaintenance    bool
	// lifecycle serializes startup recovery and shutdown. mu guards jobs and
	// maintenance together, so no worker can start while a reset is draining.
	lifecycle           sync.Mutex
	done                chan struct{}
	jobs                [jobCount]activeJob
	lastError           string
	reset               ResetState
	flights             map[string]*flight
	refreshActive       map[string]bool
	refreshCooldown     map[string]time.Time
	probes              map[string]*adProbe
	hashLocks           map[string]chan struct{}
	visitorPreparations map[string]visitorPreparation
	serviceNotices      map[string]serviceNotice
	visitorSeedersMu    sync.Mutex
	visitorSeeders      map[string]visitorSeederEntry
	trackerCapsMu       sync.Mutex
	trackerCaps         map[string]trackerCapability
	seederFlightsMu     sync.Mutex
	seederFlights       map[string]*seederWaiter
	seederSem           chan struct{}
	slots               capacityGate
	downloadSlots       capacityGate
	cleanupSlots        capacityGate
	cleanupDispatch     capacityGate
	// Public probes have their own capacity, preserving room for administrator work.
	publicProbes    map[string]*capacityGate
	automationWake  chan struct{}
	alertWake       chan struct{}
	catalogSeedWake chan struct{}
}

// New prepares the service. Start runs recovery before admitting background work.
func New(db *store.Store, v *vault.Vault, sources *providers.Registry) (*Service, error) {
	if db == nil || v == nil {
		return nil, errors.New("AIOSources dependencies required")
	}
	s := &Service{
		DB: db, Vault: v, sources: sources, Providers: debrid.New(),
		PublicTrackers: trackers.DefaultPublic(),
		TMDBBase:       "https://api.themoviedb.org/3", ExportBase: "https://files.tmdb.org/p/exports",
		MetadataHTTP: &http.Client{CheckRedirect: outbound.NoRedirect},
		done:         make(chan struct{}), flights: map[string]*flight{}, probes: map[string]*adProbe{},
		hashLocks: map[string]chan struct{}{}, seederSem: make(chan struct{}, trackerConcurrencyLimit),
		automationWake: make(chan struct{}, 1), alertWake: make(chan struct{}, 1), catalogSeedWake: make(chan struct{}, 1),
	}
	s.Network = &outbound.Router{Settings: db.NetworkSettingsCached, Secrets: v.Resolve}
	s.TrackerHTTP = trackers.NewHTTPClient(s.Network, s.trackerIPAllowed)
	s.IGDBBase, s.IGDBTokenURL = "https://api.igdb.com/v4", "https://id.twitch.tv/oauth2/token"
	s.GameHTTP = &http.Client{Transport: s.Network.Transport("metadata:igdb", outbound.HTTPTransport()), CheckRedirect: outbound.NoRedirect}
	s.gameRate.setRate(3)
	s.SoftwareHTTP = &http.Client{Transport: s.Network.Transport("metadata:software", outbound.HTTPTransport()), CheckRedirect: trustedSoftwareExport}
	s.bookRate.setRate(1)
	s.BookHTTP = &http.Client{Transport: s.Network.Transport("metadata:openlibrary", outbound.HTTPTransport()), CheckRedirect: trustedBookExport}
	s.musicRate.setRate(1)
	s.MusicHTTP = &http.Client{Transport: s.Network.Transport("metadata:musicbrainz", outbound.HTTPTransport()), CheckRedirect: trustedMusicExport}
	s.MetadataHTTP.Transport = s.Network.Transport("metadata:tmdb", outbound.HTTPTransport())
	s.NotificationHTTP = notifications.NewHTTPClient(s.Network.Transport("notifications", outbound.HTTPTransport()))
	s.Providers.Client.Timeout = 0 // Per-request policy supplies the deadline.
	s.Providers.Timeout = func(ctx context.Context) (time.Duration, error) { return s.outgoingTimeout(ctx, "debrid_seconds") }
	s.Providers.Client.Transport = s.Network.Transport("", outbound.HTTPTransport())
	return s, nil
}

func (s *Service) Start(ctx context.Context) error {
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	s.mu.Lock()
	unavailable := s.closed || s.ctx != nil
	s.mu.Unlock()
	if unavailable {
		return model.ErrConflict
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	unlock, locked, err := s.DB.AIOLock(ctx, "installation")
	if err != nil {
		return err
	}
	if !locked {
		return model.ErrBusy
	}
	defer unlock()
	if err := s.DB.RecoverOperations(ctx); err != nil {
		return err
	}
	if err := s.migrateTrackerSecrets(ctx); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.ctx, s.cancel = context.WithCancel(ctx)
	for _, run := range []func(){s.storageIndexes, s.retainHistory, s.maintenance, s.automation, s.warmTrending, s.releaseAlerts, s.catalogSeeder} {
		s.wg.Go(run)
	}
	context.AfterFunc(s.ctx, func() {
		// Stop admission under the same mutex used by every dynamic worker
		// before waiting, even if the parent context was cancelled first.
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		s.wg.Wait()
		close(s.done)
	})
	return nil
}

// runningLocked checks admission under mu, including the interval between
// parent cancellation and the shutdown callback acquiring the mutex.
func (s *Service) runningLocked() bool {
	return s.ctx != nil && !s.closed && s.ctx.Err() == nil
}

func (s *Service) runningContext() (context.Context, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ctx, s.runningLocked()
}

// Done closes once all workers have completed their final checkpoints.
func (s *Service) Done() <-chan struct{} { return s.done }

func (s *Service) Authorized(ctx context.Context, token string) bool {
	return s.ValidateToken(ctx, token) == nil
}

func (s *Service) ValidateToken(ctx context.Context, token string) error {
	if len(token) > MaxPublicInstallationSize {
		return outbound.ErrAuth
	}
	_, err := s.privateConnection(ctx, token)
	return err
}

func (s *Service) Close(ctx context.Context) error {
	for _, client := range []*http.Client{
		s.GameHTTP, s.SoftwareHTTP, s.BookHTTP, s.MusicHTTP, s.MetadataHTTP, s.NotificationHTTP, s.TrackerHTTP,
	} {
		if client != nil {
			defer client.CloseIdleConnections()
		}
	}
	if s.Providers != nil && s.Providers.Client != nil {
		defer s.Providers.Client.CloseIdleConnections()
	}
	s.lifecycle.Lock()
	s.mu.Lock()
	started := s.cancel != nil
	if !s.closed {
		s.closed = true
		if started {
			s.cancel()
		} else {
			close(s.done)
		}
	}
	s.mu.Unlock()
	s.lifecycle.Unlock()
	if !started {
		return nil
	}
	select {
	case <-s.done:
		c, err := s.DB.AIOConfig(ctx)
		if err != nil {
			return err
		}
		if c.AllDebridSecret != "" {
			key, err := s.key(ctx, c.AllDebridSecret)
			if err != nil {
				return err
			}
			return s.RecoverCleanup(ctx, key, false)
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) State() (bool, bool, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.jobs[jobVideo].running(), s.jobs[jobMatching].running(), s.lastError
}
