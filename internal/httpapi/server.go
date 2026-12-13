// Package httpapi serves the authenticated administration API and static panel.
package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"time"

	"github.com/theo-bnts/aiosources/internal/aiosource"
	"github.com/theo-bnts/aiosources/internal/connectors"
	"github.com/theo-bnts/aiosources/internal/health"
	"github.com/theo-bnts/aiosources/internal/jobs"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/providers"
	"github.com/theo-bnts/aiosources/internal/store"
	"github.com/theo-bnts/aiosources/internal/vault"
	"github.com/theo-bnts/aiosources/internal/virustotal"
)

type Options struct {
	AIOSource     *aiosource.Service
	Store         *store.Store
	Providers     *providers.Registry
	Jobs          *jobs.Manager
	Vault         *vault.Vault
	Health        *health.Service
	AdminPassword string
	PublicURL     string
	DataDir       string
	Frontend      fs.FS
	Version       string
}

type server struct {
	files          chan struct{}
	fileClient     *http.Client
	bundles        archiveBundleStore
	options        Options
	auth           *authentication
	streams        chan struct{}
	sseStreams     chan struct{}
	trustedStreams chan struct{}
	streamAuth     chan struct{}
	public         *publicAdmission
	policies       *requestPolicyCache
	torznab        chan struct{}
	torznabCaps    chan struct{}
	backup         databaseBackupController
	virustotal     *virustotal.Manager
}

