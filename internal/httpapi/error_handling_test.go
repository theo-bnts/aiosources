package httpapi

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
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
			name:       "aiosources_auth",
			err:        outbound.ErrAuth,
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
			err:        outbound.ErrInvalidResponse,
			wantStatus: http.StatusBadGateway,
			wantCode:   "invalid_response",
			wantError:  model.ProviderFailureMessage("invalid_response"),
		},
		{
			name:       "no_matching_file",
			err:        debrid.ErrNoMatchingFile,
			wantStatus: http.StatusUnprocessableEntity,
			wantCode:   "no_matching_file",
			wantError:  "No unique matching video was found.",
		},
		{
			name:       "provider_rate_limit",
			err:        &debrid.Error{Code: "rate_limit", RetryAfter: 45},
			wantStatus: http.StatusTooManyRequests,
			wantCode:   "rate_limit",
			wantError:  model.ProviderFailureMessage("rate_limit"),
			wantRetry:  "45",
		},
		{
			name:       "validation_error",
			err:        model.NewValidationError("Custom safe validation message"),
			wantStatus: http.StatusUnprocessableEntity,
			wantError:  "Custom safe validation message",
		},
		{
			name:       "not_found",
			err:        model.ErrNotFound,
			wantStatus: http.StatusNotFound,
			wantError:  "Item not found",
		},
		{
			name:       "busy",
			err:        model.ErrBusy,
			wantStatus: http.StatusConflict,
			wantCode:   "busy",
			wantError:  "An operation is already queued or running. Wait for it to finish.",
		},
		{
			name:       "conflict",
			err:        model.ErrConflict,
			wantStatus: http.StatusConflict,
			wantError:  "The state has changed. Reload before trying again.",
		},
		{
			name:       "invalid",
			err:        model.ErrInvalid,
			wantStatus: http.StatusUnprocessableEntity,
			wantError:  "Invalid configuration or operation",
		},
		{
			name:       "configuration_limit",
			err:        model.ErrConfigurationLimit,
			wantStatus: http.StatusUnprocessableEntity,
			wantError:  "This configuration exceeds the instance's size limit. Reduce optional filters or announce URLs.",
		},
		{
			name:       "archive_too_many_files",
			err:        debrid.ErrArchiveTooManyFiles,
			wantStatus: http.StatusUnprocessableEntity,
			wantCode:   "archive_too_many_files",
			wantError:  archiveTooManyFilesReason(),
		},
		{
			name:       "canceled",
			err:        context.Canceled,
			wantStatus: http.StatusServiceUnavailable,
			wantError:  "Operation interrupted or timed out",
		},
		{
			name:       "deadline_exceeded",
			err:        context.DeadlineExceeded,
			wantStatus: http.StatusServiceUnavailable,
			wantError:  "Operation interrupted or timed out",
		},
		{
			name:       "database_error_redacted",
			err:        &store.DatabaseError{},
			wantStatus: http.StatusInternalServerError,
			wantError:  "The operation failed. Check the service status.",
		},
		{
			name:       "unknown_error_redacted",
			err:        errors.New("raw-internal-secret"),
			wantStatus: http.StatusInternalServerError,
			wantError:  "The operation failed. Check the service status.",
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
			if strings.Contains(w.Body.String(), "private-dsn-secret") || strings.Contains(w.Body.String(), "42P01") || strings.Contains(w.Body.String(), "raw-internal-secret") {
				t.Fatalf("response leaked internal error details: %s", w.Body.String())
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
		handled := serveStremioPlaybackError(w, req, &debrid.Error{Code: "rate_limit", RetryAfter: 30}, false)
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
	if serveStremioPlaybackError(httptest.NewRecorder(), jsonReq, &debrid.Error{Code: "rate_limit", RetryAfter: 30}, false) {
		t.Fatal("Accept: application/json must not serve video bytes")
	}

	defaultReq := httptest.NewRequest(http.MethodGet, "/stremio/tok/play/alldebrid/src/1/movie/tt1", nil)
	if serveStremioPlaybackError(httptest.NewRecorder(), defaultReq, &debrid.Error{Code: "rate_limit"}, true) {
		t.Fatal("HideErrors=true must fall back to JSON response")
	}

	for _, nonVideoErr := range []error{outbound.ErrAuth, model.ErrInvalid, model.ErrNotFound, context.Canceled} {
		if serveStremioPlaybackError(httptest.NewRecorder(), defaultReq, nonVideoErr, false) {
			t.Fatalf("error %v must remain HTTP status response, not video", nonVideoErr)
		}
	}
}

func TestPublicStremioAccessErrorClassification(t *testing.T) {
	wAuth := httptest.NewRecorder()
	publicStremioAccessError(wAuth, outbound.ErrAuth)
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

func TestDatabaseMaintenanceGateAnswersHealthProbe(t *testing.T) {
	s := &server{backup: databaseBackupController{schemaSwapped: true}}
	handler := s.databaseMaintenanceGate(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	for path, code := range map[string]int{"/healthz": http.StatusOK, "/api/system-health": http.StatusServiceUnavailable} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != code {
			t.Fatalf("%s during restore: got %d, want %d", path, w.Code, code)
		}
	}
}

func TestRecoverRequests(t *testing.T) {
	t.Run("pre_header_json_panic", func(t *testing.T) {
		handler := recoverRequests(compressResponses(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			panic("boom")
		})))
		req := httptest.NewRequest(http.MethodGet, "/api/providers", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusInternalServerError || !strings.Contains(w.Header().Get("Content-Type"), "application/json") || w.Header().Get("Content-Encoding") != "" {
			t.Fatalf("unexpected response: code=%d headers=%v body=%q", w.Code, w.Header(), w.Body.String())
		}
		if strings.Contains(w.Body.String(), "boom") {
			t.Fatalf("panic value leaked: %s", w.Body.String())
		}
	})

	t.Run("pre_header_torznab_panic", func(t *testing.T) {
		handler := recoverRequests(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			panic("boom")
		}))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/public/torznab/api", nil))
		if w.Code != http.StatusInternalServerError || !strings.Contains(w.Header().Get("Content-Type"), "xml") || !strings.Contains(w.Body.String(), `<error code="910"`) {
			t.Fatalf("unexpected torznab panic response: code=%d headers=%v body=%q", w.Code, w.Header(), w.Body.String())
		}
	})

	t.Run("post_header_buffered_panic_returns_clean_500", func(t *testing.T) {
		handler := recoverRequests(compressResponses(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"partial":`)
			panic("mid-stream boom")
		})))
		req := httptest.NewRequest(http.MethodGet, "/api/providers", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "partial") || w.Header().Get("Content-Encoding") != "" {
			t.Fatalf("expected clean uncompressed 500 discarding buffered partial body: code=%d headers=%v body=%q", w.Code, w.Header(), w.Body.String())
		}
	})

	t.Run("post_header_flushed_panic_aborts_without_corrupting_stream", func(t *testing.T) {
		handler := recoverRequests(compressResponses(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"partial":`)
			_ = http.NewResponseController(w).Flush()
			panic("mid-stream boom")
		})))
		req := httptest.NewRequest(http.MethodGet, "/api/providers", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		w := httptest.NewRecorder()
		var recovered any
		func() {
			defer func() { recovered = recover() }()
			handler.ServeHTTP(w, req)
		}()
		if recovered != http.ErrAbortHandler {
			t.Fatalf("expected http.ErrAbortHandler, got %v", recovered)
		}
		if strings.Contains(w.Body.String(), "Internal service error") {
			t.Fatalf("error JSON was appended after headers were written: %q", w.Body.String())
		}
	})

	t.Run("abort_handler_passthrough", func(t *testing.T) {
		handler := recoverRequests(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			panic(http.ErrAbortHandler)
		}))
		var recovered any
		func() {
			defer func() { recovered = recover() }()
			handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/providers", nil))
		}()
		if recovered != http.ErrAbortHandler {
			t.Fatalf("expected http.ErrAbortHandler passthrough, got %v", recovered)
		}
	})
}
