package httpapi

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func TestPrivateNavigationPreservesNoStoreOnFrontendFallback(t *testing.T) {
	for _, modified := range []time.Time{{}, time.Now()} {
		frontend := fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte(strings.Repeat("html", 200)), ModTime: modified}}
		handler := securityHeaders(staticFrontend(frontend, "", "test", nil))
		for _, path := range []string{"/stremio/example", "/public/torznab/example", "/trusted/catalogs/example"} {
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				req := httptest.NewRequest(method, path, nil)
				req.Header.Set("Accept-Encoding", "gzip")
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, req)
				if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
					t.Errorf("%s %s returned %d with cache policy %q", method, path, w.Code, w.Header().Get("Cache-Control"))
				}
			}
		}
	}
}

func TestStaticFrontendCachesImmutableAssetsWithETagAndGzip(t *testing.T) {
	jsBody := "export const value = '" + strings.Repeat("a", 2048) + "';\n"
	indexBody := `<!doctype html><meta name="application-version" content="__AIOSOURCES_VERSION__"><meta property="og:url" content="__AIOSOURCES_PUBLIC_ORIGIN__">` + strings.Repeat(" ", 600)
	fsys := fstest.MapFS{
		"index.html":          &fstest.MapFile{Data: []byte(indexBody)},
		"assets/app-12345.js": &fstest.MapFile{Data: []byte(jsBody)},
		"assets/logo.png":     &fstest.MapFile{Data: []byte("\x89PNG\r\n\x1a\n" + strings.Repeat("x", 1024))},
	}
	handler := staticFrontend(fsys, "https://example.test", "2.8.0", nil)

	// 1. Pre-rendered index.html with gzip & ETag -> 304 Not Modified on revalidation.
	req := httptest.NewRequest(http.MethodGet, "/browse/search", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for SPA route, got %d", w.Code)
	}
	if w.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected gzip index.html, got %q", w.Header().Get("Content-Encoding"))
	}
	etag := w.Header().Get("ETag")
	if etag == "" {
		t.Fatal("expected ETag on embedded index.html")
	}
	gz, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatalf("invalid gzip payload: %v", err)
	}
	decoded, err := io.ReadAll(gz)
	_ = gz.Close()
	if err != nil || !strings.Contains(string(decoded), "https://example.test") || !strings.Contains(string(decoded), "2.8.0") {
		t.Fatalf("unexpected decoded index.html: %q err=%v", string(decoded), err)
	}

	req304 := httptest.NewRequest(http.MethodGet, "/browse/search", nil)
	req304.Header.Set("Accept-Encoding", "gzip")
	req304.Header.Set("If-None-Match", etag)
	w304 := httptest.NewRecorder()
	handler.ServeHTTP(w304, req304)
	if w304.Code != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified, got %d", w304.Code)
	}

	// 2. Hashed JS asset serves immutable Cache-Control + gzip + ETag.
	reqJS := httptest.NewRequest(http.MethodGet, "/assets/app-12345.js", nil)
	reqJS.Header.Set("Accept-Encoding", "gzip")
	wJS := httptest.NewRecorder()
	handler.ServeHTTP(wJS, reqJS)
	if wJS.Code != http.StatusOK || wJS.Header().Get("Content-Encoding") != "gzip" || !strings.Contains(wJS.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("unexpected asset response: code=%d enc=%q cc=%q", wJS.Code, wJS.Header().Get("Content-Encoding"), wJS.Header().Get("Cache-Control"))
	}

	// 3. PNG is never gzip-compressed.
	reqPNG := httptest.NewRequest(http.MethodGet, "/assets/logo.png", nil)
	reqPNG.Header.Set("Accept-Encoding", "gzip")
	wPNG := httptest.NewRecorder()
	handler.ServeHTTP(wPNG, reqPNG)
	if wPNG.Code != http.StatusOK || wPNG.Header().Get("Content-Encoding") != "" {
		t.Fatalf("PNG must not be gzipped: code=%d enc=%q", wPNG.Code, wPNG.Header().Get("Content-Encoding"))
	}
}

func TestCompressResponsesGzipSafeAPIAndSkipsSensitiveRoutes(t *testing.T) {
	largeJSON := `{"items":"` + strings.Repeat("x", 2048) + `"}`
	mux := http.NewServeMux()
	compressed := []string{"/api/torrents", "/api/catalogs/synthetic", "/public/catalogs/synthetic", "/trusted/catalogs/synthetic"}
	for _, p := range compressed {
		mux.HandleFunc("GET "+p, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_, _ = io.WriteString(w, largeJSON)
		})
	}
	mux.HandleFunc("GET /api/torrents/small", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = io.WriteString(w, `{"ok":true}`)
	})
	mux.HandleFunc("GET /api/secrets", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = io.WriteString(w, largeJSON)
	})
	mux.HandleFunc("GET /api/session", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = io.WriteString(w, largeJSON)
	})
	mux.HandleFunc("GET /api/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: "+strings.Repeat("e", 2048)+"\n\n")
	})

	handler := compressResponses(mux)

	// Safe large GET JSON is compressed.
	for _, p := range compressed {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		req.Header.Set("Accept-Encoding", "gzip")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusOK || w.Header().Get("Content-Encoding") != "gzip" || !strings.Contains(w.Header().Get("Vary"), "Accept-Encoding") {
			t.Fatalf("expected gzipped %s, got code=%d enc=%q vary=%q", p, w.Code, w.Header().Get("Content-Encoding"), w.Header().Get("Vary"))
		}
		gz, err := gzip.NewReader(w.Body)
		if err != nil {
			t.Fatalf("invalid gzip body: %v", err)
		}
		decoded, _ := io.ReadAll(gz)
		_ = gz.Close()
		if string(decoded) != largeJSON {
			t.Fatalf("gzip roundtrip mismatch")
		}
	}

	// Small payloads stay uncompressed.
	reqSmall := httptest.NewRequest(http.MethodGet, "/api/torrents/small", nil)
	reqSmall.Header.Set("Accept-Encoding", "gzip")
	wSmall := httptest.NewRecorder()
	handler.ServeHTTP(wSmall, reqSmall)
	if wSmall.Header().Get("Content-Encoding") != "" || wSmall.Body.String() != `{"ok":true}` {
		t.Fatalf("small payload should not be compressed: enc=%q body=%q", wSmall.Header().Get("Content-Encoding"), wSmall.Body.String())
	}

	// Auth, secrets, and SSE routes are never compressed (BREACH & streaming safety).
	for _, p := range []string{"/api/secrets", "/api/session", "/api/events"} {
		r := httptest.NewRequest(http.MethodGet, p, nil)
		r.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		if rec.Header().Get("Content-Encoding") != "" {
			t.Fatalf("sensitive/streaming route %s must never be compressed, got %q", p, rec.Header().Get("Content-Encoding"))
		}
	}
}
