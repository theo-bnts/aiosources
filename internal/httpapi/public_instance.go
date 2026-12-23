package httpapi

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/aiosources"
	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/store"
	"github.com/theo-bnts/aiosources/internal/stremio"
)

// publicPageIndexable reports whether search engines may list an interface page:
// the home page and public pages, while public access is on. Encrypted links
// share the /public/ prefix and stay excluded, like any page in doubt.
func (s *server) publicPageIndexable(r *http.Request) bool {
	page := r.URL.Path
	if (page != "/" && page != "/public" && !strings.HasPrefix(page, "/public/")) || noStorePath(page) || !s.publicOriginAllowed() {
		return false
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	access, err := s.options.Store.PublicAccessCached(ctx)
	return err == nil && access.Enabled
}

func (s *server) publicOriginAllowed() bool {
	u, err := url.Parse(s.auth.origin)
	if err != nil {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	ip := net.ParseIP(u.Hostname())
	return u.Scheme == "http" && ip != nil && ip.IsLoopback()
}

// enterPublicSetup reads the request body before taking a visitor slot, which a
// slow client could otherwise hold.
func (s *server) enterPublicSetup(w http.ResponseWriter, r *http.Request, input any, maxBytes int64) (func(), bool) {
	if !s.publicOriginAllowed() {
		writeError(w, http.StatusNotFound, "Public access is disabled")
		return nil, false
	}
	if !s.hasPublicOrigin(r) {
		writeError(w, http.StatusForbidden, "Request origin is not allowed")
		return nil, false
	}
	if !decodeJSONWithLimit(w, r, input, maxBytes) {
		return nil, false
	}
	return s.public.enter(w, r, publicSetup)
}

// Keep the original request cancellation for the media transfer. The shorter
// Stremio deadline still covers authorization, link resolution and file headers.
type stremioParentKey struct{}

func withStremioTimeout(w http.ResponseWriter, r *http.Request, budget time.Duration) (*http.Request, context.CancelFunc, bool) {
	parent := context.WithValue(r.Context(), stremioParentKey{}, r.Context())
	ctx, cancel, err := withDeliveryDeadline(parent, http.NewResponseController(w), time.Now().Add(budget))
	if err != nil {
		respondError(w, err)
		return nil, nil, false
	}
	return r.WithContext(ctx), cancel, true
}

type visitorStremioConfig struct {
	prefix          string
	historyOrigin   string
	configureTarget string
	originFn        func() string
	onInvalidStream func(http.ResponseWriter, *http.Request)
	onAuthFail      func(http.ResponseWriter, error)
	protect         func(bool, func(http.ResponseWriter, *http.Request, *aiosources.PublicInstallation)) http.HandlerFunc
}

func (s *server) registerPublicInstanceRoutes(mux *http.ServeMux) {
	s.registerPublicTorznabRoutes(mux)
	s.registerPublicCatalogRoutes(mux)
	s.registerPublicSharingRoutes(mux)
	mux.HandleFunc("GET /api/public-access", s.auth.protect(s.getPublicAccess))
	mux.HandleFunc("PUT /api/public-access", s.auth.protect(s.updatePublicAccess))
	mux.HandleFunc("GET /api/public/config", s.publicConfig)
	mux.HandleFunc("POST /api/public/install", s.publicInstallHandler(true))
	mux.HandleFunc("POST /api/public/credentials", s.publicInstallHandler(false))
	manifestHandler := s.protectPublicStremioDiscovery(func(w http.ResponseWriter, r *http.Request) {
		s.options.AIOSources.Player.RecordAddonRequest("public", "manifest", "", "", time.Now(), nil)
		writeJSON(w, http.StatusOK, stremio.PublicManifest())
	})
	configureHandler := s.protectPublicStremioDiscovery(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/public/connections/stremio", http.StatusSeeOther)
	})
	mux.HandleFunc("GET /manifest.json", manifestHandler)
	mux.HandleFunc("OPTIONS /manifest.json", stremioOptions)
	mux.HandleFunc("GET /configure", configureHandler)
	s.registerVisitorStremioRoutes(mux, visitorStremioConfig{
		prefix:          "/public/stremio",
		historyOrigin:   "public",
		configureTarget: "/public/connections/stremio",
		originFn:        func() string { return s.auth.origin },
		onInvalidStream: func(w http.ResponseWriter, r *http.Request) {
			s.options.AIOSources.Player.RecordAddonRequest("public", "stream", r.PathValue("type"), "", time.Now(), model.ErrInvalid)
			writeError(w, http.StatusBadRequest, "Invalid stream resource")
		},
		onAuthFail: publicStremioAccessError,
		protect:    s.protectPublicStremio,
	})
}

func publicStremioAccessError(w http.ResponseWriter, err error) {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		respondError(w, err)
		return
	}
	if errors.Is(err, outbound.ErrAuth) {
		writeError(w, http.StatusUnauthorized, "Invalid public installation")
		return
	}
	w.Header().Set("Retry-After", "1")
	writeError(w, http.StatusServiceUnavailable, "Public installation access is temporarily unavailable")
}

