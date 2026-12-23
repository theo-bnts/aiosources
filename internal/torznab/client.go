package torznab

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/theo-bnts/aiosources/internal/outbound"

	"golang.org/x/net/html"
)

const (
	maxDiscoveryProbes = 16
	maxResponseBytes   = 16 << 20
)

// Client discovers and queries a single origin, one request at a time.
type Client struct {
	config     Config
	endpoint   *url.URL
	caps       Capabilities
	httpClient *http.Client
	origin     *url.URL
	quota      RateLimit
}

// Open finds a Torznab endpoint using a bounded set of same-origin GET requests.
// A failed discovery may wrap both ErrNotFound and a typed HTTPError or APIError.
func Open(ctx context.Context, config Config) (*Client, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	initial, err := validateConfig(config)
	if err != nil {
		return nil, err
	}
	client := &Client{config: config, origin: initial}
	client.httpClient = client.makeHTTPClient()
	candidates := discoveryCandidates(initial)
	seen := make(map[string]struct{})
	var failures []error
	for probes := 0; len(candidates) > 0 && probes < maxDiscoveryProbes; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		candidate := candidates[0]
		candidates = candidates[1:]
		key := candidate.String()
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		first := probes == 0
		probes++
		var found bool
		err := client.fetch(ctx, candidate, url.Values{"t": {"caps"}}, func(data []byte, responseURL *url.URL) error {
			caps, parseErr := parseCapabilities(data)
			if parseErr == nil {
				client.caps = caps
				client.endpoint = cleanEndpoint(responseURL)
				found = true
				return nil
			}
			// Inspect only the supplied page: this is endpoint discovery, not a web crawl.
			if first {
				links := advertisedEndpoints(data, responseURL, initial)
				candidates = append(links, candidates...)
			}
			return parseErr
		}, nil)
		if found {
			return client, nil
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, err
			}
			failures = append(failures, err)
			var apiErr *APIError
			var httpErr *HTTPError
			// An unavailable, removed or refused API is not another page of its site:
			// a sibling route could answer for different indexers.
			if first && !answeredOtherPage(err) ||
				errors.Is(err, ErrRateLimited) ||
				errors.Is(err, outbound.ErrDestinationBlocked) ||
				(errors.As(err, &apiErr) && apiErr.Authentication()) ||
				(errors.As(err, &httpErr) && (httpErr.StatusCode == 401 || httpErr.StatusCode == 403 || httpErr.StatusCode == 429 || httpErr.StatusCode == 503)) {
				break
			}
		}
	}
	return nil, errors.Join(append([]error{ErrNotFound}, failures...)...)
}

// Endpoint returns the discovered URL without credentials or query parameters.
func (c *Client) Endpoint() string {
	u := *c.endpoint
	u.User = nil
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	u.RawFragment = ""
	return u.String()
}

// Capabilities returns a defensive copy of the advertised capabilities.
func (c *Client) Capabilities() Capabilities {
	result := c.caps
	if result.Searches != nil {
		result.Searches = make(map[SearchMode]SearchCapability, len(c.caps.Searches))
		for mode, capability := range c.caps.Searches {
			capability.SupportedParams = append([]string(nil), capability.SupportedParams...)
			result.Searches[mode] = capability
		}
	}
	result.Categories = cloneCategories(c.caps.Categories)
	return result
}

func cloneCategories(categories []Category) []Category {
	if categories == nil {
		return nil
	}
	result := make([]Category, len(categories))
	for i, category := range categories {
		result[i] = category
		result[i].Subcategories = cloneCategories(category.Subcategories)
	}
	return result
}

// RateLimit returns the last quota announced in response headers.
func (c *Client) RateLimit() RateLimit { return c.quota }

