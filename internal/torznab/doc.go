// Package torznab discovers a Torznab API and reads its pages for the source
// connectors.
//
// Open checks capabilities on the supplied URL, same-origin API links in returned
// HTML, and a bounded set of common API paths. SearchRaw reads one page and keeps
// each item separate, so that an invalid release never hides the others. The
// caller's HTTPClient owns authentication, pacing, quota waits and retries, and the
// caller owns the traversal. Returned URLs and attributes may contain private keys;
// errors never include URLs, credentials or server text.
package torznab
