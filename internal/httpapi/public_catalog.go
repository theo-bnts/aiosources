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
		if err := validTorrentSearch(opts, selection); err != nil {
			return nil, err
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
		if !decodeAdmittedJSON(w, r, &payload, 16384) {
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
			ticket, e := s.newVisitorTicket(r, visitor, ticketFeature)
			if e != nil {
				clear(result.ArchiveEntries)
				result.ArchiveEntries = nil
				return nil, e
			}
			s.evaluateArchiveDownloadScan(outbound.WithActor(r.Context(), actor), actor, &result)
			bundleID, e := s.storeArchiveBundle(visitorArchiveOwner(ticket), &result, visitor.Services[result.Service], true, expires)
			if e != nil {
				return nil, e
			}
			if e = s.sealVisitorDownload(ticket, &result, "", bundleID, expires); e != nil {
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
			ticket, e := s.newVisitorTicket(r, visitor, ticketFeature)
			if e != nil {
				return nil, e
			}
			s.evaluateDownloadScan(outbound.WithActor(r.Context(), actor), actor, &result)
			if e = s.sealVisitorDownload(ticket, &result, result.URL, "", expires); e != nil {
				return nil, e
			}
		}
		return result, err
	}))
}

const publicCatalogFilePurpose = "public-catalog-file-v1"

type publicCatalogFileTicket struct {
	visitorTicket
	Service    string `json:"service"`
	URL        string `json:"url,omitempty"`
	BundleID   string `json:"bundle_id,omitempty"`
	Filename   string `json:"filename,omitempty"`
	Size       int64  `json:"size,omitempty"`
	MediaType  string `json:"media_type,omitempty"`
	ReleaseKey string `json:"release_key,omitempty"`
	ScanID     string `json:"scan_id,omitempty"`
	ScanOwner  string `json:"scan_owner,omitempty"`
	Expires    int64  `json:"expires"`
}

// sealVisitorDownload replaces the host link of a prepared download with a
// ticket for this visitor.
func (s *server) sealVisitorDownload(visitor visitorTicket, result *model.CatalogDownload, link, bundleID string, expires int64) (err error) {
	result.URL, result.URLValidSeconds, err = s.sealDownloadTicket(publicCatalogFilePurpose, "/api/public/catalog-downloads/", expires, publicCatalogFileTicket{
		visitorTicket: visitor,
		Service:       result.Service,
		URL:           link,
		BundleID:      bundleID,
		Filename:      result.Filename,
		Size:          result.Size,
		MediaType:     result.MediaType,
		ReleaseKey:    result.ReleaseKey,
		Expires:       expires,
	})
	return err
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
	if !s.openDownloadTicket(publicCatalogFilePurpose, r.PathValue("token"), &ticket) {
		respondError(w, model.ErrNotFound)
		return
	}
	if !s.validVisitorAudience(ticket.visitorTicket) || !model.IsDebridService(ticket.Service) || !validCatalogFileTicket(ticket.URL, ticket.BundleID, ticket.Expires, now) {
		respondError(w, model.ErrNotFound)
		return
	}
	release, ok := s.enterConnection(w, r, ticket.Trusted != nil)
	if !ok {
		return
	}
	defer release()
	authorize := func(ctx context.Context) error {
		_, err := s.authorizeVisitorTicket(r.WithContext(ctx), ticket.visitorTicket)
		return err
	}
	if err := authorize(r.Context()); err != nil {
		respondError(w, err)
		return
	}
	r = r.WithContext(outbound.WithActor(r.Context(), grantNetworkActor(ticket.Trusted)))
	if ticket.BundleID != "" {
		s.deliverCatalogArchive(w, r, ticket.downloadTicket(), visitorArchiveOwner(ticket.visitorTicket), authorize)
		return
	}
	s.deliverCatalogFile(w, r, ticket.downloadTicket(), authorize)
}
