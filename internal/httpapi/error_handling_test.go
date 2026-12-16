package httpapi

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/theo-bnts/aiosources/internal/aiosource"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store"
)

func TestRespondErrorMappings(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
		wantError  string
		wantRetry  string
	}{
		{
			name:       "aiosource_auth",
			err:        aiosource.ErrAuth,
			wantStatus: http.StatusUnauthorized,
			wantError:  "Invalid installation token",
		},
		{
			name:       "store_auth",
			err:        store.ErrAuthentication,
			wantStatus: http.StatusUnauthorized,
			wantError:  "Authentication required",
		},
		{
			name:       "catalog_auth",
			err:        store.ErrCatalogAuthentication,
			wantStatus: http.StatusUnprocessableEntity,
			wantError:  "Selected catalog data is no longer available",
		},
		{
			name:       "invalid_response",
			err:        aiosource.ErrInvalidResponse,
			wantStatus: http.StatusBadGateway,
			wantCode:   "invalid_response",
			wantError:  model.ProviderFailureMessage("invalid_response"),
		},
		{
			name:       "no_matching_file",
			err:        aiosource.ErrNoMatchingFile,
			wantStatus: http.StatusUnprocessableEntity,
			wantCode:   "no_matching_file",
			wantError:  "No unique matching video was found.",
		},
		{
			name:       "provider_rate_limit",
			err:        &aiosource.ProviderError{Code: "rate_limit", RetryAfter: 45},
			wantStatus: http.StatusTooManyRequests,
			wantCode:   "rate_limit",
			wantError:  model.ProviderFailureMessage("rate_limit"),
			wantRetry:  "45",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			respondError(w, tc.err)
			if w.Code != tc.wantStatus {
				t.Fatalf("status=%d, want %d (%s)", w.Code, tc.wantStatus, w.Body.String())
			}
			if tc.wantRetry != "" && w.Header().Get("Retry-After") != tc.wantRetry {
				t.Fatalf("Retry-After=%q, want %q", w.Header().Get("Retry-After"), tc.wantRetry)
			}
			var payload struct {
				Error string `json:"error"`
				Code  string `json:"code"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
				t.Fatalf("invalid JSON %s: %v", w.Body.String(), err)
			}
			if payload.Error != tc.wantError || payload.Code != tc.wantCode {
				t.Fatalf("payload=%+v, want error=%q code=%q", payload, tc.wantError, tc.wantCode)
			}
		})
	}
}

func TestStremioErrorVideoEndpointAndMiddleware(t *testing.T) {
	s := &server{}
	mux := http.NewServeMux()
	// Exercise real production Stremio route registration so any ServeMux conflict panics immediately.
	s.registerStremioRoutes(mux)
	handler := securityHeaders(compressResponses(mux))

	if shouldCompressAPIPath("/stremio/errors/authentication.mp4") {
		t.Fatal("MP4 error video route must never be gzipped")
	}
	if noStorePath("/stremio/errors/authentication.mp4") {
		t.Fatal("MP4 error video route should remain cacheable")
	}
	if !noStorePath("/stremio/errors/manifest.json") {
		t.Fatal("non-video /stremio/errors/ routes must retain no-store")
	}

	req := httptest.NewRequest(http.MethodGet, "/stremio/errors/authentication.mp4", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	body := w.Body.Bytes()
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "video/mp4" || w.Header().Get("Cache-Control") != "public, max-age=3600" || w.Header().Get("Access-Control-Allow-Origin") != "*" || w.Header().Get("Content-Encoding") != "" {
		t.Fatalf("unexpected error video response: code=%d headers=%v", w.Code, w.Header())
	}
	if len(body) < 12 || string(body[4:8]) != "ftyp" {
		t.Fatalf("expected valid MP4 bytes, got len=%d", len(body))
	}
	if _, err := gzip.NewReader(w.Body); err == nil {
		t.Fatal("MP4 bytes must not be gzip-compressed")
	}

	headReq := httptest.NewRequest(http.MethodHead, "/stremio/errors/pending.mp4", nil)
	headW := httptest.NewRecorder()
	handler.ServeHTTP(headW, headReq)
	if headW.Code != http.StatusOK || headW.Header().Get("Content-Type") != "video/mp4" || headW.Header().Get("Content-Length") == "" || headW.Body.Len() != 0 {
		t.Fatalf("unexpected HEAD response: code=%d len=%d headers=%v", headW.Code, headW.Body.Len(), headW.Header())
	}

	rangeReq := httptest.NewRequest(http.MethodGet, "/stremio/errors/subscription.mp4", nil)
	rangeReq.Header.Set("Range", "bytes=0-63")
	rangeW := httptest.NewRecorder()
	handler.ServeHTTP(rangeW, rangeReq)
	if rangeW.Code != http.StatusPartialContent || rangeW.Body.Len() != 64 {
		t.Fatalf("unexpected Range response: code=%d len=%d", rangeW.Code, rangeW.Body.Len())
	}

	optReq := httptest.NewRequest(http.MethodOptions, "/stremio/errors/authentication.mp4", nil)
	optW := httptest.NewRecorder()
	handler.ServeHTTP(optW, optReq)
	if optW.Code != http.StatusNoContent || !strings.Contains(optW.Header().Get("Access-Control-Allow-Headers"), "Range") || !strings.Contains(optW.Header().Get("Access-Control-Allow-Methods"), "HEAD") {
		t.Fatalf("unexpected OPTIONS response: code=%d headers=%v", optW.Code, optW.Header())
	}

	for _, bad := range []string{
		"/stremio/errors/unknown.mp4",
		"/stremio/errors/authentication",
		"/stremio/errors/..%2Fauthentication.mp4",
		"/stremio/errors/manifest.json",
		"/stremio/errors/configure",
		"/stremio/some-token/unknown",
	} {
		badW := httptest.NewRecorder()
		handler.ServeHTTP(badW, httptest.NewRequest(http.MethodGet, bad, nil))
		if badW.Code != http.StatusNotFound {
			t.Fatalf("expected 404 for %q, got %d", bad, badW.Code)
		}
	}
}

func TestServeStremioPlaybackErrorModes(t *testing.T) {
	for _, accept := range []string{"", "*/*", "video/*", "video/mp4", "application/json, */*;q=0.8"} {
		req := httptest.NewRequest(http.MethodGet, "/stremio/tok/play/alldebrid/src/1/movie/tt1", nil)
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		w := httptest.NewRecorder()
		handled := serveStremioPlaybackError(w, req, &aiosource.ProviderError{Code: "rate_limit", RetryAfter: 30}, false)
		if !handled {
			t.Fatalf("Accept=%q should have served video response", accept)
		}
		body := w.Body.Bytes()
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "video/mp4" || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-AIOSources-Error-Code") != "rate_limit" || w.Header().Get("Retry-After") != "30" || len(body) < 12 || string(body[4:8]) != "ftyp" {
			t.Fatalf("Accept=%q unexpected video response: code=%d headers=%v len=%d", accept, w.Code, w.Header(), len(body))
		}
	}

	jsonReq := httptest.NewRequest(http.MethodGet, "/stremio/tok/play/alldebrid/src/1/movie/tt1", nil)
	jsonReq.Header.Set("Accept", "application/json")
	if serveStremioPlaybackError(httptest.NewRecorder(), jsonReq, &aiosource.ProviderError{Code: "rate_limit", RetryAfter: 30}, false) {
		t.Fatal("Accept: application/json must not serve video bytes")
	}

	defaultReq := httptest.NewRequest(http.MethodGet, "/stremio/tok/play/alldebrid/src/1/movie/tt1", nil)
	if serveStremioPlaybackError(httptest.NewRecorder(), defaultReq, &aiosource.ProviderError{Code: "rate_limit"}, true) {
		t.Fatal("HideErrors=true must fall back to JSON response")
	}

	for _, nonVideoErr := range []error{aiosource.ErrAuth, model.ErrInvalid, model.ErrNotFound, context.Canceled} {
		if serveStremioPlaybackError(httptest.NewRecorder(), defaultReq, nonVideoErr, false) {
			t.Fatalf("error %v must remain HTTP status response, not video", nonVideoErr)
		}
	}
}

func TestPublicStremioAccessErrorClassification(t *testing.T) {
	wAuth := httptest.NewRecorder()
	publicStremioAccessError(wAuth, aiosource.ErrAuth)
	if wAuth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for ErrAuth, got %d", wAuth.Code)
	}

	wDB := httptest.NewRecorder()
	publicStremioAccessError(wDB, errors.New("db unavailable"))
	if wDB.Code != http.StatusServiceUnavailable || wDB.Header().Get("Retry-After") != "1" {
		t.Fatalf("expected 503 + Retry-After=1 for storage error, got %d headers=%v", wDB.Code, wDB.Header())
	}

	wTimeout := httptest.NewRecorder()
	publicStremioAccessError(wTimeout, context.DeadlineExceeded)
	if wTimeout.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for timeout, got %d", wTimeout.Code)
	}
}

func TestDatabaseMaintenanceGateTorznabXML(t *testing.T) {
	s := &server{backup: databaseBackupController{schemaSwapped: true}}
	handler := s.databaseMaintenanceGate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("request %s unexpectedly bypassed maintenance gate", r.URL.Path)
	}))

	for _, p := range []string{"/torznab/abc/api", "/public/torznab/api", "/trusted/torznab/cfg/api"} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, p, nil))
		if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") != "5" || !strings.Contains(w.Header().Get("Content-Type"), "xml") || !strings.Contains(w.Body.String(), `<error code="910"`) {
			t.Fatalf("%s during restore: code=%d headers=%v body=%s", p, w.Code, w.Header(), w.Body.String())
		}
	}

	apiW := httptest.NewRecorder()
	handler.ServeHTTP(apiW, httptest.NewRequest(http.MethodPost, "/api/sources", nil))
	if apiW.Code != http.StatusServiceUnavailable || apiW.Header().Get("Retry-After") != "5" || !strings.Contains(apiW.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("/api/sources during restore: code=%d headers=%v body=%s", apiW.Code, apiW.Header(), apiW.Body.String())
	}
}
