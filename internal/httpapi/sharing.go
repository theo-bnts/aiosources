package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store"
)

func (s *server) registerSharingRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/shares", s.auth.protect(s.listShares))
	mux.HandleFunc("POST /api/shares", s.auth.protect(s.createShare))
	mux.HandleFunc("PUT /api/shares/{id}", s.auth.protect(s.updateShare))
	mux.HandleFunc("POST /api/shares/{id}/rotate", s.auth.protect(s.rotateShare))
	mux.HandleFunc("DELETE /api/shares/{id}", s.auth.protect(s.deleteShare))
	// Own every method at this exact path. Never route a sharing credential to
	// administrator authentication or permit write methods on the public feed.
	mux.HandleFunc("/api/catalogs/{id}", s.catalogFeed)
	mux.HandleFunc("GET /api/torznab/endpoints", s.auth.protect(s.listShares))
	mux.HandleFunc("POST /api/torznab/endpoints", s.auth.protect(s.createShare))
	mux.HandleFunc("PUT /api/torznab/endpoints/{id}", s.auth.protect(s.updateShare))
	mux.HandleFunc("POST /api/torznab/endpoints/{id}/rotate", s.auth.protect(s.rotateShare))
	mux.HandleFunc("DELETE /api/torznab/endpoints/{id}", s.auth.protect(s.deleteShare))
	mux.HandleFunc("GET /api/stremio/connections", s.auth.protect(s.listShares))
	mux.HandleFunc("POST /api/stremio/connections", s.auth.protect(s.createShare))
	mux.HandleFunc("PUT /api/stremio/connections/{id}", s.auth.protect(s.updateShare))
	mux.HandleFunc("POST /api/stremio/connections/{id}/rotate", s.auth.protect(s.rotateShare))
	mux.HandleFunc("DELETE /api/stremio/connections/{id}", s.auth.protect(s.deleteShare))
	mux.HandleFunc("/torznab/{id}/api", s.torznabFeed)
}

func shareRequestFormat(r *http.Request) string {
	if strings.HasPrefix(r.URL.Path, "/api/stremio/connections") {
		return "stremio"
	}
	if strings.HasPrefix(r.URL.Path, "/api/torznab/") {
		return "torznab"
	}
	return "catalog"
}

func (s *server) shareRequestAllowed(w http.ResponseWriter, r *http.Request) bool {
	item, err := s.options.Store.Sharing.Share(r.Context(), r.PathValue("id"))
	if err != nil {
		respondError(w, err)
		return false
	}
	if item.Format != shareRequestFormat(r) {
		respondError(w, model.ErrNotFound)
		return false
	}
	return true
}

func (s *server) sharingPublicURL() string {
	origin := s.connectionOrigin()
	if !strings.HasPrefix(origin, "https://") {
		return ""
	}
	return origin
}

func (s *server) requireCatalogHTTPS(w http.ResponseWriter) bool {
	if s.sharingPublicURL() == "" {
		writeError(w, http.StatusUnprocessableEntity, "The administrator must configure an HTTPS public address for catalog sharing")
		return false
	}
	return true
}

// Private app connections follow the explicitly configured origin, including
// HTTP on a trusted internal network. Never infer it from forwarded headers.
func (s *server) connectionOrigin() string {
	return configuredOrigin(s.options.PublicURL)
}

func (s *server) shareURL(share *model.Share) {
	if share.Format == "stremio" {
		share.URL = s.connectionOrigin() + "/stremio/s1." + url.PathEscape(share.ID)
		return
	}
	if share.Format == "torznab" {
		if origin := s.connectionOrigin(); origin != "" {
			share.URL = origin + "/torznab/" + url.PathEscape(share.ID) + "/api"
		}
		return
	}
	if origin := s.sharingPublicURL(); origin != "" {
		share.URL = origin + "/api/catalogs/" + url.PathEscape(share.ID)
	}
}

type sharingSource struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (s *server) validSharingSources() ([]sharingSource, map[string]bool, error) {
	providers, err := s.options.Providers.List()
	if err != nil {
		return nil, nil, err
	}
	sources := []sharingSource{}
	valid := make(map[string]bool, len(providers))
	for _, provider := range providers {
		valid[provider.ID] = provider.Valid
		if provider.Valid {
			sources = append(sources, sharingSource{ID: provider.ID, Name: provider.Name})
		}
	}
	return sources, valid, nil
}

func bearerPassword(r *http.Request) (string, bool) {
	authorizations := r.Header.Values("Authorization")
	if len(authorizations) != 1 {
		return "", false
	}
	parts := strings.Fields(authorizations[0])
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return "", false
	}
	return parts[1], true
}

