package httpapi

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
)

func TestStremioPlaybackRelayUsesFileLimitsAndSafeRangeHeaders(t *testing.T) {
	f, addon, conn := addonAPI(t)
	grant := createStremioAccess(t, f, model.ShareInput{Name: "Player", Scope: "all", Enabled: true, StreamPreferences: &model.StreamPreferences{}})
	settings, err := f.db.NetworkSettings(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	settings.Overrides["stremio:torbox"] = model.NetworkDirect
	if err := f.db.UpdateNetworkSettings(f.ctx, settings); err != nil {
		t.Fatal(err)
	}
	s := &server{options: Options{Store: f.db, AIOSource: addon}, files: make(chan struct{}, 1), streams: make(chan struct{}, 1), streamAuth: make(chan struct{}, 1)}
	status := http.StatusPartialContent
	var calls int
	s.fileClient = &http.Client{Transport: catalogFileRoundTrip(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Header.Get("Range") != "bytes=2-4" || req.Header.Get("If-Range") != "tag" || req.Header.Get("Accept-Encoding") != "identity" || req.Header.Get("Authorization")+req.Header.Get("Cookie")+req.Header.Get("Referer") != "" {
			t.Fatal("unexpected upstream headers", req.Header)
		}
		if deadline, ok := req.Context().Deadline(); !ok || time.Until(deadline) < time.Hour {
			t.Fatal("transfer limited by preparation timeout")
		}
		if len(s.files) != 1 {
			t.Fatal("missing transfer slot")
		}
		headers := http.Header{"Content-Type": {"video/mp4; charset=binary"}, "Content-Length": {"3"}, "Content-Range": {"bytes 2-4/6"}, "Accept-Ranges": {"bytes"}, "Set-Cookie": {"secret=x"}, "Content-Disposition": {"attachment"}, "Location": {"https://video.example/secret"}}
		if status == 416 {
			headers.Set("Content-Range", "bytes */6")
		}
		return &http.Response{StatusCode: status, Header: headers, Body: io.NopCloser(strings.NewReader("abc"))}, nil
	})}
	link := "https://video.example/secret"
	mux := http.NewServeMux()
	mux.HandleFunc("GET /stremio/{token}/play/{service}", s.aioProtect(func(w http.ResponseWriter, r *http.Request) {
		s.deliverStremioPlayback(w, r, link, nil)
	}))
	send := func(method string) *publicDeadlineRecorder {
		r := httptest.NewRequest(method, stremioAccessPath(grant)+"/play/torbox", nil)
		r.Header.Set("Authorization", "Bearer private")
		r.Header.Set("Cookie", "private=x")
		r.Header.Set("Referer", "https://addon.example/secret")
		r.Header.Set("Range", "bytes=2-4")
		r.Header.Set("If-Range", "tag")
		w := &publicDeadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
		mux.ServeHTTP(w, r)
		return w
	}
	w := send("GET")
	if w.Code != 206 || w.Body.String() != "abc" || w.Header().Get("Content-Type") != "video/mp4" || w.Header().Get("Content-Range") != "bytes 2-4/6" || w.Header().Get("Content-Disposition")+w.Header().Get("Set-Cookie")+w.Header().Get("Location") != "" || time.Until(w.deadline) < time.Hour {
		t.Fatal("unsafe or broken playback", w.Code, w.Header(), w.Body.String())
	}
	if w = send("HEAD"); w.Code != 206 || w.Body.Len() != 0 || w.Header().Get("Content-Length") != "3" {
		t.Fatal("HEAD failed", w.Code)
	}
	status = 416
	if w = send("GET"); w.Code != 416 || w.Header().Get("Content-Range") != "bytes */6" {
		t.Fatal("invalid range lost", w.Code)
	}
	s.files <- struct{}{}
	if w = send("GET"); w.Code != 429 || w.Header().Get("Location") != "" {
		t.Fatal("busy relay fell back to redirect", w.Code)
	}
	<-s.files
	link = "http://video.example/secret"
	if w = send("GET"); w.Code < 400 || calls != 3 || len(s.files) != 0 {
		t.Fatal("unsafe destination or leaked slot", w.Code, calls)
	}
	var active int
	if err := conn.QueryRow(f.ctx, "SELECT count(*) FROM aiosources.share_requests WHERE lease_until IS NOT NULL").Scan(&active); err != nil || active != 0 {
		t.Fatal("leaked playback lease", active, err)
	}
}

func TestStremioTrustedProxyFailureNeverExposesLink(t *testing.T) {
	f, _, _ := addonAPI(t)
	var calls atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "CONNECT" || r.Host != "1.1.1.1:443" {
			t.Error("wrong proxy destination", r.Method, r.Host)
		}
		calls.Add(1)
		w.WriteHeader(502)
	}))
	defer proxy.Close()
	settings, err := f.db.NetworkSettings(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	settings.Proxies = []model.NetworkProxy{{ID: "gateway", Name: "Gateway", URL: proxy.URL, Enabled: true}}
	settings.UserRouting = map[string]map[string]string{"alice": {"stremio:torbox": "gateway"}}
	settings.Overrides["downloads"] = model.NetworkClientDirect
	if err := f.db.UpdateNetworkSettings(f.ctx, settings); err != nil {
		t.Fatal(err)
	}
	s := &server{options: Options{Store: f.db}, fileClient: newCatalogFileClient(), files: make(chan struct{}, 1)}
	router := &outbound.Router{Settings: f.db.NetworkSettingsCached}
	s.fileClient.Transport = router.Transport("downloads", s.fileClient.Transport.(*http.Transport))
	defer s.fileClient.CloseIdleConnections()
	send := func(actor model.NetworkActor, link string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/play", nil).WithContext(f.ctx)
		r.SetPathValue("service", "torbox")
		w := httptest.NewRecorder()
		r, cancel, ok := withStremioTimeout(w, r, 5*time.Second)
		if !ok {
			t.Fatal("setup failed")
		}
		defer cancel()
		r = r.WithContext(outbound.WithActor(r.Context(), actor))
		s.deliverStremioPlayback(w, r, link, func(context.Context) bool { return true })
		return w
	}
	link := "https://1.1.1.1/secret"
	if w := send(model.NetworkActor{Role: model.NetworkAudiencePublic}, link); w.Code != 307 || w.Header().Get("Location") != link || calls.Load() != 0 {
		t.Fatal("public playback was relayed")
	}
	actor := model.NetworkActor{Role: model.NetworkAudienceTrusted, UserID: "alice"}
	for _, url := range []string{"https://127.0.0.1/secret", link} {
		w := send(actor, url)
		if w.Code < 400 || w.Header().Get("Location") != "" || strings.Contains(w.Body.String(), "secret") {
			t.Fatal("provider link exposed", w.Code)
		}
	}
	if calls.Load() != 1 {
		t.Fatal("wrong number of CONNECT requests", calls.Load())
	}
}
