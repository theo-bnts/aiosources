package aiosource

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/outbound"
)

const (
	httpScrapeBatchSize   = 40
	udpScrapeBatchSize    = 74
	maxScrapeBodyBytes    = 1 << 20
	maxBencodeDepth       = 32
	udpProtocolID         = uint64(0x41727101980)
	udpActionConnect      = uint32(0)
	udpActionScrape       = uint32(2)
	udpConnectRequestSize = 16
	udpConnectReplySize   = 16
	udpScrapeHeaderSize   = 16
	udpScrapeReplyHeader  = 8
	udpScrapeEntrySize    = 12
)

type scrapeStatus int

const (
	scrapeStatusTransient scrapeStatus = iota
	scrapeStatusOK
	scrapeStatusUnsupported
	scrapeStatusBatchRejected
)

var errScrapeDisabled = errors.New("tracker scrape disabled")

type trackerScrapeEntry struct {
	Seeders     int
	Leechers    int
	HasLeechers bool
	Downloaded  int
}

// DefaultPublicTrackers returns open BitTorrent trackers supporting BEP 48
// HTTP/HTTPS or BEP 15 UDP scraping. HTTP/HTTPS trackers work even when traffic
// is routed through an outbound HTTP/SOCKS5 proxy; UDP trackers accelerate
// direct connections.
func DefaultPublicTrackers() []string {
	return []string{
		"http://tracker.opentrackr.org:1337/announce",
		"http://nyaa.tracker.wf:7777/announce",
		"udp://tracker.opentrackr.org:1337/announce",
		"udp://open.stealth.si:80/announce",
		"udp://tracker.torrent.eu.org:451/announce",
		"udp://exodus.desync.com:6969/announce",
		"udp://open.demonii.com:1337/announce",
	}
}

// trackerRedirectPolicy permits at most two redirects on the exact same
// hostname without scheme downgrade (for example http -> https upgrades),
// preventing passkeys from ever being forwarded to another host.
func trackerRedirectPolicy(req *http.Request, via []*http.Request) error {
	if len(via) == 0 || len(via) > 2 {
		return http.ErrUseLastResponse
	}
	prev := via[len(via)-1].URL
	next := req.URL
	if next.User != nil || next.Fragment != "" || next.Opaque != "" {
		return http.ErrUseLastResponse
	}
	if !strings.EqualFold(prev.Hostname(), next.Hostname()) {
		return http.ErrUseLastResponse
	}
	if next.Scheme != "https" && !(prev.Scheme == "http" && next.Scheme == "http") {
		return http.ErrUseLastResponse
	}
	samePort := prev.Port() == next.Port()
	standardHTTPSUpgrade := prev.Scheme == "http" && next.Scheme == "https" &&
		(prev.Port() == "" || prev.Port() == "80") &&
		(next.Port() == "" || next.Port() == "443")
	if !samePort && !standardHTTPSUpgrade {
		return http.ErrUseLastResponse
	}
	return nil
}

func newTrackerHTTPClient(router *outbound.Router, allowIP func(netip.Addr) bool) *http.Client {
	if allowIP == nil {
		allowIP = outbound.AllowPublicIP
	}
	direct := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, errors.New("invalid tracker destination")
		}
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil || len(ips) == 0 {
			return nil, errors.New("tracker destination unavailable")
		}
		for _, ip := range ips {
			if !allowIP(ip) {
				return nil, errors.New("tracker destination not permitted")
			}
		}
		for _, ip := range ips {
			conn, dialErr := outbound.Dial(ctx, network, net.JoinHostPort(ip.String(), port), direct.DialContext)
			if dialErr == nil {
				return conn, nil
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
		}
		return nil, errors.New("tracker destination unavailable")
	}
	base := &http.Transport{
		DialContext:            dial,
		ForceAttemptHTTP2:      true,
		MaxIdleConns:           16,
		MaxIdleConnsPerHost:    4,
		IdleConnTimeout:        30 * time.Second,
		TLSHandshakeTimeout:    5 * time.Second,
		ResponseHeaderTimeout:  5 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
	}
	var transport http.RoundTripper = base
	if router != nil {
		transport = router.Transport("", base)
	}
	return &http.Client{
		Transport:     transport,
		CheckRedirect: trackerRedirectPolicy,
	}
}