func validateConfig(config Config) (*url.URL, error) {
	switch config.PublishedAtUnit {
	case "", "seconds", "milliseconds":
	default:
		return nil, errors.New("torznab: published_at_unit must be seconds or milliseconds")
	}
	if config.PageSize < 0 {
		return nil, errors.New("torznab: page size must not be negative")
	}
	u, err := url.Parse(config.URL)
	if err != nil || !validHTTPURL(u) || strings.Contains(config.URL, "#") {
		return nil, errors.New("torznab: an absolute HTTP(S) URL without userinfo or fragment is required")
	}
	if addr, err := netip.ParseAddr(u.Hostname()); err == nil && (addr.Zone() != "" || !outbound.AllowPeerIP(addr.AsSlice())) {
		return nil, outbound.ErrDestinationBlocked
	}
	if _, err := url.ParseQuery(u.RawQuery); err != nil {
		return nil, errors.New("torznab: invalid endpoint query")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	return cleanEndpoint(u), nil
}

func validHTTPURL(u *url.URL) bool {
	if u == nil || (!strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https")) ||
		u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return false
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return false
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return false
	}
	return true
}

func sameOrigin(a, b *url.URL) bool {
	return validHTTPURL(a) && validHTTPURL(b) && strings.EqualFold(a.Scheme, b.Scheme) &&
		strings.EqualFold(a.Hostname(), b.Hostname()) && effectivePort(a) == effectivePort(b)
}

func effectivePort(u *url.URL) string {
	if port := u.Port(); port != "" {
		n, _ := strconv.Atoi(port)
		return strconv.Itoa(n)
	}
	if strings.EqualFold(u.Scheme, "https") {
		return "443"
	}
	return "80"
}

func reservedParameter(key string) bool {
	switch strings.ToLower(key) {
	case "t", "apikey", "o", "q", "cat", "tag", "attrs", "extended", "offset", "limit",
		"rid", "tvdbid", "tvmazeid", "imdbid", "imdb", "tmdbid", "traktid", "season", "ep",
		"artist", "album", "label", "track", "year", "genre", "author", "title", "publisher",
		"booktitle", "maxage", "minsize", "maxsize", "id", "password", "del":
		return true
	}
	return false
}

func cleanEndpoint(u *url.URL) *url.URL {
	result := *u
	query := result.Query()
	for key := range query {
		if reservedParameter(key) {
			delete(query, key)
		}
	}
	result.RawQuery = query.Encode()
	result.ForceQuery = false
	result.User = nil
	result.Fragment = ""
	result.RawFragment = ""
	return &result
}

func (c *Client) makeHTTPClient() *http.Client {
	client := *c.config.HTTPClient
	originalRedirect := client.CheckRedirect
	client.CheckRedirect = func(request *http.Request, via []*http.Request) error {
		if originalRedirect != nil {
			if err := originalRedirect(request, via); err != nil {
				return err
			}
		}
		if !sameOrigin(c.origin, request.URL) {
			return errors.New("torznab: cross-origin redirect refused")
		}
		if len(via) >= 10 {
			return errors.New("torznab: redirect limit exceeded")
		}
		// A redirect must not select a different API key from its Location header.
		query := request.URL.Query()
		for key := range query {
			if strings.EqualFold(key, "apikey") {
				delete(query, key)
			}
		}
		request.URL.RawQuery = query.Encode()
		return nil
	}
	return &client
}

// answeredOtherPage reports that the supplied address works but is not the API.
func answeredOtherPage(err error) bool {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return false
	}
	var httpErr *HTTPError
	if errors.As(err, &httpErr) {
		switch httpErr.StatusCode {
		case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusGone:
			return true
		}
		return false
	}
	return errors.Is(err, errProtocol)
}

func discoveryCandidates(initial *url.URL) []*url.URL {
	routes := []string{"/api", "/api/torznab/all", "/api/torznab", "/torznab/api", "/torznab", "/api/v2.0/indexers/all/results/torznab/api"}
	candidates := []*url.URL{initial}
	prefix := strings.TrimRight(initial.Path, "/")
	if path.Ext(prefix) != "" || apiLooking(initial) {
		prefix = path.Dir(prefix)
	}
	if prefix != "" && prefix != "/" && prefix != "." {
		for _, route := range routes {
			u := *initial
			u.Path = prefix + route
			u.RawPath = ""
			candidates = append(candidates, &u)
		}
		// The root routes of a deeper API address can belong to other indexers.
		if apiLooking(initial) {
			return candidates
		}
	}
	for _, route := range routes {
		u := *initial
		u.Path = route
		u.RawPath = ""
		candidates = append(candidates, &u)
	}
	return candidates
}

func apiLooking(u *url.URL) bool {
	lowerPath := strings.ToLower(u.Path)
	if strings.Contains(lowerPath, "torznab") || strings.Contains(lowerPath, "newznab") {
		return true
	}
	for _, segment := range strings.Split(lowerPath, "/") {
		if segment == "api" || strings.HasPrefix(segment, "api.") {
			return true
		}
	}
	for key, values := range u.Query() {
		if strings.EqualFold(key, "t") {
			for _, value := range values {
				switch strings.ToLower(value) {
				case "caps", "search", "tvsearch", "movie", "music", "book":
					return true
				}
			}
		}
	}
	return false
}

func advertisedEndpoints(data []byte, responseURL, initial *url.URL) []*url.URL {
	base := responseURL
	baseSeen := false
	var links []*url.URL
	seen := make(map[string]struct{})
	tokens := html.NewTokenizer(bytes.NewReader(data))
	for len(links) < maxDiscoveryProbes-1 {
		kind := tokens.Next()
		if kind == html.ErrorToken {
			break
		}
		if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
			continue
		}
		token := tokens.Token()
		if token.Data != "a" && token.Data != "link" && token.Data != "base" {
			continue
		}
		var href string
		for _, attribute := range token.Attr {
			if attribute.Key == "href" {
				href = attribute.Val
				break
			}
		}
		ref, err := url.Parse(strings.TrimSpace(href))
		if err != nil || href == "" || ref.User != nil {
			continue
		}
		target := base.ResolveReference(ref)
		if !sameOrigin(initial, target) {
			continue
		}
		if _, err := url.ParseQuery(target.RawQuery); err != nil {
			continue
		}
		if token.Data == "base" {
			if !baseSeen {
				base = target
				baseSeen = true
			}
			continue
		}
		if !apiLooking(target) {
			continue
		}
		target = cleanEndpoint(target)
		query := initial.Query()
		for key, values := range target.Query() {
			query[key] = values
		}
		target.RawQuery = query.Encode()
		key := target.String()
		if _, exists := seen[key]; !exists {
			seen[key] = struct{}{}
			links = append(links, target)
		}
	}
	return links
}

