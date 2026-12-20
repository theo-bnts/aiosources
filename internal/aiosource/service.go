// Package aiosource coordinates metadata imports, identification and playback.
package aiosource

import (
	"context"
	"errors"
	"net/http"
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

// Service coordinates startup, shutdown and maintenance across the workers.
type Service struct {
	serviceRuntime
	videoSync
	bookSync
	gameSync
	musicSync
	softwareSync
	identifier
	installations
	trackerService
	debridCache
	playbackService
	catalogService
	alertService

	cancel context.CancelFunc
	// Serialize startup recovery and shutdown. The shared runtime mutex guards
	// job admission and maintenance so a reset can drain workers safely.
	lifecycle       sync.Mutex
	done            chan struct{}
	catalogSeedWake chan struct{}
}

// Workers share one admission lock, cancellation context and job registry.
// Each worker owns its domain state and only references the peers it calls.
type serviceRuntime struct {
	sources        *providers.Registry
	DB             *store.Store
	Vault          *vault.Vault
	Providers      *debrid.Client
	Network        *outbound.Router
	ctx            context.Context
	mu             sync.Mutex
	bgWork         sync.RWMutex
	wg             sync.WaitGroup
	closed         bool
	dbMaintenance  bool
	jobs           [jobCount]activeJob
	lastError      string
	reset          ResetState
	automationWake chan struct{}
	alertWake      chan struct{}
}

func newService() *Service {
	s := &Service{}
	rt := &s.serviceRuntime
	s.videoSync = videoSync{serviceRuntime: rt}
	s.bookSync = bookSync{serviceRuntime: rt}
	s.gameSync = gameSync{serviceRuntime: rt}
	s.musicSync = musicSync{serviceRuntime: rt}
	s.softwareSync = softwareSync{serviceRuntime: rt}
	s.identifier = identifier{serviceRuntime: rt}
	s.installations = installations{serviceRuntime: rt}
	s.trackerService = trackerService{serviceRuntime: rt, access: &s.installations}
	s.debridCache = debridCache{serviceRuntime: rt}
	s.playbackService = playbackService{serviceRuntime: rt, cache: &s.debridCache, access: &s.installations}
	s.catalogService = catalogService{serviceRuntime: rt, cache: &s.debridCache, access: &s.installations, player: &s.playbackService, trackers: &s.trackerService}
	s.alertService = alertService{serviceRuntime: rt, cache: &s.debridCache, access: &s.installations}
	return s
}

// New prepares the service. Start runs recovery before admitting background work.
func New(db *store.Store, v *vault.Vault, sources *providers.Registry) (*Service, error) {
	if db == nil || v == nil {
		return nil, errors.New("AIOSources dependencies required")
	}
	s := newService()
	s.DB, s.Vault, s.sources = db, v, sources
	s.Providers = debrid.New()
	s.done = make(chan struct{})
	s.automationWake = make(chan struct{}, 1)
	s.alertWake = make(chan struct{}, 1)
	s.catalogSeedWake = make(chan struct{}, 1)
	s.flights = make(map[string]*flight)
	s.probes = make(map[string]*adProbe)
	s.hashLocks = make(map[string]chan struct{})
	s.seederSem = make(chan struct{}, trackerConcurrencyLimit)
	s.PublicTrackers = trackers.DefaultPublic()
	s.TMDBBase, s.ExportBase = "https://api.themoviedb.org/3", "https://files.tmdb.org/p/exports"
	s.MetadataHTTP = &http.Client{CheckRedirect: outbound.NoRedirect}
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
func (s *serviceRuntime) runningLocked() bool {
	return s.ctx != nil && !s.closed && s.ctx.Err() == nil
}

func (s *serviceRuntime) runningContext() (context.Context, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ctx, s.runningLocked()
}

// Done closes once all workers have completed their final checkpoints.
func (s *Service) Done() <-chan struct{} { return s.done }

func (s *installations) Authorized(ctx context.Context, token string) bool {
	return s.ValidateToken(ctx, token) == nil
}

func (s *installations) ValidateToken(ctx context.Context, token string) error {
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

func (s *serviceRuntime) State() (bool, bool, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.jobs[jobVideo].running(), s.jobs[jobMatching].running(), s.lastError
}
