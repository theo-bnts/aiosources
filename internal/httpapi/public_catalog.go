package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/aiosources"
	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/release"
	"github.com/theo-bnts/aiosources/internal/store"
)

type publicCatalogAction func(http.ResponseWriter, *http.Request, *aiosources.PublicInstallation) (any, error)

func optionalBearerCredential(r *http.Request) (string, bool, bool) {
	values := r.Header.Values("Authorization")
	if len(values) == 0 {
		return "", false, true
	}
	if len(values) != 1 || !strings.HasPrefix(values[0], "Bearer ") {
		return "", true, false
	}
	return strings.TrimPrefix(values[0], "Bearer "), true, true
}

func publicCatalogDisabledMessage(feature string) string {
	if feature == "trending" {
		return "Public Trending is disabled"
	}
	return "Public Search is disabled"
}

func publicCatalogCredentialMessage(feature string) string {
	if feature == "trending" {
		return "Enter your debrid service keys to use Trending."
	}
	return "Enter your debrid service keys to use Search."
}

func (s *server) publicCatalogHandler(feature string, budget time.Duration, action publicCatalogAction) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.publicOriginAllowed() {
			writeError(w, http.StatusNotFound, publicCatalogDisabledMessage(feature))
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !s.hasPublicOrigin(r) {
			writeError(w, http.StatusForbidden, "Request origin is not allowed")
			return
		}
		ctx, cancel := context.WithTimeout(outbound.WithActor(r.Context(), model.NetworkActor{Role: model.NetworkAudiencePublic}), budget)
		defer cancel()
		r = r.WithContext(ctx)
		release, ok := s.public.enter(w, r, publicAddon)
		if !ok {
			return
		}
		defer release()
		access, err := s.options.Store.PublicAccess(ctx)
		if err != nil {
			respondError(w, err)
			return
		}
		if !access.Enabled || !access.Allows(feature) {
			writeError(w, http.StatusNotFound, publicCatalogDisabledMessage(feature))
			return
		}
		token, present, valid := optionalBearerCredential(r)
		var visitor *aiosources.PublicInstallation
		if !present && access.UseInstanceDebrid {
			visitor, err = s.options.AIOSources.Access.PublicInstanceCatalog(ctx, s.auth.origin, feature)
		} else {
			if !present || !valid {
				writeError(w, http.StatusUnauthorized, publicCatalogCredentialMessage(feature))
				return
			}
			visitor, err = s.options.AIOSources.Access.OpenPublicInstallation(ctx, s.auth.origin, token)
		}
		if err != nil {
			if errors.Is(err, outbound.ErrAuth) {
				writeError(w, http.StatusUnauthorized, "Your saved service configuration is no longer available. Enter your keys again.")
			} else {
				respondError(w, err)
			}
			return
		}
		defer clear(visitor.Services)
		defer clear(visitor.Announces)
		result, actionErr := action(w, r, visitor)
		if result == nil && actionErr == nil {
			return
		}
		// A slow provider response cannot outlive the permission that authorized
		// this page.
		latest, err := s.options.Store.PublicAccess(ctx)
		if err != nil {
			respondError(w, err)
			return
		}
		if !latest.Enabled || !latest.Allows(feature) {
			writeError(w, http.StatusNotFound, publicCatalogDisabledMessage(feature))
			return
		}
		if latest.Generation != visitor.Generation {
			writeError(w, http.StatusUnauthorized, "Your saved service configuration is no longer available. Enter your keys again.")
			return
		}
		writeVisitorCatalogResult(w, result, actionErr)
	}
}

func writeVisitorCatalogResult(w http.ResponseWriter, result any, err error) {
	if err != nil && !errors.Is(err, debrid.ErrPending) {
		respondError(w, err)
		return
	}
	status := http.StatusOK
	if errors.Is(err, debrid.ErrPending) {
		status = http.StatusAccepted
		w.Header().Set("Retry-After", "15")
	}
	writeJSON(w, status, result)
}

func (s *server) registerPublicCatalogRoutes(mux *http.ServeMux) {
	s.registerVisitorCatalogRoutes(mux, "/api/public", s.publicCatalogHandler)
	mux.HandleFunc("GET /api/public/catalog-downloads/{token}", s.publicCatalogFile)
}

