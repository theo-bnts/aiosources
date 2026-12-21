// Package torznab discovers and consumes Torznab APIs without provider-specific
// paths or XML mappings in the calling application.
//
// # Discovery and authentication
//
// Open accepts a website URL or a complete API URL. It checks capabilities on
// the supplied URL, same-origin API links in returned HTML, and a bounded set
// of common API paths. This is discovery, not proof that an API does not exist:
// unlinked custom endpoints and APIs hosted on other origins require their exact
// URL. Probes only use GET and never submit login forms or solve challenges.
//
// Authentication supports API keys, existing Cookie headers, a supplied HTTP
// client's cookie jar, and HTTP Basic username/password. Arbitrary website login
// forms require site-specific authentication outside this package. Credentials
// are restricted to the supplied origin, and errors omit URLs and server error
// descriptions. HTTPS is recommended for private remote indexers. When exposed
// through a server-side service, restrict user-supplied URLs to trusted origins
// yourself: this package intentionally permits locally hosted indexer endpoints.
//
// # Metadata and traversal
//
// Capabilities reports advertised search modes, parameters, categories and page
// sizes. There is no universal advertised schema for every release attribute.
// Search and Walk retain all extended values in Item.Attributes, and Attributes
// reports names observed so far. Missing optional numeric values remain nil.
// Returned download URLs and attributes may contain private keys: protect stored
// data and do not publish it unintentionally.
//
// Publication dates normalize to UTC. Config.PublishedAtUnit optionally accepts
// integer Unix dates in "seconds" or "milliseconds"; the unit is never inferred.
// Textual RFC 3339 and RFC 5322 dates remain accepted. Dates retain subsecond
// precision and must fall in UTC years 1 through 9999. With a unit configured,
// invalid dates fail Search and are marked on the affected RawItem in SearchRaw.
// Lossless raw responses and item fragments remain unchanged.
//
// RateLimit reports observed quotas, not page sizes. The client respects common
// quota headers, Retry-After, and the optional newznab:apilimits extension. Local
// pacing defaults to one second between requests when no stronger restriction
// applies. An unknown quota remains unknown; an exhausted quota without a reset
// stops with ErrRateLimited. HTTP 429/503 with Retry-After have bounded retries.
// Requests and waits honor context cancellation.
//
// Walk streams one page at a time, automatically negotiating limit and advancing
// offset by the actual number of records. It detects repeated pages and refuses
// to silently call inconsistent pagination complete. A successful walk means
// the accessible result set ended, not that the full site history was indexed.
// Some indexers expose only recent results or require search text. Moving feeds
// can contain overlapping pages: persist using stable identities and upserts.
// Callback errors stop immediately; persistence and scheduling belong to callers.
//
// Example usage:
//
//	client, err := torznab.Open(ctx, torznab.Config{
//		URL: "https://indexer.example",
//		APIKey: os.Getenv("TORZNAB_API_KEY"),
//	})
//	if err != nil {
//		return err
//	}
//	return client.Walk(ctx, torznab.Query{}, func(page torznab.Page) error {
//		for _, item := range page.Items {
//			if err := store(item); err != nil {
//				return err
//			}
//		}
//		return nil
//	})
package torznab
