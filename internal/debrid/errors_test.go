package debrid

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/release"
)

func TestProviderFailuresKeepSafeCategoriesAndNeverRetainPayloads(t *testing.T) {
	for _, tc := range []struct {
		service, apiCode, category string
		status                     int
	}{
		{"alldebrid", "MAGNET_TOO_MANY", "account_limit", 200},
		{"alldebrid", "MAGNET_TOO_MANY_ACTIVE", "account_limit", 429},
		{"alldebrid", "MAGNET_MUST_BE_PREMIUM", "subscription", 200},
		{"alldebrid", "MAGNET_TOO_LARGE", "file_too_large", 200},
		{"alldebrid", "MAGNET_INVALID_URI", "invalid_torrent", 200},
		{"alldebrid", "MAGNET_INVALID_ID", "not_found", 200},
		{"alldebrid", "MAGNET_PROCESSING_COOLDOWN", "transfer_failed", 200},
		{"alldebrid", "MAGNET_LINKS_REMOVED", "transfer_failed", 200},
		{"alldebrid", "MAGNET_UPLOAD_FAILED", "transfer_failed", 200},
		{"alldebrid", "MAGNET_INTERNAL_ERROR", "transfer_failed", 200},
		{"alldebrid", "MAGNET_PROCESSING_FAILED", "transfer_failed", 200},
		{"alldebrid", "LINK_TEMPORARY_UNAVAILABLE", "provider_error", 200},
		{"alldebrid", "MAINTENANCE", "provider_unavailable", 503},
		{"alldebrid", "AUTH_BAD_APIKEY", "authentication", 200},
		{"alldebrid", "AUTH_BLOCKED", "address_blocked", 200},
		{"alldebrid", "NO_SERVER", "address_blocked", 200},
		{"alldebrid", "MAGNET_NO_SERVER", "address_blocked", 200},
		{"alldebrid", "AUTH_BAD_APIKEY", "rate_limit", 429},
		{"torbox", "ACTIVE_LIMIT", "account_limit", 400},
		{"torbox", "MONTHLY_LIMIT", "account_limit", 400},
		{"torbox", "DAILY_BANDWIDTH_LIMIT_EXCEEDED", "account_limit", 429},
		{"torbox", "COOLDOWN_LIMIT", "rate_limit", 400},
		{"torbox", "COOLDOWN_LIMIT", "rate_limit", 200},
		{"torbox", "PLAN_RESTRICTED_FEATURE", "subscription", 403},
		{"torbox", "DOWNLOAD_TOO_LARGE", "file_too_large", 400},
		{"torbox", "BOZO_TORRENT", "invalid_torrent", 400},
		{"torbox", "ITEM_NOT_ALLOWED", "invalid_torrent", 403},
		{"torbox", "ITEM_NOT_FOUND", "not_found", 400},
		{"torbox", "ITEM_NOT_FOUND", "not_found", 200},
		{"torbox", "DOWNLOAD_NOT_CACHED", "not_cached", 400},
		{"torbox", "DOWNLOAD_NOT_CACHED", "not_cached", 200},
		{"torbox", "BAD_TOKEN", "authentication", 403},
		{"torbox", "DATABASE_ERROR", "provider_unavailable", 500},
		{"torbox", "ITEM_NOT_FOUND", "provider_unavailable", 500},
		{"torbox", "DOWNLOAD_SERVER_ERROR", "transfer_failed", 500},
		{"torbox", "NO_SERVERS_AVAILABLE_ERROR", "provider_unavailable", 503},
		{"torbox", "synthetic-private-key https://private.example/announce", "provider_error", 400},
	} {
		t.Run(tc.service+"/"+tc.apiCode, func(t *testing.T) {
			const private = "synthetic-private-key https://private.example/announce"
			p := providerTest(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Retry-After", "120")
				w.WriteHeader(tc.status)
				if tc.service == "alldebrid" {
					fmt.Fprintf(w, `{"status":"error","error":{"code":%q,"message":%q},"data":null}`, tc.apiCode, private)
				} else {
					fmt.Fprintf(w, `{"success":false,"error":%q,"detail":%q,"data":null}`, tc.apiCode, private)
				}
			})
			history := &CallLog{}
			ctx := context.WithValue(context.Background(), providerHistoryKey{}, history)
			_, err := p.request(ctx, tc.service, "synthetic-provider-key", "POST", "v4/magnet/upload", nil, "")
			var failure *Error
			if !errors.As(err, &failure) || failure.Code != tc.category || (errors.Is(err, outbound.ErrAuth) != (tc.category == "authentication")) {
				t.Fatalf("incorrect provider failure: %v", err)
			}
			if strings.Contains(err.Error(), "synthetic-private") || strings.Contains(err.Error(), "private.example") {
				t.Fatal("provider error retained credential-bearing text")
			}
			if (tc.category == "rate_limit" || tc.category == "provider_unavailable") && failure.RetryAfter != 120 {
				t.Fatalf("provider retry header lost: %d", failure.RetryAfter)
			}
			if len(history.calls) != 1 || history.calls[0].ErrorCode != tc.category || history.calls[0].HTTPStatus != tc.status || !history.calls[0].Valid() {
				t.Fatalf("actual failed call not classified: %+v", history.calls)
			}
		})
	}
}

