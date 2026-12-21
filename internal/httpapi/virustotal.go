package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/store"
	"github.com/theo-bnts/aiosources/internal/virustotal"
)

const publicScanReadPurpose = "public-virustotal-scan-v1"

type publicScanReadTicket struct {
	ScanID     string              `json:"scan_id"`
	OwnerKey   string              `json:"owner_key"`
	Trusted    *model.TrustedGrant `json:"trusted,omitempty"`
	Session    string              `json:"session,omitempty"`
	Feature    string              `json:"feature,omitempty"`
	Audience   string              `json:"audience"`
	Generation int64               `json:"generation"`
	Expires    int64               `json:"expires"`
}

func (s *server) registerVirusTotalRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/settings/security/virustotal", s.auth.protect(s.getVirusTotalSettings))
	mux.HandleFunc("PUT /api/settings/security/virustotal", s.auth.protect(s.updateVirusTotalSettings))
	mux.HandleFunc("POST /api/settings/security/virustotal/test", s.auth.protect(s.testVirusTotalKey))
	mux.HandleFunc("POST /api/settings/security/virustotal/cache/clear", s.auth.protect(s.clearVirusTotalCache))
	mux.HandleFunc("POST /api/catalog-downloads/{token}/scan", s.auth.protect(s.startCatalogFileScan))
	mux.HandleFunc("GET /api/security/scans", s.auth.protect(s.listAdminScans))
	mux.HandleFunc("GET /api/security/scans/{id}", s.auth.protect(s.getAdminScan))
	mux.HandleFunc("POST /api/public/catalog-downloads/{token}/scan", s.startPublicCatalogFileScan)
	mux.HandleFunc("GET /api/public/scans/{token}", s.getPublicScan)
}

func (s *server) getVirusTotalSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := s.options.Store.Connections.VirusTotalSettings(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	var quota model.VirusTotalQuotaStatus
	if s.virustotal != nil {
		quota, err = s.virustotal.QuotaStatus(r.Context())
		if err != nil {
			respondError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, struct {
		Settings model.VirusTotalSettings    `json:"settings"`
		Quota    model.VirusTotalQuotaStatus `json:"quota"`
	}{settings, quota})
}

func (s *server) updateVirusTotalSettings(w http.ResponseWriter, r *http.Request) {
	var input model.VirusTotalSettings
	if !decodeJSONWithLimit(w, r, &input, 256<<10) {
		return
	}
	if input.UserOverrides == nil {
		input.UserOverrides = map[string]string{}
	}
	for k, v := range input.UserOverrides {
		if v == "" {
			delete(input.UserOverrides, k)
		}
	}
	if input.Categories == nil {
		input.Categories = []string{}
	}
	if err := s.options.Store.Connections.UpdateVirusTotalSettings(r.Context(), input); err != nil {
		respondError(w, err)
		return
	}
	if s.virustotal != nil {
		s.virustotal.ClearAuthError()
	}
	s.notify("virustotal", "")
	s.getVirusTotalSettings(w, r)
}

func (s *server) testVirusTotalKey(w http.ResponseWriter, r *http.Request) {
	if s.virustotal == nil {
		writeError(w, http.StatusServiceUnavailable, "VirusTotal scanner is unavailable")
		return
	}
	var input struct {
		APIKeySecret string `json:"api_key_secret"`
	}
	if r.ContentLength != 0 && !decodeJSONWithLimit(w, r, &input, 4096) {
		return
	}
	secretRef := strings.TrimSpace(input.APIKeySecret)
	if secretRef == "" {
		settings, err := s.options.Store.Connections.VirusTotalSettings(r.Context())
		if err != nil {
			respondError(w, err)
			return
		}
		secretRef = settings.APIKeySecret
	}
	result, err := s.virustotal.TestAPIKey(r.Context(), secretRef)
	if err != nil {
		var rlErr *virustotal.RateLimitError
		if errors.As(err, &rlErr) {
			if rlErr.RetryAfter > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(rlErr.RetryAfter))
			}
			writeError(w, http.StatusTooManyRequests, rlErr.Message)
			return
		}
		var validationErr *model.ValidationError
		var dbErr *store.DatabaseError
		if errors.As(err, &validationErr) || errors.As(err, &dbErr) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			respondError(w, err)
			return
		}
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *server) clearVirusTotalCache(w http.ResponseWriter, r *http.Request) {
	removed, err := s.options.Store.Connections.ClearVirusTotalCache(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Removed int64 `json:"removed"`
	}{removed})
}

