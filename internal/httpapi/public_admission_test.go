package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/inbound"
	"github.com/theo-bnts/aiosources/internal/model"
)

func TestPublicQuotasUseTrustedVisitorAddressesAndSeparateRequestFamilies(t *testing.T) {
	resolver, err := inbound.New(&model.IncomingNetwork{Enabled: true, IPHeader: "CF-Connecting-IP", Format: "single", TrustedProxies: []string{"10.0.0.2"}})
	if err != nil {
		t.Fatal(err)
	}
	a := &publicAdmission{policy: func(context.Context) (requestPolicy, error) {
		return requestPolicy{clients: resolver, limits: model.PublicLimits{SetupPerMinute: 2, RequestsPerMinute: 3, Concurrent: 5}}, nil
	}}
	for _, peer := range []string{"10.0.0.2:1234", "192.0.2.5:1234"} {
		for i := range 6 {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = peer
			r.Header.Set("CF-Connecting-IP", fmt.Sprintf("203.0.113.%d", i%2))
			release, retry, err := a.reserve(r, publicSetup)
			want := i < 4
			if peer == "192.0.2.5:1234" {
				want = i < 2
			}
			if err != nil || (release != nil) != want {
				t.Fatal("visitor quotas were shared or spoofed", i, peer)
			}
			if release != nil {
				release()
			} else if retry < 1 || retry > 60 {
				t.Fatal("invalid retry deadline")
			}
		}
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.0.0.2:1234"
	r.Header.Set("CF-Connecting-IP", "203.0.113.0")
	for range 20 {
		release, _, err := a.reserve(r, publicConfig)
		if err != nil || release == nil {
			t.Fatal("homepage refresh consumed setup quota")
		}
		release()
	}
	for i := range 4 {
		release, _, err := a.reserve(r, publicAddon)
		if err != nil || (release != nil) != (i < 3) {
			t.Fatal("addon and setup quotas are not independent")
		}
		if release != nil {
			release()
		}
	}
}

func TestPublicConcurrencyUpdatesDoNotDropActiveSlots(t *testing.T) {
	limits := model.DefaultPublicLimits()
	a := &publicAdmission{policy: func(context.Context) (requestPolicy, error) { return requestPolicy{limits: limits}, nil }}
	r := httptest.NewRequest("GET", "/", nil)
	var releases []func()
	for range 50 {
		release, _, _ := a.reserve(r, publicConfig)
		if release == nil {
			t.Fatal("default capacity is below 50")
		}
		releases = append(releases, release)
	}
	if release, retry, _ := a.reserve(r, publicConfig); release != nil || retry != 1 {
		t.Fatal("capacity was exceeded")
	}
	limits.Concurrent = 1
	for _, release := range releases[:49] {
		release()
		release()
	}
	if release, _, _ := a.reserve(r, publicConfig); release != nil {
		t.Fatal("lowering the limit released an active request")
	}
	releases[49]()
	release, _, _ := a.reserve(r, publicConfig)
	if release == nil {
		t.Fatal("capacity did not recover after release")
	}
	release()
	limits.Concurrent = 2
	var wg sync.WaitGroup
	for range 100 {
		wg.Go(func() {
			release, _, _ := a.reserve(r, publicConfig)
			if release != nil {
				release()
			}
		})
	}
	wg.Wait()
	if a.inflight != 0 {
		t.Fatal("concurrent admission leaked slots")
	}
}

func TestPublicAdmissionFailsClosedWhenSettingsCannotBeRead(t *testing.T) {
	a := &publicAdmission{policy: func(context.Context) (requestPolicy, error) {
		return requestPolicy{}, errors.New("private database diagnostic")
	}}
	w := httptest.NewRecorder()
	if _, ok := a.enter(w, httptest.NewRequest("GET", "/", nil), publicAddon); ok || w.Code != 503 {
		t.Fatal("unavailable policy was ignored")
	}
	if a.inflight != 0 || len(a.windows) != 0 {
		t.Fatal("failed admission consumed a slot")
	}
}

func TestPublicMinuteLimitsCanBeDisabledIndependently(t *testing.T) {
	for _, unlimited := range []publicRequest{publicSetup, publicAddon} {
		limits := model.PublicLimits{SetupPerMinute: 1, RequestsPerMinute: 1, Concurrent: 1}
		if unlimited == publicSetup {
			limits.SetupPerMinute = 0
		} else {
			limits.RequestsPerMinute = 0
		}
		a := &publicAdmission{policy: func(context.Context) (requestPolicy, error) { return requestPolicy{limits: limits}, nil }}
		r := httptest.NewRequest("GET", "/", nil)
		for range 150 {
			release, _, err := a.reserve(r, unlimited)
			if err != nil || release == nil {
				t.Fatal("disabled minute limit still rejected a request", unlimited, err)
			}
			release()
		}
		if len(a.windows) != 0 {
			t.Fatal("an unlimited request allocated visitor counters")
		}
		limited := publicSetup
		if unlimited == publicSetup {
			limited = publicAddon
		}
		release, _, err := a.reserve(r, limited)
		if err != nil || release == nil {
			t.Fatal("independent limited request was rejected", err)
		}
		release()
		if release, _, _ = a.reserve(r, limited); release != nil {
			t.Fatal("disabling one family removed the other family's limit")
		}
	}
}

func TestUnlimitedPublicRequestsIgnoreBoundedVisitorCounterCapacity(t *testing.T) {
	limits := model.PublicLimits{SetupPerMinute: 1}
	a := &publicAdmission{policy: func(context.Context) (requestPolicy, error) { return requestPolicy{limits: limits}, nil }, windows: map[string]loginWindow{}}
	for i := range 8192 {
		a.windows[fmt.Sprint(i)] = loginWindow{attempts: 1, until: time.Now().Add(time.Minute)}
	}
	r := httptest.NewRequest("GET", "/", nil)
	var releases []func()
	for range 75 {
		release, _, err := a.reserve(r, publicAddon)
		if err != nil || release == nil {
			t.Fatal("an unlimited request was rejected by a disabled limit or unrelated counters", err)
		}
		releases = append(releases, release)
	}
	limits.Concurrent = 1
	if release, _, _ := a.reserve(r, publicAddon); release != nil {
		t.Fatal("enabling concurrency lost requests admitted while it was disabled")
	}
	for _, release := range releases {
		release()
	}
	release, _, err := a.reserve(r, publicAddon)
	if err != nil || release == nil {
		t.Fatal("concurrency did not recover after active requests finished", err)
	}
	release()
	if a.inflight != 0 || len(a.windows) != 8192 {
		t.Fatal("unlimited traffic leaked slots or allocated visitor counters")
	}
}

func TestHeldPublicSetupBodiesDoNotBlockOtherVisitors(t *testing.T) {
	f, _, _ := addonAPI(t)
	if saved := f.request("PUT", "/api/public-access", `{"revision":1,"enabled":true,"search_enabled":true,"stremio_enabled":true}`, true, ""); saved.Code != http.StatusNoContent {
		t.Fatal(saved.Code, saved.Body)
	}
	started, release := make(chan struct{}, 50), make(chan struct{})
	var held sync.WaitGroup
	for i := range 50 {
		held.Go(func() {
			r := httptest.NewRequest("POST", "/api/public/install", nil).WithContext(f.ctx)
			r.Body = &heldAuthenticationBody{started: started, release: release, reader: strings.NewReader("{}")}
			r.RemoteAddr = fmt.Sprintf("198.51.100.%d:4000", i/10+1)
			r.Header.Set("Origin", "https://addon.example")
			r.Header.Set("Content-Type", "application/json")
			f.handler.ServeHTTP(httptest.NewRecorder(), r)
		})
	}
	defer held.Wait()
	defer close(release)
	for range 50 {
		select {
		case <-started:
		case <-time.After(10 * time.Second):
			t.Fatal("setup requests did not reach their body")
		}
	}
	r := httptest.NewRequest("GET", "/api/public/config", nil).WithContext(f.ctx)
	r.RemoteAddr = "203.0.113.7:4000"
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatal("held bodies used every public slot", w.Code, w.Body)
	}
}

type readDeadlineRecorder struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
}

func (w *readDeadlineRecorder) SetReadDeadline(deadline time.Time) error {
	w.deadlines = append(w.deadlines, deadline)
	return nil
}

func TestAdmittedBodiesHaveAShortReadDeadlineThatEndsWithTheBody(t *testing.T) {
	for body, complete := range map[string]bool{"{}": true, "{": false} {
		r := httptest.NewRequest("POST", "/", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := &readDeadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
		if decodeAdmittedJSON(w, r, &struct{}{}, 1024) != complete {
			t.Fatal("unexpected decoding result", body)
		}
		if remaining := time.Until(w.deadlines[0]); remaining <= 0 || remaining > admittedBodyTimeout {
			t.Fatal("body read is not bounded", remaining)
		}
		// Discarding an incomplete body must stay bounded too.
		if cleared := len(w.deadlines) == 2 && w.deadlines[1].IsZero(); cleared != complete {
			t.Fatal("deadline does not match the state of the body", body, w.deadlines)
		}
	}
}