func (s *server) registerVisitorCatalogRoutes(mux *http.ServeMux, prefix string, handler func(string, time.Duration, publicCatalogAction) http.HandlerFunc) {
	mux.HandleFunc("GET "+prefix+"/catalog/torrents", handler("search", 20*time.Second, func(w http.ResponseWriter, r *http.Request, visitor *aiosources.PublicInstallation) (any, error) {
		opts, selection, filters, ok := catalogReleaseInput(w, r)
		if !ok {
			return nil, nil
		}
		if len([]rune(release.Normalize(opts.Query))) < 2 || selection.Season != nil || selection.Episode != nil || selection.File != "" {
			return nil, model.ErrInvalid
		}
		result, err := s.options.AIOSources.Catalog.CatalogTorrents(r.Context(), opts, filters, visitor)
		if err == nil {
			s.annotateReleaseArchiveSupport(r.Context(), visitorNetworkActor(visitor), result.Items)
		}
		return result, err
	}))
	mux.HandleFunc("GET "+prefix+"/catalog/search", handler("search", 10*time.Second, func(w http.ResponseWriter, r *http.Request, visitor *aiosources.PublicInstallation) (any, error) {
		opts, filters, ok := catalogSearchInput(w, r)
		if !ok {
			return nil, nil
		}
		return s.options.AIOSources.Catalog.PublicCatalogSearch(r.Context(), visitor, opts, filters)
	}))
	mux.HandleFunc("GET "+prefix+"/catalog/trending", handler("trending", 30*time.Second, func(w http.ResponseWriter, r *http.Request, visitor *aiosources.PublicInstallation) (any, error) {
		opts, ok := catalogTrendingInput(w, r)
		if !ok {
			return nil, nil
		}
		return s.options.AIOSources.Catalog.PublicCatalogTrending(r.Context(), visitor, opts)
	}))
	mux.HandleFunc("GET "+prefix+"/catalog/{id}", handler("browse", 10*time.Second, func(w http.ResponseWriter, r *http.Request, visitor *aiosources.PublicInstallation) (any, error) {
		id, ok := catalogID(w, r)
		if !ok {
			return nil, nil
		}
		if len(r.URL.Query().Get("q")) > 500 {
			return nil, model.ErrInvalid
		}
		return s.options.AIOSources.Catalog.PublicCatalogTitle(r.Context(), visitor, id, catalogLanguage(r), release.Normalize(r.URL.Query().Get("q")))
	}))
	mux.HandleFunc("GET "+prefix+"/catalog/{id}/releases", handler("browse", 20*time.Second, func(w http.ResponseWriter, r *http.Request, visitor *aiosources.PublicInstallation) (any, error) {
		id, ok := catalogID(w, r)
		if !ok {
			return nil, nil
		}
		opts, selection, filters, ok := catalogReleaseInput(w, r)
		if !ok {
			return nil, nil
		}
		result, err := s.options.AIOSources.Catalog.PublicCatalogReleases(r.Context(), visitor, id, selection, opts, filters)
		if err == nil {
			s.annotateReleaseArchiveSupport(r.Context(), visitorNetworkActor(visitor), result.Items)
		}
		return result, err
	}))
	mux.HandleFunc("POST "+prefix+"/catalog/{id}/availability", handler("browse", 35*time.Second, func(w http.ResponseWriter, r *http.Request, visitor *aiosources.PublicInstallation) (any, error) {
		id, ok := catalogID(w, r)
		if !ok {
			return nil, nil
		}
		if id == 0 {
			if visitor.Trusted != nil {
				if !currentTrustedSession(r).User.Allows("search") {
					writeError(w, http.StatusForbidden, "This feature is not enabled for your account")
					return nil, nil
				}
			} else {
				access, err := s.options.Store.PublicAccess(r.Context())
				if err != nil {
					return nil, err
				}
				if !access.Enabled || !access.SearchEnabled {
					writeError(w, http.StatusNotFound, publicCatalogDisabledMessage("search"))
					return nil, nil
				}
			}
		}
		s.streamCatalogAvailability(w, r, id, visitor)
		return nil, nil
	}))
	mux.HandleFunc("POST "+prefix+"/catalog/{id}/download", handler("browse", 65*time.Second, func(w http.ResponseWriter, r *http.Request, visitor *aiosources.PublicInstallation) (any, error) {
		id, ok := catalogID(w, r)
		if !ok {
			return nil, nil
		}
		ticketFeature := "browse"
		if id == 0 {
			ticketFeature = "search"
			if visitor.Trusted != nil {
				if !currentTrustedSession(r).User.Allows("search") {
					writeError(w, http.StatusForbidden, "This feature is not enabled for your account")
					return nil, nil
				}
			} else {
				access, err := s.options.Store.PublicAccess(r.Context())
				if err != nil {
					return nil, err
				}
				if !access.Enabled || !access.SearchEnabled {
					writeError(w, http.StatusNotFound, publicCatalogDisabledMessage("search"))
					return nil, nil
				}
			}
		}
		var payload struct {
			model.CatalogDownloadInput
			AllFiles *bool `json:"all_files,omitempty"`
		}
		if !decodeJSONWithLimit(w, r, &payload, 16384) {
			return nil, nil
		}
		input := payload.CatalogDownloadInput
		if payload.AllFiles != nil {
			if *payload.AllFiles {
				input.AllFiles = true
			} else if input.PreparationID != "" && input.File == "" {
				input.ResetSelection = true
			}
		}
		if input.AllFiles && input.File != "" {
			return nil, model.ErrInvalid
		}
		actor := visitorNetworkActor(visitor)
		if input.AllFiles {
			targetService := input.Service
			if targetService == "" && input.PreparationID != "" {
				if resolved, ok := s.options.AIOSources.Catalog.PublicCatalogPreparationService(visitor, input.PreparationID); ok {
					targetService = resolved
				}
			}
			if model.IsDebridService(targetService) && !s.archiveServiceRelayAllowed(r.Context(), actor, targetService) {
				writeArchiveDirectConflict(w, actor)
				return nil, nil
			}
		}
		result, err := s.options.AIOSources.Catalog.PublicCatalogDownload(r.Context(), visitor, id, input)
		if err != nil && !errors.Is(err, debrid.ErrPending) {
			clear(result.ArchiveEntries)
			result.ArchiveEntries = nil
			return nil, err
		}
		if errors.Is(err, debrid.ErrPending) && len(result.Files) > 1 {
			result.ArchiveAvailable, result.ArchiveReason = s.archiveSupport(r.Context(), actor, result.Service, len(result.Files))
		}
		if len(result.ArchiveEntries) > 0 {
			if !model.IsDebridService(result.Service) {
				clear(result.ArchiveEntries)
				result.ArchiveEntries = nil
				return nil, outbound.ErrInvalidResponse
			}
			if s.downloadDeliveryMode(r.Context(), actor, result.Service) == "direct" {
				clear(result.ArchiveEntries)
				result.ArchiveEntries = nil
				writeArchiveDirectConflict(w, actor)
				return nil, nil
			}
			expires, e := s.downloadTicketExpiry(r.Context())
			if e != nil {
				clear(result.ArchiveEntries)
				result.ArchiveEntries = nil
				return nil, e
			}
			audience := s.auth.origin
			sessionID := ""
			if visitor.Trusted != nil {
				ts, ok := r.Context().Value(trustedSessionKey{}).(trustedSession)
				if !ok || ts.ID == "" {
					clear(result.ArchiveEntries)
					result.ArchiveEntries = nil
					return nil, outbound.ErrAuth
				}
				audience = s.trustedSearchAudience()
				sessionID = ts.ID
			}
			s.evaluateArchiveDownloadScan(outbound.WithActor(r.Context(), actor), actor, &result)
			owner := visitorArchiveOwner(visitor.Trusted, sessionID, audience, visitor.Generation)
			bundleID, e := s.storeArchiveBundle(owner, &result, visitor.Services[result.Service], true, expires)
			if e != nil {
				return nil, e
			}
			result.URL, result.URLValidSeconds, e = s.sealDownloadTicket("public-catalog-file-v1", "/api/public/catalog-downloads/", expires, publicCatalogFileTicket{
				Trusted:    visitor.Trusted,
				Session:    sessionID,
				Feature:    ticketFeature,
				Service:    result.Service,
				BundleID:   bundleID,
				Filename:   result.Filename,
				Size:       result.Size,
				MediaType:  result.MediaType,
				ReleaseKey: result.ReleaseKey,
				Audience:   audience,
				Generation: visitor.Generation,
				Expires:    expires,
			})
			if e != nil {
				return nil, e
			}
			return result, err
		}
		if result.URL != "" {
			if !validCatalogFileURL(result.URL) {
				return nil, outbound.ErrInvalidResponse
			}
			expires, e := s.downloadTicketExpiry(r.Context())
			if e != nil {
				return nil, e
			}
			audience := s.auth.origin
			sessionID := ""
			if visitor.Trusted != nil {
				ts, ok := r.Context().Value(trustedSessionKey{}).(trustedSession)
				if !ok || ts.ID == "" {
					return nil, outbound.ErrAuth
				}
				audience = s.trustedSearchAudience()
				sessionID = ts.ID
			}
			s.evaluateDownloadScan(outbound.WithActor(r.Context(), actor), actor, &result)
			result.URL, result.URLValidSeconds, e = s.sealDownloadTicket("public-catalog-file-v1", "/api/public/catalog-downloads/", expires, publicCatalogFileTicket{
				Trusted:    visitor.Trusted,
				Session:    sessionID,
				Feature:    ticketFeature,
				Service:    result.Service,
				URL:        result.URL,
				Filename:   result.Filename,
				Size:       result.Size,
				MediaType:  result.MediaType,
				ReleaseKey: result.ReleaseKey,
				Audience:   audience,
				Generation: visitor.Generation,
				Expires:    expires,
			})
			if e != nil {
				return nil, e
			}
		}
		return result, err
	}))
}

