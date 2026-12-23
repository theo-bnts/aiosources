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
	"github.com/theo-bnts/aiosources/internal/stremio"
)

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
