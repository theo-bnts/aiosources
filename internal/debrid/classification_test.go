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

func TestTransferStatesMeanTheSameForEveryService(t *testing.T) {
	const hash = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const failed, refused = "transfer_failed", "invalid_torrent"
	for service, states := range map[string]map[string]string{
		"torbox": {
			"failed": failed, "failed (processing)": failed, "Failed (uploading)": failed, "error": failed, "dead": failed, "missingFiles": failed,
			"downloading": "", "processing": "", "stalled (no seeds)": "", "a state added later": "",
		},
		"realdebrid": {"error": failed, "dead": failed, "magnet_error": refused, "virus": refused, "downloading": ""},
		"deepbrid":   {"error": failed, "dead": failed, "magnet_error": refused, "virus": refused, "downloading": ""},
		"premiumize": {"error": failed, "running": ""},
	} {
		for state, code := range states {
			t.Run(service+"/"+state, func(t *testing.T) {
				p := providerTest(t, func(w http.ResponseWriter, r *http.Request) {
					if r.Method != http.MethodGet {
						t.Error("a readiness check changed the account")
					}
					switch service {
					case "torbox":
						fmt.Fprintf(w, `{"success":true,"data":{"hash":%q,"download_state":%q,"download_finished":true,"download_present":false,"files":[]}}`, hash, state)
					case "realdebrid":
						fmt.Fprintf(w, `{"id":"17","hash":%q,"status":%q}`, hash, state)
					case "deepbrid":
						fmt.Fprintf(w, `{"error":0,"id":"17","status":%q}`, state)
					case "premiumize":
						fmt.Fprintf(w, `{"status":"success","transfers":[{"id":"17","status":%q}]}`, state)
					}
				})
				p.TBBase, p.RDBase, p.PMBase, p.DBBase = p.ADBase, p.ADBase, p.ADBase, p.ADBase
				r := release.Resource{Type: "movie"}
				var err error
				if service == "torbox" {
					_, _, _, err = p.TBPrepare(t.Context(), "synthetic-key", hash, "unused", r, false, "17")
				} else {
					_, err = p.Prepare(t.Context(), service, "synthetic-key", hash, "unused", r, false, "17", nil, nil)
				}
				if errors.Is(err, ErrPending) != (code == "") || code != "" && FailureCode(err) != code {
					t.Fatalf("got %v, want %q", err, code)
				}
			})
		}
	}
}

func TestAllDebridValidateKey(t *testing.T) {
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
}
