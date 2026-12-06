package aiosource

import (
	"context"
	"errors"
	"github.com/theo-bnts/aiosources/internal/books"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/music"
	"github.com/theo-bnts/aiosources/internal/notifications"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/providers"
	"github.com/theo-bnts/aiosources/internal/software"
	"github.com/theo-bnts/aiosources/internal/store"
	"github.com/theo-bnts/aiosources/internal/vault"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"sync"
	"time"
)

type Service struct {
	sources                   *providers.Registry
	DB                        *store.Store
	Vault                     *vault.Vault
	Providers                 *ProviderHTTP
	TMDBBase, ExportBase      string
	MetadataHTTP              *http.Client
	GameHTTP                  *http.Client
	IGDBBase, IGDBTokenURL    string
	gameRate                  metadataRequestLimiter
	gameTokenMu               sync.Mutex
	gameToken                 igdbToken
	gamesRunning              bool
	gamesCancel               context.CancelFunc
	gamesDone                 <-chan struct{}
	SoftwareHTTP              *http.Client
	SoftwareNVDMetaURL        string
	SoftwareNVDDumpURL        string
	SoftwareNVDAPIBase        string
	SoftwareWinGetURL         string
	SoftwareWinGetIndexURL    string
	SoftwareWinGetCacheBase   string
	SoftwareHomebrewURL       string
	SoftwareCaskFlowIconsURL  string
	softwareRunning           bool
	softwareCancel            context.CancelFunc
	softwareDone              <-chan struct{}
	BookHTTP                  *http.Client
	BookExportURL             string
	BookAPIURL                string
	bookRate                  metadataRequestLimiter
	booksRunning              bool
	booksCancel               context.CancelFunc
	booksDone                 <-chan struct{}
	MusicHTTP                 *http.Client
	MusicExportBase           string
	MusicReplicationBase      string
	musicRate                 metadataRequestLimiter
	musicRunning              bool
	musicCancel               context.CancelFunc
	musicDone                 <-chan struct{}
	Network                   *outbound.Router
	publicURL                 string
	NotificationHTTP          *http.Client
	TrackerHTTP               *http.Client
	PublicTrackers            []string
	trackerAllowIP            func(netip.Addr) bool
	notificationOpts          notifications.Options
	alertsMu                  sync.Mutex
	metadataRate              metadataRequestLimiter
	ctx                       context.Context
	cancel                    context.CancelFunc
	mu                        sync.Mutex
	bgWork                    sync.RWMutex
	wg                        sync.WaitGroup
	closed                    bool
	dbMaintenance             bool
	syncCancel, matchCancel   context.CancelFunc
	syncDone, matchDone       <-chan struct{}
	syncRunning, matchRunning bool
	lastError                 string
	reset                     ResetState
	flights                   map[string]*flight
	refreshActive             map[string]bool
	refreshCooldown           map[string]time.Time
	probes                    map[string]*adProbe
	hashLocks                 map[string]chan struct{}
	visitorPreparations       map[string]visitorPreparation
	visitorSeedersMu          sync.Mutex
	visitorSeeders            map[string]visitorSeederEntry
	trackerCapsMu             sync.Mutex
	trackerCaps               map[string]trackerCapability
	seederFlightsMu           sync.Mutex
	seederFlights             map[string]*seederWaiter
	seederSem                 chan struct{}
	slots                     capacityGate
	downloadSlots             capacityGate
	cleanupSlots              capacityGate
	cleanupDispatch           capacityGate
	// Public probes have their own capacity, preserving room for administrator work.
	publicProbes    map[string]*capacityGate
	automationWake  chan struct{}
	alertWake       chan struct{}
	catalogSeedWake chan struct{}
}
type flight struct {
	warm      bool // Immutable admission state, shared by callers joining this check.
	automatic bool
	done      chan struct{}
	err       error
	cancel    context.CancelFunc
	mu        sync.Mutex
	closed    bool
	watchers  map[chan model.AIOAvailability]struct{}
}