func New(options Options) (http.Handler, error) {
	if options.Store == nil || options.Providers == nil || options.Jobs == nil || options.Vault == nil || options.Frontend == nil {
		return nil, errors.New("API dependencies and compiled frontend are required")
	}
	auth, err := newAuthentication(options.AdminPassword, options.PublicURL, options.Store)
	if err != nil {
		return nil, err
	}
	options.PublicURL = auth.origin
	if _, err := fs.Stat(options.Frontend, "index.html"); err != nil {
		return nil, errors.New("compiled frontend index.html is missing; build web before starting the server")
	}
	s := &server{
		options:        options,
		files:          make(chan struct{}, 8),
		fileClient:     newCatalogFileClient(),
		auth:           auth,
		streams:        make(chan struct{}, 64),
		sseStreams:     make(chan struct{}, 64),
		trustedStreams: make(chan struct{}, 64),
		torznab:        make(chan struct{}, 8),
		torznabCaps:    make(chan struct{}, 8),
		streamAuth:     make(chan struct{}, 64),
	}
	if options.AIOSource != nil && options.PublicURL != "" {
		options.AIOSource.SetPublicURLIfEmpty(options.PublicURL)
	}
	cleanupStaleDatabaseRestores(options.DataDir)
	s.initRequestPolicy()
	network := &outbound.Router{Settings: options.Store.NetworkSettingsCached, Secrets: options.Vault.Resolve}
	s.fileClient.Transport = network.Transport("downloads", s.fileClient.Transport.(*http.Transport))
	s.virustotal = virustotal.NewManager(options.Store, options.Vault.Resolve, network.Transport("security:virustotal", outbound.HTTPTransport()))
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if err := options.Store.Ping(ctx); err != nil {
			writeError(w, http.StatusServiceUnavailable, "Database unavailable")
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /api/session", auth.sessionHandler)
	mux.HandleFunc("POST /api/login", auth.loginHandler)
	mux.HandleFunc("POST /api/logout", auth.protect(auth.logoutHandler))
	mux.HandleFunc("GET /api/health", auth.protect(s.health))
	mux.HandleFunc("GET /api/providers", auth.protect(s.listProviders))
	mux.HandleFunc("GET /api/files/statistics", auth.protect(s.fileStatistics))
	mux.HandleFunc("GET /api/source-torrent-stats", auth.protect(s.sourceTorrentStats))
	mux.HandleFunc("GET /api/schedules", auth.protect(s.listSchedules))
	mux.HandleFunc("GET /api/provider-schema", auth.protect(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, providers.JSONSchema())
	}))
	mux.HandleFunc("GET /api/providers/{id}", auth.protect(s.getProvider))
	mux.HandleFunc("PUT /api/providers/{id}", auth.protect(s.saveProvider))
	mux.HandleFunc("DELETE /api/providers/{id}", auth.protect(s.deleteProvider))
	mux.HandleFunc("POST /api/providers/validate", auth.protect(s.validateProvider))
	mux.HandleFunc("POST /api/providers/torznab-capabilities", auth.protect(s.inspectTorznabCapabilities))
	mux.HandleFunc("GET /api/adapters", auth.protect(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"items": connectors.Adapters()})
	}))
	mux.HandleFunc("GET /api/secrets", auth.protect(s.listSecrets))
	mux.HandleFunc("PUT /api/secrets/{name}", auth.protect(s.putSecret))
	mux.HandleFunc("DELETE /api/secrets/{name}", auth.protect(s.deleteSecret))
	mux.HandleFunc("GET /api/runs", auth.protect(s.listRuns))
	mux.HandleFunc("POST /api/runs", auth.protect(s.startRun))
	mux.HandleFunc("GET /api/runs/{id}", auth.protect(s.getRun))
	mux.HandleFunc("POST /api/runs/{id}/pause", auth.protect(s.pauseRun))
	mux.HandleFunc("POST /api/runs/{id}/cancel", auth.protect(s.cancelRun))
	mux.HandleFunc("POST /api/runs/{id}/resume", auth.protect(s.resumeRun))
	mux.HandleFunc("POST /api/runs/{id}/discard-preparation", auth.protect(s.discardRunPreparation))
	mux.HandleFunc("GET /api/runs/{id}/events", auth.protect(s.runEvents))
	mux.HandleFunc("GET /api/events", auth.protect(s.events))
	mux.HandleFunc("GET /api/raw", auth.protect(s.listRaw))
	mux.HandleFunc("GET /api/raw/{id}", auth.protect(s.rawDetail))
	mux.HandleFunc("GET /api/raw/{id}/download", auth.protect(s.rawDownload))
	mux.HandleFunc("GET /api/pages/{id}/download", auth.protect(s.pageDownload))
	mux.HandleFunc("GET /api/torrents", auth.protect(s.torrents))
	s.registerAIOSource(mux)
	s.registerActivityRoutes(mux)
	s.registerSharingRoutes(mux)
	s.registerRemoteRoutes(mux)
	s.registerSecurityRoutes(mux)
	s.registerHistoryRoutes(mux)
	s.registerSystemHealthRoutes(mux)
	s.registerStorageRoutes(mux)
	s.registerCollectionSettingsRoutes(mux)
	s.registerRuntimeSettingsRoutes(mux)
	s.registerNetworkRoutes(mux)
	s.registerVirusTotalRoutes(mux)
	s.registerNotificationRoutes(mux)
	s.registerTrustedUsers(mux)
	mux.HandleFunc("/api/", auth.protect(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "API route not found")
	}))
	mux.Handle("/", staticFrontend(options.Frontend, auth.origin, options.Version))
	return &apiHandler{
		Handler: securityHeaders(recoverRequests(s.databaseMaintenanceGate(compressResponses(mux)))),
		srv:     s,
	}, nil
}

type apiHandler struct {
	http.Handler
	srv *server
}

// Shutdown cancels and drains tracked asynchronous HTTP background tasks
// (such as an in-flight database restore) before the database pools close.
func (h *apiHandler) Shutdown(ctx context.Context) error {
	h.srv.bundles.clearAll()
	backupErr := h.srv.backup.shutdown(ctx)
	vtErr := h.srv.virustotal.Shutdown(ctx)
	return errors.Join(backupErr, vtErr)
}

func recoverRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if value := recover(); value != nil {
				if value == http.ErrAbortHandler {
					panic(value)
				}
				slog.Error("Administration handler panic", "panic_type", fmt.Sprintf("%T", value))
				writeError(w, http.StatusInternalServerError, "Internal service error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}
