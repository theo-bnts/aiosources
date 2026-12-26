<p align="center"><img src="web/public/logo.png" alt="AIOSources logo" width="112" height="112"></p>

# AIOSources

**Turn your online indexers into one self-hosted, offline-first local indexer for movies, series, games, software, music & books, with debrid and app connectors.**

AIOSources imports catalogs from your own authorized online sources into a local PostgreSQL database and matches records locally against offline metadata mirrors. It **stores index records and metadata references only — never media files or artwork**. Because searches run strictly against your local database, results are instant, send no queries to upstream sources or metadata APIs, and stay available even when an upstream site goes offline.

> **Open source & authorized use:** Distributed under the [MIT license](LICENSE), AIOSources is self-hosted and ships with no configured sources, trackers, media files, credentials, or announce URLs. It is designed strictly for content, accounts, and sources you are authorized to access—such as open-source software distributions, OS ISOs, public-domain or Creative Commons catalogs, and authorized private archives or indexers. Instance operators are solely responsible for the sources, credentials, and data they configure or share. See [Usage and service terms](docs/LEGAL.md).

[Install](#install) · [Image tags](#image-tags) · [Environment variables](#environment-variables) · [Documentation](#documentation) · [Help and support](#help-and-support)

## What it does

- **Import your sources:** Schedule full and incremental imports from Torznab, UNIT3D, JSON APIs, HTML pages, or shared remote AIOSources catalogs (extensible to additional source types over time).
- **Match locally across all categories:** Maintain local metadata mirrors for movies & series (TMDB), games (IGDB), software (NVD CPE, WinGet, Homebrew Cask), music (MusicBrainz), and books & audiobooks (Open Library), with manual review for ambiguous matches.
- **Browse & download with debrid:** Search and browse trending titles through the built-in web UI with AllDebrid, Debrid-Link, Deepbrid, Premiumize, Real-Debrid, and TorBox — including browser downloads, streamed multi-file `.zip` archives, and optional VirusTotal scanning.
- **Connect your apps:** Expose independent, revocable connections for Stremio, Nuvio, AIOStreams, Torznab clients, and release alerts (Discord, ntfy, Gotify, Telegram, Slack, and custom webhooks).
- **Multi-user & catalog sharing:** Offer scoped access to trusted accounts or public visitors (client-side encrypted visitor credentials by default), and sync read-only catalogs between AIOSources instances.
- **Built for self-hosting:** Encrypted Secrets vault, incoming/outgoing proxy routing (WARP, VPN, HTTP/SOCKS5, MediaFlow Proxy Light), storage retention controls, and built-in PostgreSQL backup/restore.

Using someone else's public instance? See [Users and public access](docs/USERS.md#using-a-public-instance) — no Docker setup or administrator account required.

## Requirements

- Docker with Docker Compose (`linux/amd64` and `linux/arm64` images available).
- Minimum resources: **4 vCPU, 4 GB RAM, and 50 GB of storage** when all features and metadata catalogs are enabled (smaller setups need less).
- HTTPS via a reverse proxy or tunnel for internet access (HTTP is suitable on a trusted local network).

Sources, metadata providers, and debrid accounts are all optional and configured directly inside the web interface after installation.

## Install

Save this as `compose.yaml`. Replace `XXX.XXX.XXX.XXX` with your server address, set an `ADMIN_PASSWORD` of 12–72 bytes, and change the database password in **both** `POSTGRES_PASSWORD` and `DATABASE_URL`:

```yaml
services:
  aiosources_postgres:
    image: postgres:19-alpine
    restart: unless-stopped
    environment:
      POSTGRES_DB: aiosources
      POSTGRES_USER: aiosources
      POSTGRES_PASSWORD: aiosources
    volumes:
      - aiosources_postgres_data:/var/lib/postgresql
    networks:
      - aiosources_postgres
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U $${POSTGRES_USER} -d $${POSTGRES_DB}"]
      interval: 5s
      timeout: 5s
      retries: 10
    stop_grace_period: 1m
  aiosources:
    depends_on:
      aiosources_postgres:
        condition: service_healthy
    image: ghcr.io/theo-bnts/aiosources:stable
    restart: unless-stopped
    environment:
      DATABASE_URL: postgresql://aiosources:aiosources@aiosources_postgres:5432/aiosources
      PUBLIC_URL: http://XXX.XXX.XXX.XXX:7000 # Replace with your IP address or domain.
      ADMIN_PASSWORD: XXX # Password for the administration interface.
    volumes:
      - aiosources_data:/data:rw
    ports:
      - 7000:7000
    networks:
      - aiosources_postgres
    dns: # Remove these two lines to use the host's DNS, for example for local names.
      - 1.1.1.1
    read_only: true
    tmpfs:
      - /tmp:rw,noexec,nosuid,size=256m
    cap_drop:
      - ALL
    security_opt:
      - no-new-privileges:true
    stop_grace_period: 45s

volumes:
  aiosources_postgres_data:
  aiosources_data:

networks:
  aiosources_postgres:
```

Once the stack is running, open `http://YOUR_SERVER_IP:7000` and sign in with your administrator password. Keep both persistent volumes (`aiosources_postgres_data` and `aiosources_data`). They hold your database, source definitions, settings, and encryption key.

See [Quick start](docs/QUICK_START.md) for the post-install workflow and [Deployment & maintenance](docs/DEPLOYMENT.md) for HTTPS, backups, and advanced settings.

## Image tags

- **`ghcr.io/theo-bnts/aiosources:stable`** — recommended production channel following promoted releases.
- **`:<version>`** — a fixed stable release, such as `:2.8.0`. `:latest` is the same image as `:stable`.
- **`:preview`** — the test image published by CI on `main`. Preview builds have no GitHub release or Git tag.
- **`:<full-commit-sha>`** — use the full 40-character commit SHA as the tag to pin any published build.

Always back up both persistent volumes before updating or switching channels (an older image may refuse a schema upgraded by a newer release). Upgrading to 2.8 requires running 2.6 or later first; migrating from V1 requires starting with fresh volumes.

## Environment variables

Most configuration lives in the web UI. Source credentials, metadata tokens, and debrid keys belong in **Secrets** inside the interface rather than environment variables.

| Variable | Purpose |
| --- | --- |
| `DATABASE_URL` | PostgreSQL connection URL (required). |
| `PUBLIC_URL` | External origin (scheme, host, optional port) used in generated connection and sharing links. |
| `ADMIN_PASSWORD` | Administrator sign-in password (12–72 bytes; generated at first boot if omitted). |
| `DATA_DIR` | Persistent application data directory (`/data` in the container). |
| `PROVIDERS_DIR` | Directory for source definitions (`/data/providers` in the container). |
| `BIND` | Listening interface and port (`0.0.0.0:7000` in the container). |
| `MASTER_KEY` | Optional 32-byte encryption key for externally managed secrets. Preserve existing keys on upgrade. |

See [Deployment & maintenance](docs/DEPLOYMENT.md) before changing paths, passwords, or encryption keys.

## Documentation

| Guide | Covers |
| --- | --- |
| [Quick start](docs/QUICK_START.md) | Core workflow, setup order, and visitor overview |
| [Sources](docs/SOURCES.md) | Templates (Torznab, UNIT3D, JSON, HTML), schedules, and private sources |
| [Metadata catalogs](docs/METADATA.md) | Videos, Games, Software, Music, Books, and manual identification review |
| [Debrid & downloads](docs/DEBRID.md) | Availability checks, streamed ZIPs, VirusTotal scanning, and cleanup |
| [App connectors](docs/CONNECTORS.md) | Stremio, Nuvio, AIOStreams, Torznab, and release alerts |
| [Catalog sharing](docs/SHARING.md) | Exporting and syncing read-only catalogs between instances |
| [Users & public access](docs/USERS.md) | Administrator, trusted accounts, public visitor mode, and privacy |
| [Network & proxies](docs/NETWORK.md) | Incoming reverse proxies, outgoing WARP/VPN/MediaFlow routing, and timeouts |
| [Deployment & maintenance](docs/DEPLOYMENT.md) | HTTPS, storage retention, backups/restore, upgrades, and troubleshooting |

## Help and support

- [GitHub Issues](https://github.com/theo-bnts/aiosources/issues) for reproducible bugs and feature requests (remove API keys, private links, and personal data before posting).
- [Discord](https://discord.gg/BeWXEDsuQK) for community help **in French only**.
- [GitHub Sponsors](https://github.com/sponsors/theo-bnts) to support development.
- [Contributing](.github/CONTRIBUTING.md) · [Security policy](.github/SECURITY.md)

## License and acknowledgements

AIOSources is distributed under the [MIT license](LICENSE). See [Usage and service terms](docs/LEGAL.md) and [third-party license notices](web/public/THIRD-PARTY-NOTICES.txt).

Film and series metadata and posters are provided by [TMDB](https://www.themoviedb.org). This product uses the TMDB API but is not endorsed or certified by TMDB; TMDB branding and data remain subject to their [terms](https://developer.themoviedb.org/docs/faq). Game metadata and covers are provided by [IGDB](https://www.igdb.com); software metadata and icons by [NIST NVD](https://nvd.nist.gov), [Microsoft WinGet](https://github.com/microsoft/winget-pkgs), [Homebrew](https://brew.sh), [CaskFlow](https://github.com/alielsokary/CaskFlow) (MIT), [Wikidata](https://www.wikidata.org) (CC0), and [Wikimedia Commons](https://commons.wikimedia.org) (this product uses the NVD API but is not endorsed or certified by the NVD); music metadata and cover art by [MusicBrainz](https://musicbrainz.org) and the [Cover Art Archive](https://coverartarchive.org); and book metadata and covers by [Open Library](https://openlibrary.org).

## Star History

<a href="https://www.star-history.com/?repos=theo-bnts%2Faiosources&type=date&legend=top-left">
 <picture>
   <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/chart?repos=theo-bnts/aiosources&type=date&theme=dark&legend=top-left" />
   <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/chart?repos=theo-bnts/aiosources&type=date&theme=light&legend=top-left" />
   <img alt="Star History Chart" src="https://api.star-history.com/chart?repos=theo-bnts/aiosources&type=date&legend=top-left" />
 </picture>
</a>