func (f *flight) subscribe() (<-chan model.AIOAvailability, func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		ch := make(chan model.AIOAvailability)
		close(ch)
		return ch, func() {}
	}
	ch := make(chan model.AIOAvailability, 128)
	if f.watchers == nil {
		f.watchers = map[chan model.AIOAvailability]struct{}{}
	}
	f.watchers[ch] = struct{}{}
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			f.mu.Lock()
			if !f.closed {
				delete(f.watchers, ch)
			}
			f.mu.Unlock()
		})
	}
}

func (f *flight) hasWatchers() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.closed && len(f.watchers) > 0
}

func (f *flight) notify(item model.AIOAvailability) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed || len(f.watchers) == 0 {
		return
	}
	for ch := range f.watchers {
		select {
		case ch <- item:
		default:
			// Slow consumer reconciles any missed observations from DB on finish.
		}
	}
}

func (f *flight) finish() {
	f.mu.Lock()
	if !f.closed {
		f.closed = true
		for ch := range f.watchers {
			close(ch)
			delete(f.watchers, ch)
		}
	}
	f.mu.Unlock()
}

func New(ctx context.Context, db *store.Store, v *vault.Vault, sources *providers.Registry) (*Service, error) {
	if db == nil || v == nil {
		return nil, errors.New("AIOSources dependencies required")
	}
	life, cancel := context.WithCancel(ctx)
	s := &Service{DB: db, Vault: v, sources: sources, Providers: NewProviderHTTP(), PublicTrackers: DefaultPublicTrackers(), TMDBBase: "https://api.themoviedb.org/3", ExportBase: "https://files.tmdb.org/p/exports", MetadataHTTP: &http.Client{CheckRedirect: noRedirect}, ctx: life, cancel: cancel, flights: map[string]*flight{}, probes: map[string]*adProbe{}, hashLocks: map[string]chan struct{}{}, seederSem: make(chan struct{}, trackerConcurrencyLimit)}
	s.Network = &outbound.Router{Settings: db.NetworkSettingsCached, Secrets: v.Resolve}
	s.TrackerHTTP = newTrackerHTTPClient(s.Network, s.trackerIPAllowed)
	s.IGDBBase, s.IGDBTokenURL = "https://api.igdb.com/v4", "https://id.twitch.tv/oauth2/token"
	s.GameHTTP = &http.Client{Transport: s.Network.Transport("metadata:igdb", outbound.HTTPTransport()), CheckRedirect: noRedirect}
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
	release, locked, err := db.AIOLock(ctx, "installation")
	if err != nil {
		cancel()
		return nil, err
	}
	if !locked {
		cancel()
		return nil, model.ErrBusy
	}
	defer release()
	s.automationWake = make(chan struct{}, 1)
	s.alertWake = make(chan struct{}, 1)
	s.catalogSeedWake = make(chan struct{}, 1)
	if err = db.RecoverOperations(ctx); err != nil {
		cancel()
		return nil, err
	}
	if err = s.migrateTrackerSecrets(ctx); err != nil {
		cancel()
		return nil, err
	}
	s.wg.Add(7)
	go s.storageIndexes()
	go s.retainHistory()
	go s.maintenance()
	go s.automation()
	go s.warmTrending()
	go s.releaseAlerts()
	go s.catalogSeeder()
	return s, nil
}
func (s *Service) Authorized(ctx context.Context, token string) bool {
	return s.ValidateToken(ctx, token) == nil
}

