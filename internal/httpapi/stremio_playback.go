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

	"github.com/theo-bnts/aiosources/internal/debrid"
	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/store"
	"github.com/theo-bnts/aiosources/internal/stremio"
)

// stremioFile is a resolved debrid link. When this server relays it, the file is
// already open, so a host that refuses it is answered like any other failure.
type stremioFile struct {
	link     string
	response *http.Response
	ctx      context.Context
	cancel   context.CancelFunc
	close    func()
}

// playStremio resolves and opens one stream, then delivers it if the access
// still allows it. Only authenticated playback handlers call it.
func (s *server) playStremio(w http.ResponseWriter, r *http.Request, origin string, hideErrors bool, resolve func(context.Context) (string, error), allowed func() bool) {
	var file *stremioFile
	_, err := s.options.AIOSources.Player.TracePlayback(r.Context(), origin, r.PathValue("service"), r.PathValue("type"), r.PathValue("id"), func(ctx context.Context) (string, error) {
		link, err := resolve(ctx)
		if err == nil {
			file, err = s.openStremioFile(r, link)
		}
		return link, err
	})
	if err != nil {
		if serveStremioPlaybackError(w, r, err, hideErrors) {
			return
		}
		if errors.Is(err, debrid.ErrPending) {
			w.Header().Set("Retry-After", "10")
			writeError(w, http.StatusTooEarly, "Torrent is not ready yet. Try again shortly.")
			return
		}
		respondError(w, err)
		return
	}
	defer file.close()
	if allowed() {
		s.deliverStremioFile(w, r, file)
	}
}

func (s *server) openStremioFile(r *http.Request, link string) (*stremioFile, error) {
	setup := r.Context()
	service := r.PathValue("service")
	target := "stremio:" + service
	actor := outbound.ActorFrom(setup)
	settings, err := s.options.Store.Connections.NetworkSettingsCached(setup)
	if err != nil {
		return nil, err
	}
	if settings.RouteFor(actor, target) == model.NetworkClientDirect {
		return &stremioFile{link: link, close: func() {}}, nil
	}
	hours, err := s.options.Store.Runtime.RuntimeValue(setup, "downloads", "duration_hours")
	if err != nil {
		return nil, err
	}
	select {
	case s.files <- struct{}{}:
	default:
		return nil, errTransferCapacity
	}
	parent, ok := setup.Value(stremioParentKey{}).(context.Context)
	if !ok {
		parent = setup
	}
	ctx, cancel := context.WithTimeout(outbound.WithActor(parent, actor), time.Duration(hours)*time.Hour)
	stop := context.AfterFunc(setup, cancel)
	response, err := s.openRelayedFile(outbound.WithTarget(ctx, target), r, link)
	stop()
	if interrupted := setup.Err(); interrupted != nil {
		err = interrupted
	}
	release := func() {
		if response != nil {
			response.Body.Close()
		}
		cancel()
		<-s.files
	}
	if err != nil {
		release()
		s.options.AIOSources.Player.RecordDeliveryFailure(service, err)
		return nil, err
	}
	return &stremioFile{response: response, ctx: ctx, cancel: cancel, close: release}, nil
}

func (s *server) openRelayedFile(ctx context.Context, r *http.Request, link string) (*http.Response, error) {
	if !validCatalogFileURL(link) {
		return nil, debrid.ItemFailure(outbound.ErrInvalidResponse)
	}
	return s.openFile(ctx, r, link)
}

func (s *server) deliverStremioFile(w http.ResponseWriter, r *http.Request, file *stremioFile) {
	if file.response == nil {
		http.Redirect(w, r, file.link, http.StatusTemporaryRedirect)
		return
	}
	w.Header().Set("Access-Control-Expose-Headers", "Accept-Ranges, Content-Range, ETag")
	if access, ok := r.Context().Value(privateConnectionContextKey{}).(*store.CatalogDownload); ok {
		if err := access.RenewPlayback(r.Context()); err != nil {
			privateConnectionError(w, err)
			return
		}
		go keepPlaybackLease(file.ctx, file.cancel, access)
	}
	response := file.response
	if response.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		writeRangeNotSatisfiable(w, response)
		return
	}
	deadline, _ := file.ctx.Deadline()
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

func (s *server) stremioErrorVideo(w http.ResponseWriter, r *http.Request, video string) {
	slug, ok := strings.CutSuffix(video, ".mp4")
	if !ok {
		stremioNotFound(w, r)
		return
	}
	data, ok := stremio.ErrorVideo(slug)
	if !ok {
		stremioNotFound(w, r)
		return
	}
	serveStremioErrorVideoBytes(w, r, slug+".mp4", data, "public, max-age=3600")
}

func serveStremioPlaybackError(w http.ResponseWriter, r *http.Request, err error, hideErrors bool) bool {
	code, slug, retryAfter, ok := stremio.PlaybackErrorInfo(err)
	if !ok || hideErrors || requestWantsJSON(r) {
		return false
	}
	data, found := stremio.ErrorVideo(slug)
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