// trackerAnnounceSupportsScrape reports whether an announce URL can even carry
// a protocol-defined scrape request in the current network configuration.
// Trackers whose protocol supports scrape (even if commonly disabled by site
// policy) return true; non-scrapeable URLs or proxy-blocked UDP return false.
func trackerAnnounceSupportsScrape(ctx context.Context, router *outbound.Router, target, announceURL string) bool {
	u, err := url.Parse(announceURL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return false
	}
	switch u.Scheme {
	case "http", "https":
		_, ok := deriveHTTPScrapeURL(announceURL)
		return ok
	case "udp":
		if u.Port() == "" {
			return false
		}
		portNum, err := strconv.Atoi(u.Port())
		if err != nil || portNum < 1 || portNum > 65535 {
			return false
		}
		return udpDirectAllowed(ctx, router, target)
	default:
		return false
	}
}

// deriveHTTPScrapeURL converts an HTTP/HTTPS announce URL to its BEP 48 scrape
// endpoint while keeping query parameters (such as passkeys) untouched.
func deriveHTTPScrapeURL(announceURL string) (string, bool) {
	u, err := url.Parse(announceURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return "", false
	}
	path := u.Path
	if idx := strings.LastIndex(path, "/"); idx >= 0 {
		tail := path[idx+1:]
		if strings.HasPrefix(tail, "announce") {
			u.Path = path[:idx+1] + "scrape" + tail[len("announce"):]
			return u.String(), true
		}
	}
	if idx := strings.LastIndex(path, "/announce/"); idx >= 0 {
		u.Path = path[:idx] + "/scrape/" + path[idx+len("/announce/"):]
		return u.String(), true
	}
	return "", false
}

// encodeInfoHashParam converts a 40-character SHA-1 hex info hash into its
// BEP 48 percent-encoded 20-byte query parameter value.
func encodeInfoHashParam(hexHash string) (string, bool) {
	if len(hexHash) != 40 {
		return "", false
	}
	raw, err := hex.DecodeString(hexHash)
	if err != nil || len(raw) != 20 {
		return "", false
	}
	const hexDigits = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(60)
	for _, c := range raw {
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(hexDigits[c>>4])
			b.WriteByte(hexDigits[c&0x0f])
		}
	}
	return b.String(), true
}

func appendScrapeHashes(baseScrapeURL string, hashes []string) (string, bool) {
	var b strings.Builder
	b.WriteString(baseScrapeURL)
	sep := "?"
	if strings.Contains(baseScrapeURL, "?") {
		if strings.HasSuffix(baseScrapeURL, "?") || strings.HasSuffix(baseScrapeURL, "&") {
			sep = ""
		} else {
			sep = "&"
		}
	}
	written := 0
	for _, h := range hashes {
		encoded, ok := encodeInfoHashParam(h)
		if !ok {
			continue
		}
		if written == 0 {
			b.WriteString(sep)
		} else {
			b.WriteByte('&')
		}
		b.WriteString("info_hash=")
		b.WriteString(encoded)
		written++
	}
	if written == 0 {
		return "", false
	}
	return b.String(), true
}

func scrapeHTTPTracker(ctx context.Context, client *http.Client, target, announceURL string, hashes []string) (map[string]trackerScrapeEntry, bool) {
	entries, status := scrapeHTTPTrackerDetailed(ctx, client, target, announceURL, hashes)
	return entries, status == scrapeStatusOK
}

func scrapeHTTPTrackerDetailed(ctx context.Context, client *http.Client, target, announceURL string, hashes []string) (map[string]trackerScrapeEntry, scrapeStatus) {
	if client == nil || len(hashes) == 0 {
		return nil, scrapeStatusTransient
	}
	baseScrape, ok := deriveHTTPScrapeURL(announceURL)
	if !ok {
		return nil, scrapeStatusUnsupported
	}
	reqURL, ok := appendScrapeHashes(baseScrape, hashes)
	if !ok {
		return nil, scrapeStatusTransient
	}
	reqCtx := ctx
	if target != "" {
		reqCtx = outbound.WithTarget(ctx, target)
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, scrapeStatusTransient
	}
	req.Header.Set("User-Agent", "AIOSources")
	resp, err := client.Do(req)
	if err != nil {
		return nil, scrapeStatusTransient
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusBadRequest, http.StatusRequestURITooLong:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, scrapeStatusBatchRejected
	case http.StatusForbidden, http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusGone:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, scrapeStatusUnsupported
	default:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, scrapeStatusTransient
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxScrapeBodyBytes+1))
	if err != nil || len(body) == 0 || len(body) > maxScrapeBodyBytes {
		return nil, scrapeStatusTransient
	}
	entries, err := parseBencodeScrape(body)
	if err != nil {
		if errors.Is(err, errScrapeDisabled) {
			return nil, scrapeStatusUnsupported
		}
		if ct := strings.ToLower(resp.Header.Get("Content-Type")); strings.Contains(ct, "text/html") {
			return nil, scrapeStatusUnsupported
		}
		return nil, scrapeStatusTransient
	}
	return entries, scrapeStatusOK
}