func (s *Service) ValidateToken(ctx context.Context, token string) error {
	if len(token) > MaxPublicInstallationSize {
		return ErrAuth
	}
	_, err := s.privateConnection(ctx, token)
	return err
}
func (s *Service) Close(ctx context.Context) error {
	if s.GameHTTP != nil {
		defer s.GameHTTP.CloseIdleConnections()
	}
	if s.SoftwareHTTP != nil {
		defer s.SoftwareHTTP.CloseIdleConnections()
	}
	if s.BookHTTP != nil {
		defer s.BookHTTP.CloseIdleConnections()
	}
	if s.MusicHTTP != nil {
		defer s.MusicHTTP.CloseIdleConnections()
	}
	if s.MetadataHTTP != nil {
		defer s.MetadataHTTP.CloseIdleConnections()
	}
	if s.NotificationHTTP != nil {
		defer s.NotificationHTTP.CloseIdleConnections()
	}
	if s.TrackerHTTP != nil {
		defer s.TrackerHTTP.CloseIdleConnections()
	}
	if s.Providers != nil && s.Providers.Client != nil {
		defer s.Providers.Client.CloseIdleConnections()
	}
	s.mu.Lock()
	s.closed = true
	s.cancel()
	s.mu.Unlock()
	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	select {
	case <-done:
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
	return s.syncRunning, s.matchRunning, s.lastError
}

var secretRefRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

func (s *Service) SaveConfig(ctx context.Context, c model.AIOConfig) error {
	languages, valid := books.ImportLanguages(c.OpenLibraryLanguages)
	if !valid {
		return model.ErrInvalid
	}
	c.OpenLibraryLanguages = languages
	musicTypes, valid := music.ImportTypes(c.MusicBrainzTypes)
	if !valid {
		return model.ErrInvalid
	}
	c.MusicBrainzTypes = musicTypes
	musicLanguages, valid := music.ImportLanguages(c.MusicBrainzLanguages)
	if !valid {
		return model.ErrInvalid
	}
	c.MusicBrainzLanguages = musicLanguages
	softwarePlatforms, valid := software.ImportPlatforms(c.SoftwarePlatforms)
	if !valid {
		return model.ErrInvalid
	}
	c.SoftwarePlatforms = softwarePlatforms
	current, err := s.DB.AIOConfig(ctx)
	if err != nil {
		return err
	}
	if store.BookSelectionKey(current) != store.BookSelectionKey(c) {
		release, locked, err := s.DB.AIOLock(ctx, "openlibrary")
		if err != nil {
			return err
		}
		if !locked {
			return model.ErrBusy
		}
		defer release()
	}
	if store.SoftwareSelectionKey(current) != store.SoftwareSelectionKey(c) {
		release, locked, err := s.DB.AIOLock(ctx, "software")
		if err != nil {
			return err
		}
		if !locked {
			return model.ErrBusy
		}
		defer release()
	}
	if store.MusicSelectionKey(current) != store.MusicSelectionKey(c) {
		release, locked, err := s.DB.AIOLock(ctx, "musicbrainz")
		if err != nil {
			return err
		}
		if !locked {
			return model.ErrBusy
		}
		defer release()
	}
	if c.SoftwareMinutes < 15 || c.SoftwareMinutes > 1440 {
		return model.ErrInvalid
	}
	if c.MusicBrainzMinutes < 15 || c.MusicBrainzMinutes > 1440 {
		return model.ErrInvalid
	}
	if c.IGDBClientIDSecret != "" && c.IGDBClientID != "" {
		return model.ErrInvalid
	}
	if c.IGDBClientID != "" {
		if err := validateIGDBClientID(strings.TrimSpace(c.IGDBClientID)); err != nil {
			return err
		}
	}
	hasIGDBClientID := c.IGDBClientIDSecret != "" || strings.TrimSpace(c.IGDBClientID) != ""
	if c.IGDBMinutes < 5 || c.IGDBMinutes > 1440 || c.IGDBRequestsPerSecond < 1 || c.IGDBRequestsPerSecond > 4 || c.IGDBReconcileDays < 1 || c.IGDBReconcileDays > 30 || c.IGDBEnabled && (!hasIGDBClientID || c.IGDBSecret == "") {
		return model.ErrInvalid
	}
	if c.OpenLibraryMinutes < 5 || c.OpenLibraryMinutes > 1440 || c.SyncMinutes < 5 || c.SyncMinutes > 1440 || c.MatchSeconds < 5 || c.MatchSeconds > 86400 || c.TMDBRequestsPerSecond < 1 || c.TMDBRequestsPerSecond > 40 || c.CacheMinutes < 5 || c.CacheMinutes > 43200 || c.ResponseSeconds < 2 || c.ResponseSeconds > 60 || len(c.Trackers) > 200 {
		return model.ErrInvalid
	}
	refs := c.SecretReferences()
	for id, t := range c.Trackers {
		if !providers.ValidID(id) {
			return model.ErrInvalid
		}
		if (t.Announce == "") != (t.PasskeySecret == "") {
			return model.ErrInvalid
		}
		if t.AnnounceSecret != "" && t.Announce != "" {
			return model.ErrInvalid
		}
		refs = append(refs, t.AnnounceSecret, t.PasskeySecret)
	}
	for _, name := range refs {
		if name == "" {
			continue
		}
		if !secretRefRE.MatchString(name) {
			return model.ErrInvalid
		}
		if _, err := s.Vault.Resolve(ctx, name); err != nil {
			return err
		}
	}
	if err := s.saveTrackerSecrets(ctx, c); err != nil {
		return err
	}
	if !c.AutoCache {
		s.mu.Lock()
		for _, f := range s.flights {
			if f.automatic {
				f.cancel()
			}
		}
		s.mu.Unlock()
	}
	s.wakeAutomation()
	return nil
}
func (s *Service) key(ctx context.Context, name string) (string, error) {
	if name == "" {
		return "", nil
	}
	v, err := s.Vault.Resolve(ctx, name)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(v), nil
}
func (s *Service) StartSync(ctx context.Context) error {
	c, err := s.DB.AIOConfig(ctx)
	if err != nil {
		return err
	}
	if c.TMDBSecret == "" {
		return model.ErrInvalid
	}
	if _, err = s.key(ctx, c.TMDBSecret); err != nil {
		return err
	}
	return s.startJob(true, func(ctx context.Context) error { return s.Sync(ctx, c) })
}
func (s *Service) StartMatch() error { return s.startMatch("manual") }
func (s *Service) startMatch(trigger string) error {
	return s.startJob(false, func(ctx context.Context) error { return s.match(ctx, trigger) })
}
func (s *Service) startJob(syncJob bool, run func(context.Context) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return model.ErrConflict
	}
	if s.maintenanceActiveLocked() || (syncJob && s.syncRunning) || (!syncJob && s.matchRunning) {
		return model.ErrBusy
	}
	ctx, cancel := context.WithCancel(s.ctx)
	done := make(chan struct{})
	if syncJob {
		s.syncRunning = true
		s.syncCancel = cancel
		s.syncDone = done
	} else {
		s.matchRunning = true
		s.matchCancel = cancel
		s.matchDone = done
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		err := run(ctx)
		cancel()
		s.mu.Lock()
		if syncJob {
			s.syncRunning = false
			s.syncCancel = nil
			s.syncDone = nil
		} else {
			s.matchRunning = false
			s.matchCancel = nil
			s.matchDone = nil
		}
		// Information failures are retained in PostgreSQL. A successful local
		// identification pass must never erase an unrelated TMDB failure.
		if !syncJob && err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, model.ErrBusy) {
			s.lastError = "The operation failed. Check credentials, network and database status."
		} else if !syncJob && err == nil {
			s.lastError = ""
		}
		close(done)
		s.mu.Unlock()
		if err == nil {
			s.wakeAutomation()
		}
	}()
	return nil
}
func (s *Service) Stop(syncJob, matchJob bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if syncJob && s.syncCancel != nil {
		s.syncCancel()
	}
	if matchJob && s.matchCancel != nil {
		s.matchCancel()
	}
}
func (s *Service) Match(ctx context.Context) error {
	return s.match(ctx, "manual")
}
func (s *Service) match(ctx context.Context, trigger string) (matchErr error) {
	release, locked, err := s.DB.AIOLock(ctx, "matcher")
	if err != nil {
		return err
	}
	if !locked {
		return model.ErrBusy
	}
	defer release()
	if trigger == "automatic" {
		c, err := s.DB.AIOConfig(ctx)
		if err != nil {
			return err
		}
		status, err := s.DB.AIOAutomationStatus(ctx)
		if err != nil {
			return err
		}
		// Recheck the durable clock and current opt-in after acquiring the lock.
		// Metadata notifications and other instances use this same admission.
		if AutomationPlan(c, status, false, false, time.Now()).Identification != "pending" {
			return nil
		}
	}
	history, err := s.beginOperation(ctx, "matching", "local", trigger, "", "matcher")
	if err != nil {
		return err
	}
	defer func() { history.finish(ctx, matchErr) }()
	history.checkpoint(ctx, "identification")
	if err := s.drainMatching(ctx, history); err != nil {
		return err
	}
	return s.drainCorrespondences(ctx, history)
}

