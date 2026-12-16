package httpapi

import (
	"bytes"
	"context"
	"errors"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/aiosource"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/store"
)

// Only authenticated playback handlers supply a resolved debrid link here.
func (s *server) deliverStremioPlayback(w http.ResponseWriter, r *http.Request, link string, recheck func(context.Context) bool) {
	setup := r.Context()
	target := "stremio:" + r.PathValue("service")
	actor := outbound.ActorFrom(setup)
	settings, err := s.options.Store.NetworkSettingsCached(setup)
	if err != nil {
		respondError(w, err)
		return
	}
	if settings.RouteFor(actor, target) == model.NetworkClientDirect {
		http.Redirect(w, r, link, http.StatusTemporaryRedirect)
		return
	}
	if !model.IsStremioTarget(target) || !validCatalogFileURL(link) {
		respondError(w, aiosource.ErrInvalidResponse)
		return
	}
	select {
	case s.files <- struct{}{}:
		defer func() { <-s.files }()
	default:
		w.Header().Set("Retry-After", "1")
		writeError(w, http.StatusTooManyRequests, "Server download capacity reached. Try again shortly.")
		return
	}
	hours, err := s.options.Store.RuntimeValue(setup, "downloads", "duration_hours")
	if err != nil {
		respondError(w, err)
		return
	}
	parent, ok := setup.Value(stremioParentKey{}).(context.Context)
	if !ok {
		parent = setup
	}
	ctx, cancel := context.WithTimeout(outbound.WithActor(parent, actor), time.Duration(hours)*time.Hour)
	defer cancel()
	w.Header().Set("Access-Control-Expose-Headers", "Accept-Ranges, Content-Range, ETag")
	stop := context.AfterFunc(setup, cancel)
	defer stop()
	response := s.openFileResponse(outbound.WithTarget(ctx, target), w, r, link)
	if response == nil {
		return
	}
	defer response.Body.Close()
	if recheck != nil && !recheck(setup) {
		return
	}
	if access, ok := setup.Value(privateConnectionContextKey{}).(*store.CatalogDownload); ok {
		if err := access.RenewPlayback(setup); err != nil {
			privateConnectionError(w, err)
			return
		}
		go keepPlaybackLease(ctx, cancel, access)
	}
	if !stop() || setup.Err() != nil {
		respondError(w, context.DeadlineExceeded)
		return
	}
	deadline, _ := ctx.Deadline()
	if err := http.NewResponseController(w).SetWriteDeadline(deadline); err != nil && !errors.Is(err, http.ErrNotSupported) {
		respondError(w, err)
		return
	}
	// Never serve active provider content on the instance origin.
	contentType := "application/octet-stream"
	if kind, _, err := mime.ParseMediaType(response.Header.Get("Content-Type")); err == nil && (strings.HasPrefix(kind, "video/") || strings.HasPrefix(kind, "audio/")) {
		contentType = kind
	}
	w.Header().Set("Content-Type", contentType)
	setFileHeaders(w, response)
	w.WriteHeader(response.StatusCode)
	if r.Method != http.MethodHead {
		copyFileBody(w, response.Body, nil)
	}
}

func requestWantsJSON(r *http.Request) bool {
	accept := r.Header.Get("Accept")
	if accept == "" {
		return false
	}
	wantsJSON := false
	for part := range strings.SplitSeq(accept, ",") {
		mediaType, _, _ := strings.Cut(part, ";")
		mediaType = strings.ToLower(strings.TrimSpace(mediaType))
		switch mediaType {
		case "*/*", "video/*", "video/mp4", "application/octet-stream":
			return false
		case "application/json":
			wantsJSON = true
		}
	}
	return wantsJSON
}

func serveStremioErrorVideoBytes(w http.ResponseWriter, r *http.Request, name string, data []byte, cacheControl string) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Expose-Headers", "Accept-Ranges, Content-Range, Content-Length")
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", cacheControl)
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}

func (s *server) stremioErrorVideo(w http.ResponseWriter, r *http.Request) {
	slug, ok := strings.CutSuffix(r.PathValue("video"), ".mp4")
	if !ok {
		stremioNotFound(w, r)
		return
	}
	data, ok := aiosource.StremioErrorVideo(slug)
	if !ok {
		stremioNotFound(w, r)
		return
	}
	serveStremioErrorVideoBytes(w, r, slug+".mp4", data, "public, max-age=3600")
}

func serveStremioPlaybackError(w http.ResponseWriter, r *http.Request, err error, hideErrors bool) bool {
	code, slug, retryAfter, ok := aiosource.StremioPlaybackErrorInfo(err)
	if !ok || hideErrors || requestWantsJSON(r) {
		return false
	}
	data, found := aiosource.StremioErrorVideo(slug)
	if !found {
		return false
	}
	w.Header().Set("X-AIOSources-Error-Code", code)
	if retryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
	}
	serveStremioErrorVideoBytes(w, r, slug+".mp4", data, "no-store")
	return true
}

func keepPlaybackLease(ctx context.Context, cancel context.CancelFunc, access *store.CatalogDownload) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			check, done := context.WithTimeout(ctx, 10*time.Second)
			err := access.RenewPlayback(check)
			done()
			if err != nil {
				cancel()
				return
			}
		}
	}
}