func (s *server) downloadDeliveryMode(ctx context.Context, actor model.NetworkActor, service string) string {
	if s.options.Store == nil || service == "" {
		return "relay"
	}
	settings, err := s.options.Store.Connections.NetworkSettingsCached(ctx)
	if err != nil {
		return "relay"
	}
	if settings.RouteFor(actor, "download:"+service) == model.NetworkClientDirect {
		return "direct"
	}
	return "relay"
}

func (s *server) evaluateDownloadScan(ctx context.Context, actor model.NetworkActor, item *model.CatalogDownload) {
	if item.URL == "" {
		return
	}
	delivery := s.downloadDeliveryMode(ctx, actor, item.Service)
	item.Delivery = delivery
	if s.virustotal == nil {
		return
	}
	eligibility, err := s.virustotal.Evaluate(ctx, actor, item.MediaType, item.Size, item.ReleaseKey, delivery == "direct")
	if err != nil {
		return
	}
	if eligibility.Enabled && eligibility.Allowed {
		item.Scan = &eligibility
	}
}

func adminScanOwnerKey(sessionID string) string {
	return "admin:" + sessionID
}

func trustedScanOwnerKey(userID, sessionID string) string {
	return "trusted:" + userID + ":" + sessionID
}

func newPublicScanOwnerKey() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "public:" + hex.EncodeToString(raw[:]), nil
}

func (s *server) evaluateTicketScan(ctx context.Context, actor model.NetworkActor, ticket catalogFileTicket, archiveOwner string) (model.VirusTotalEligibility, error) {
	direct := s.downloadDeliveryMode(ctx, actor, ticket.Service) == "direct"
	if ticket.BundleID == "" {
		return s.virustotal.Evaluate(ctx, actor, ticket.MediaType, ticket.Size, ticket.ReleaseKey, direct)
	}
	// The signed ticket carries the measured size, but its in-memory bundle
	// may already have expired or been evicted.
	bundle, ok := s.bundles.get(ticket.BundleID, archiveOwner, ticket.Service, time.Now().Unix())
	if !ok {
		return model.VirusTotalEligibility{}, model.ErrNotFound
	}
	wipeArchiveBundle(&bundle)
	return s.evaluateArchiveScan(ctx, actor, ticket.MediaType, ticket.Size, direct)
}

type scanResponse struct {
	Scan            model.VirusTotalScan `json:"scan"`
	DownloadURL     string               `json:"download_url"`
	URLValidSeconds int                  `json:"url_valid_seconds"`
	StatusURL       string               `json:"status_url"`
}

func writeScanUnavailable(w http.ResponseWriter, eligibility model.VirusTotalEligibility) {
	if eligibility.RetryAfterSeconds > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(eligibility.RetryAfterSeconds))
	}
	writeJSON(w, http.StatusConflict, struct {
		Message     string                      `json:"error"`
		Code        string                      `json:"code"`
		Eligibility model.VirusTotalEligibility `json:"eligibility"`
	}{eligibility.Reason, eligibility.Code, eligibility})
}

