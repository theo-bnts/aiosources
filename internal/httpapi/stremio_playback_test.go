package httpapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/stremio"
)

func TestStremioDefaultPlaybackRelayUsesFileLimitsAndSafeRangeHeaders(t *testing.T) {
	f, addon, conn := addonAPI(t)
	grant := createStremioAccess(t, f, model.ShareInput{Name: "Player", Scope: "all", Enabled: true, StreamPreferences: &model.StreamPreferences{}})
	s := &server{options: Options{Store: f.db, AIOSources: addon}, files: make(chan struct{}, 1), streams: make(chan struct{}, 1), streamAuth: make(chan struct{}, 1)}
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
		s.playStremio(w, r, "private", true, func(context.Context) (string, error) { return link, nil }, func() bool { return true })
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
	f, addon, _ := addonAPI(t)
	var calls atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "CONNECT" || r.Host != "1.1.1.1:443" {
			t.Error("wrong proxy destination", r.Method, r.Host)
		}
		calls.Add(1)
		w.WriteHeader(502)
	}))
	defer proxy.Close()
	settings, err := f.db.Connections.NetworkSettings(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	settings.Proxies = []model.NetworkProxy{{ID: "gateway", Name: "Gateway", URL: proxy.URL, Enabled: true}}
	settings.UserRouting = map[string]map[string]string{"alice": {"debrid:torbox": "gateway"}}
	settings.Overrides["download:torbox"] = model.NetworkClientDirect
	if err := f.db.Connections.UpdateNetworkSettings(f.ctx, settings); err != nil {
		t.Fatal(err)
	}
	s := &server{options: Options{Store: f.db, AIOSources: addon}, fileClient: newCatalogFileClient(), files: make(chan struct{}, 1)}
	router := &outbound.Router{Settings: f.db.Connections.NetworkSettingsCached}
	s.fileClient.Transport = router.Transport("", s.fileClient.Transport.(*http.Transport))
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
		s.playStremio(w, r, "trusted", true, func(context.Context) (string, error) { return link, nil }, func() bool { return true })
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

func TestStremioExplainsAndRecordsPlaybackThatCannotBeDelivered(t *testing.T) {
	f, addon, conn := addonAPI(t)
	hash := strings.Repeat("a", 40)
	if err := f.db.Metadata.Videos.SaveAIOWork(f.ctx, model.AIOWork{Type: "movie", TMDB: "101", IMDb: "tt1234567", Titles: []string{"Example Movie"}, Years: []int{2021}}, []string{"example movie"}); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(f.ctx, `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('source','one',jsonb_build_object('title','Example.Movie.2021','info_hash',$1::text,'imdb_id','tt1234567'))`, hash); err != nil {
		t.Fatal(err)
	}
	if err := addon.Identification.Match(f.ctx); err != nil {
		t.Fatal(err)
	}
	if err := addon.Vault.Put(f.ctx, "exampleKey", "synthetic-key"); err != nil {
		t.Fatal(err)
	}
	config, _ := f.db.AIOConfig(f.ctx)
	config.Trackers = map[string]model.AIOTracker{"source": {Private: false}}
	config.TorBoxSecret = "exampleKey"
	if err := f.db.SetAIOConfig(f.ctx, config); err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/torrents/createtorrent":
			fmt.Fprintf(w, `{"success":true,"data":{"torrent_id":7,"hash":"%s"}}`, hash)
		case "/torrents/mylist":
			fmt.Fprintf(w, `{"success":true,"data":{"hash":"%s","download_finished":true,"download_present":true,"files":[{"id":3,"name":"Example.Movie.mp4","size":100}]}}`, hash)
		case "/torrents/requestdl":
			fmt.Fprint(w, `{"success":true,"data":"https://video.example/secret"}`)
		default:
			t.Error("unexpected provider request", r.URL.Path)
		}
	}))
	defer upstream.Close()
	addon.Providers.TBBase = upstream.URL
	grant := createStremioAccess(t, f, model.ShareInput{Name: "Player", Scope: "all", Enabled: true, StreamPreferences: &model.StreamPreferences{}})
	s := &server{options: Options{Store: f.db, AIOSources: addon}, files: make(chan struct{}, 1), streams: make(chan struct{}, 1), streamAuth: make(chan struct{}, 1)}
	mux := http.NewServeMux()
	s.registerStremioRoutes(mux)
	path := stremioAccessPath(grant) + "/play/torbox/source/one/movie/tt1234567"
	answer := func(status int) func(context.CancelFunc) (*http.Response, error) {
		return func(context.CancelFunc) (*http.Response, error) {
			return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"video/mp4"}}, Body: io.NopCloser(strings.NewReader("movie"))}, nil
		}
	}
	for _, tc := range []struct {
		name          string
		host          func(context.CancelFunc) (*http.Response, error)
		busy, stale   bool
		status        int
		video, code   string
		outcome, logs string
	}{
		{name: "played", host: answer(200), status: 200, outcome: "results"},
		{name: "range past the end", host: answer(416), status: 416, outcome: "results"},
		{name: "file refused", host: answer(403), status: 200, video: "release_unavailable", code: "invalid_response", outcome: "failed", logs: "parse"},
		{name: "file missing", host: answer(404), status: 200, video: "release_unavailable", code: "not_found", outcome: "failed", logs: "not_found"},
		{name: "host unreachable", host: func(context.CancelFunc) (*http.Response, error) { return nil, errors.New("private route detail") }, status: 200, video: "provider_unavailable", code: "invalid_response", outcome: "failed", logs: "parse"},
		{name: "player left", host: func(leave context.CancelFunc) (*http.Response, error) { leave(); return nil, context.Canceled }, status: 503, outcome: "cancelled"},
		{name: "server full", busy: true, status: 429, outcome: "busy"},
		{name: "release removed", stale: true, status: 200, video: "release_unavailable", code: "release_unavailable", outcome: "invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := conn.Exec(f.ctx, "DELETE FROM aiosources.stremio_requests"); err != nil {
				t.Fatal(err)
			}
			if _, err := conn.Exec(f.ctx, "DELETE FROM aiosources.activity_logs WHERE kind='debrid.playback_failed'"); err != nil {
				t.Fatal(err)
			}
			if tc.stale {
				if _, err := conn.Exec(f.ctx, "DELETE FROM aiosources.torrents WHERE source_id='one'"); err != nil {
					t.Fatal(err)
				}
			}
			if tc.busy {
				s.files <- struct{}{}
				defer func() { <-s.files }()
			}
			ctx, leave := context.WithCancel(f.ctx)
			defer leave()
			s.fileClient = &http.Client{Transport: catalogFileRoundTrip(func(*http.Request) (*http.Response, error) {
				if tc.host == nil {
					t.Error("the file host was called")
					return nil, context.Canceled
				}
				return tc.host(leave)
			})}
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil).WithContext(ctx))
			if w.Code != tc.status || w.Header().Get("X-AIOSources-Error-Code") != tc.code || strings.Contains(w.Body.String(), "secret") || strings.Contains(w.Body.String(), "private") {
				t.Errorf("got %d %q, want %d %q", w.Code, w.Header().Get("X-AIOSources-Error-Code"), tc.status, tc.code)
			}
			if tc.video != "" {
				if video, _ := stremio.ErrorVideo(tc.video); !bytes.Equal(w.Body.Bytes(), video) {
					t.Errorf("the failure is not explained by the %s video", tc.video)
				}
			}
			var outcome, logs string
			if err := conn.QueryRow(f.ctx, "SELECT outcome FROM aiosources.stremio_requests").Scan(&outcome); err != nil || outcome != tc.outcome {
				t.Errorf("history says %q, want %q (%v)", outcome, tc.outcome, err)
			}
			if err := conn.QueryRow(f.ctx, "SELECT coalesce(string_agg(data->>'failure_code',','),'') FROM aiosources.activity_logs WHERE kind='debrid.playback_failed'").Scan(&logs); err != nil || logs != tc.logs {
				t.Errorf("logs say %q, want %q (%v)", logs, tc.logs, err)
			}
			if !tc.busy && len(s.files) != 0 {
				t.Error("leaked transfer slot")
			}
		})
	}
}
