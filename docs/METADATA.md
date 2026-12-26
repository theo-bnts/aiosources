# Metadata catalogs

[Back to README](../README.md) · [Sources](SOURCES.md) · [App connectors](CONNECTORS.md) · [Usage terms](LEGAL.md)

AIOSources maintains local PostgreSQL mirrors of metadata catalogs under **Metadata → Catalogs**. Search, trending, and identification run strictly against these local mirrors—your search queries and torrent titles are never leaked to external metadata APIs, and lookups remain instant even offline. Posters, icons, and covers load directly in the browser from each provider's official image service and are never stored on disk.

## Catalog overview

| Category | Provider(s) | Key required? | Sync model | Available outputs |
| --- | --- | --- | --- | --- |
| **Videos** | TMDB | Yes (free read token) | Daily ID exports + 14-day change lists + detail API | Search, Trending, Stremio, Torznab, Alerts |
| **Games** | IGDB (via Twitch) | Yes (free Twitch app) | Incremental timestamps + 7-day full reconciliation | Search, Trending, Torznab, Alerts |
| **Software** | NVD CPE, WinGet, Homebrew Cask | No *(optional NVD key)* | Bulk archives + incremental CPE API + icon index | Search, Trending, Torznab, Alerts |
| **Music** | MusicBrainz, Cover Art Archive | No *(optional MetaBrainz token)* | Twice-weekly dumps *(or hourly replication)* | Search, Trending, Torznab, Alerts |
| **Books** | Open Library | No | Monthly full dumps + Recent Changes API | Search, Trending, Torznab, Alerts |

## Catalog details

### Videos (TMDB)
Requires a free [TMDB API read access token](https://www.themoviedb.org/settings/api) saved in **Secrets**. AIOSources combines daily ID exports with TMDB's 14-day change lists and individual detail fetches. If updates are interrupted beyond the 14-day window, AIOSources progressively refreshes existing records while keeping the published catalog available. TMDB branding and data remain subject to TMDB's terms of use.

### Games (IGDB)
Requires a free **Confidential** [Twitch developer application](https://dev.twitch.tv/console/apps) (Client ID + Secret in **Secrets**). Updates run incrementally by default every 15 minutes (paced at 3 req/s within IGDB's 4 req/s cap), paired with a weekly full reconciliation to catch upstream deletions and relation edits. Matching strictly separates incompatible platforms, numbered sequels, and DLC.

### Software (NVD CPE, WinGet, Homebrew Cask)
Works 100% locally with no API key by combining NIST NVD CPE 2.0, Microsoft WinGet, and Homebrew Cask (plus optional CaskFlow, WinGet CDN, and Wikidata remote icon indexes). Adding a free [NVD API key](https://nvd.nist.gov/developers/request-an-api-key) increases incremental polling from 5 to 50 requests per 30 seconds. Filters exclude web plugins and developer libraries by default and can optionally include OS ISOs or filter by platform (`Windows`, `macOS`, `Linux`, `Android`, `iOS`). Pauses exceeding 110 days trigger a fresh snapshot rebuild; anti-collision rules keep software distinct from PC games, books, music, and year-bearing video titles.

### Music (MusicBrainz & Cover Art Archive)
Works without an API key using twice-weekly full exports: the core export is public domain (CC0), while the Cover Art Archive index, imported by default, is licensed under CC BY-NC-SA 3.0 for non-commercial use. Adding a free [MetaBrainz Live Data Feed token](https://metabrainz.org/profile) enables hourly global replication packets (licensed under CC BY-NC-SA 3.0 for non-commercial use). To stay compact, AIOSources stores core release metadata and skips individual tracklists and genres. Long pauses (>7 days / 168 packets) or biannual schema upgrades trigger automatic full-export recovery (pausing safely fail-closed if a newer upstream schema requires an AIOSources update). Default filters keep official releases and exclude audiobooks so Open Library handles them.

### Books & audiobooks (Open Library)
Works without an API key using Open Library's monthly exports and Recent Changes feed (default 15-minute poll). The initial export scan can take several hours depending on hardware and network speed. **Relevant editions only** starts enabled to focus storage on digital, audiobook, and locally matched editions, alongside an optional edition-language filter. If a busy upstream period or long outage breaks Recent Changes continuity, AIOSources waits for the next monthly export while keeping the existing catalog searchable.

## Identification & manual review

Automatic matching under **Metadata → Identification** links imported source records to local catalog entries using normalized identifiers (`imdb_id`, `tmdb_id`, `igdb_id`, `mbid`, ISBN, etc.) and strict title/year/category rules.

- **Several readings, complete titles:** A release name is tried with other typography, sequel numerals, word orders, and without edition labels. A match needs the complete catalog title, or a near-identical one with corroborating evidence such as an identifier, year, artist, vendor, or platform.
- **Uncertain matches are never silently guessed:** Homonyms, multi-book collections, discographies, box sets, and conflicting identifiers stay queued under **Matches → Results** for manual review.
- **Manual precedence:** Manual decisions always override automatic suggestions.
- **Unmatched access:** Records without a metadata match remain searchable via **Search torrents**, where the **Type** filter includes them, and **Sources → Files**.

## Catalog maintenance & behavior

All five metadata catalogs share consistent operational rules:

- **Non-blocking filter changes:** The next update applies new catalog filters without taking your existing catalog offline; when automatic updates are off, start it from **Manual actions**. Out-of-scope entries are pruned only after completion.
- **Independent controls:** Each catalog keeps its own **Statistics**, **History**, outgoing proxy route under **Administration → Network**, and **Maintenance → Reset** action (which clears only that catalog and its identifications while keeping sources, other catalogs, and debrid files intact).
- **Provider limits:** Neither metadata mirror can invent missing upstream facts; corrections appear once published upstream and applied locally.