// WakeCatalogSeed notifies the background catalog baseline/entity seeder that
// sharing policy changed and asynchronous backfill work may now be pending.
func (s *Service) WakeCatalogSeed() {
	if s == nil || s.catalogSeedWake == nil {
		return
	}
	select {
	case s.catalogSeedWake <- struct{}{}:
	default:
	}
}

func (s *Service) catalogSeeder() {
	defer s.wg.Done()
	drain := func() {
		for s.ctx.Err() == nil {
			release, ok := s.beginBackgroundTick()
			if !ok {
				return
			}
			more, err := s.DB.SeedCatalogTrackingBatch(s.ctx, 0)
			release()
			if err != nil || !more {
				return
			}
		}
	}
	drain()
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.catalogSeedWake:
			drain()
		case <-ticker.C:
			drain()
		}
	}
}

func (s *Service) warmTrending() {
	defer s.wg.Done()
	// Warm decision counts promptly after startup so Identification and Source
	// Statistics pages respond immediately without waiting for trending scans.
	countsTimer := time.NewTimer(1 * time.Second)
	select {
	case <-s.ctx.Done():
		countsTimer.Stop()
		return
	case <-countsTimer.C:
	}
	if release, ok := s.beginBackgroundTick(); ok {
		_ = s.DB.WarmDecisionCounts(s.ctx)
		release()
	}
	initial := time.NewTimer(9 * time.Second)
	defer initial.Stop()
	select {
	case <-s.ctx.Done():
		return
	case <-initial.C:
	}
	if release, ok := s.beginBackgroundTick(); ok {
		_ = s.DB.RefreshStaleCatalogTrending(s.ctx)
		release()
	}
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
		}
		if release, ok := s.beginBackgroundTick(); ok {
			_ = s.DB.WarmDecisionCounts(s.ctx)
			_ = s.DB.RefreshStaleCatalogTrending(s.ctx)
			release()
		}
	}
}