func TestAllDebridItemAndNestedErrorsRemainDiagnosable(t *testing.T) {
	for _, data := range []string{
		`{"error":{"code":"MAGNET_TOO_MANY","message":"synthetic-private-key"}}`,
		`{"magnets":[{"error":{"code":"MAGNET_TOO_MANY","message":"synthetic-private-key"}}]}`,
	} {
		p := providerTest(t, func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprintf(w, `{"status":"success","data":%s}`, data)
		})
		history := &CallLog{}
		ctx := context.WithValue(context.Background(), providerHistoryKey{}, history)
		magnet, err := p.ADAdd(ctx, "synthetic-key", strings.Repeat("a", 40), strings.Repeat("a", 40))
		var failure *Error
		if !errors.As(err, &failure) || failure.Code != "account_limit" || magnet.ID != 0 || len(history.calls) != 1 || history.calls[0].ErrorCode != "account_limit" {
			t.Fatal("item error became a parse error or a successful call", err, history.calls)
		}
	}
}

func TestAllDebridFailuresAboutOneTorrentAreNotServiceFailures(t *testing.T) {
	hash := strings.Repeat("a", 40)
	calls := map[string]func(context.Context, *Client) error{
		"inventory": func(ctx context.Context, p *Client) error {
			_, err := p.ADInventory(ctx, "synthetic-key")
			return err
		},
		"upload": func(ctx context.Context, p *Client) error {
			_, err := p.ADAdd(ctx, "synthetic-key", hash, hash)
			return err
		},
		"files": func(ctx context.Context, p *Client) error {
			_, err := p.ADFiles(ctx, "synthetic-key", 1)
			return err
		},
		"unlock": func(ctx context.Context, p *Client) error {
			_, err := p.ADUnlock(ctx, "synthetic-key", "https://files.example/one")
			return err
		},
	}
	for _, tc := range []struct {
		body, code string
		ambiguous  bool
	}{
		{`{"status":"error","error":{"code":"SYNTHETIC_UNKNOWN"}}`, "provider_error", true},
		{`{"status":"success","data":{}}`, "invalid_response", true},
		{`{"status":"error","error":{"code":"AUTH_BAD_APIKEY"}}`, "authentication", false},
		{`{"status":"error","error":{"code":"MAGNET_TOO_MANY"}}`, "account_limit", false},
		{`{"status":"error","error":{"code":"MAINTENANCE"}}`, "provider_unavailable", false},
	} {
		p := providerTest(t, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, tc.body) })
		for name, call := range calls {
			err := call(t.Context(), p)
			if FailureCode(err) != tc.code || StopChecks(err) == tc.ambiguous {
				t.Fatalf("%s lost the failure %s: %v", name, tc.code, err)
			}
			if IsItemError(err) != (tc.ambiguous && name != "inventory") {
				t.Fatalf("%s attributed %s to the wrong scope", name, tc.code)
			}
			if IsItemError(&CleanupError{Cause: err}) {
				t.Fatalf("%s: a failed cleanup became a torrent failure", name)
			}
		}
	}
}

