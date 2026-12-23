package connectors

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestHTTPJSONPaginationDiagnosticsNeverExposeUntrustedValues(t *testing.T) {
	for _, tc := range []struct {
		name, body, reason string
		context            map[string]any
	}{
		{"position mismatch", `{"items":[{"id":"one"}],"current":8,"total":12}`, "position_mismatch", map[string]any{"expected_position": int64(2), "actual_position": int64(8)}},
		{"invalid position", `{"items":[],"current":"credential-secret","total":12}`, "invalid_position", nil},
		{"invalid total", `{"items":[],"current":2,"total":"https://private.example/?token=credential-secret"}`, "invalid_total", nil},
		{"unsafe numeric total", `{"items":[],"current":2,"total":9007199254740993}`, "empty_before_total", map[string]any{"actual_position": int64(2)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Private", "credential-secret")
				_, _ = io.WriteString(w, tc.body)
			}))
			t.Cleanup(server.Close)
			p := protocolProvider("http_json", server.URL)
			p.HTTP.ItemsPath = "/items"
			p.Pagination = model.Pagination{Type: "offset", CurrentPath: "/current", TotalPath: "/total"}
			total := int64(12)
			cursor := protocolCursor(t, jsonCursor{Version: 1, Offset: 2, Total: &total})
			page, err := protocolOpen(t, p, model.ModeFull, Environment{}).Fetch(t.Context(), cursor)
			if err == nil || page.Done || !bytes.Equal(page.Next, cursor) || page.Metadata["failure_reason"] != tc.reason {
				t.Fatalf("rejection lost reason or advanced checkpoint: %+v %v", page.Metadata, err)
			}
			for key, want := range tc.context {
				if page.Metadata[key] != want {
					t.Fatalf("missing %s: %+v", key, page.Metadata)
				}
			}
			if tc.name == "unsafe numeric total" && page.Metadata["expected_total"] != nil {
				t.Fatalf("unsafe browser integer published: %+v", page.Metadata)
			}
			encoded, err := json.Marshal(page.Metadata)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(encoded)+page.Error, "credential-secret") || strings.Contains(string(encoded), "private.example") {
				t.Fatalf("upstream data escaped diagnostics: %s %s", encoded, page.Error)
			}
		})
	}
}