func (s *server) getPublicAccess(w http.ResponseWriter, r *http.Request) {
	value, err := s.options.Store.PublicAccess(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, value)
}

func (s *server) updatePublicAccess(w http.ResponseWriter, r *http.Request) {
	var input struct {
		model.PublicAccess
		SeedersEnabled  *bool `json:"seeders_enabled"`
		TrendingEnabled *bool `json:"trending_enabled"`
		StremioEnabled  *bool `json:"stremio_enabled"`
		CatalogEnabled  *bool `json:"catalog_enabled"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	value := input.PublicAccess
	if input.SeedersEnabled == nil || input.TrendingEnabled == nil || input.StremioEnabled == nil || input.CatalogEnabled == nil {
		// Keep permissions omitted by a form opened before the upgrade.
		current, err := s.options.Store.PublicAccess(r.Context())
		if err != nil {
			respondError(w, err)
			return
		}
		if input.SeedersEnabled == nil {
			input.SeedersEnabled = &current.SeedersEnabled
		}
		if input.TrendingEnabled == nil {
			input.TrendingEnabled = &current.TrendingEnabled
		}
		if input.StremioEnabled == nil {
			input.StremioEnabled = &current.StremioEnabled
		}
		if input.CatalogEnabled == nil {
			input.CatalogEnabled = &current.CatalogEnabled
		}
	}
	value.SeedersEnabled = *input.SeedersEnabled
	value.TrendingEnabled = *input.TrendingEnabled
	value.StremioEnabled = *input.StremioEnabled
	value.CatalogEnabled = *input.CatalogEnabled
	if value.Enabled && !s.publicOriginAllowed() {
		writeError(w, http.StatusBadRequest, "Set PUBLIC_URL to the external HTTPS origin before enabling public access.")
		return
	}
	if err := s.options.Store.SetPublicAccess(r.Context(), value); err != nil {
		respondError(w, err)
		return
	}
	s.options.AIOSources.WakeCatalogSeed()
	s.notify("public-access", "")
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) publicConfig(w http.ResponseWriter, r *http.Request) {
	// Listing consented source names reads definitions too. Bound this work
	// like other anonymous requests, without charging homepage refreshes
	// against the visitor's setup or addon request quota.
	release, ok := s.public.enter(w, r, publicConfig)
	if !ok {
		return
	}
	defer release()
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	value, err := s.options.Store.PublicAccess(ctx)
	if err != nil {
		respondError(w, err)
		return
	}
	enabled := value.Enabled && s.publicOriginAllowed()
	info := visitorConfig{
		Enabled:              enabled,
		UseInstanceDebrid:    enabled && value.UseInstanceDebrid,
		UseInstanceAnnounces: enabled && value.UseInstanceAnnounces,
		Providers:            aiosources.PublicProviders,
		StremioEnabled:       enabled && value.StremioEnabled,
		TorznabEnabled:       enabled && value.TorznabEnabled,
		TrendingEnabled:      enabled && value.TrendingEnabled,
		SearchEnabled:        enabled && value.SearchEnabled,
		CatalogEnabled:       enabled && value.CatalogEnabled,
		SeedersEnabled:       enabled && value.Allows("browse") && value.SeedersEnabled,
	}
	var allSources []aiosources.PublicPrivateSource
	if enabled {
		var e error
		allSources, e = s.options.AIOSources.Access.PublicSources(ctx)
		if e != nil {
			respondError(w, e)
			return
		}
		info.Sources = &allSources
		sources, err := s.options.AIOSources.Access.PublicPrivateSources(ctx)
		if err != nil {
			respondError(w, err)
			return
		}
		if len(sources) > 0 && !value.UseInstanceAnnounces {
			info.PrivateSources = &sources
		}
	}
	if info.UseInstanceDebrid || info.SeedersEnabled {
		config, e := s.options.Store.AIOConfigCached(ctx)
		if e != nil {
			respondError(w, e)
			return
		}
		if value.UseInstanceDebrid {
			info.Providers = availablePublicProviders(config, false)
		}
		info.AutoSeeders = new(info.SeedersEnabled && config.AutoSeeders)
	}
	if info.CatalogEnabled {
		if err := s.populateCatalogPolicyConfig(ctx, &info, allSources); err != nil {
			respondError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *server) publicInstallHandler(stremio bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			aiosources.PublicCredentialChanges
			Preferences model.StreamPreferences `json:"preferences"`
		}
		defer func() { clear(input.Services); clear(input.Announces) }()
		// A remembered encrypted configuration and replacement values can be
		// larger than either final URL. The sealed result keeps its own hard cap.
		release, ok := s.enterPublicSetup(w, r, &input, 2*aiosources.MaxPublicInstallationSize)
		if !ok {
			return
		}
		defer release()
		ctx, cancel := context.WithTimeout(outbound.WithActor(r.Context(), model.NetworkActor{Role: model.NetworkAudiencePublic}), 20*time.Second)
		defer cancel()
		if !aiosources.ValidStreamPreferences(input.Preferences) {
			respondError(w, model.ErrInvalid)
			return
		}
		saved, err := s.options.AIOSources.Access.ResolvePublicCredential(ctx, s.auth.origin, input.PublicCredentialChanges)
		if err != nil {
			publicCredentialError(w, err)
			return
		}
		defer func() { clear(saved.Services); clear(saved.Announces) }()
		hasAnnounces := len(saved.Announces) > 0
		create := s.options.AIOSources.Access.CreatePublicInstallation
		if !stremio {
			create = s.options.AIOSources.Access.CreatePublicSearchCredential
		}
		configuration, err := create(ctx, s.auth.origin, saved.Services, saved.Announces)
		if err == nil {
			configuration, err = aiosources.WithInstallationPreferences(configuration, input.Preferences)
		}
		if err == nil {
			err = s.options.AIOSources.Access.CheckPublicConfigurationSize(ctx, "stremio", configuration)
		}
		if err != nil {
			var providerErr *debrid.Error
			var dbErr *store.DatabaseError
			switch {
			case errors.Is(err, model.ErrNotFound):
				writeError(w, http.StatusNotFound, "Public access is disabled")
			case errors.As(err, &providerErr), errors.As(err, &dbErr), errors.Is(err, model.ErrConfigurationLimit), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
				respondError(w, err)
			case hasAnnounces && errors.Is(err, model.ErrInvalid):
				writeError(w, http.StatusBadRequest, "Check the service keys and complete announce URLs. Visitor announce URLs must be enabled for the selected private sources.")
			default:
				writeError(w, http.StatusBadRequest, "Could not validate the service keys. Check the keys, subscription and provider connection.")
			}
			return
		}
		credential, err := s.options.AIOSources.Access.PublicBrowserCredential(ctx, s.auth.origin, saved)
		if err != nil {
			respondError(w, err)
			return
		}
		manifest := ""
		if stremio {
			manifest = s.auth.origin + "/public/stremio/" + configuration + "/manifest.json"
		}
		writeJSON(w, http.StatusOK, struct {
			aiosources.PublicBrowserCredential
			ManifestURL string `json:"manifest_url"`
		}{credential, manifest})
	}
}

func (s *server) protectPublicStremio(manifest bool, next func(http.ResponseWriter, *http.Request, *aiosources.PublicInstallation)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if !s.publicOriginAllowed() {
			writeError(w, http.StatusUnauthorized, "Invalid public installation")
			return
		}
		release, ok := s.public.enter(w, r, publicAddon)
		if !ok {
			return
		}
		defer release()
		budget, err := s.options.Store.Runtime.ConnectionTimeout(r.Context(), "stremio")
		if err != nil {
			respondError(w, err)
			return
		}
		if manifest {
			budget = min(budget, 5*time.Second)
		}
		r, cancel, ok := withStremioTimeout(w, r, budget)
		if !ok {
			return
		}
		defer cancel()
		r = r.WithContext(outbound.WithActor(r.Context(), model.NetworkActor{Role: model.NetworkAudiencePublic}))
		visitor, err := s.options.AIOSources.Access.OpenPublicInstallation(r.Context(), s.auth.origin, r.PathValue("configuration"))
		if err != nil {
			publicStremioAccessError(w, err)
			return
		}
		defer func() { clear(visitor.Services); clear(visitor.Announces) }()
		if err := s.options.AIOSources.Access.CheckPublicStremio(r.Context(), visitor); err != nil {
			publicStremioAccessError(w, err)
			return
		}
		next(w, r, visitor)
	}
}

func (s *server) registerVisitorStremioRoutes(mux *http.ServeMux, cfg visitorStremioConfig) {
	mux.HandleFunc("GET "+cfg.prefix+"/{configuration}/manifest.json", cfg.protect(true, func(w http.ResponseWriter, r *http.Request, visitor *aiosources.PublicInstallation) {
		s.options.AIOSources.Player.RecordAddonRequest(cfg.historyOrigin, "manifest", "", "", time.Now(), nil)
		writeJSON(w, http.StatusOK, stremio.InstallationManifest(visitor.Preferences))
	}))
	mux.HandleFunc("GET "+cfg.prefix+"/{configuration}/configure", cfg.protect(true, func(w http.ResponseWriter, r *http.Request, _ *aiosources.PublicInstallation) {
		http.Redirect(w, r, cfg.configureTarget, http.StatusSeeOther)
	}))
	mux.HandleFunc("GET "+cfg.prefix+"/{configuration}/stream/{type}/{id}", cfg.protect(false, func(w http.ResponseWriter, r *http.Request, visitor *aiosources.PublicInstallation) {
		resourceID, ok := parseStremioStreamResourceID(r)
		if !ok {
			cfg.onInvalidStream(w, r)
			return
		}
		streams, err := s.options.AIOSources.Player.PublicStreams(r.Context(), cfg.originFn(), r.PathValue("configuration"), r.PathValue("type"), resourceID, visitor)
		if err != nil {
			respondError(w, err)
			return
		}
		if err := s.options.AIOSources.Access.CheckPublicStremio(r.Context(), visitor); err != nil {
			cfg.onAuthFail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, streamResponse{Streams: streams})
	}))
	mux.HandleFunc("GET "+cfg.prefix+"/{configuration}/play/{service}/{source}/{type}/{id}", cfg.protect(false, func(w http.ResponseWriter, r *http.Request, visitor *aiosources.PublicInstallation) {
		link, err := s.options.AIOSources.Player.TracePlayback(r.Context(), cfg.historyOrigin, r.PathValue("service"), r.PathValue("type"), r.PathValue("id"), func(ctx context.Context) (string, error) {
			return s.options.AIOSources.Player.PublicPlaybackSource(ctx, r.PathValue("source"), r.PathValue("service"), r.PathValue("type"), r.PathValue("id"), visitor)
		})
		if err != nil {
			if serveStremioPlaybackError(w, r, err, visitor.Preferences.HideErrors) {
				return
			}
			if errors.Is(err, debrid.ErrPending) {
				w.Header().Set("Retry-After", "10")
				writeError(w, http.StatusTooEarly, "Playback is being prepared. Try again shortly.")
				return
			}
			respondError(w, err)
			return
		}
		authorized := func(ctx context.Context) bool {
			if err := s.options.AIOSources.Access.CheckPublicStremio(ctx, visitor); err != nil {
				cfg.onAuthFail(w, err)
				return false
			}
			return true
		}
		if authorized(r.Context()) {
			s.deliverStremioPlayback(w, r, link, authorized)
		}
	}))
	mux.HandleFunc("OPTIONS "+cfg.prefix+"/{rest...}", stremioOptions)
	mux.HandleFunc(cfg.prefix+"/", stremioNotFound)
}

func (s *server) protectPublicStremioDiscovery(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if !s.publicOriginAllowed() {
			writeError(w, http.StatusNotFound, "Public access is disabled")
			return
		}
		release, ok := s.public.enter(w, r, publicAddon)
		if !ok {
			return
		}
		defer release()
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		access, err := s.options.Store.PublicAccessCached(ctx)
		if err != nil {
			respondError(w, err)
			return
		}
		if !access.Enabled || !access.StremioEnabled {
			writeError(w, http.StatusNotFound, "Public access is disabled")
			return
		}
		next(w, r.WithContext(ctx))
	}
}

func availablePublicProviders(config model.AIOConfig, includeAll bool) []aiosources.PublicProvider {
	providers := []aiosources.PublicProvider{}
	for _, provider := range aiosources.PublicProviders {
		if includeAll || config.DebridSecret(provider.ID) != "" {
			providers = append(providers, provider)
		}
	}
	return providers
}

func (s *server) hasPublicOrigin(r *http.Request) bool {
	origins := r.Header.Values("Origin")
	return len(origins) == 1 && origins[0] == s.auth.origin
}

func publicCredentialError(w http.ResponseWriter, err error) {
	if errors.Is(err, outbound.ErrAuth) {
		// The code separates an unreadable credential from an expired session.
		writeJSON(w, http.StatusUnauthorized, errorResponse{Message: "Your saved credentials are no longer available. Enter them again.", Code: "credentials_unavailable"})
	} else if errors.Is(err, model.ErrInvalid) {
		writeError(w, http.StatusBadRequest, "Check the service keys and complete announce URLs for the permitted private sources.")
	} else {
		respondError(w, err)
	}
}