func udpDirectAllowed(ctx context.Context, router *outbound.Router, target string) bool {
	if router == nil || router.Settings == nil {
		return true
	}
	settings, err := router.Settings(ctx)
	if err != nil || settings.Validate() != nil {
		return false
	}
	route := settings.Route(target)
	return route == model.NetworkDirect || route == model.NetworkSystem
}

func randomUint32() (uint32, error) {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint32(b[:]), nil
}

// scrapeUDPTracker implements BEP 15 UDP tracker scraping. It never bypasses an
// administrator-configured outbound proxy and pins validated public IPs.
func scrapeUDPTracker(ctx context.Context, router *outbound.Router, allowIP func(netip.Addr) bool, target, announceURL string, hashes []string) (map[string]trackerScrapeEntry, bool) {
	if len(hashes) == 0 {
		return nil, false
	}
	if !udpDirectAllowed(ctx, router, target) {
		return nil, false
	}
	u, err := url.Parse(announceURL)
	if err != nil || u.Scheme != "udp" || u.Hostname() == "" || u.Port() == "" || u.User != nil || u.Fragment != "" {
		return nil, false
	}
	portNum, err := strconv.Atoi(u.Port())
	if err != nil || portNum < 1 || portNum > 65535 {
		return nil, false
	}
	if allowIP == nil {
		allowIP = outbound.AllowPublicIP
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", u.Hostname())
	if err != nil || len(ips) == 0 {
		return nil, false
	}
	for _, ip := range ips {
		if !allowIP(ip) {
			return nil, false
		}
	}
	var dialer net.Dialer
	var conn net.Conn
	for _, ip := range ips {
		conn, err = dialer.DialContext(ctx, "udp", net.JoinHostPort(ip.String(), u.Port()))
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			return nil, false
		}
	}
	if conn == nil {
		return nil, false
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	deadline := time.Now().Add(4 * time.Second)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return nil, false
	}

	txID, err := randomUint32()
	if err != nil {
		return nil, false
	}
	var connectReq [udpConnectRequestSize]byte
	binary.BigEndian.PutUint64(connectReq[0:8], udpProtocolID)
	binary.BigEndian.PutUint32(connectReq[8:12], udpActionConnect)
	binary.BigEndian.PutUint32(connectReq[12:16], txID)
	if _, err := conn.Write(connectReq[:]); err != nil {
		return nil, false
	}
	var connectReply [64]byte
	n, err := conn.Read(connectReply[:])
	if err != nil || n < udpConnectReplySize {
		return nil, false
	}
	if binary.BigEndian.Uint32(connectReply[0:4]) != udpActionConnect || binary.BigEndian.Uint32(connectReply[4:8]) != txID {
		return nil, false
	}
	connID := binary.BigEndian.Uint64(connectReply[8:16])

	// Validate & decode hashes once before chunking.
	type rawHash struct {
		hex string
		raw [20]byte
	}
	decoded := make([]rawHash, 0, len(hashes))
	for _, h := range hashes {
		if len(h) != 40 {
			continue
		}
		b, e := hex.DecodeString(h)
		if e != nil || len(b) != 20 {
			continue
		}
		var item rawHash
		item.hex = strings.ToLower(h)
		copy(item.raw[:], b)
		decoded = append(decoded, item)
	}
	if len(decoded) == 0 {
		return nil, false
	}

	results := make(map[string]trackerScrapeEntry, len(decoded))
	responded := false
	for start := 0; start < len(decoded); start += udpScrapeBatchSize {
		if ctx.Err() != nil {
			break
		}
		end := min(start+udpScrapeBatchSize, len(decoded))
		chunk := decoded[start:end]
		scrapeTxID, err := randomUint32()
		if err != nil {
			break
		}
		reqBuf := make([]byte, udpScrapeHeaderSize+len(chunk)*20)
		binary.BigEndian.PutUint64(reqBuf[0:8], connID)
		binary.BigEndian.PutUint32(reqBuf[8:12], udpActionScrape)
		binary.BigEndian.PutUint32(reqBuf[12:16], scrapeTxID)
		for i, item := range chunk {
			copy(reqBuf[udpScrapeHeaderSize+i*20:], item.raw[:])
		}
		if _, err := conn.Write(reqBuf); err != nil {
			break
		}
		replyBuf := make([]byte, udpScrapeReplyHeader+len(chunk)*udpScrapeEntrySize+64)
		rn, err := conn.Read(replyBuf)
		if err != nil || rn < udpScrapeReplyHeader {
			break
		}
		if binary.BigEndian.Uint32(replyBuf[0:4]) != udpActionScrape || binary.BigEndian.Uint32(replyBuf[4:8]) != scrapeTxID {
			break
		}
		responded = true
		count := min(len(chunk), (rn-udpScrapeReplyHeader)/udpScrapeEntrySize)
		for i := 0; i < count; i++ {
			off := udpScrapeReplyHeader + i*udpScrapeEntrySize
			seeders := int(int32(binary.BigEndian.Uint32(replyBuf[off : off+4])))
			completed := int(int32(binary.BigEndian.Uint32(replyBuf[off+4 : off+8])))
			leechers := int(int32(binary.BigEndian.Uint32(replyBuf[off+8 : off+12])))
			if seeders < 0 {
				continue
			}
			entry := trackerScrapeEntry{Seeders: seeders}
			if leechers >= 0 {
				entry.Leechers = leechers
				entry.HasLeechers = true
			}
			if completed >= 0 {
				entry.Downloaded = completed
			}
			results[chunk[i].hex] = entry
		}
	}
	if !responded {
		return nil, false
	}
	return results, true
}

