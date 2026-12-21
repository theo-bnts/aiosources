package httpapi

import (
	"compress/gzip"
	"io"
	"net/http"
	"strings"
	"sync"
)

const gzipMinBytes = 1024

var gzipWriterPool = sync.Pool{
	New: func() any {
		w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
		return w
	},
}

func acceptsGzip(r *http.Request) bool {
	header := r.Header.Get("Accept-Encoding")
	if header == "" {
		return false
	}
	for part := range strings.SplitSeq(header, ",") {
		part = strings.TrimSpace(part)
		encoding, params, hasParams := strings.Cut(part, ";")
		if !strings.EqualFold(strings.TrimSpace(encoding), "gzip") {
			continue
		}
		if !hasParams {
			return true
		}
		rejected := false
		for param := range strings.SplitSeq(params, ";") {
			k, v, ok := strings.Cut(strings.TrimSpace(param), "=")
			if ok && strings.EqualFold(strings.TrimSpace(k), "q") {
				v = strings.TrimSpace(v)
				if v == "0" || v == "0.0" || v == "0.00" || v == "0.000" {
					rejected = true
				}
			}
		}
		if !rejected {
			return true
		}
	}
	return false
}

// shouldCompressAPIPath gates dynamic gzip compression to read-only JSON/XML
// API and feed routes, excluding SSE streams, binary downloads, static assets
// (which handle pre-compressed serving directly) and all auth/secret/token
// routes to eliminate BREACH oracle surfaces.
func shouldCompressAPIPath(p string) bool {
	if strings.HasPrefix(p, "/api/") {
		switch {
		case p == "/api/events",
			p == "/api/session",
			p == "/api/login",
			p == "/api/logout",
			p == "/api/trusted/login",
			strings.HasPrefix(p, "/api/secrets"),
			strings.HasPrefix(p, "/api/shares"),
			strings.HasPrefix(p, "/api/stremio/connections"),
			strings.HasPrefix(p, "/api/torznab/endpoints"),
			strings.HasPrefix(p, "/api/trusted-users"),
			strings.HasPrefix(p, "/api/security/scans"),
			strings.HasPrefix(p, "/api/public/scans/"),
			strings.HasPrefix(p, "/api/settings/security/virustotal"),
			strings.HasPrefix(p, "/api/settings/storage/database/export"),
			strings.HasSuffix(p, "/events"),
			strings.HasSuffix(p, "/availability"),
			strings.HasSuffix(p, "/download"),
			strings.Contains(p, "/catalog-downloads/"):
			return false
		}
		return true
	}
	if strings.HasPrefix(p, "/torznab/") || strings.HasPrefix(p, "/public/torznab/") || strings.HasPrefix(p, "/trusted/torznab/") {
		return true
	}
	if (p == "/manifest.json" || strings.HasPrefix(p, "/stremio/") || strings.HasPrefix(p, "/public/stremio/") || strings.HasPrefix(p, "/trusted/stremio/")) &&
		!strings.Contains(p, "/play/") &&
		!strings.HasPrefix(p, "/stremio/errors/") {
		return true
	}
	if strings.HasPrefix(p, "/catalog/") || strings.HasPrefix(p, "/public/catalog/") || strings.HasPrefix(p, "/trusted/catalog/") {
		return true
	}
	return false
}

func isCompressibleContentType(ct string) bool {
	if ct == "" {
		return false
	}
	mediaType, _, _ := strings.Cut(ct, ";")
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "application/json", "application/xml", "text/xml", "application/rss+xml", "text/plain", "text/csv":
		return true
	default:
		return false
	}
}

type gzipResponseWriter struct {
	http.ResponseWriter
	gz          *gzip.Writer
	buf         []byte
	status      int
	decided     bool
	compressing bool
	wroteHeader bool
}

func (g *gzipResponseWriter) Unwrap() http.ResponseWriter {
	return g.ResponseWriter
}

func (g *gzipResponseWriter) WriteHeader(code int) {
	if g.wroteHeader {
		return
	}
	g.status = code
	g.wroteHeader = true
	if code != http.StatusOK || g.Header().Get("Content-Encoding") != "" || !isCompressibleContentType(g.Header().Get("Content-Type")) {
		g.decided = true
		g.ResponseWriter.WriteHeader(code)
	}
}

func (g *gzipResponseWriter) Write(p []byte) (int, error) {
	if !g.wroteHeader {
		g.WriteHeader(http.StatusOK)
	}
	if g.decided {
		if g.compressing {
			return g.gz.Write(p)
		}
		return g.ResponseWriter.Write(p)
	}
	if len(g.buf)+len(p) < gzipMinBytes {
		g.buf = append(g.buf, p...)
		return len(p), nil
	}
	g.startGzip()
	if len(g.buf) > 0 {
		if _, err := g.gz.Write(g.buf); err != nil {
			g.buf = nil
			return 0, err
		}
		g.buf = nil
	}
	return g.gz.Write(p)
}

func (g *gzipResponseWriter) startGzip() {
	g.decided = true
	g.compressing = true
	h := g.Header()
	h.Del("Content-Length")
	h.Set("Content-Encoding", "gzip")
	h.Add("Vary", "Accept-Encoding")
	g.ResponseWriter.WriteHeader(g.status)
	gz := gzipWriterPool.Get().(*gzip.Writer)
	gz.Reset(g.ResponseWriter)
	g.gz = gz
}

func (g *gzipResponseWriter) Flush() {
	if !g.decided {
		g.decided = true
		if g.wroteHeader {
			g.ResponseWriter.WriteHeader(g.status)
		}
		if len(g.buf) > 0 {
			_, _ = g.ResponseWriter.Write(g.buf)
			g.buf = nil
		}
	} else if g.compressing && g.gz != nil {
		_ = g.gz.Flush()
	}
	if flusher, ok := g.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (g *gzipResponseWriter) finish() {
	if g.compressing && g.gz != nil {
		_ = g.gz.Close()
		g.gz.Reset(io.Discard)
		gzipWriterPool.Put(g.gz)
		g.gz = nil
		return
	}
	if !g.decided && g.wroteHeader {
		g.decided = true
		g.ResponseWriter.WriteHeader(g.status)
		if len(g.buf) > 0 {
			_, _ = g.ResponseWriter.Write(g.buf)
			g.buf = nil
		}
	}
}

func compressResponses(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Range") != "" || !shouldCompressAPIPath(r.URL.Path) || !acceptsGzip(r) {
			next.ServeHTTP(w, r)
			return
		}
		gw := &gzipResponseWriter{ResponseWriter: w, status: http.StatusOK}
		completed := false
		defer func() {
			if completed {
				gw.finish()
			}
		}()
		next.ServeHTTP(gw, r)
		completed = true
	})
}
