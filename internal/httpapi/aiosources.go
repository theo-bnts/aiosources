package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/store"
	"github.com/theo-bnts/aiosources/internal/stremio"
)

// Both paths use the same authentication and CSRF checks. Existing clients
// can finish requests after an upgrade without redirecting writes.
func (s *server) handleAIOSources(mux *http.ServeMux, method, path string, handler http.HandlerFunc) {
	protected := s.auth.protect(handler)
	for _, prefix := range []string{"/api/aiosources", "/api/aiosource"} {
		mux.HandleFunc(method+" "+prefix+path, protected)
	}
}

func (s *server) registerAIOSourcesRoutes(mux *http.ServeMux) {
	if s.options.AIOSources == nil {
		return
	}
	s.registerPublicInstanceRoutes(mux)
	s.registerAIOStatusRoutes(mux)
	s.handleAIOSources(mux, "GET", "/matches", s.aioMatches)
	s.handleAIOSources(mux, "GET", "/matches/{id}", s.aioReviewDetail)
	s.handleAIOSources(mux, "PUT", "/matches/{id}", s.aioReviewSave)
	s.handleAIOSources(mux, "GET", "/candidates", s.aioReviewCandidates)
	s.handleAIOSources(mux, "PUT", "/config", s.aioConfig)
	s.handleAIOSources(mux, "POST", "/{action}", s.aioAction)
	s.registerCatalogRoutes(mux)
	s.registerOperationRoutes(mux)
	s.registerCorrespondenceRoutes(mux)
	s.registerDebridRoutes(mux)
	s.registerStremioRoutes(mux)
}

func (s *server) registerStremioRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/stremio/statistics", s.auth.protect(s.stremioStatistics))
	mux.HandleFunc("GET /api/stremio/requests", s.auth.protect(s.stremioRequests))
	mux.HandleFunc("GET /api/stremio/requests/{id}", s.auth.protect(s.stremioRequest))
	manifestHandler := s.aioProtect(func(w http.ResponseWriter, r *http.Request) {
		manifest, err := s.options.AIOSources.Access.PrivateManifest(r.Context(), r.PathValue("token"))
		if err != nil {
			respondError(w, err)
			return
		}
		if !validatePrivateConnection(w, r) {
			return
		}
		s.options.AIOSources.Player.RecordAddonRequest("private", "manifest", "", "", time.Now(), nil)
		writeJSON(w, http.StatusOK, manifest)
	})
	configureHandler := s.aioProtect(func(w http.ResponseWriter, r *http.Request) {
		if validatePrivateConnection(w, r) {
			http.Redirect(w, r, "/connections/stremio/settings", http.StatusSeeOther)
		}
	})
	// Dispatch 3-segment /stremio/ paths here because Go's ServeMux treats
	// /stremio/errors/{video} and /stremio/{token}/manifest.json as ambiguous
	// on /stremio/errors/manifest.json. Installation tokens can never be "errors".
	mux.HandleFunc("GET /stremio/{token}/{resource}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("token") == "errors" {
			s.stremioErrorVideo(w, r, r.PathValue("resource"))
			return
		}
		switch r.PathValue("resource") {
		case "manifest.json":
			manifestHandler(w, r)
		case "configure":
			configureHandler(w, r)
		default:
			stremioNotFound(w, r)
		}
	})
	mux.HandleFunc("GET /stremio/{token}/stream/{type}/{id}", s.aioProtect(s.aioStreams))
	mux.HandleFunc("GET /stremio/{token}/play/{service}/{provider}/{source}/{type}/{id}", s.aioProtect(s.aioPlayback))
	mux.HandleFunc("OPTIONS /stremio/{rest...}", stremioOptions)
	mux.HandleFunc("/stremio/", stremioNotFound)
}

func stremioOptions(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
	if strings.Contains(r.URL.Path, "/play/") || strings.HasPrefix(r.URL.Path, "/stremio/errors/") {
		w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Range, If-Range")
	}
	w.WriteHeader(http.StatusNoContent)
}

func stremioNotFound(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusNotFound, "Addon route not found")
}

