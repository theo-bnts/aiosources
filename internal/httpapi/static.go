package httpapi

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"html"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"
)

type cachedStaticAsset struct {
	raw         []byte
	gzipped     []byte
	etag        string
	gzipETag    string
	contentType string
}

func isCompressibleStaticExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".html", ".js", ".mjs", ".css", ".svg", ".json", ".txt", ".xml", ".webmanifest":
		return true
	default:
		return false
	}
}

func detectStaticContentType(name string, raw []byte) string {
	if path.Ext(name) == ".webmanifest" {
		return "application/manifest+json" // Unknown to the MIME table of Go.
	}
	if ext := path.Ext(name); ext != "" {
		if ctype := mime.TypeByExtension(ext); ctype != "" {
			return ctype
		}
	}
	return http.DetectContentType(raw)
}

func buildStaticAsset(name string, raw []byte) *cachedStaticAsset {
	sum := sha256.Sum256(raw)
	tag := hex.EncodeToString(sum[:16])
	asset := &cachedStaticAsset{
		raw:         raw,
		etag:        `"` + tag + `"`,
		contentType: detectStaticContentType(name, raw),
	}
	if len(raw) >= 512 && isCompressibleStaticExt(path.Ext(name)) {
		var buf bytes.Buffer
		if gz, err := gzip.NewWriterLevel(&buf, gzip.DefaultCompression); err == nil {
			if _, wErr := gz.Write(raw); wErr == nil && gz.Close() == nil && buf.Len() < len(raw) {
				asset.gzipped = buf.Bytes()
				asset.gzipETag = `"` + tag + `-gz"`
			}
		}
	}
	return asset
}

// A client-side fallback can be reached through an incomplete private link.
// Preserve any stricter policy already set by the request middleware.
func setStaticCacheControl(h http.Header, name string) {
	if h.Get("Cache-Control") != "" {
		return
	}
	switch {
	case name == "index.html":
		h.Set("Cache-Control", "no-cache")
	case strings.HasPrefix(name, "assets/"):
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	default:
		h.Set("Cache-Control", "public, max-age=3600")
	}
}

func serveCachedStaticAsset(w http.ResponseWriter, r *http.Request, name string, modTime time.Time, asset *cachedStaticAsset) {
	setStaticCacheControl(w.Header(), name)
	if asset.gzipped != nil {
		w.Header().Add("Vary", "Accept-Encoding")
		if r.Header.Get("Range") == "" && acceptsGzip(r) {
			w.Header().Set("Content-Type", asset.contentType)
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Set("ETag", asset.gzipETag)
			http.ServeContent(w, r, name, modTime, bytes.NewReader(asset.gzipped))
			return
		}
	}
	w.Header().Set("Content-Type", asset.contentType)
	w.Header().Set("ETag", asset.etag)
	http.ServeContent(w, r, name, modTime, bytes.NewReader(asset.raw))
}

// indexable, when set, lifts the search engine exclusion set by securityHeaders.
func staticFrontend(frontend fs.FS, origin, version string, indexable func(*http.Request) bool) http.Handler {
	origin = sharePreviewOrigin(origin)
	if version == "" {
		version = "dev"
	}
	version = html.EscapeString(version)

	// Pre-render immutable index.html (embedded production assets have zero
	// ModTime) and lazily cache pre-gzipped static assets with strong ETags so
	// browsers receive 304 Not Modified and 3.5x smaller payloads with zero
	// per-request compression CPU.
	var immutable bool
	var cachedIndex *cachedStaticAsset
	if info, err := fs.Stat(frontend, "index.html"); err == nil && info.ModTime().IsZero() {
		if raw, readErr := fs.ReadFile(frontend, "index.html"); readErr == nil {
			raw = bytes.ReplaceAll(raw, []byte("__AIOSOURCES_PUBLIC_ORIGIN__"), []byte(origin))
			raw = bytes.ReplaceAll(raw, []byte("__AIOSOURCES_VERSION__"), []byte(version))
			cachedIndex = buildStaticAsset("index.html", raw)
			immutable = true
		}
	}
	var assets sync.Map // map[string]*cachedStaticAsset (immutable FS only)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if indexable != nil && indexable(r) {
			w.Header().Del("X-Robots-Tag")
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "" || name == "." {
			name = "index.html"
		}
		if !fs.ValidPath(name) || strings.Contains(name, "\\") {
			http.NotFound(w, r)
			return
		}
		if immutable {
			if name == "index.html" && cachedIndex != nil {
				serveCachedStaticAsset(w, r, "index.html", time.Time{}, cachedIndex)
				return
			}
			if val, ok := assets.Load(name); ok {
				serveCachedStaticAsset(w, r, name, time.Time{}, val.(*cachedStaticAsset))
				return
			}
		}

		file, err := frontend.Open(name)
		if err != nil {
			// Only client navigation routes get the SPA entrypoint, never missing assets.
			if path.Ext(name) != "" || strings.HasPrefix(name, "assets/") {
				http.NotFound(w, r)
				return
			}
			name = "index.html"
			if immutable && cachedIndex != nil {
				serveCachedStaticAsset(w, r, "index.html", time.Time{}, cachedIndex)
				return
			}
			file, err = frontend.Open(name)
		}
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil || info.IsDir() {
			http.NotFound(w, r)
			return
		}
		if name == "index.html" {
			// Social crawlers read the initial HTML without running JavaScript.
			// Use only the configured origin, never request paths, query strings,
			// forwarded headers or a visitor's credential-bearing URL.
			data, err := io.ReadAll(file)
			if err != nil {
				http.Error(w, "Asset read failed", http.StatusInternalServerError)
				return
			}
			data = bytes.ReplaceAll(data, []byte("__AIOSOURCES_PUBLIC_ORIGIN__"), []byte(origin))
			data = bytes.ReplaceAll(data, []byte("__AIOSOURCES_VERSION__"), []byte(version))
			serveCachedStaticAsset(w, r, name, info.ModTime(), buildStaticAsset(name, data))
			return
		}
		if immutable && info.Size() <= 4<<20 {
			data, err := io.ReadAll(file)
			if err != nil {
				http.Error(w, "Asset read failed", http.StatusInternalServerError)
				return
			}
			asset := buildStaticAsset(name, data)
			assets.Store(name, asset)
			serveCachedStaticAsset(w, r, name, time.Time{}, asset)
			return
		}
		setStaticCacheControl(w.Header(), name)
		if seeker, ok := file.(io.ReadSeeker); ok {
			http.ServeContent(w, r, name, info.ModTime(), seeker)
			return
		}
		// An arbitrary fs.FS need not provide Seek; production embed.FS does.
		data, err := io.ReadAll(file)
		if err != nil {
			http.Error(w, "Asset read failed", http.StatusInternalServerError)
			return
		}
		http.ServeContent(w, r, name, info.ModTime(), bytes.NewReader(data))
	})
}
