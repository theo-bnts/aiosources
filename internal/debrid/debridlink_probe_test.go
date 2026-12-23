package debrid

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

// dlCheckNew checks one hash as availability does: after a complete inventory.
func dlCheckNew(p *Client, ctx context.Context, key, hash string) ([]model.AIOAvailability, error) {
	prior, err := p.DLInventory(ctx, key)
	if err != nil {
		return nil, err
	}
	return p.DLCheck(ctx, key, hash, func(id string) bool { return prior[id] })
}

func TestDebridLinkProbeCleansOnlyConfirmedNewObjects(t *testing.T) {
	for _, scenario := range []string{"new", "existing on later page", "inventory failure", "cancelled", "incomplete"} {
		t.Run(scenario, func(t *testing.T) {
			hash := strings.Repeat("a", 40)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			adds, deletes := 0, 0
			p := extendedProviderTest(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer synthetic-key" {
					t.Error("probe used another account")
				}
				switch r.URL.Path {
				case "/seedbox/list":
					if r.URL.Query().Get("ids") != "" {
						if scenario == "cancelled" {
							cancel()
							return
						}
						fmt.Fprint(w, `{"success":true,"value":[{"id":"probe"}]}`)
						return
					}
					if scenario == "inventory failure" {
						w.WriteHeader(503)
						return
					}
					if scenario == "existing on later page" && r.URL.Query().Get("page") == "0" {
						items := []map[string]string{}
						for i := range 100 {
							items = append(items, map[string]string{"id": fmt.Sprint("prior", i)})
						}
						_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "value": items})
					} else if scenario == "existing on later page" {
						fmt.Fprint(w, `{"success":true,"value":[{"id":"probe"}]}`)
					} else {
						fmt.Fprint(w, `{"success":true,"value":[]}`)
					}
				case "/seedbox/add":
					adds++
					var input map[string]any
					_ = json.NewDecoder(r.Body).Decode(&input)
					if input["url"] != hash {
						t.Error("probe included a source URL or announce")
					}
					if scenario == "incomplete" {
						fmt.Fprint(w, `{"success":true,"value":{"id":"probe"}}`)
					} else if scenario == "cancelled" {
						fmt.Fprintf(w, `{"success":true,"value":{"id":"probe","hashString":"%s","isZip":true}}`, hash)
					} else {
						fmt.Fprintf(w, `{"success":true,"value":{"id":"probe","hashString":"%s","downloadPercent":100,"files":[{"name":"Example.mkv","size":100,"downloadPercent":100,"downloadUrl":"https://provider.example/private"}]}}`, hash)
					}
				case "/seedbox/probe/remove":
					deletes++
					if r.Method != http.MethodDelete {
						t.Error("unexpected removal method")
					}
					fmt.Fprint(w, `{"success":true,"value":["probe"]}`)
				default:
					t.Error("unexpected endpoint")
				}
			})
			items, err := dlCheckNew(p, ctx, "synthetic-key", hash)
			if scenario == "new" || scenario == "existing on later page" {
				if err != nil || len(items) != 1 || !items[0].Shareable || !items[0].Cached {
					t.Fatal("verified cache evidence lost", err)
				}
			} else if err == nil || len(items) != 0 {
				t.Fatal("failed or incomplete result was accepted", err)
			}
			wantAdds, wantDeletes := 1, 1
			if scenario == "inventory failure" {
				wantAdds, wantDeletes = 0, 0
			} else if scenario == "existing on later page" || scenario == "incomplete" {
				wantDeletes = 0
			}
			if adds != wantAdds || deletes != wantDeletes {
				t.Fatal("ownership protection or compensation failed", adds, deletes)
			}
		})
	}
}

func TestDebridLinkProbeRecordsUncachedOn422WithoutAborting(t *testing.T) {
	hash := strings.Repeat("e", 40)
	deletes := 0
	p := extendedProviderTest(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/seedbox/list":
			fmt.Fprint(w, `{"success":true,"value":[]}`)
		case "/seedbox/add":
			w.WriteHeader(http.StatusUnprocessableEntity)
			fmt.Fprint(w, `{"success":false,"error":"notAddTorrent"}`)
		default:
			deletes++
			w.WriteHeader(404)
		}
	})
	items, err := dlCheckNew(p, t.Context(), "synthetic-key", hash)
	if err != nil {
		t.Fatalf("uncached bare-hash 422 must not abort batch with error: %v", err)
	}
	if len(items) != 1 || items[0].Hash != hash || items[0].Cached || !items[0].Shareable {
		t.Fatalf("expected single shareable uncached observation, got %+v", items)
	}
	if deletes != 0 {
		t.Fatalf("unexpected cleanup delete on 422 rejection: %d", deletes)
	}
}

func TestDebridLinkProbeWrapsCleanupFailure(t *testing.T) {
	hash := strings.Repeat("f", 40)
	p := extendedProviderTest(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/seedbox/list":
			fmt.Fprint(w, `{"success":true,"value":[]}`)
		case "/seedbox/add":
			fmt.Fprintf(w, `{"success":true,"value":{"id":"probe","hashString":"%s","downloadPercent":100,"files":[{"name":"Example.mkv","size":100,"downloadPercent":100,"downloadUrl":"https://provider.example/private"}]}}`, hash)
		case "/seedbox/probe/remove":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
			w.WriteHeader(404)
		}
	})
	items, err := dlCheckNew(p, t.Context(), "synthetic-key", hash)
	var cleanupErr *CleanupError
	if !errors.As(err, &cleanupErr) || !StopChecks(err) || FailureCode(err) != "provider_unavailable" {
		t.Fatalf("expected wrapped CleanupError with StopChecks=true and provider_unavailable, got %T %v", err, err)
	}
	if len(items) != 1 || !items[0].Cached || !items[0].Shareable {
		t.Fatalf("expected verified cached observation preserved on cleanup error, got %+v", items)
	}
}
