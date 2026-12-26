# Sources

[Back to README](../README.md) · [Quick start](QUICK_START.md) · [Metadata catalogs](METADATA.md) · [Catalog sharing](SHARING.md)

AIOSources ships with no preconfigured sources or credentials. Administrators connect only sources they are authorized to access, either visually in **Sources → Indexers → Torrents** or by importing JSON definitions. The collection engine currently targets torrent indexers (plus shared remote AIOSources catalogs) and is built to accommodate additional source types over time.

## Source templates

| Template | Best used for | Authentication & format notes |
| --- | --- | --- |
| **Torznab** | Indexer APIs or Torznab feeds from other tools | Standard XML feed; optional `replace_invalid_xml_controls` handles malformed control characters |
| **UNIT3D** | Compatible UNIT3D-based platforms | Pre-mapped JSON API structure ready to adapt per site |
| **JSON** | Structured REST or JSON listing endpoints | Uses `"adapter": "json"` with configurable field paths and pagination |
| **HTML** | Websites exposing listings only in page HTML | Uses CSS selectors for rows, fields, pagination, and optional detail pages |

Store all site credentials, API keys, and cookies in **Administration → Security → Secrets** and reference them by name—never embed secrets inside JSON definitions you plan to share.

## HTML source specifics

When configuring an **HTML** source, keep these constraints in mind:

- **Stable selectors:** Target a repeating row element and extract an immutable record identifier (such as a numeric ID in a link) rather than a title or row index that can shift when new listings arrive.
- **Detail pages:** If the main listing omits an info hash or key metadata, configure a detail-page URL and selectors; because detail fetches multiply HTTP requests, adjust request spacing accordingly.
- **Invalid records:** By default, a page stops if a required field is missing or invalid. Enabling **Reject the invalid record and continue** skips malformed individual rows, removed detail pages (404 or 410) and unreadable torrent files, and keeps their published version, while still stopping safely on broken layouts or connection failures.
- **Hard limits:** The HTML collector cannot execute client-side JavaScript or bypass login challenges, CAPTCHAs, or anti-bot protections. Site redesigns can invalidate selectors without warning.

## Imports, schedules & reliability

Each source supports four run types:

- **Preview:** Inspects parsed fields and pagination without saving records to the published catalog.
- **(Re)build:** Rebuilds the source catalog and swaps it in atomically on success; existing published records remain searchable throughout the rebuild. A (Re)build that returns no records never replaces an existing catalog; delete the source to remove its records. When the source announces a total, a rise during a (Re)build means that new records are arriving: the import completes, but published records missing from the listing are kept until another (Re)build; a lower total stops the import.
- **Update:** Fetches new torrents after the initial complete catalog is built. It never removes torrents deleted from the source: only a (Re)build does, started by hand or with **Rebuild whole source periodically**.
- **Fetch source details:** Fills fields missing from published records, newest first (optionally scoped to specific categories or unresolved items). With **Fetch source details after imports**, each successful import adds its new torrents to the list of the source, and details are fetched until the next import is due. Details always give way to imports and the page budget does not limit them, so keep the request spacing and limits the source allows. A detail that fails stays in the list, behind the others, and is tried again with the increasing delays of **Information retries**. The source card shows how many torrents are left.

A new source becomes searchable only after its first complete import publishes. Long imports respect page and duration budgets: paused runs checkpoint progress and resume cleanly, and **Retry failed scheduled imports** (off by default) retries transient failures from the last committed page. A saved change of the source applies to its import from the next page: the import continues with a new name, schedule or request pace, and starts over when the address, filters or fields change.

## Announce URLs, private sources & raw browsing

Classify each source and add its announce URL under **Debrid → Settings → Announce URLs**. Seeder checks contact only the tracker of that URL: no tracker is bundled, and a source without a URL shows unknown seeders. For a public source the URL is optional and never added to downloads.

Enable **Private source** when downloading requires a personal announce URL, stored in **Secrets**. Without an authorized announce URL, uncached private-source records are omitted from direct downloads and Torznab magnets (cached debrid playback still depends on your debrid service).

To inspect imported records directly—including releases not yet matched to a metadata catalog—use **Sources → Files**.
