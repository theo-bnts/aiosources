package connectors

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/theo-bnts/aiosources/internal/model"
)

func TestHTMLInvalidRecordPolicyPreservesValidRowsAndReportsRejections(t *testing.T) {
	for _, policy := range []string{"", "fail", "reject"} {
		t.Run("policy_"+policy, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				htmlResponse(w, htmlListing(`<article data-id="one"><span class="title">First example</span><span class="hash">`+strings.Repeat("a", 40)+`</span></article><article data-id="two"><span class="title">Second example</span><span class="hash">invalid-upstream-value</span></article><article data-id="three"><span class="title">Third example</span><span class="hash">`+strings.Repeat("b", 40)+`</span></article>`))
			}))
			t.Cleanup(server.Close)
			p := htmlProvider(server.URL)
			p.HTML.InvalidRecordPolicy = policy
			p.HTML.Fields["info_hash"] = model.HTMLField{Selector: ".hash", Format: "info_hash", Required: true}
			source := protocolOpen(t, p, model.ModeFull, Environment{})
			defer source.Close()
			page, err := source.Fetch(t.Context(), nil)
			if policy != "reject" {
				if err == nil || page.Done || len(page.Next) > 0 {
					t.Fatal("strict policy advanced an invalid page")
				}
				return
			}
			if err != nil || !page.Done || len(page.Items) != 3 || len(page.Next) == 0 || page.Items[1].Error == "" || len(page.Items[1].Fields) != 0 || page.Items[1].SourceID != "two" || page.Items[0].Error != "" || page.Items[2].Error != "" {
				t.Fatalf("record rejection lost valid rows or progress: items=%d done=%v err=%v", len(page.Items), page.Done, err)
			}
			if strings.Contains(page.Items[1].Error, "invalid-upstream-value") {
				t.Fatal("rejected field leaked upstream data")
			}
		})
	}
}

func TestHTMLRecordRejectionStillStopsEmptyInvalidPagesAndMissingIdentities(t *testing.T) {
	for _, body := range []string{htmlListing(htmlRow("one", "invalid")), htmlListing(`<article data-id=""><span class="title">Example</span></article>`), `<form>Sign in</form>`} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { htmlResponse(w, body) }))
		p := htmlProvider(server.URL)
		p.HTML.InvalidRecordPolicy = "reject"
		p.HTML.Fields["info_hash"] = model.HTMLField{Selector: ".hash", Format: "info_hash", Required: true}
		source := protocolOpen(t, p, model.ModeFull, Environment{})
		page, err := source.Fetch(t.Context(), nil)
		source.Close()
		server.Close()
		if err == nil || page.Done || len(page.Next) > 0 {
			t.Fatal("rejection bypassed page or identity validation")
		}
	}
}

func TestHTMLRejectsOnlyRecordsWithARemovedDetailOrInvalidFile(t *testing.T) {
	const torrent = "d4:infod6:lengthi1e4:name1:a12:piece lengthi1e6:pieces20:aaaaaaaaaaaaaaaaaaaaee"
	row := func(id string) string {
		return `<article data-id="` + id + `"><span class="title">Record ` + id + `</span><a class="detail" href="/detail/` + id + `">Details</a></article>`
	}
	for _, test := range []struct {
		name, policy string
		rows         []string
		status       int
		file         string
		reason       string
		rejected     int
	}{
		{"removed detail", "reject", []string{"one", "bad", "three"}, http.StatusNotFound, "", "", 1},
		{"permanently removed detail", "reject", []string{"one", "bad", "three"}, http.StatusGone, "", "", 1},
		{"invalid file", "reject", []string{"one", "bad", "three"}, http.StatusOK, "not a torrent", "", 1},
		{"every detail removed", "reject", []string{"bad"}, http.StatusNotFound, "", "html_field_invalid", 0},
		{"refused detail", "reject", []string{"one", "bad", "three"}, http.StatusForbidden, "", "", 0},
		{"invalid file with the default policy", "fail", []string{"one", "bad", "three"}, http.StatusOK, "not a torrent", "html_torrent_invalid", 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/":
					var body strings.Builder
					for _, id := range test.rows {
						body.WriteString(row(id))
					}
					htmlResponse(w, htmlListing(body.String()))
				case "/detail/bad":
					w.Header().Set("Content-Type", "text/html")
					w.WriteHeader(test.status)
					_, _ = w.Write([]byte(`<main id="detail"><a class="file" href="/file/bad">Download</a></main>`))
				case "/file/bad":
					_, _ = w.Write([]byte(test.file))
				case "/file/good":
					_, _ = w.Write([]byte(torrent))
				default:
					htmlResponse(w, `<main id="detail"><a class="file" href="/file/good">Download</a></main>`)
				}
			}))
			t.Cleanup(server.Close)
			p := htmlProvider(server.URL + "/")
			delete(p.HTML.Fields, "info_hash")
			p.HTML.InvalidRecordPolicy = test.policy
			p.HTML.Details = &model.HTMLDetails{URL: model.HTMLField{Selector: ".detail", Attribute: "href"}, PageSelector: "#detail",
				Fields: map[string]model.HTMLField{"info_hash": {Selector: ".file", Attribute: "href", Format: "torrent", Required: true}}}
			page, err := protocolOpen(t, p, model.ModeFull, Environment{}).Fetch(t.Context(), nil)
			if test.rejected == 0 {
				if reason, _ := page.Metadata["failure_reason"].(string); err == nil || page.Done || reason != test.reason {
					t.Fatalf("page was accepted or lost its reason: %v %v", err, page.Metadata)
				}
				return
			}
			if err != nil || !page.Done || len(page.Items) != 3 || page.Items[1].Error == "" || page.Items[0].Error != "" || page.Items[2].Error != "" || page.Metadata["failure_reason"] != nil {
				t.Fatalf("record was not rejected alone: err=%v items=%+v metadata=%v", err, page.Items, page.Metadata)
			}
		})
	}
}