func (s *Service) maintenance() {
	defer s.wg.Done()
	timer := time.NewTicker(30 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-timer.C:
		}
		release, ok := s.beginBackgroundTick()
		if !ok {
			continue
		}
		c, err := s.DB.AIOConfig(s.ctx)
		if err != nil {
			release()
			continue
		}
		_ = s.DB.RecoverOperations(s.ctx)
		s.maintainDebrid(s.ctx, c)
		release()
	}
}

func (s *Service) maintainDebrid(ctx context.Context, c model.AIOConfig) {
	if c.AllDebridSecret != "" {
		key, e := s.key(ctx, c.AllDebridSecret)
		if e == nil {
			_ = s.RecoverCleanup(ctx, key, false)
		}
	}
	if !c.AutoCache {
		return
	}
	for service, name := range c.DebridSecrets() {
		if name == "" || service == "deepbrid" {
			continue
		}
		key, e := s.key(ctx, name)
		if e != nil {
			continue
		}
		resources, e := s.DB.AIOResources(ctx, service, fingerprint(key), time.Now().Add(-time.Duration(c.CacheMinutes)*time.Minute))
		if e != nil {
			continue
		}
		for _, r := range resources {
			warm := freshResource(r, r.Hashes, time.Now(), time.Duration(c.CacheMinutes)*time.Minute)
			_, _ = s.cacheFlightTriggered(service, key, r.Key, r.Hashes, c, "automatic", warm)
		}
	}
}
func (s *Service) observe(service string, err error) {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return
	}
	switch providerFailureCode(err) {
	case "not_found", "not_cached", "invalid_torrent", "file_too_large", "transfer_failed":
		// These outcomes describe an individual transfer or cache entry.
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.ctx), 5*time.Second)
	defer cancel()
	_ = s.DB.AIOIncident(ctx, service, err != nil)
}
