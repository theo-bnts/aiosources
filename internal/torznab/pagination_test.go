package torznab

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func paginationClient(t *testing.T, advisory bool, search http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		if r.URL.Query().Get("t") == "caps" {
			fmt.Fprint(w, `<caps><limits default="4" max="4"/><searching><search available="yes" supportedParams="q"/><movie-search available="no"/></searching></caps>`)
			return
		}
		search(w, r)
	}))
	t.Cleanup(server.Close)
	client, err := Open(context.Background(), Config{URL: server.URL + "/api", HTTPClient: server.Client(), AdvisoryTotals: advisory})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func releaseXML(id string) string {
	return `<item><guid>` + id + `</guid><title>Release ` + id + `</title><torznab:attr name="category" value="2000"/><torznab:attr name="size" value="12"/></item>`
}

func feedXML(metadata string, items ...string) string {
	return `<rss xmlns:torznab="http://torznab.com/schemas/2015/feed" xmlns:newznab="http://www.newznab.com/DTD/2010/feeds/attributes/"><channel>` + metadata + strings.Join(items, "") + `</channel></rss>`
}

func TestSearchAcceptsEquivalentPaginationAliases(t *testing.T) {
	const guid = "urn:provider:release:alpha/suffix"
	const hash = "0123456789abcdef0123456789abcdef01234567"
	fragment := `<item><guid isPermaLink="false">` + guid + `</guid><title>A &amp; B</title><torznab:attr name="infohash" value="` + hash + `"/></item>`
	for _, test := range []struct {
		name    string
		headers string
		offset  int
		total   int
	}{
		{
			name:    "newznab then torznab",
			headers: `<newznab:response offset="0" total="1001"/><torznab:response offset="0" total="1001"/>`,
			total:   1001,
		},
		{
			name:    "reverse aliases with equivalent numeric values",
			headers: `<t:response xmlns:t="http://torznab.com/schemas/2015/feed" offset="04" total="09"/><n:response xmlns:n="http://www.newznab.com/DTD/2010/feeds/attributes/" offset="4" total="9"/>`,
			offset:  4,
			total:   9,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := feedXML(test.headers, "\n"+fragment+"\n")
			client := paginationClient(t, false, func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, body)
			})
			query := Query{Offset: test.offset}
			raw, err := client.SearchRaw(context.Background(), query)
			if err != nil {
				t.Fatal(err)
			}
			if got := raw.Page; got.Offset != test.offset || got.Total == nil || *got.Total != test.total {
				t.Fatalf("pagination = %#v", got)
			}
			if string(raw.Body) != body || len(raw.Items) != 1 || string(raw.Items[0].Body) != fragment {
				t.Fatal("archival response or item bytes changed")
			}
			if raw.Items[0].Error != nil || raw.Items[0].Item.GUID != guid || raw.Items[0].Item.InfoHash != hash {
				t.Fatalf("valid archival identity rejected: %#v", raw.Items[0])
			}
		})
	}
}

func TestSearchRejectsInvalidPaginationAliases(t *testing.T) {
	const first = `<newznab:response offset="0" total="1001"/>`
	for name, headers := range map[string]string{
		"conflicting offset": first + `<torznab:response offset="1" total="1001"/>`,
		"conflicting total":  first + `<torznab:response offset="0" total="1002"/>`,
		"negative offset":    first + `<torznab:response offset="-1" total="1001"/>`,
		"overflow total":     first + `<torznab:response offset="0" total="9223372036854775808"/>`,
		"missing offset":     first + `<torznab:response total="1001"/>`,
		"missing total":      first + `<torznab:response offset="0"/>`,
		"same namespace":     first + `<n:response xmlns:n="http://www.newznab.com/DTD/2010/feeds/attributes/" offset="0" total="1001"/>`,
		"no namespace":       `<response/><response/>`,
		"unknown namespace":  first + `<other:response xmlns:other="urn:other" offset="0" total="1001"/>`,
		"third response":     first + `<torznab:response offset="0" total="1001"/>` + first,
	} {
		t.Run(name, func(t *testing.T) {
			fragment := releaseXML("native-guid")
			body := feedXML(headers, fragment)
			client := paginationClient(t, false, func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, body)
			})
			raw, err := client.SearchRaw(context.Background(), Query{})
			if !errors.Is(err, errProtocol) {
				t.Fatalf("SearchRaw accepted invalid pagination: %v", err)
			}
			if string(raw.Body) != body || len(raw.Items) != 1 || string(raw.Items[0].Body) != fragment {
				t.Fatal("invalid pagination discarded archival bytes")
			}
		})
	}
}