func (s *server) listShares(w http.ResponseWriter, r *http.Request) {
	items, err := s.options.Store.Sharing.SharesByFormat(r.Context(), shareRequestFormat(r))
	if err != nil {
		respondError(w, err)
		return
	}
	sources, _, err := s.validSharingSources()
	if err != nil {
		respondError(w, err)
		return
	}
	for index := range items {
		s.shareURL(&items[index])
	}
	publicURL := s.sharingPublicURL()
	switch shareRequestFormat(r) {
	case "stremio", "torznab":
		publicURL = s.connectionOrigin()
	}
	writeJSON(w, http.StatusOK, struct {
		Items     []model.Share   `json:"items"`
		Fields    []string        `json:"fields"`
		Sources   []sharingSource `json:"sources"`
		PublicURL string          `json:"public_url"`
	}{items, store.CatalogFields(), sources, publicURL})
}

func (s *server) validateShare(w http.ResponseWriter, r *http.Request, input model.ShareInput) bool {
	if err := store.ValidateShare(input); err != nil {
		message := "Select at least one shared data type, provide a name, safe fields when sharing torrents, source permissions, requests per minute between 1 and 3600, and concurrent downloads between 1 and 16"
		if input.Format == "stremio" {
			message = "Provide a name, source permissions, valid playback filters and limits within their allowed ranges (zero means no limit)"
		} else if input.Format == "torznab" {
			message = "Provide a name, source permissions, valid media and cache filters, and limits within their allowed ranges (zero means no limit)"
		}
		writeError(w, http.StatusUnprocessableEntity, message)
		return false
	}
	if input.Format == "catalog" && input.Enabled && !s.requireCatalogHTTPS(w) {
		return false
	}
	if input.Format == "torznab" && input.Enabled && s.connectionOrigin() == "" {
		writeError(w, http.StatusUnprocessableEntity, "Configure PUBLIC_URL with the HTTP or HTTPS origin used by your clients")
		return false
	}
	if input.Scope == "all" {
		return true
	}
	_, valid, err := s.validSharingSources()
	if err != nil {
		respondError(w, err)
		return false
	}
	for _, id := range input.SourceIDs {
		if !valid[id] {
			// A removed/broken definition must never prevent the owner from
			// disabling its unchanged grant. New or enabled selections still
			// require current valid definitions.
			if !input.Enabled && r.PathValue("id") != "" {
				current, err := s.options.Store.Sharing.Share(r.Context(), r.PathValue("id"))
				if err != nil {
					respondError(w, err)
					return false
				}
				if current.Scope == input.Scope && slices.Equal(current.SourceIDs, input.SourceIDs) {
					return true
				}
			}
			writeError(w, http.StatusUnprocessableEntity, "Every selected source must be an existing valid provider")
			return false
		}
	}
	return true
}

func (s *server) createShare(w http.ResponseWriter, r *http.Request) {
	var input model.ShareInput
	if !s.decodeShare(w, r, &input) || !s.validateShare(w, r, input) {
		return
	}
	result, err := s.options.Store.Sharing.CreateShare(r.Context(), input)
	if err != nil {
		respondError(w, err)
		return
	}
	s.options.AIOSources.WakeCatalogSeed()
	s.notify("shares", result.Share.ID)
	s.shareURL(&result.Share)
	writeJSON(w, http.StatusCreated, result)
}

func (s *server) updateShare(w http.ResponseWriter, r *http.Request) {
	var input model.ShareInput
	if !s.shareRequestAllowed(w, r) || !s.decodeShare(w, r, &input) || !s.validateShare(w, r, input) {
		return
	}
	if input.RequestsPerMinute == nil || input.MaxConcurrentDownloads == nil {
		writeError(w, http.StatusUnprocessableEntity, "Provide requests_per_minute and max_concurrent_downloads when updating a share")
		return
	}
	result, err := s.options.Store.Sharing.UpdateShare(r.Context(), r.PathValue("id"), input)
	if err != nil {
		respondError(w, err)
		return
	}
	s.options.AIOSources.WakeCatalogSeed()
	s.notify("shares", result.ID)
	s.shareURL(&result)
	writeJSON(w, http.StatusOK, result)
}

