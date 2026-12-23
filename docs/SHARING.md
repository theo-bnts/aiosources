# Catalog sharing

[Back to README](../README.md) · [Sources](SOURCES.md) · [Users & public access](USERS.md) · [Usage terms](LEGAL.md)

AIOSources instances can exchange read-only catalog data directly without exposing source definitions or account credentials. A host publishes shares under **Connections → Shared catalogs**, and a receiving instance syncs them under **Sources → Remote catalogs**.

## Requirements & access modes

On the publishing instance, set `PUBLIC_URL` to its external HTTPS origin. All catalog links require HTTPS. Administrators can prepare disabled shares before configuring it. When switching from HTTP to HTTPS, regenerate public and trusted links and update the URL and password on each receiving instance.

- **Administrators** can create named shares with a dedicated URL, generated password, source filter, optional request limits and optional expiration.
- **Trusted users** can create links when the administrator allows shared catalogs for their account.
- **Public visitors** can create links when the administrator enables public access and shared catalogs.

Under **Administration → Users**, administrators can limit sources, fields, data types and debrid services separately for trusted users and public visitors.

## Shared vs. excluded data

New shares and remote catalogs in the web interface start with all available data selected, including torrent details. Trusted users and public visitors can narrow the choices allowed by the administrator. New named shares and remote connections start disabled. Existing configurations keep their selections.

The receiver gets only the data selected on both sides. If a sync reports no matching data, check **Shared data** on both instances. Select at least one common type. For a cache-only sync, both sides must also allow at least one common debrid service.

| Shared when enabled | Never shared |
| --- | --- |
| Torrent records with selected published fields (titles, hashes, sizes, categories, dates) | API keys, passwords, and Secrets |
| Media, book and music identifiers, authors, artists, years, and season/episode tags (with Torrents) | Private announce URLs or passkeys |
| Audio/subtitle languages and video/audio quality tags (with Torrents) | Personal debrid playback or download links |
| Relative file trees, sizes, and positions (with Torrents) | Source definitions (HTML/JSON/Torznab configs) |
| Film/series TMDB metadata (independent of Torrents) | Administrator settings, user lists, and history |
| Recent debrid cache observations, including hashes, file paths and sizes, even when Torrents is off | Personal debrid account libraries |

Book and music identifiers (ISBN, Open Library, author, artist, album) travel only when both instances run a version that shares them. The first sync after both are updated downloads the full catalog again.

When the administrator enables **Torrent records** or limits the sources, the host shares cache observations only for hashes in the permitted catalog. Deselecting torrent records on a visitor link or receiver keeps that limit in place.

When the administrator disables **Torrent records**, the host skips torrent entries and details and does not need the torrent change journal for that share. With all sources allowed, cache observations can then include hashes outside the host catalog. A receiver syncing without torrent records keeps only observations for hashes already present locally. With torrent records, include **Info hash** so the receiver can match observations to the imported records.

## Sync & local identification

The first sync downloads the shared catalog. Scheduled syncs then fetch incremental updates. During a **Full resync**, existing records stay searchable until the new catalog is ready.

To continue a paused sync from its last checkpoint, choose **Resume** in the run details. If the sync is set to resume automatically, choose **Keep paused** to put it on hold.

Receiving instances always run metadata identification **locally** against their own TMDB, IGDB, Software, MusicBrainz, and Open Library catalogs—remote manual matches are never imported, and local metadata takes priority when merging film/series records. Shared debrid cache observations carry no keys or personal links and expire normally.

## Revocation & responsibility

Existing public and trusted links follow the current permissions. If the administrator removes access to all the debrid services selected for a link, it stops sharing cache observations. If none of its selected torrent fields are allowed, it stops sharing torrent records and their details. The link still serves other permitted data as long as at least one source and one data type remain in scope.

Disabling a share, revoking public or trusted catalog access, or rotating a password blocks future syncs with that access. These changes cannot remove copies a recipient already downloaded. Only share catalog data you are authorized to redistribute.