func (s *server) aioMatches(w http.ResponseWriter, r *http.Request) {
	opts, ok := listOptions(w, r)
	if !ok {
		return
	}
	if !model.ValidSelection(opts.Status, model.IsIdentificationStatus) {
		writeError(w, http.StatusBadRequest, "Unknown identification result")
		return
	}
	ctx, cancel, ok := withStatisticsDeadline(w, r)
	if !ok {
		return
	}
	defer cancel()
	result, err := s.options.Store.ListAIOMatchDiagnostics(ctx, opts)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
func (s *server) aioProtect(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if !s.authorizeAddon(w, r) {
			return
		}
		select {
		case s.streams <- struct{}{}:
			defer func() { <-s.streams }()
		case <-r.Context().Done():
			return
		default:
			if r.Pattern == "GET /stremio/{token}/stream/{type}/{id}" {
				s.options.AIOSources.Player.RecordRejectedStream(r.PathValue("type"), strings.TrimSuffix(r.PathValue("id"), ".json"), true)
			}
			w.Header().Set("Retry-After", "1")
			writeError(w, http.StatusTooManyRequests, "Too many active requests")
			return
		}
		s.privateConnectionRequest(w, r.WithContext(outbound.WithActor(r.Context(), model.NetworkActor{Role: model.NetworkAudienceAdmin})), next)
	}
}