type publicCatalogFileTicket struct {
	Trusted    *model.TrustedGrant `json:"trusted,omitempty"`
	Session    string              `json:"session,omitempty"`
	Feature    string              `json:"feature,omitempty"`
	Service    string              `json:"service"`
	URL        string              `json:"url,omitempty"`
	BundleID   string              `json:"bundle_id,omitempty"`
	Filename   string              `json:"filename,omitempty"`
	Size       int64               `json:"size,omitempty"`
	MediaType  string              `json:"media_type,omitempty"`
	ReleaseKey string              `json:"release_key,omitempty"`
	ScanID     string              `json:"scan_id,omitempty"`
	ScanOwner  string              `json:"scan_owner,omitempty"`
	Audience   string              `json:"audience"`
	Generation int64               `json:"generation"`
	Expires    int64               `json:"expires"`
}

func (ticket publicCatalogFileTicket) downloadTicket() catalogFileTicket {
	return catalogFileTicket{
		Service:    ticket.Service,
		URL:        ticket.URL,
		BundleID:   ticket.BundleID,
		Filename:   ticket.Filename,
		Size:       ticket.Size,
		MediaType:  ticket.MediaType,
		ReleaseKey: ticket.ReleaseKey,
		ScanID:     ticket.ScanID,
		ScanOwner:  ticket.ScanOwner,
		Expires:    ticket.Expires,
	}
}