func (s *server) rotateShare(w http.ResponseWriter, r *http.Request) {
	if !s.shareRequestAllowed(w, r) {
		return
	}
	revision, ok := decodeRevision(w, r)
	if !ok {
		return
	}
	result, err := s.options.Store.Sharing.RotateShare(r.Context(), r.PathValue("id"), revision)
	if err != nil {
		respondError(w, err)
		return
	}
	s.notify("shares", result.Share.ID)
	s.shareURL(&result.Share)
	writeJSON(w, http.StatusOK, result)
}

func (s *server) deleteShare(w http.ResponseWriter, r *http.Request) {
	if !s.shareRequestAllowed(w, r) {
		return
	}
	revision, ok := decodeRevision(w, r)
	if !ok {
		return
	}
	if err := s.options.Store.Sharing.DeleteShare(r.Context(), r.PathValue("id"), revision); err != nil {
		respondError(w, err)
		return
	}
	s.notify("shares", r.PathValue("id"))
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) decodeShare(w http.ResponseWriter, r *http.Request, input *model.ShareInput) bool {
	if !decodeJSON(w, r, input) {
		return false
	}
	format := shareRequestFormat(r)
	if input.Format != "" && input.Format != format {
		respondError(w, model.ErrInvalid)
		return false
	}
	input.Format = format
	if format == "torznab" || format == "stremio" {
		input.Fields = store.CatalogFields()
	}
	return true
}

func (s *server) prepareCatalogFeedRequest(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Vary", "Authorization, "+model.CatalogEntitiesHeader+", "+model.CatalogDetailsHeader+", "+model.CatalogAvailabilityServicesHeader+", "+model.CatalogProtocolHeader)
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, http.StatusMethodNotAllowed, "Shared catalogs are read-only")
		return false
	}
	// Only the configured HTTPS origin establishes the reverse-proxy boundary.
	if s.sharingPublicURL() == "" {
		writeError(w, http.StatusServiceUnavailable, "HTTPS catalog sharing is not configured")
		return false
	}
	return true
}

func (s *server) catalogFeedContext(w http.ResponseWriter, r *http.Request, unavailableMessage string) (context.Context, context.CancelFunc, *http.ResponseController, bool) {
	budget, err := s.options.Store.Runtime.ConnectionTimeout(r.Context(), "catalog")
	if err != nil {
		respondError(w, err)
		return nil, nil, nil, false
	}
	controller := http.NewResponseController(w)
	ctx, cancel, err := withDeliveryDeadline(r.Context(), controller, time.Now().Add(budget))
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, unavailableMessage)
		return nil, nil, nil, false
	}
	return ctx, cancel, controller, true
}

// Use the original request after the work deadline. Keep failure reporting
// bounded even when the database itself caused the timeout.
func (s *server) recordFeedFailure(r *http.Request, kind string, started time.Time, status int) {
	ctx, cancel := context.WithTimeout(r.Context(), 100*time.Millisecond)
	defer cancel()
	data := map[string]any{"duration_ms": time.Since(started).Milliseconds()}
	if status != 0 {
		data["status_code"] = status
	}
	_ = s.options.Store.Activity.RecordActivity(ctx, "warn", kind, "", "", "", data)
}

