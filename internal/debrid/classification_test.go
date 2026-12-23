package debrid

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/theo-bnts/aiosources/internal/release"
)

func TestPremiumizeHTTP200MessageClassification(t *testing.T) {
	const rawSecret = "secret-internal-token"
	cases := []struct {
		message  string
		wantCode string
	}{
		{"Not logged in (" + rawSecret + ")", "authentication"},
		{"Customer is not premium", "subscription"},
		{"Too many requests, slow down", "rate_limit"},
		{"Fair use limit exceeded", "account_limit"},
		{"Torrent is too large", "file_too_large"},
		{"File not found or deleted", "not_found"},
		{"Server under maintenance temporarily", "provider_unavailable"},
		{"Invalid magnet URI", "invalid_torrent"},
		{"Unexpected failure " + rawSecret, "provider_error"},
		{"Could not generate download link", "provider_error"},
		{"premiumize.me is under maintenance", "provider_unavailable"},
	}
	for _, tc := range cases {
		body, _ := json.Marshal(map[string]any{
			"status":  "error",
			"message": tc.message,
		})
		pe := decodeProviderError("premiumize", body)
		if pe == nil || pe.Code != tc.wantCode {
			t.Fatalf("message %q: got %+v, want code %q", tc.message, pe, tc.wantCode)
		}
		if strings.Contains(pe.Error(), rawSecret) {
			t.Fatalf("provider error leaked raw upstream text: %q", pe.Error())
		}
	}
}

func TestTorBoxDownloadStateAndAllDebridValidateKey(t *testing.T) {
	const hash = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	t.Run("torbox_download_states", func(t *testing.T) {
		for _, tc := range []struct {
			state    string
			wantCode string
			wantPend bool
		}{
			{"error", "transfer_failed", false},
			{"failed", "transfer_failed", false},
			{"dead", "transfer_failed", false},
			{"downloading", "", true},
		} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/torrents/createtorrent":
					fmt.Fprintf(w, `{"success":true,"data":{"torrent_id":42,"hash":%q}}`, hash)
				case "/torrents/mylist":
					fmt.Fprintf(w, `{"success":true,"data":{"hash":%q,"download_state":%q,"download_finished":false,"download_present":false,"files":[]}}`, hash, tc.state)
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			p := New()
			p.TBBase, p.Client = srv.URL, srv.Client()
			_, _, _, err := p.TBPrepare(context.Background(), "tb-key", hash, "magnet:?xt=urn:btih:"+hash, release.Resource{Type: "movie"}, false, "")
			srv.Close()
			if tc.wantPend {
				if !errors.Is(err, ErrPending) {
					t.Fatalf("state %q: expected ErrPending unwrap, got %v", tc.state, err)
				}
			} else if got := FailureCode(err); got != tc.wantCode {
				t.Fatalf("state %q: got code %q, want %q (err=%v)", tc.state, got, tc.wantCode, err)
			}
		}
	})

	t.Run("alldebrid_validate_key", func(t *testing.T) {
		var body string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, body)
		}))
		defer srv.Close()
		p := New()
		p.ADBase, p.Client = srv.URL, srv.Client()

		body = `{"status":"success","data":{"user":{"isPremium":false}}}`
		if err := p.ValidateKey(context.Background(), "alldebrid", "valid-key"); FailureCode(err) != "subscription" {
			t.Fatalf("expected subscription for non-premium user, got %v", err)
		}

		body = `{"status":"success","demo":true,"data":{"user":{"isPremium":true}}}`
		if err := p.ValidateKey(context.Background(), "alldebrid", "valid-key"); FailureCode(err) != "authentication" {
			t.Fatalf("expected authentication for demo flag, got %v", err)
		}
	})
}
