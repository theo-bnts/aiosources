# Catalog sharing

[Back to README](../README.md) · [Sources](SOURCES.md) · [Users & public access](USERS.md) · [Usage terms](../LEGAL.md)

AIOSources instances can exchange read-only catalog data directly without exposing source definitions or account credentials. A host publishes shares under **Connections → Shared catalogs**, and a receiving instance syncs them under **Sources → Remote catalogs**.

## Requirements & access modes

Catalog sharing requires an external HTTPS origin configured in `PUBLIC_URL`. Hosts can offer two modes:

- **Named shares:** Private shares created by the administrator with a dedicated URL, generated password, source filter, optional request limits, and optional expiration.
- **Public catalog sharing:** When enabled under **Administration → Users → Public**, visitors can generate their own read-only share links within the data boundaries permitted by the administrator.

## Shared vs. excluded data

Catalog sharing exposes three independent modules—**Torrents**, **Metadata**, and **Debrid cache observations**—and at least one must be enabled by both the sender and the receiver. Optional data groups start **disabled** (Torrents starts enabled for compatibility with existing shares and older instances):

| Shared when enabled | Never shared |
| --- | --- |
| Torrent records with selected published fields (titles, hashes, sizes, categories, dates) | API keys, passwords, and Secrets |
| Media identifiers, years, and season/episode tags (with Torrents) | Private announce URLs or passkeys |
| Audio/subtitle languages and video/audio quality tags (with Torrents) | Personal debrid playback or download links |
| Relative file trees, sizes, and positions (with Torrents) | Source definitions (HTML/JSON/Torznab configs) |
| Film/series TMDB metadata (independent of Torrents) | Administrator settings, user lists, and history |
| Recent reusable debrid cache observations, optionally filtered by service (independent of Torrents) | Personal debrid account libraries |

**Cache-only and metadata-only sharing:** When **Torrent records** is disabled, no torrent entries or details are exported, and the host does not need to maintain the torrent change journal for that share. When a receiving instance disables **Torrent records**, imported cache observations are kept only for hashes already present in the receiver's local sources.

## Sync & local identification

The first sync downloads the shared catalog. Scheduled syncs then fetch incremental updates. During a **Full resync**, existing records stay searchable until the new catalog is ready.

To continue a paused sync from its last checkpoint, choose **Resume** in the run details. If the sync is set to resume automatically, choose **Keep paused** to put it on hold.

Receiving instances always run metadata identification **locally** against their own TMDB, IGDB, Software, MusicBrainz, and Open Library catalogs—remote manual matches are never imported, and local metadata takes priority when merging film/series records. Shared debrid cache observations carry no keys or personal links and expire normally.

## Revocation & responsibility

Disabling a share, revoking public or trusted catalog access, rotating a share password, or narrowing a policy immediately blocks future syncs, though it cannot remove copies a recipient already downloaded. Only share catalog data you are authorized to redistribute.