func writeCatalogFeedJSON(w http.ResponseWriter, controller *http.ResponseController, head bool, payload any, encodeErrorMessage string, validate func() bool) {
	var body []byte
	if !head {
		var err error
		body, err = json.Marshal(payload)
		if err != nil {
			writeError(w, http.StatusInternalServerError, encodeErrorMessage)
			return
		}
	}
	if validate != nil && !validate() {
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if !head {
		if _, err := w.Write(body); err != nil {
			return
		}
	}
	// net/http can buffer a small response until ServeHTTP returns. Flush before
	// releasing admission so even buffered delivery is inside the lease.
	_ = controller.Flush()
}

func (s *server) catalogFeed(w http.ResponseWriter, r *http.Request) {
	if !s.prepareCatalogFeedRequest(w, r) {
		return
	}
	password, ok := bearerPassword(r)
	if !ok {
		catalogFeedError(w, store.ErrCatalogAuthentication)
		return
	}
	ctx, cancel, controller, ok := s.catalogFeedContext(w, r, "Catalogue delivery is unavailable")
	if !ok {
		return
	}
	defer cancel()
	request, ok := catalogPageInput(w, r)
	if !ok {
		return
	}

	download, err := s.options.Store.BeginCatalogDownload(ctx, r.PathValue("id"), password)
	if err != nil {
		catalogFeedError(w, err)
		return
	}
	stopRelease := context.AfterFunc(r.Context(), func() { _ = download.Close() })
	defer func() {
		stopRelease()
		_ = download.Close()
	}()
	result, err := download.Page(ctx, request)
	if err != nil {
		catalogFeedError(w, err)
		return
	}
	writeCatalogFeedJSON(w, controller, request.Head, result, "Could not encode the catalogue response", func() bool {
		if err := download.Validate(ctx); err != nil {
			catalogFeedError(w, err)
			return false
		}
		return true
	})
}

func catalogFeedError(w http.ResponseWriter, err error) {
	var quota *store.CatalogQuotaError
	switch {
	case errors.Is(err, store.ErrCatalogAuthentication):
		w.Header().Set("WWW-Authenticate", `Bearer realm="catalogue"`)
		writeError(w, http.StatusUnauthorized, "A valid sharing password is required")
	case errors.Is(err, store.ErrCatalogSelection):
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Code: model.CatalogSelectionMismatchCode, Message: "No requested data matches this catalog share"})
	case errors.As(err, &quota):
		w.Header().Set("Retry-After", strconv.Itoa(quota.RetryAfter))
		writeError(w, http.StatusTooManyRequests, quota.Error())
	case errors.Is(err, store.ErrCatalogCursor):
		writeError(w, http.StatusBadRequest, "Invalid or outdated catalogue continuation; restart the download")
	case errors.Is(err, store.ErrCatalogExpired):
		writeJSON(w, http.StatusGone, errorResponse{Code: model.CatalogSnapshotExpiredCode, Message: "Catalog snapshot expired; restart the download"})
	case errors.Is(err, store.ErrCatalogPreparing):
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusServiceUnavailable, "Catalogue snapshot is still being prepared; retry shortly")
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		if errors.Is(err, context.DeadlineExceeded) {
			slog.Warn("Shared catalog request timed out")
		}
		writeError(w, http.StatusServiceUnavailable, "Catalogue delivery timed out or was interrupted")
		_ = http.NewResponseController(w).Flush()
	default:
		respondError(w, err)
	}
}

func catalogPageInput(w http.ResponseWriter, r *http.Request) (store.CatalogPageRequest, bool) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid catalogue query")
		return store.CatalogPageRequest{}, false
	}
	for key, values := range query {
		if len(values) != 1 || (key != "limit" && key != "cursor" && key != "checkpoint") {
			writeError(w, http.StatusBadRequest, "Only limit, cursor, or checkpoint catalogue parameters are allowed")
			return store.CatalogPageRequest{}, false
		}
	}
	if query.Has("cursor") && query.Has("checkpoint") {
		writeError(w, http.StatusBadRequest, "Use either cursor or checkpoint, never both")
		return store.CatalogPageRequest{}, false
	}
	requestedEntities, validEntities := model.ParseCatalogEntities(r.Header.Get(model.CatalogEntitiesHeader))
	requestedDetails, validDetails := model.ParseCatalogDetails(r.Header.Get(model.CatalogDetailsHeader))
	requestedServices, validServices := model.ParseCatalogAvailabilityServices(r.Header.Get(model.CatalogAvailabilityServicesHeader))
	if !validEntities || !validDetails || !validServices ||
		len(r.Header.Values(model.CatalogEntitiesHeader)) > 1 ||
		len(r.Header.Values(model.CatalogDetailsHeader)) > 1 ||
		len(r.Header.Values(model.CatalogAvailabilityServicesHeader)) > 1 {
		writeError(w, http.StatusBadRequest, "Invalid catalog data selection")
		return store.CatalogPageRequest{}, false
	}
	requestedEntities.Identifiers, requestedEntities.Languages = requestedDetails.Identifiers, requestedDetails.Languages
	requestedEntities.Technical, requestedEntities.Files = requestedDetails.Technical, requestedDetails.Files
	requestedEntities.AvailabilityServices = requestedServices
	if !requestedEntities.Valid() {
		writeError(w, http.StatusBadRequest, "Invalid catalog data selection")
		return store.CatalogPageRequest{}, false
	}
	// Receivers older than this header, or an unreadable value, get protocol 0.
	protocol, _ := strconv.Atoi(r.Header.Get(model.CatalogProtocolHeader))
	request := store.CatalogPageRequest{Entities: requestedEntities, Protocol: protocol, Cursor: query.Get("cursor"), Checkpoint: query.Get("checkpoint"), Head: r.Method == http.MethodHead}
	if query.Has("limit") {
		request.Limit, err = strconv.Atoi(query.Get("limit"))
		if err != nil || request.Limit < 1 || request.Limit > 1000 {
			writeError(w, http.StatusBadRequest, "Limit must be between 1 and 1000")
			return store.CatalogPageRequest{}, false
		}
	}
	return request, true
}