func (s *server) authorizeAddon(w http.ResponseWriter, r *http.Request) bool {
	// Authentication precedes the playback limit, so it needs its own bound.
	// Invalid tokens cannot create an unbounded database-waiting queue.
	select {
	case s.streamAuth <- struct{}{}:
		defer func() { <-s.streamAuth }()
	default:
		w.Header().Set("Retry-After", "1")
		writeError(w, http.StatusTooManyRequests, "Too many active requests")
		return false
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if err := s.options.AIOSources.Access.ValidateToken(ctx, r.PathValue("token")); err != nil {
		if errors.Is(err, outbound.ErrAuth) {
			writeError(w, http.StatusUnauthorized, "Invalid installation token")
		} else {
			w.Header().Set("Retry-After", "1")
			writeError(w, http.StatusServiceUnavailable, "Authentication storage is unavailable")
		}
		return false
	}
	return true
}

func (s *server) aioConfig(w http.ResponseWriter, r *http.Request) {
	defaults := store.DefaultAIOConfig()
	c := model.AIOConfig{
		AutoCache:                defaults.AutoCache,
		IGDBMinutes:              defaults.IGDBMinutes,
		IGDBRequestsPerSecond:    defaults.IGDBRequestsPerSecond,
		IGDBReconcileDays:        defaults.IGDBReconcileDays,
		SoftwareMinutes:          defaults.SoftwareMinutes,
		SoftwareIncludeNVD:       defaults.SoftwareIncludeNVD,
		SoftwareExcludePlugins:   defaults.SoftwareExcludePlugins,
		SoftwareIncludeOS:        defaults.SoftwareIncludeOS,
		SoftwareIncludeIcons:     defaults.SoftwareIncludeIcons,
		SoftwarePlatforms:        defaults.SoftwarePlatforms,
		OpenLibraryMinutes:       defaults.OpenLibraryMinutes,
		OpenLibraryRelevantOnly:  defaults.OpenLibraryRelevantOnly,
		OpenLibraryLanguages:     defaults.OpenLibraryLanguages,
		MusicBrainzMinutes:       defaults.MusicBrainzMinutes,
		MusicBrainzOfficialOnly:  defaults.MusicBrainzOfficialOnly,
		MusicBrainzExcludeSpoken: defaults.MusicBrainzExcludeSpoken,
		MusicBrainzIncludeCovers: defaults.MusicBrainzIncludeCovers,
		MusicBrainzTypes:         defaults.MusicBrainzTypes,
		MusicBrainzLanguages:     defaults.MusicBrainzLanguages,
		TMDBRequestsPerSecond:    defaults.TMDBRequestsPerSecond,
		MatchSeconds:             defaults.MatchSeconds,
	}
	input := struct {
		*model.AIOConfig
		AutoSeeders *bool `json:"auto_seeders"`
	}{AIOConfig: &c}
	if !decodeJSON(w, r, &input) {
		return
	}
	// Older configuration forms must not re-enable disabled tracker checks.
	if input.AutoSeeders == nil {
		current, err := s.options.Store.AIOConfig(r.Context())
		if err != nil {
			respondError(w, err)
			return
		}
		c.AutoSeeders = current.AutoSeeders
	} else {
		c.AutoSeeders = *input.AutoSeeders
	}
	if err := s.options.AIOSources.SaveConfig(r.Context(), c); err != nil {
		respondError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *server) aioAction(w http.ResponseWriter, r *http.Request) {
	var err error
	switch r.PathValue("action") {
	case "sync-software":
		err = s.options.AIOSources.Software.StartSoftware(r.Context(), "manual")
	case "stop-software":
		s.options.AIOSources.Software.StopSoftware()
	case "reset-software":
		err = s.options.AIOSources.StartReset("software")
	case "sync-music":
		err = s.options.AIOSources.Music.StartMusic(r.Context(), "manual")
	case "stop-music":
		s.options.AIOSources.Music.StopMusic()
	case "reset-music":
		err = s.options.AIOSources.StartReset("music")
	case "sync-games":
		err = s.options.AIOSources.Games.StartGames(r.Context(), "manual")
	case "stop-games":
		s.options.AIOSources.Games.StopGames()
	case "reset-games":
		err = s.options.AIOSources.StartReset("games")
	case "sync-books":
		err = s.options.AIOSources.Books.StartBooks("manual")
	case "stop-books":
		s.options.AIOSources.Books.StopBooks()
	case "sync":
		err = s.options.AIOSources.Videos.StartSync(r.Context())
	case "match":
		err = s.options.AIOSources.Identification.StartMatch()
	case "recompute-correspondences":
		err = s.options.AIOSources.Identification.StartCorrespondenceRecompute(r.Context())
	case "stop":
		s.options.AIOSources.Stop(true, true)
	case "stop-sync":
		s.options.AIOSources.Stop(true, false)
	case "stop-matching":
		s.options.AIOSources.Stop(false, true)
	case "reset-books":
		err = s.options.AIOSources.StartReset("books")
	case "reset-videos":
		err = s.options.AIOSources.StartReset("videos")
	case "reset-metadata":
		err = s.options.AIOSources.StartReset("metadata")
	case "reset-mapping":
		err = s.options.AIOSources.StartReset("mapping")
	case "reset-cache":
		err = s.options.AIOSources.StartReset("cache")
	case "retry-cleanup":
		c, e := s.options.Store.AIOConfig(r.Context())
		if e != nil {
			err = e
			break
		}
		if c.AllDebridSecret == "" {
			err = model.ErrInvalid
			break
		}
		key, e := s.options.Vault.Resolve(r.Context(), c.AllDebridSecret)
		if e != nil {
			err = e
			break
		}
		err = s.options.AIOSources.Debrid.RecoverCleanup(r.Context(), key, true)
	default:
		writeError(w, http.StatusNotFound, "AIOSources action not found")
		return
	}
	if err != nil {
		respondError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *server) aioOrigin(r *http.Request) string {
	if s.options.PublicURL != "" {
		return s.options.PublicURL
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	u := url.URL{Scheme: scheme, Host: r.Host}
	return u.String()
}
func parseStremioStreamResourceID(r *http.Request) (string, bool) {
	id := r.PathValue("id")
	if !strings.HasSuffix(id, ".json") || len(id) > 160 {
		return "", false
	}
	return strings.TrimSuffix(id, ".json"), true
}

type streamResponse struct {
	Streams []stremio.Stream `json:"streams"`
}

func (s *server) aioStreams(w http.ResponseWriter, r *http.Request) {
	resourceID, ok := parseStremioStreamResourceID(r)
	if !ok {
		s.options.AIOSources.Player.RecordRejectedStream(r.PathValue("type"), "", false)
		writeError(w, http.StatusBadRequest, "Invalid stream resource")
		return
	}
	streams, err := s.options.AIOSources.Player.Streams(r.Context(), s.aioOrigin(r), r.PathValue("token"), r.PathValue("type"), resourceID)
	if err != nil {
		respondError(w, err)
		return
	}
	if !validatePrivateConnection(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, streamResponse{Streams: streams})
}
func (s *server) aioPlayback(w http.ResponseWriter, r *http.Request) {
	preferences, err := s.options.AIOSources.Access.PrivatePreferences(r.Context(), r.PathValue("token"))
	if err != nil {
		respondError(w, err)
		return
	}
	link, err := s.options.AIOSources.Player.TracePlayback(r.Context(), "private", r.PathValue("service"), r.PathValue("type"), r.PathValue("id"), func(ctx context.Context) (string, error) {
		return s.options.AIOSources.Player.PlaybackWithPreferences(ctx, r.PathValue("service"), r.PathValue("provider"), r.PathValue("source"), r.PathValue("type"), r.PathValue("id"), preferences)
	})
	if err != nil {
		if serveStremioPlaybackError(w, r, err, preferences.HideErrors) {
			return
		}
		if errors.Is(err, debrid.ErrPending) {
			w.Header().Set("Retry-After", "10")
			writeError(w, http.StatusTooEarly, "Torrent is not ready yet. Try again shortly.")
			return
		}
		respondError(w, err)
		return
	}
	if !validatePrivateConnection(w, r) {
		return
	}
	s.deliverStremioPlayback(w, r, link, nil)
}