func (s *server) startCatalogFileScan(w http.ResponseWriter, r *http.Request) {
	if s.virustotal == nil {
		writeError(w, http.StatusServiceUnavailable, "VirusTotal scanning is unavailable")
		return
	}
	var input struct {
		ForceRescan bool `json:"force_rescan"`
	}
	if r.ContentLength != 0 && !decodeJSONWithLimit(w, r, &input, 1024) {
		return
	}
	var ticket catalogFileTicket
	now := time.Now().Unix()
	sessionID := currentSession(r).id
	if !s.openDownloadTicket(catalogFilePurpose, r.PathValue("token"), &ticket) || (ticket.Service != "" && !model.IsDebridService(ticket.Service)) || ticket.Session != sessionID || !validCatalogFileTicket(ticket.URL, ticket.BundleID, ticket.Expires, now) {
		respondError(w, model.ErrNotFound)
		return
	}
	actor := model.NetworkActor{Role: model.NetworkAudienceAdmin}
	eligibility, err := s.evaluateTicketScan(r.Context(), actor, ticket, adminArchiveOwner(sessionID))
	if err != nil {
		respondError(w, err)
		return
	}
	if !eligibility.Enabled || !eligibility.Allowed {
		writeError(w, http.StatusForbidden, "VirusTotal scanning is not enabled for your account.")
		return
	}
	if !eligibility.Available {
		writeScanUnavailable(w, eligibility)
		return
	}
	ownerKey := adminScanOwnerKey(sessionID)
	scan, err := s.virustotal.CreatePending(ownerKey, ticket.Filename, ticket.ReleaseKey, ticket.Size, input.ForceRescan)
	if err != nil {
		respondError(w, err)
		return
	}
	expires, err := s.downloadTicketExpiry(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	ticket.ScanID = scan.ID
	ticket.ScanOwner = ownerKey
	if ticket.BundleID == "" {
		ticket.Expires = max(ticket.Expires, expires)
	}
	downloadURL, validSeconds, err := s.sealDownloadTicket(catalogFilePurpose, "/api/catalog-downloads/", ticket.Expires, ticket)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, scanResponse{
		Scan: scan, DownloadURL: downloadURL, URLValidSeconds: validSeconds,
		StatusURL: "/api/security/scans/" + scan.ID,
	})
}

func (s *server) listAdminScans(w http.ResponseWriter, r *http.Request) {
	if s.virustotal == nil {
		writeItems(w, []model.VirusTotalScan{})
		return
	}
	writeItems(w, s.virustotal.ListForOwner(adminScanOwnerKey(currentSession(r).id)))
}

func (s *server) getAdminScan(w http.ResponseWriter, r *http.Request) {
	if s.virustotal == nil {
		respondError(w, model.ErrNotFound)
		return
	}
	scan, ok := s.virustotal.Get(r.PathValue("id"), adminScanOwnerKey(currentSession(r).id))
	if !ok {
		respondError(w, model.ErrNotFound)
		return
	}
	writeJSON(w, http.StatusOK, scan)
}