func isScrapeDisabledMessage(msg []byte) bool {
	lower := strings.ToLower(string(msg))
	return strings.Contains(lower, "scrape") &&
		(strings.Contains(lower, "disabled") ||
			strings.Contains(lower, "not allowed") ||
			strings.Contains(lower, "not supported") ||
			strings.Contains(lower, "unsupported") ||
			strings.Contains(lower, "forbidden") ||
			strings.Contains(lower, "denied"))
}

func scrapeDictInt(meta map[string]any, keys ...string) (int, bool) {
	for _, key := range keys {
		raw, ok := meta[key]
		if !ok {
			continue
		}
		v, ok := raw.(int64)
		if ok && v >= 0 && v <= int64(^uint(0)>>1) {
			return int(v), true
		}
	}
	return 0, false
}

// parseBencodeScrape decodes a BEP 48 bencoded scrape response. Keys inside
// "files" are normally raw 20-byte SHA-1 hashes (never assumed to be UTF-8),
// with fallback support for 40-char hex keys used by some custom trackers.
func parseBencodeScrape(data []byte) (map[string]trackerScrapeEntry, error) {
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	data = bytes.TrimSpace(data)
	p := bencodeParser{data: data}
	root, err := p.parseDict(0)
	if err != nil {
		return nil, err
	}
	if failure, ok := root["failure reason"]; ok {
		if msg, isBytes := failure.([]byte); isBytes && len(msg) > 0 {
			if isScrapeDisabledMessage(msg) {
				return nil, errScrapeDisabled
			}
			return nil, errors.New("tracker scrape refused")
		}
	}
	rawFiles, ok := root["files"]
	if !ok {
		return nil, errors.New("tracker scrape missing files")
	}
	files, ok := rawFiles.(map[string]any)
	if !ok {
		return nil, errors.New("tracker scrape invalid files")
	}
	out := make(map[string]trackerScrapeEntry, len(files))
	for rawKey, rawVal := range files {
		var hash string
		switch len(rawKey) {
		case 20:
			hash = hex.EncodeToString([]byte(rawKey))
		case 40:
			if _, err := hex.DecodeString(rawKey); err != nil {
				continue
			}
			hash = strings.ToLower(rawKey)
		default:
			continue
		}
		meta, ok := rawVal.(map[string]any)
		if !ok {
			continue
		}
		complete, ok := scrapeDictInt(meta, "complete", "seeders")
		if !ok {
			continue
		}
		entry := trackerScrapeEntry{Seeders: complete}
		if incomplete, ok := scrapeDictInt(meta, "incomplete", "leechers"); ok {
			entry.Leechers = incomplete
			entry.HasLeechers = true
		}
		if downloaded, ok := scrapeDictInt(meta, "downloaded"); ok {
			entry.Downloaded = downloaded
		}
		out[hash] = entry
	}
	return out, nil
}

