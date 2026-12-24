package trackers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
	"github.com/theo-bnts/aiosources/internal/trackers/trackertest"
)

func TestDeriveHTTPScrapeURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"https://tracker.example/announce", "https://tracker.example/scrape", true},
		{"https://tracker.example/announce.php?passkey=secret123", "https://tracker.example/scrape.php?passkey=secret123", true},
		{"https://tracker.example/secret123/announce", "https://tracker.example/secret123/scrape", true},
		{"https://tracker.example/announce/secret123", "https://tracker.example/scrape/secret123", true},
		{"http://tracker.example:6969/v1/announce?token=a&b=2", "http://tracker.example:6969/v1/scrape?token=a&b=2", true},
		{"https://tracker.example/api/peers", "", false},
		{"udp://tracker.example:1337/announce", "", false},
		{"https://user:pass@tracker.example/announce", "", false},
	}
	for _, tc := range cases {
		got, ok := HTTPScrapeURL(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Errorf("deriveHTTPScrapeURL(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestParseBencodeScrape(t *testing.T) {
	// Include raw non-UTF-8 bytes (0xff, 0x80, 0x00) in binary 20-byte hash keys.
	hashA := "ff8000112233445566778899aabbccddeeff0011"
	hashZero := strings.Repeat("0", 40)
	body := trackertest.ScrapeResponse(map[string]trackertest.HTTPCounts{
		hashA:    {Complete: 42, Incomplete: 7, Downloaded: 100},
		hashZero: {Complete: 0, Incomplete: 0, Downloaded: 5},
	})
	entries, err := parseBencodeScrape(body)
	if err != nil {
		t.Fatalf("parseBencodeScrape failed: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(entries))
	}
	if entries[hashA].Seeders != 42 || !entries[hashA].HasLeechers || entries[hashA].Leechers != 7 {
		t.Fatalf("unexpected hashA entry: %+v", entries[hashA])
	}
	if entries[hashZero].Seeders != 0 || !entries[hashZero].HasLeechers || entries[hashZero].Leechers != 0 {
		t.Fatalf("unexpected hashZero entry: %+v", entries[hashZero])
	}
	if _, err := parseBencodeScrape([]byte("d14:failure reason12:not allowed!e")); err == nil {
		t.Fatal("expected failure reason to return error")
	}
	if _, err := parseBencodeScrape([]byte("d14:failure reason34:Scrape disabled on private trackere")); !errors.Is(err, errScrapeDisabled) {
		t.Fatalf("expected errScrapeDisabled, got %v", err)
	}
	// Accept 40-char hex keys, seeders/leechers aliases and harmless leading whitespace/BOM.
	hexBody := "\xef\xbb\xbf \nd5:filesd40:" + strings.ToUpper(hashA) + "d7:seedersi9e8:leechersi2eeee\n"
	hexEntries, err := parseBencodeScrape([]byte(hexBody))
	if err != nil || hexEntries[hashA].Seeders != 9 || hexEntries[hashA].Leechers != 2 {
		t.Fatalf("hex/alias bencode scrape failed: %+v %v", hexEntries, err)
	}
	if _, err := parseBencodeScrape([]byte("not bencode")); err == nil {
		t.Fatal("expected invalid bencode to fail")
	}
	// Deeply nested garbage must be rejected without overflowing the stack.
	deep := bytes.Repeat([]byte("l"), 64)
	deep = append(deep, bytes.Repeat([]byte("e"), 64)...)
	if _, err := parseBencodeScrape(deep); err == nil {
		t.Fatal("expected deeply nested bencode to fail")
	}
}

func TestHTTPTrackerScrapeAndSSRFGuard(t *testing.T) {
	hashA := "ff8000112233445566778899aabbccddeeff0011"
	hashB := strings.Repeat("b", 40)
	var seenPasskey atomic.Value
	var seenHashes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/scrape.php" {
			http.NotFound(w, r)
			return
		}
		seenPasskey.Store(r.URL.Query().Get("passkey"))
		hashes := r.URL.Query()["info_hash"]
		seenHashes.Store(int32(len(hashes)))
		// Return hashA with 17 seeders, omit hashB (must stay unknown).
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(trackertest.ScrapeResponse(map[string]trackertest.HTTPCounts{
			hashA: {Complete: 17, Incomplete: 3, Downloaded: 99},
		}))
	}))
	defer srv.Close()

	// Default production SSRF guard must reject loopback tracker addresses.
	defaultClient := NewHTTPClient(nil, nil)
	if _, status := ScrapeHTTP(context.Background(), defaultClient, "", srv.URL+"/announce.php?passkey=my-secret", []string{hashA, hashB}); status == OK {
		t.Fatal("production SSRF guard allowed loopback HTTP tracker scrape")
	}

	// With test IP allowlist, scrape succeeds, preserves passkey, and leaves omitted hash absent.
	testClient := NewHTTPClient(nil, func(netip.Addr) bool { return true })
	entries, status := ScrapeHTTP(context.Background(), testClient, "", srv.URL+"/announce.php?passkey=my-secret", []string{hashA, hashB})
	if status != OK {
		t.Fatal("expected HTTP scrape to succeed")
	}
	if seenPasskey.Load() != "my-secret" || seenHashes.Load() != 2 {
		t.Fatalf("unexpected query passkey=%v hashes=%d", seenPasskey.Load(), seenHashes.Load())
	}
	if entries[hashA].Seeders != 17 || entries[hashA].Leechers != 3 {
		t.Fatalf("unexpected entry for hashA: %+v", entries[hashA])
	}
	if _, exists := entries[hashB]; exists {
		t.Fatalf("omitted hashB should not exist in scrape result: %+v", entries[hashB])
	}

	// Redirects across hosts/ports must be refused to prevent passkey leaks.
	redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, srv.URL+"/scrape.php", http.StatusFound)
	}))
	defer redirectSrv.Close()
	if _, status := ScrapeHTTP(context.Background(), testClient, "", redirectSrv.URL+"/announce.php?passkey=secret", []string{hashA}); status == OK {
		t.Fatal("expected cross-port redirect scrape to be rejected")
	}

	// Same-host/same-port path redirect is permitted and preserves scrape results.
	sameHostRedirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/old/scrape" {
			http.Redirect(w, r, "/new/scrape?"+r.URL.RawQuery, http.StatusMovedPermanently)
			return
		}
		if r.URL.Path == "/new/scrape" {
			_, _ = w.Write(trackertest.ScrapeResponse(map[string]trackertest.HTTPCounts{
				hashA: {Complete: 21, Incomplete: 2, Downloaded: 50},
			}))
			return
		}
		http.NotFound(w, r)
	}))
	defer sameHostRedirect.Close()
	redirected, status := ScrapeHTTP(context.Background(), testClient, "", sameHostRedirect.URL+"/old/announce?passkey=secret", []string{hashA})
	if status != OK || redirected[hashA].Seeders != 21 {
		t.Fatalf("same-host redirect failed: status=%v entries=%+v", status, redirected)
	}

	// Verify HTTPS downgrade is rejected while HTTP->HTTPS upgrade on standard ports is accepted.
	httpsReq, _ := http.NewRequest(http.MethodGet, "https://tracker.example/scrape", nil)
	httpDowngrade, _ := http.NewRequest(http.MethodGet, "http://tracker.example/scrape", nil)
	if trackerRedirectPolicy(httpDowngrade, []*http.Request{httpsReq}) == nil {
		t.Fatal("redirect policy allowed https -> http downgrade")
	}
	httpOrig, _ := http.NewRequest(http.MethodGet, "http://tracker.example/scrape", nil)
	httpsUpgrade, _ := http.NewRequest(http.MethodGet, "https://tracker.example/scrape", nil)
	if err := trackerRedirectPolicy(httpsUpgrade, []*http.Request{httpOrig}); err != nil {
		t.Fatalf("redirect policy rejected standard http -> https upgrade: %v", err)
	}
	crossHost, _ := http.NewRequest(http.MethodGet, "https://evil.example/scrape", nil)
	if trackerRedirectPolicy(crossHost, []*http.Request{httpsReq}) == nil {
		t.Fatal("redirect policy allowed cross-host redirect")
	}

	// trackerAnnounceSupportsScrape skips URLs without a BEP 48 announce path.
	if SupportsScrape(context.Background(), nil, "", "https://tracker.example/peer-only?k=1") {
		t.Fatal("non-BEP48 HTTP URL should not report scrape support")
	}
	if !SupportsScrape(context.Background(), nil, "", "https://tracker.example/announce/passkey") {
		t.Fatal("BEP48 HTTP URL should report scrape support")
	}
}