func (s *server) publicCatalogFile(w http.ResponseWriter, r *http.Request) {
	var ticket publicCatalogFileTicket
	now := time.Now().Unix()
	if !s.openDownloadTicket("public-catalog-file-v1", r.PathValue("token"), &ticket) {
		respondError(w, model.ErrNotFound)
		return
	}
	expectedAudience := s.auth.origin
	if ticket.Trusted != nil {
		expectedAudience = s.trustedSearchAudience()
	}
	if expectedAudience == "" || ticket.Audience != expectedAudience || !model.IsDebridService(ticket.Service) || !validCatalogFileTicket(ticket.URL, ticket.BundleID, ticket.Expires, now) {
		respondError(w, model.ErrNotFound)
		return
	}
	release, ok := s.enterConnection(w, r, ticket.Trusted != nil)
	if !ok {
		return
	}
	defer release()
	feature := ticket.Feature
	if feature == "" {
		feature = "search"
	}
	authorize := func(ctx context.Context) error {
		if ticket.Trusted != nil {
			if ticket.Session == "" {
				return model.ErrNotFound
			}
			ts, err := s.auth.lookupTrusted(r.WithContext(ctx))
			if errors.Is(err, store.ErrAuthentication) {
				return model.ErrNotFound
			}
			if err != nil {
				return err
			}
			if ts.ID != ticket.Session || ts.User.ID != ticket.Trusted.UserID || ts.User.Generation != ticket.Trusted.Generation || !ts.User.Allows(feature) {
				return model.ErrNotFound
			}
			return nil
		}
		if !s.publicOriginAllowed() {
			return model.ErrNotFound
		}
		access, e := s.options.Store.PublicAccess(ctx)
		if e != nil {
			return e
		}
		if !access.Enabled || !access.Allows(feature) || access.Generation != ticket.Generation {
			return model.ErrNotFound
		}
		return nil
	}
	if err := authorize(r.Context()); err != nil {
		respondError(w, err)
		return
	}
	actor := model.NetworkActor{Role: model.NetworkAudiencePublic}
	if ticket.Trusted != nil {
		actor = model.NetworkActor{Role: model.NetworkAudienceTrusted, UserID: ticket.Trusted.UserID}
	}
	r = r.WithContext(outbound.WithActor(r.Context(), actor))
	if ticket.BundleID != "" {
		owner := visitorArchiveOwner(ticket.Trusted, ticket.Session, ticket.Audience, ticket.Generation)
		s.deliverCatalogArchive(w, r, ticket.downloadTicket(), owner, authorize)
		return
	}
	s.deliverCatalogFile(w, r, ticket.downloadTicket(), authorize)
}
