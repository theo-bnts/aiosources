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
)

func (s *server) registerAIOSourceRoutes(mux *http.ServeMux) {
	if s.options.AIOSource == nil {
		return
	}
	s.registerPublicInstanceRoutes(mux)
	s.registerAIOStatusRoutes(mux)
	mux.HandleFunc("GET /api/aiosource/matches", s.auth.protect(s.aioMatches))
	mux.HandleFunc("GET /api/aiosource/matches/{id}", s.auth.protect(s.aioReviewDetail))
	mux.HandleFunc("PUT /api/aiosource/matches/{id}", s.auth.protect(s.aioReviewSave))
	mux.HandleFunc("GET /api/aiosource/candidates", s.auth.protect(s.aioReviewCandidates))
	mux.HandleFunc("PUT /api/aiosource/config", s.auth.protect(s.aioConfig))
	mux.HandleFunc("POST /api/aiosource/{action}", s.auth.protect(s.aioAction))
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
		manifest, err := s.options.AIOSource.PrivateManifest(r.Context(), r.PathValue("token"))
		if err != nil {
			respondError(w, err)
			return
		}
		if !validatePrivateConnection(w, r) {
			return
		}
		s.options.AIOSource.RecordAddonRequest("private", "manifest", "", "", time.Now(), nil)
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
	if !model.ValidSelection(opts.Status, func(value string) bool {
		return value == "matched" || value == "ambiguous" || value == "unmatched" || value == "pending"
	}) {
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
				s.options.AIOSource.RecordRejectedStream(r.PathValue("type"), strings.TrimSuffix(r.PathValue("id"), ".json"), true)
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
	if err := s.options.AIOSource.ValidateToken(ctx, r.PathValue("token")); err != nil {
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
	if err := s.options.AIOSource.SaveConfig(r.Context(), c); err != nil {
		respondError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *server) aioAction(w http.ResponseWriter, r *http.Request) {
	var err error
	switch r.PathValue("action") {
	case "sync-software":
		err = s.options.AIOSource.StartSoftware(r.Context(), "manual")
	case "stop-software":
		s.options.AIOSource.StopSoftware()
	case "reset-software":
		err = s.options.AIOSource.StartReset("software")
	case "sync-music":
		err = s.options.AIOSource.StartMusic(r.Context(), "manual")
	case "stop-music":
		s.options.AIOSource.StopMusic()
	case "reset-music":
		err = s.options.AIOSource.StartReset("music")
	case "sync-games":
		err = s.options.AIOSource.StartGames(r.Context(), "manual")
	case "stop-games":
		s.options.AIOSource.StopGames()
	case "reset-games":
		err = s.options.AIOSource.StartReset("games")
	case "sync-books":
		err = s.options.AIOSource.StartBooks("manual")
	case "stop-books":
		s.options.AIOSource.StopBooks()
	case "sync":
		err = s.options.AIOSource.StartSync(r.Context())
	case "match":
		err = s.options.AIOSource.StartMatch()
	case "recompute-correspondences":
		err = s.options.AIOSource.StartCorrespondenceRecompute(r.Context())
	case "stop":
		s.options.AIOSource.Stop(true, true)
	case "stop-sync":
		s.options.AIOSource.Stop(true, false)
	case "stop-matching":
		s.options.AIOSource.Stop(false, true)
	case "reset-books":
		err = s.options.AIOSource.StartReset("books")
	case "reset-videos":
		err = s.options.AIOSource.StartReset("videos")
	case "reset-metadata":
		err = s.options.AIOSource.StartReset("metadata")
	case "reset-mapping":
		err = s.options.AIOSource.StartReset("mapping")
	case "reset-cache":
		err = s.options.AIOSource.StartReset("cache")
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
		err = s.options.AIOSource.RecoverCleanup(r.Context(), key, true)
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

func (s *server) aioStreams(w http.ResponseWriter, r *http.Request) {
	resourceID, ok := parseStremioStreamResourceID(r)
	if !ok {
		s.options.AIOSource.RecordRejectedStream(r.PathValue("type"), "", false)
		writeError(w, http.StatusBadRequest, "Invalid stream resource")
		return
	}
	streams, err := s.options.AIOSource.Streams(r.Context(), s.aioOrigin(r), r.PathValue("token"), r.PathValue("type"), resourceID)
	if err != nil {
		respondError(w, err)
		return
	}
	if !validatePrivateConnection(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"streams": streams})
}
func (s *server) aioPlayback(w http.ResponseWriter, r *http.Request) {
	preferences, err := s.options.AIOSource.PrivatePreferences(r.Context(), r.PathValue("token"))
	if err != nil {
		respondError(w, err)
		return
	}
	link, err := s.options.AIOSource.TracePlayback(r.Context(), "private", r.PathValue("service"), r.PathValue("type"), r.PathValue("id"), func(ctx context.Context) (string, error) {
		return s.options.AIOSource.PlaybackWithPreferences(ctx, r.PathValue("service"), r.PathValue("provider"), r.PathValue("source"), r.PathValue("type"), r.PathValue("id"), preferences)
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