type bencodeParser struct {
	data []byte
	pos  int
}

func (p *bencodeParser) parseValue(depth int) (any, error) {
	if depth > maxBencodeDepth || p.pos >= len(p.data) {
		return nil, errors.New("invalid bencode")
	}
	switch p.data[p.pos] {
	case 'd':
		return p.parseDict(depth + 1)
	case 'l':
		return p.parseList(depth + 1)
	case 'i':
		return p.parseInt()
	default:
		if p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
			return p.parseBytes()
		}
		return nil, errors.New("invalid bencode token")
	}
}

func (p *bencodeParser) parseDict(depth int) (map[string]any, error) {
	if depth > maxBencodeDepth || p.pos >= len(p.data) || p.data[p.pos] != 'd' {
		return nil, errors.New("invalid bencode dict")
	}
	p.pos++
	out := map[string]any{}
	for p.pos < len(p.data) && p.data[p.pos] != 'e' {
		key, err := p.parseBytes()
		if err != nil {
			return nil, err
		}
		val, err := p.parseValue(depth)
		if err != nil {
			return nil, err
		}
		out[string(key)] = val
	}
	if p.pos >= len(p.data) || p.data[p.pos] != 'e' {
		return nil, errors.New("unterminated bencode dict")
	}
	p.pos++
	return out, nil
}

func (p *bencodeParser) parseList(depth int) ([]any, error) {
	if depth > maxBencodeDepth || p.pos >= len(p.data) || p.data[p.pos] != 'l' {
		return nil, errors.New("invalid bencode list")
	}
	p.pos++
	out := []any{}
	for p.pos < len(p.data) && p.data[p.pos] != 'e' {
		val, err := p.parseValue(depth)
		if err != nil {
			return nil, err
		}
		out = append(out, val)
	}
	if p.pos >= len(p.data) || p.data[p.pos] != 'e' {
		return nil, errors.New("unterminated bencode list")
	}
	p.pos++
	return out, nil
}

func (p *bencodeParser) parseInt() (int64, error) {
	if p.pos >= len(p.data) || p.data[p.pos] != 'i' {
		return 0, errors.New("invalid bencode int")
	}
	p.pos++
	start := p.pos
	for p.pos < len(p.data) && p.data[p.pos] != 'e' {
		p.pos++
	}
	if p.pos >= len(p.data) || p.pos == start {
		return 0, errors.New("unterminated bencode int")
	}
	raw := string(p.data[start:p.pos])
	p.pos++
	if raw == "-0" || (len(raw) > 1 && raw[0] == '0') || (len(raw) > 2 && raw[0] == '-' && raw[1] == '0') {
		return 0, errors.New("non-canonical bencode int")
	}
	return strconv.ParseInt(raw, 10, 64)
}

func (p *bencodeParser) parseBytes() ([]byte, error) {
	start := p.pos
	for p.pos < len(p.data) && p.data[p.pos] >= '0' && p.data[p.pos] <= '9' {
		p.pos++
	}
	if p.pos == start || p.pos >= len(p.data) || p.data[p.pos] != ':' {
		return nil, errors.New("invalid bencode string length")
	}
	if p.pos-start > 1 && p.data[start] == '0' {
		return nil, errors.New("non-canonical bencode string length")
	}
	length, err := strconv.Atoi(string(p.data[start:p.pos]))
	if err != nil || length < 0 || length > len(p.data)-p.pos-1 {
		return nil, errors.New("bencode string out of range")
	}
	p.pos++
	val := p.data[p.pos : p.pos+length]
	p.pos += length
	return val, nil
}
