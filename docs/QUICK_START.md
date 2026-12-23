# Quick start

[Back to README](../README.md) · [Sources](SOURCES.md) · [Metadata catalogs](METADATA.md) · [App connectors](CONNECTORS.md)

AIOSources turns authorized online sources into one self-hosted, offline-first local indexer. Instead of querying trackers and metadata APIs on every search, it maintains local mirrors in PostgreSQL so browsing, identification, and app requests stay fast and resilient when an upstream site goes down.

## How AIOSources works

1. **Import authorized sources:** Scheduled or manual imports collect index records (titles, info hashes or references, sizes, categories, and dates) from your configured sources into PostgreSQL. Media files and artwork are never downloaded or stored.
2. **Match against local metadata:** Background jobs match imported records against offline metadata mirrors for films, series, games, software, music, and books, keeping ambiguous entries for manual review.
3. **Search, download & connect apps:** Search and Trending query only your local database. External traffic occurs solely during scheduled imports, optional tracker seeder checks, debrid operations, and browser-side image loading from official metadata CDNs.

## Recommended administrator setup

Once signed in at your instance URL with `ADMIN_PASSWORD`:

1. **Add sources** under **Sources → Indexers → Torrents → Settings** (or connect a shared catalog under **Sources → Remote catalogs**). Store any credentials in **Administration → Security → Secrets**, test with a preview, and wait for the first **Full** import to publish.
2. **Enable metadata catalogs** under **Metadata → Catalogs** for the media types you want to identify (Videos, Games, Software, Music, Books), and enable automatic matching under **Metadata → Identification → Settings**.
3. **Configure debrid & proxies (optional)** under **Debrid → Settings** and **Administration → Network** if you want cached availability checks, browser downloads, VirusTotal scanning, or proxy routing.
4. **Create app connections or users** under **Connections** (Stremio/AIOStreams, Torznab, Shared catalogs, Alerts) and **Administration → Users** (Trusted users or Public access).

> **Tip:** Use the **Search settings** bar at the top of the interface to jump directly to any option (including collapsed sections), and hover or tap the **i** icon next to any setting for inline explanations.

## Using a public instance

If you are connecting to an instance hosted by someone else, you do not need Docker or an administrator account. Open the host's public URL, optionally add your own debrid keys in your browser configuration, and browse or generate connection links. See [Users and public access](USERS.md#using-a-public-instance) for details on privacy and browser-stored credentials.