func (s *server) startPublicCatalogFileScan(w http.ResponseWriter, r *http.Request) {
	if s.virustotal == nil {
		writeError(w, http.StatusServiceUnavailable, "VirusTotal scanning is unavailable")
		return
	}
	var input struct {
		ForceRescan bool `json:"force_rescan"`
	}
	if r.ContentLength != 0 && !decodeJSONWithLimit(w, r, &input, 1024) {
		return
	}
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
	if ticket.Trusted == nil && !s.hasPublicOrigin(r) {
		writeError(w, http.StatusForbidden, "Request origin is not allowed")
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
	var actor model.NetworkActor
	var ownerKey string
	if ticket.Trusted != nil {
		ts, err := s.auth.lookupTrusted(r)
		if err != nil {
			if !errors.Is(err, store.ErrAuthentication) {
				respondError(w, err)
				return
			}
			respondError(w, model.ErrNotFound)
			return
		}
		if ts.ID == "" || ts.ID != ticket.Session || ts.User.ID != ticket.Trusted.UserID || ts.User.Generation != ticket.Trusted.Generation || !ts.User.Allows(feature) {
			respondError(w, model.ErrNotFound)
			return
		}
		if !s.auth.validCSRF(r, ts.CSRF) {
			writeError(w, http.StatusForbidden, "Invalid form session. Reload the page.")
			return
		}
		actor = model.NetworkActor{Role: model.NetworkAudienceTrusted, UserID: ts.User.ID}
		ownerKey = trustedScanOwnerKey(ts.User.ID, ts.ID)
	} else {
		if !s.publicOriginAllowed() {
			respondError(w, model.ErrNotFound)
			return
		}
		access, err := s.options.Store.PublicAccess(r.Context())
		if err != nil {
			respondError(w, err)
			return
		}
		if !access.Enabled || !access.Allows(feature) || access.Generation != ticket.Generation {
			respondError(w, model.ErrNotFound)
			return
		}
		actor = model.NetworkActor{Role: model.NetworkAudiencePublic}
		ownerKey, err = newPublicScanOwnerKey()
		if err != nil {
			respondError(w, err)
			return
		}
	}
	ctx := outbound.WithActor(r.Context(), actor)
	archiveOwner := visitorArchiveOwner(ticket.Trusted, ticket.Session, ticket.Audience, ticket.Generation)
	eligibility, err := s.evaluateTicketScan(ctx, actor, ticket.downloadTicket(), archiveOwner)
	if err != nil {
		respondError(w, err)
		return
	}
	if !eligibility.Enabled || !eligibility.Allowed {
		writeError(w, http.StatusForbidden, "VirusTotal scanning is not enabled for your access.")
		return
	}
	if !eligibility.Available {
		writeScanUnavailable(w, eligibility)
		return
	}
	scan, err := s.virustotal.CreatePending(ownerKey, ticket.Filename, ticket.ReleaseKey, ticket.Size, input.ForceRescan)
	if err != nil {
		respondError(w, err)
		return
	}
	expires, err := s.downloadTicketExpiry(ctx)
	if err != nil {
		respondError(w, err)
		return
	}
	ticket.ScanID = scan.ID
	ticket.ScanOwner = ownerKey
	if ticket.BundleID == "" {
		ticket.Expires = max(ticket.Expires, expires)
	}
	downloadURL, validSeconds, err := s.sealDownloadTicket("public-catalog-file-v1", "/api/public/catalog-downloads/", ticket.Expires, ticket)
	if err != nil {
		respondError(w, err)
		return
	}
	readExpires := time.Now().Add(45 * time.Minute).Unix()
	statusURL, _, err := s.sealDownloadTicket(publicScanReadPurpose, "/api/public/scans/", readExpires, publicScanReadTicket{
		ScanID:     scan.ID,
		OwnerKey:   ownerKey,
		Trusted:    ticket.Trusted,
		Session:    ticket.Session,
		Feature:    feature,
		Audience:   expectedAudience,
		Generation: ticket.Generation,
		Expires:    readExpires,
	})
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, scanResponse{
		Scan: scan, DownloadURL: downloadURL, URLValidSeconds: validSeconds,
		StatusURL: statusURL,
	})
}

func (s *server) getPublicScan(w http.ResponseWriter, r *http.Request) {
	if s.virustotal == nil {
		respondError(w, model.ErrNotFound)
		return
	}
	var ticket publicScanReadTicket
	now := time.Now().Unix()
	if !s.openDownloadTicket(publicScanReadPurpose, r.PathValue("token"), &ticket) || ticket.Expires <= now || ticket.Expires > now+3600 || ticket.ScanID == "" || ticket.OwnerKey == "" {
		respondError(w, model.ErrNotFound)
		return
	}
	expectedAudience := s.auth.origin
	if ticket.Trusted != nil {
		expectedAudience = s.trustedSearchAudience()
	}
	if expectedAudience == "" || ticket.Audience != expectedAudience {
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
	if ticket.Trusted != nil {
		ts, err := s.auth.lookupTrusted(r)
		if err != nil {
			if !errors.Is(err, store.ErrAuthentication) {
				respondError(w, err)
				return
			}
			respondError(w, model.ErrNotFound)
			return
		}
		if ts.ID == "" || ts.ID != ticket.Session || ts.User.ID != ticket.Trusted.UserID || ts.User.Generation != ticket.Trusted.Generation || !ts.User.Allows(feature) {
			respondError(w, model.ErrNotFound)
			return
		}
	} else {
		if !s.publicOriginAllowed() {
			respondError(w, model.ErrNotFound)
			return
		}
		access, err := s.options.Store.PublicAccess(r.Context())
		if err != nil {
			respondError(w, err)
			return
		}
		if !access.Enabled || !access.Allows(feature) || access.Generation != ticket.Generation {
			respondError(w, model.ErrNotFound)
			return
		}
	}
	scan, ok := s.virustotal.Get(ticket.ScanID, ticket.OwnerKey)
	if !ok {
		respondError(w, model.ErrNotFound)
		return
	}
	writeJSON(w, http.StatusOK, scan)
}
