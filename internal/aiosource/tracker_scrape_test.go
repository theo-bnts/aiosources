package aiosource

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
)

func bencodeScrapeResponse(entries map[string]struct{ complete, incomplete, downloaded int }) []byte {
	var b bytes.Buffer
	b.WriteString("d5:filesd")
	for hexHash, item := range entries {
		raw, err := hex.DecodeString(hexHash)
		if err != nil || len(raw) != 20 {
			panic("invalid test hash: " + hexHash)
		}
		fmt.Fprintf(&b, "20:")
		b.Write(raw)
		fmt.Fprintf(&b, "d8:completei%de10:downloadedi%de10:incompletei%dee", item.complete, item.downloaded, item.incomplete)
	}
	b.WriteString("ee")
	return b.Bytes()
}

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
		got, ok := deriveHTTPScrapeURL(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Errorf("deriveHTTPScrapeURL(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestParseBencodeScrape(t *testing.T) {
	// Include raw non-UTF-8 bytes (0xff, 0x80, 0x00) in binary 20-byte hash keys.
	hashA := "ff8000112233445566778899aabbccddeeff0011"
	hashZero := strings.Repeat("0", 40)
	body := bencodeScrapeResponse(map[string]struct{ complete, incomplete, downloaded int }{
		hashA:    {complete: 42, incomplete: 7, downloaded: 100},
		hashZero: {complete: 0, incomplete: 0, downloaded: 5},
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
		_, _ = w.Write(bencodeScrapeResponse(map[string]struct{ complete, incomplete, downloaded int }{
			hashA: {complete: 17, incomplete: 3, downloaded: 99},
		}))
	}))
	defer srv.Close()

	// Default production SSRF guard must reject loopback tracker addresses.
	defaultClient := newTrackerHTTPClient(nil, nil)
	if _, ok := scrapeHTTPTracker(context.Background(), defaultClient, "", srv.URL+"/announce.php?passkey=my-secret", []string{hashA, hashB}); ok {
		t.Fatal("production SSRF guard allowed loopback HTTP tracker scrape")
	}

	// With test IP allowlist, scrape succeeds, preserves passkey, and leaves omitted hash absent.
	testClient := newTrackerHTTPClient(nil, func(netip.Addr) bool { return true })
	entries, ok := scrapeHTTPTracker(context.Background(), testClient, "", srv.URL+"/announce.php?passkey=my-secret", []string{hashA, hashB})
	if !ok {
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

	// Redirects must be refused to prevent cross-host passkey leaks.
	redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, srv.URL+"/scrape.php", http.StatusFound)
	}))
	defer redirectSrv.Close()
	if _, ok := scrapeHTTPTracker(context.Background(), testClient, "", redirectSrv.URL+"/announce.php?passkey=secret", []string{hashA}); ok {
		t.Fatal("expected redirect scrape to be rejected")
	}
}

func startMockUDPTracker(t *testing.T, counts map[string]struct{ seeders, completed, leechers int32 }) string {
	t.Helper()
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	const connID = uint64(0x1122334455667788)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			if n < 16 {
				continue
			}
			action := binary.BigEndian.Uint32(buf[8:12])
			txID := binary.BigEndian.Uint32(buf[12:16])
			switch action {
			case udpActionConnect:
				var resp [16]byte
				binary.BigEndian.PutUint32(resp[0:4], udpActionConnect)
				binary.BigEndian.PutUint32(resp[4:8], txID)
				binary.BigEndian.PutUint64(resp[8:16], connID)
				_, _ = pc.WriteTo(resp[:], addr)
			case udpActionScrape:
				if binary.BigEndian.Uint64(buf[0:8]) != connID {
					continue
				}
				hashCount := (n - 16) / 20
				resp := make([]byte, 8+hashCount*12)
				binary.BigEndian.PutUint32(resp[0:4], udpActionScrape)
				binary.BigEndian.PutUint32(resp[4:8], txID)
				for i := 0; i < hashCount; i++ {
					h := hex.EncodeToString(buf[16+i*20 : 16+(i+1)*20])
					entry := counts[h]
					off := 8 + i*12
					binary.BigEndian.PutUint32(resp[off:off+4], uint32(entry.seeders))
					binary.BigEndian.PutUint32(resp[off+4:off+8], uint32(entry.completed))
					binary.BigEndian.PutUint32(resp[off+8:off+12], uint32(entry.leechers))
				}
				_, _ = pc.WriteTo(resp, addr)
			}
		}
	}()
	return "udp://" + pc.LocalAddr().String() + "/announce"
}

func TestUDPTrackerScrapeBatchingSSRFAndProxyBypassGuard(t *testing.T) {
	// Test > 74 hashes to verify multi-chunk BEP 15 scraping over one connect.
	hashes := make([]string, 80)
	counts := make(map[string]struct{ seeders, completed, leechers int32 }, 80)
	for i := 0; i < 80; i++ {
		h := fmt.Sprintf("%040x", i+1)
		hashes[i] = h
		counts[h] = struct{ seeders, completed, leechers int32 }{seeders: int32(i), completed: 10, leechers: 2}
	}
	announce := startMockUDPTracker(t, counts)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Default SSRF guard blocks loopback UDP trackers.
	if _, ok := scrapeUDPTracker(ctx, nil, nil, "", announce, hashes[:3]); ok {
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
	if _, ok := scrapeUDPTracker(ctx, proxiedRouter, func(netip.Addr) bool { return true }, "source:public-trackers", announce, hashes[:3]); ok {
		t.Fatal("UDP scrape bypassed configured outbound proxy")
	}

	// Direct route with allowed test IP succeeds across all 80 hashes (2 chunks).
	directRouter := &outbound.Router{
		Settings: func(context.Context) (model.NetworkSettings, error) {
			return model.NetworkSettings{Revision: 1, Default: model.NetworkDirect}, nil
		},
	}
	entries, ok := scrapeUDPTracker(ctx, directRouter, func(netip.Addr) bool { return true }, "source:public-trackers", announce, hashes)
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