func TestSearchNegotiatesTheAdvertisedPageSize(t *testing.T) {
	for limit, want := range map[int]string{0: "4", 2: "2", 500: "4"} {
		client := paginationClient(t, false, func(w http.ResponseWriter, r *http.Request) {
			if got := r.URL.Query().Get("limit"); got != want {
				t.Errorf("limit %d was sent as %q, want %q", limit, got, want)
			}
			fmt.Fprint(w, feedXML(""))
		})
		if _, err := client.SearchRaw(t.Context(), Query{Limit: limit}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSearchChecksOffsetAndTotal(t *testing.T) {
	for _, tc := range []struct {
		name     string
		metadata string
		advisory bool
		stalled  bool
	}{
		{"matching", `<newznab:response offset="2" total="4"/>`, false, false},
		{"ignored offset", `<newznab:response offset="0" total="4"/>`, false, true},
		{"too many items", `<newznab:response offset="2" total="3"/>`, false, true},
		{"too many items for an advisory total", `<newznab:response offset="2" total="3"/>`, true, false},
		{"ignored offset with an advisory total", `<newznab:response offset="0" total="3"/>`, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := paginationClient(t, tc.advisory, func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprint(w, feedXML(tc.metadata, releaseXML("a"), releaseXML("b")))
			})
			page, err := client.SearchRaw(t.Context(), Query{Offset: 2})
			if errors.Is(err, ErrPaginationStalled) != tc.stalled || !tc.stalled && err != nil {
				t.Fatalf("pagination error = %v", err)
			}
			if len(page.Items) != 2 || page.Page.Total == nil {
				t.Fatalf("items or total were lost: %#v", page.Page)
			}
		})
	}
}

func TestPageFingerprintIdentifiesRepeatedPages(t *testing.T) {
	const hash = "0123456789abcdef0123456789abcdef01234567"
	magnet := func(name string) string {
		return `<item><link>magnet:?xt=urn:btih:` + hash + `&amp;dn=` + name + `</link></item>`
	}
	native := func(id string) string {
		return `<item><link>https://indexer.example/get?id=` + id + `</link><infohash>` + hash + `</infohash></item>`
	}
	for _, tc := range []struct {
		name          string
		first, second string
		same          bool
	}{
		{"reordered page", releaseXML("a") + releaseXML("b"), releaseXML("b") + releaseXML("a"), true},
		{"other releases", releaseXML("a"), releaseXML("b"), false},
		{"same magnet with different display names", magnet("first"), magnet("second"), true},
		{"distinct native links with the same hash", native("0"), native("1"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var digests [2][sha256.Size]byte
			for i, items := range []string{tc.first, tc.second} {
				page, err := readPage([]byte(feedXML("", items)), 0, "")
				if err != nil {
					t.Fatal(err)
				}
				digests[i] = PageFingerprint(page.Items)
			}
			if (digests[0] == digests[1]) != tc.same {
				t.Fatalf("repeated page = %t, want %t", digests[0] == digests[1], tc.same)
			}
		})
	}
}

func TestSearchRejectsUnavailableModeAndReservedParameters(t *testing.T) {
	requests := 0
	client := paginationClient(t, false, func(w http.ResponseWriter, r *http.Request) {
		requests++
		http.Error(w, "should not be called", http.StatusBadRequest)
	})
	_, err := client.SearchRaw(context.Background(), Query{Mode: ModeMovie})
	if !errors.Is(err, ErrUnsupportedSearch) {
		t.Fatalf("unavailable mode error=%v", err)
	}
	_, err = client.SearchRaw(context.Background(), Query{Params: url.Values{"APIKEY": {"replacement"}}})
	if err == nil || requests != 0 {
		t.Fatalf("reserved parameter error=%v requests=%d", err, requests)
	}
}

func TestSearchRejectsElementsWithTooManyAttributes(t *testing.T) {
	var attributes strings.Builder
	for i := range 20000 {
		fmt.Fprintf(&attributes, ` a%d="1"`, i)
	}
	client := paginationClient(t, false, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, feedXML(`<item`+attributes.String()+`/>`))
	})
	started := time.Now()
	if _, err := client.SearchRaw(context.Background(), Query{}); err == nil {
		t.Fatal("hostile element accepted")
	}
	// Comparing every pair of attributes would take about a second.
	if elapsed := time.Since(started); elapsed > 500*time.Millisecond {
		t.Fatal("hostile element was processed first", elapsed)
	}
}
