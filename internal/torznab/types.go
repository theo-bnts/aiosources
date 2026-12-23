package torznab

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// Config configures automatic discovery on one site.
type Config struct {
	// URL is a site URL or a complete Torznab endpoint. Discovery probes a
	// bounded set of common paths and same-origin links advertised by the site.
	URL string
	// HTTPClient is required. It owns authentication, pacing, quota waits and
	// retries. Cross-origin redirects are refused whatever its own policy.
	HTTPClient *http.Client
	// PageSize is the preferred number of results per request. Zero uses the
	// indexer's advertised default. The advertised maximum is always respected.
	PageSize int
	// AdvisoryTotals retains response totals as metadata without using them
	// as bounds or completion signals. Enable only for indexers with capped
	// totals. Offset checks still apply.
	AdvisoryTotals bool
	// ReplaceInvalidXMLControls replaces forbidden ASCII control bytes with
	// spaces when parsing search responses. Disabled by default. RawPage and
	// RawItem retain the original bytes; all other XML checks still apply.
	ReplaceInvalidXMLControls bool
	// PublishedAtUnit enables integer Unix publication dates in seconds or
	// milliseconds. Empty accepts textual dates only; units are never guessed.
	// Textual dates remain supported, and normalized dates use UTC.
	PublishedAtUnit string
}

// SearchMode selects a Torznab search function.
type SearchMode string

const (
	ModeSearch SearchMode = "search"
	ModeTV     SearchMode = "tvsearch"
	ModeMovie  SearchMode = "movie"
	ModeMusic  SearchMode = "music"
	ModeBook   SearchMode = "book"
)

// Query describes a search. Its zero value requests the indexer's unfiltered
// feed. Some indexers restrict that feed to recent releases or require a query.
type Query struct {
	Mode       SearchMode
	Text       string
	Categories []int
	// Offset is the initial result offset, allowing an application to resume.
	// Offsets are not stable checkpoints if the indexer changes its ordering.
	Offset int
	// Limit overrides Config.PageSize for this query.
	Limit int
	// Params adds search-specific parameters, such as imdbid, tvdbid, season,
	// ep, or maxage. It cannot override a ManagedParameter. SupportedParams is
	// advisory because implementations vary.
	Params url.Values
}

// Capabilities describes the limits, search modes, and categories of an indexer.
type Capabilities struct {
	Title      string
	Limits     Limits
	Searches   map[SearchMode]SearchCapability
	Categories []Category
}

// Limits contains advertised result counts. Zero means not advertised.
type Limits struct {
	Default int
	Max     int
}

// SearchCapability describes one advertised search function.
type SearchCapability struct {
	Available       bool
	SupportedParams []string
}

// Category is a provider-advertised category, including its subcategories.
type Category struct {
	ID            int
	Name          string
	Subcategories []Category
}

// Item is a normalized RSS release. A missing size remains nil rather than
// becoming zero. Seeder and peer counts are transient and left uninterpreted in
// Attributes, so an unreadable one never rejects a release. Attributes preserves all unique extended values, including
// provider-specific metadata and external IDs. URLs may contain private keys.
type Item struct {
	GUID        string              `json:"guid,omitempty"`
	Title       string              `json:"title"`
	Link        string              `json:"link,omitempty"`
	Comments    string              `json:"comments,omitempty"`
	PublishedAt *time.Time          `json:"published_at,omitempty"`
	Size        *int64              `json:"size,omitempty"`
	InfoHash    string              `json:"info_hash,omitempty"`
	MagnetURL   string              `json:"magnet_url,omitempty"`
	Categories  []int               `json:"categories,omitempty"`
	Attributes  map[string][]string `json:"attributes,omitempty"`
}

// Page is one result page. Offset is the server offset, or the requested offset
// if omitted by the server. Total is nil when no total was advertised. A server's
// total covers its accessible search results, not necessarily its full history.
type Page struct {
	Items     []Item     `json:"items"`
	Offset    int        `json:"offset"`
	Total     *int       `json:"total,omitempty"`
	RateLimit *RateLimit `json:"rate_limit,omitempty"`
}

// RateLimit contains the most recently observed API quota. Nil fields mean
// unknown, not unlimited. Limits in t=caps describe page size, not this quota.
// ResetAt is when another request may become available, not a guarantee that
// the entire quota is replenished. Values are derived from response headers or
// a newznab:apilimits element; discovery does not deliberately exhaust a quota.
type RateLimit struct {
	Limit     *int64     `json:"limit,omitempty"`
	Remaining *int64     `json:"remaining,omitempty"`
	ResetAt   *time.Time `json:"reset_at,omitempty"`
}

// APIError represents a Torznab <error> document, including HTTP 200 responses.
// Its description is not kept: a server may echo credentials there.
type APIError struct{ Code int }

// Authentication reports that the server refused the credentials.
func (e *APIError) Authentication() bool { return e.Code >= 100 && e.Code <= 102 }

func (e *APIError) Error() string {
	return fmt.Sprintf("torznab: API error %d", e.Code)
}

// HTTPError represents a non-successful HTTP status.
type HTTPError struct{ StatusCode int }

func (e *HTTPError) Error() string {
	return fmt.Sprintf("torznab: HTTP status %d", e.StatusCode)
}

var (
	// ErrNotFound means no valid Torznab capabilities document was found at
	// the inspected paths. It does not prove the site has no hidden endpoint.
	ErrNotFound = errors.New("torznab: no Torznab endpoint found at the inspected paths")
	// ErrRateLimited means a quota is exhausted without a usable reset time.
	ErrRateLimited = errors.New("torznab: API quota exhausted without a reset time")
	// ErrPaginationStalled indicates an offset mismatch or inconsistent
	// pagination metadata: the traversal must not be reported as complete.
	ErrPaginationStalled = errors.New("torznab: pagination did not advance consistently")
	// ErrUnsupportedSearch indicates a search mode explicitly unavailable or
	// a specialized mode not advertised by the indexer.
	ErrUnsupportedSearch = errors.New("torznab: unsupported search mode")
)
