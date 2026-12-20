// Package httpapi serves the authenticated administration API and static panel.
package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"

	"github.com/theo-bnts/aiosources/internal/aiosource"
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
	s.registerSessionRoutes(mux)
	s.registerProviderRoutes(mux)
	s.registerSourceStatisticsRoutes(mux)
	s.registerSecretRoutes(mux)
	s.registerRunRoutes(mux)
	s.registerRawRoutes(mux)
	s.registerAIOSourceRoutes(mux)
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
	s.registerTrustedUsersRoutes(mux)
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