func TestUnusableAnswerKeepsTheSameScopeForEveryService(t *testing.T) {
	hash := strings.Repeat("a", 40)
	const account, torrent = "account", "torrent"
	save := func(string) error { return nil }
	check := func(service string) func(context.Context, *Client) error {
		return func(ctx context.Context, p *Client) error {
			_, err := p.Check(ctx, service, "synthetic-key", []string{hash})
			return err
		}
	}
	prepare := func(service, id string) func(context.Context, *Client) error {
		return func(ctx context.Context, p *Client) error {
			_, err := p.Prepare(ctx, service, "synthetic-key", hash, "magnet:?xt=urn:btih:"+hash, release.Resource{Type: "movie"}, false, id, nil, save)
			return err
		}
	}
	// Paths without an answer get an unusable one.
	for _, tc := range []struct {
		name, scope string
		answers     map[string]string
		call        func(context.Context, *Client) error
	}{
		{"debridlink inventory", account, nil, func(ctx context.Context, p *Client) error {
			_, err := p.DLInventory(ctx, "synthetic-key")
			return err
		}},
		{"debridlink check", torrent, nil, func(ctx context.Context, p *Client) error {
			_, err := p.DLCheck(ctx, "synthetic-key", hash, func(string) bool { return false })
			return err
		}},
		{"debridlink playback", torrent, nil, prepare("debridlink", "")},
		{"realdebrid inventory", account, nil, check("realdebrid")},
		{"realdebrid check", torrent, map[string]string{"/torrents": `[{"id":"x","hash":"` + hash + `","status":"downloaded"}]`}, check("realdebrid")},
		{"realdebrid playback", torrent, nil, prepare("realdebrid", "x")},
		{"premiumize inventory", account, nil, check("premiumize")},
		{"premiumize check", torrent, map[string]string{"/cache/check": `{"status":"success","response":[true]}`}, check("premiumize")},
		{"premiumize playback", torrent, map[string]string{"/cache/check": `{"status":"success","response":[true]}`}, prepare("premiumize", "")},
		{"deepbrid check", torrent, nil, func(ctx context.Context, p *Client) error {
			_, err := p.DBFiles(ctx, "synthetic-key", "1", nil)
			return err
		}},
		{"deepbrid playback", torrent, nil, prepare("deepbrid", "1")},
		{"torbox check", account, nil, check("torbox")},
		{"torbox playback", torrent, nil, func(ctx context.Context, p *Client) error {
			_, _, _, err := p.TBPrepare(ctx, "synthetic-key", hash, "magnet:?xt=urn:btih:"+hash, release.Resource{Type: "movie"}, false, "")
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status := http.StatusOK
			p := providerTest(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
				if answer := tc.answers[r.URL.Path]; answer != "" {
					fmt.Fprint(w, answer)
					return
				}
				fmt.Fprint(w, `"unusable"`)
			})
			p.RDBase, p.PMBase, p.DLBase, p.DBBase = p.ADBase, p.ADBase, p.ADBase, p.ADBase
			if err := tc.call(t.Context(), p); FailureCode(err) != "invalid_response" || IsItemError(err) != (tc.scope == torrent) {
				t.Fatalf("unusable answer attributed to the wrong scope: %v", err)
			}
			status = http.StatusServiceUnavailable
			if err := tc.call(t.Context(), p); !StopChecks(err) || IsItemError(err) {
				t.Fatalf("an outage was hidden: %v", err)
			}
		})
	}
}

