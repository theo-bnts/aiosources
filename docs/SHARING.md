# Catalog sharing

[Back to README](../README.md) · [Sources](SOURCES.md) · [Users & public access](USERS.md) · [Usage terms](../LEGAL.md)

AIOSources instances can exchange read-only catalog data directly without exposing source definitions or account credentials. A host publishes shares under **Connections → Shared catalogs**, and a receiving instance syncs them under **Sources → Remote catalogs**.

## Requirements & access modes

Catalog sharing requires an external HTTPS origin configured in `PUBLIC_URL`. Hosts can offer two modes:

- **Named shares:** Private shares created by the administrator with a dedicated URL, generated password, source filter, optional request limits, and optional expiration.
- **Public catalog sharing:** When enabled under **Administration → Users → Public**, visitors can generate their own read-only share links within the data boundaries permitted by the administrator.

## Shared vs. excluded data

Optional data groups start **disabled** and must be permitted by both the sender and the receiver:

| Shared when enabled | Never shared |
| --- | --- |
| Published torrent fields (titles, hashes, sizes, categories, dates) | API keys, passwords, and Secrets |
| Media identifiers, years, and season/episode tags | Private announce URLs or passkeys |
| Audio/subtitle languages and video/audio quality tags | Personal debrid playback or download links |
| Relative file trees, sizes, and positions | Source definitions (HTML/JSON/Torznab configs) |
| Film/series metadata and recent reusable debrid cache observations | Administrator settings, user lists, and history |

## Sync & local identification

The initial sync downloads the permitted snapshot; subsequent scheduled imports fetch incremental updates (with a manual **Full resync** available). Existing local records stay searchable until a full resync succeeds.

The receiver saves progress after each validated page. A timeout, an empty HTTP 200 response or a temporary gateway error triggers a retry of the same request within the import’s saved retry limit. If a scheduled sync has already saved pages and exhausts its retries, it pauses until the next scheduled sync. For a manual import or a retry limit of zero, use **Resume** in run details. **Keep paused** prevents scheduled continuation.

If the host reports that a snapshot has expired, the receiver requests a fresh full snapshot once per attempt. It replaces the pending data only after validating the first new page. Previously published records remain available until the new sync completes.

Receiving instances always run metadata identification **locally** against their own TMDB, IGDB, Software, MusicBrainz, and Open Library catalogs—remote manual matches are never imported, and local metadata takes priority when merging film/series records. Shared debrid cache observations carry no keys or personal links and expire normally.

## Revocation & responsibility

Disabling a share, revoking public catalog access, or rotating a share password immediately blocks future syncs, though it cannot remove copies a recipient already downloaded. Only share catalog data you are authorized to redistribute.