// fetch hands a successful document to consume. A nil observe is allowed; otherwise
// it receives the bytes of every response, including refused ones.
func (c *Client) fetch(ctx context.Context, target *url.URL, params url.Values, consume func([]byte, *url.URL) error, observe func([]byte)) error {
	if !sameOrigin(c.origin, target) {
		return errors.New("torznab: cross-origin request refused")
	}
	u := cleanEndpoint(target)
	query := u.Query()
	for key, values := range params {
		if reservedParameter(key) {
			key = strings.ToLower(key)
		}
		query[key] = append([]string(nil), values...)
	}
	u.RawQuery = query.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return errors.New("torznab: could not construct HTTP request")
	}
	request.Header.Set("Accept", "application/rss+xml, application/xml, text/xml, text/html;q=0.5")
	response, err := c.httpClient.Do(request)
	if err != nil {
		if response != nil && response.Body != nil {
			if observe != nil {
				data, _ := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
				observe(data)
			}
			response.Body.Close()
		}
		return safeRequestError(ctx, err)
	}
	now := time.Now()
	rate := headerRateLimit(response.Header, now)
	c.quota.Limit = cmp.Or(rate.Limit, c.quota.Limit)
	c.quota.Remaining = cmp.Or(rate.Remaining, c.quota.Remaining)
	c.quota.ResetAt = cmp.Or(rate.ResetAt, c.quota.ResetAt)
	var httpErr error
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		httpErr = &HTTPError{StatusCode: response.StatusCode}
	}
	data, readErr := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if observe != nil {
		observe(data[:min(len(data), maxResponseBytes)])
	}
	response.Body.Close()
	if readErr != nil {
		return errors.Join(httpErr, safeRequestError(ctx, readErr))
	}
	if len(data) > maxResponseBytes {
		return errors.Join(httpErr, errors.New("torznab: response exceeds the size limit"))
	}
	data = utf8Document(data)
	apiErr := parseAPIError(data)
	if httpErr != nil {
		var authentication *APIError
		if errors.As(apiErr, &authentication) && authentication.Authentication() {
			return errors.Join(httpErr, apiErr)
		}
		_, retryValid := outbound.RetryAfter(response.Header.Get("Retry-After"), now)
		if !retryValid && (response.StatusCode == http.StatusTooManyRequests || (rate.Remaining != nil && *rate.Remaining == 0 && rate.ResetAt == nil)) {
			return errors.Join(httpErr, apiErr, ErrRateLimited)
		}
		return errors.Join(httpErr, apiErr)
	}
	if apiErr != nil {
		return apiErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	responseURL := request.URL
	if response.Request != nil {
		responseURL = response.Request.URL
	}
	return consume(data, responseURL)
}

type requestError struct{ cause error }

func (e *requestError) Error() string { return "torznab: HTTP request failed" }
func (e *requestError) Unwrap() error { return e.cause }

func safeRequestError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	// Preserve transport classifications without formatting causes that may
	// contain URLs, credentials, redirect targets or response data.
	return &requestError{cause: err}
}

func headerRateLimit(header http.Header, now time.Time) RateLimit {
	var rate RateLimit
	rate.Limit = headerNonnegativeInteger(header, "RateLimit-Limit", "X-RateLimit-Limit")
	rate.Remaining = headerNonnegativeInteger(header, "RateLimit-Remaining", "X-RateLimit-Remaining")
	if delta := headerNonnegativeInteger(header, "RateLimit-Reset"); delta != nil && *delta <= int64((1<<63-1)/time.Second) {
		reset := now.Add(time.Duration(*delta) * time.Second)
		rate.ResetAt = &reset
	} else if epoch := headerNonnegativeInteger(header, "X-RateLimit-Reset"); epoch != nil {
		reset := time.Unix(*epoch, 0)
		rate.ResetAt = &reset
	}
	return rate
}

func headerNonnegativeInteger(header http.Header, names ...string) *int64 {
	for _, name := range names {
		value, err := strconv.ParseInt(strings.TrimSpace(header.Get(name)), 10, 64)
		if err == nil && value >= 0 {
			return &value
		}
	}
	return nil
}