func TestUDPTrackerScrapeBatchingSSRFAndProxyBypassGuard(t *testing.T) {
	// Test > 74 hashes to verify multi-chunk BEP 15 scraping over one connect.
	hashes := make([]string, 80)
	counts := make(map[string]trackertest.UDPCounts, 80)
	for i := 0; i < 80; i++ {
		h := fmt.Sprintf("%040x", i+1)
		hashes[i] = h
		counts[h] = trackertest.UDPCounts{Seeders: int32(i), Completed: 10, Leechers: 2}
	}
	announce := trackertest.StartUDP(t, counts)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Default SSRF guard blocks loopback UDP trackers.
	if _, ok := ScrapeUDP(ctx, nil, nil, "", announce, hashes[:3]); ok {
		t.Fatal("production SSRF guard allowed loopback UDP tracker scrape")
	}

	// Configured proxy route must skip direct UDP rather than leaking the host IP.
	proxiedRouter := &outbound.Router{
		Settings: func(context.Context) (model.NetworkSettings, error) {
			return model.NetworkSettings{
				Revision: 1,
				Default:  "warp",
				Proxies:  []model.NetworkProxy{{ID: "warp", Name: "WARP", URL: "socks5://127.0.0.1:1080", Enabled: true}},
			}, nil
		},
	}
	if _, ok := ScrapeUDP(ctx, proxiedRouter, func(netip.Addr) bool { return true }, "source:example", announce, hashes[:3]); ok {
		t.Fatal("UDP scrape bypassed configured outbound proxy")
	}

	// Direct route with allowed test IP succeeds across all 80 hashes (2 chunks).
	directRouter := &outbound.Router{
		Settings: func(context.Context) (model.NetworkSettings, error) {
			return model.NetworkSettings{Revision: 1, Default: model.NetworkDirect}, nil
		},
	}
	entries, ok := ScrapeUDP(ctx, directRouter, func(netip.Addr) bool { return true }, "source:example", announce, hashes)
	if !ok {
		t.Fatal("expected UDP scrape to succeed")
	}
	if len(entries) != 80 {
		t.Fatalf("expected 80 entries across 2 UDP chunks, got %d", len(entries))
	}
	if entries[hashes[0]].Seeders != 0 || entries[hashes[79]].Seeders != 79 || entries[hashes[79]].Leechers != 2 {
		t.Fatalf("unexpected UDP scrape values: first=%+v last=%+v", entries[hashes[0]], entries[hashes[79]])
	}
}

func TestUDPTrackerScrapeSendsLostDatagramsAgain(t *testing.T) {
	hashes := make([]string, 2*UDPBatchSize)
	counts := make(map[string]trackertest.UDPCounts, len(hashes))
	for i := range hashes {
		hashes[i] = fmt.Sprintf("%040x", i+1)
		counts[hashes[i]] = trackertest.UDPCounts{Seeders: int32(i)}
	}
	// The first connection request and the second batch are lost once each.
	announce := trackertest.StartLossyUDP(t, counts, 1, 4)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	entries, ok := ScrapeUDP(ctx, nil, func(netip.Addr) bool { return true }, "", announce, hashes)
	if !ok || len(entries) != len(hashes) || entries[hashes[UDPBatchSize]].Seeders != UDPBatchSize {
		t.Fatalf("a lost datagram hid seeders: ok=%v entries=%d", ok, len(entries))
	}
}