func TestAllDebridInventoryAndValidationDiagnostics(t *testing.T) {
	hash := strings.Repeat("a", 40)
	p := New()
	p.Client = &http.Client{Transport: testRoundTrip(func(r *http.Request) (*http.Response, error) {
		var body string
		switch r.URL.Path {
		case "/v4.1/magnet/status":
			body = fmt.Sprintf(`{"status":"success","data":{"magnets":[{"id":7,"hash":%q,"statusCode":15},{"id":8,"hash":%q,"statusCode":1}]}}`, hash, hash)
		case "/v4/magnet/upload":
			body = fmt.Sprintf(`{"status":"success","data":{"magnets":[{"id":9,"hash":%q}]}}`, hash)
		default:
			t.Fatalf("unexpected endpoint %s", r.URL.Path)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	history := &CallLog{}
	ctx := context.WithValue(t.Context(), providerHistoryKey{}, history)
	inventory, err := p.ADInventory(ctx, "synthetic-key")
	if selected := ExistingAD(inventory, hash); err != nil || len(inventory) != 2 || selected == nil || selected.ID != 8 {
		t.Fatalf("active inventory entry must take priority over a failed transfer: %v %v", inventory, err)
	}
	added, err := p.ADAdd(ctx, "synthetic-key", hash, hash)
	if !errors.Is(err, outbound.ErrInvalidResponse) || added.ID != 9 {
		t.Fatalf("a malformed readiness response must retain the verified transfer ID: %v %v", added, err)
	}
	if len(history.calls) != 2 || history.calls[0].ErrorCode != "" || history.calls[1].HTTPStatus != http.StatusOK || history.calls[1].ErrorCode != "invalid_response" || !history.calls[1].Valid() {
		t.Fatalf("invalid HTTP 200 should appear as a failed provider call: %+v", history.calls)
	}
}

func TestProviderHTTPFailuresAndRetryHeadersDoNotDependOnValidJSON(t *testing.T) {
	for _, status := range []int{401, 403, 429, 500, 503} {
		p := providerTest(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "999999")
			w.WriteHeader(status)
			fmt.Fprint(w, "<html>synthetic-private-provider-key</html>")
		})
		_, err := p.request(context.Background(), "torbox", "synthetic-key", "GET", "test", nil, "")
		var failure *Error
		if !errors.As(err, &failure) || strings.Contains(err.Error(), "synthetic-private") {
			t.Fatal("HTTP error required valid JSON or retained its body", err)
		}
		if status == 429 && (failure.Code != "rate_limit" || failure.RetryAfter != 3600) {
			t.Fatal("rate limit lost or unbounded", failure)
		}
	}
	for _, value := range []string{"", "0", "-1", "999999", "invalid", time.Now().Add(time.Minute).UTC().Format(http.TimeFormat)} {
		err := NewError("rate_limit", value)
		if err.RetryAfter < 1 || err.RetryAfter > 3600 {
			t.Fatal("unbounded retry header", err.RetryAfter)
		}
	}
}

type testRoundTrip func(*http.Request) (*http.Response, error)

func (f testRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestExchangeDistinguishesInFlightTimeoutFromPreExpiredDeadline(t *testing.T) {
	var calls atomic.Int32
	p := providerTest(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		<-r.Context().Done()
	})
	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()
	_, err := p.request(expired, "torbox", "synthetic-key", "GET", "test", nil, "")
	var pe *Error
	if !errors.Is(err, context.DeadlineExceeded) || errors.As(err, &pe) || calls.Load() != 0 {
		t.Fatalf("pre-expired context must return bare DeadlineExceeded without calling upstream: err=%v calls=%d", err, calls.Load())
	}

	inFlight, cancelInFlight := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancelInFlight()
	_, err = p.request(inFlight, "torbox", "synthetic-key", "GET", "test", nil, "")
	if !errors.As(err, &pe) || pe.Code != "timeout" || !errors.Is(err, context.DeadlineExceeded) || calls.Load() != 1 {
		t.Fatalf("in-flight deadline must return *debrid.Error{Code: timeout}: err=%v calls=%d", err, calls.Load())
	}
}
