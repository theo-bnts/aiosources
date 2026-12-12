<p align="center"><img src="web/public/logo.png" alt="AIOSources logo" width="112" height="112"></p>

# AIOSources

**Your sources, together. Find a title, choose a version and watch or download it.**

AIOSources brings your own source catalogs into one searchable library. Connect it to Stremio, Nuvio, AIOStreams or a Torznab-compatible application, or use its web interface. Once configured, imports, film, series, game, software, music and book identification, and availability checks can run automatically.

AIOSources is open source and self-hosted. It includes no sources or media: connect services you are authorized to use and share only information you have the right to share.

[Install](#install-your-instance) · [First steps](#first-steps) · [Connect your apps](#connect-your-apps) · [Documentation](#documentation) · [Help](#help-and-support)

## What you can do

- **Find the right version.** Search films, series, games, software, music and books by their familiar titles, vendors, artists or authors, choose an episode or file and compare releases. Filter by year, language, source or cached availability.
- **Connect your own sources.** Use Torznab, HTML, JSON or UNIT3D templates. Configure them visually or import your own JSON, preview the results and schedule updates.
- **Watch and download.** Connect your player, download a ready file from the browser or add a release to your debrid account and follow its preparation.
- **Choose your debrid services.** AllDebrid, Debrid-Link, Deepbrid, Premiumize, Real-Debrid and TorBox are supported. Availability features vary by service.
- **Tailor each connection.** Create several Stremio or Torznab connections with different sources, media types, services, filters and sorting priorities.
- **Share a catalog or open a public instance.** Exchange catalogs with other instances, or offer public Search, Stremio, Torznab and read-only catalog sharing.
- **Keep control.** Review uncertain identifications, see request history, choose retained data and search indexes, understand storage use and find any setting from the search bar on desktop or mobile.

Using someone else's public instance? Follow the [visitor guide](docs/PUBLIC_INSTANCES.md#use-a-public-instance). You do not need Docker or an AIOSources administrator account.

## Install your instance

### Requirements

- A server or computer running Docker with Docker Compose. Linux `amd64` and `arm64` images are available.
- Recommended resources: **4 vCPU, 8 GB RAM and 80 GB of storage** if all features are used (all metadata catalogs, automatic identification, sources and search indexes). Smaller setups work when only a subset of features is enabled.
- Access to compatible sources you are authorized to use. Source configurations are supplied by you.
- A [TMDB API read access token](https://www.themoviedb.org/settings/api) for film and series identification. Book identification uses Open Library and needs no API key. Its optional catalog uses relevance filters by default to reduce storage; you can also limit edition languages.
- For game identification, a [Twitch developer application](https://dev.twitch.tv/console/apps) with its client ID and client secret. [Set up games](docs/GAMES.md).
- For software identification, NIST NVD CPE 2.0, Microsoft WinGet, Homebrew Cask and optional WinGet and CaskFlow icon indexes work locally with no API key required; an optional free [NVD API key](https://nvd.nist.gov/developers/request-an-api-key) accelerates incremental updates. [Set up software](docs/SOFTWARE.md).
- For music identification, MusicBrainz and Cover Art Archive work with no API key using twice-weekly CC0 exports; an optional free [MetaBrainz Live Data Feed token](https://metabrainz.org/profile) enables hourly updates. [Set up music](docs/MUSIC.md).
- Optionally, an account with a supported debrid service for debrid playback and downloads.
- An HTTPS address for use over the internet. HTTP is suitable for a trusted local network.

### Start with Docker Compose

Save this as `compose.yaml`. Replace `XXX.XXX.XXX.XXX` with your server address and `XXX` with an administrator password of 12–72 bytes. Change the database password in **both** `POSTGRES_PASSWORD` and `DATABASE_URL`.

```yaml
services:
  aiosources_postgres:
    image: postgres:18-alpine
    command: postgres -c shared_buffers=16MB
    restart: unless-stopped
    environment:
      POSTGRES_DB: aiosources
      POSTGRES_USER: aiosources
      POSTGRES_PASSWORD: aiosources
    volumes:
      - aiosources_postgres_data:/var/lib/postgresql
    networks:
      - aiosources_postgres
  aiosources:
    depends_on:
      - aiosources_postgres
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
      - aiosources # Also connect AIOStreams to this network if needed.
      - aiosources_postgres
    dns:
      - 1.1.1.1

volumes:
  aiosources_postgres_data:
  aiosources_data:

networks:
  aiosources:
  aiosources_postgres:
```

Start the application:

```sh
docker compose up -d
```

Open `http://YOUR_SERVER_IP:7000` and sign in with your administrator password. Keep both volumes: they contain your settings, catalog and credentials. For internet access, configure HTTPS and set `PUBLIC_URL` to that external address; changing this value does not enable HTTPS by itself. See [installation settings](docs/SETTINGS.md).

The example gives PostgreSQL a 16 MB shared cache for servers with limited RAM. If your server has RAM to spare, increasing `shared_buffers` to `64MB` or `128MB` can make searches faster, especially when several run at once. After editing the `command` line, apply the change with `docker compose up -d aiosources_postgres`.

## First steps

1. **Add a source** in **Sources → Indexers → Torrents → Settings**. Choose a template or import your JSON, select its credential from Secrets, and save. Enable the source and use **Run manual import → Preview** to check a sample, then start an import. Choose automatic updates in the source's **Schedules** section.
2. **Set up film and series information** in **Metadata → Catalogs → Videos → Settings** with your TMDB token and enable automatic updates.
3. **For games**, add your Twitch client ID and client secret in **Metadata → Catalogs → Games → Settings**, then enable IGDB updates. [Game setup](docs/GAMES.md).
4. **For software**, choose your catalog filters and enable Software updates in **Metadata → Catalogs → Software → Settings**, optionally adding a free NVD API key for faster incremental updates. [Software setup](docs/SOFTWARE.md).
5. **For music**, choose your catalog filters and enable MusicBrainz updates in **Metadata → Catalogs → Music → Settings**, optionally adding a MetaBrainz Live Data Feed token for hourly updates. [Music setup](docs/MUSIC.md).
6. **For books**, choose your catalog filters and enable Open Library updates in **Metadata → Catalogs → Books → Settings**. The default keeps digital, audio and locally referenced editions; language filtering is optional and starts disabled. The first import can take hours; later updates follow recent changes. [Book setup and recovery](docs/BOOKS.md).
7. **Review identification** in **Metadata → Identification** for videos, games, software, music and books. Adjust automatic identification in its **Settings** tab. Videos, Games, Software, Music, Books and Identification each keep their own history.
8. **Add your debrid keys** in **Debrid → Settings** if you want debrid playback or browser downloads. Only configured services are offered for your private connections.
9. **Open Search** to find a title, or create a connection for your preferred application below.

A new source becomes available after its first successful complete import. A paused import can usually resume; its history explains whether it is waiting for a limit, a source response or an action from you.

## Connect your apps

### Stremio, Nuvio and AIOStreams

These connections play films and series. Use the web interface or Torznab for games, software, music and books.

1. Open **Connections → Stremio → Settings** and choose **Create access**.
2. Give the connection a name. Optionally choose **Filters**, up to three **Sorting** priorities, or adjust **Request limits** and **Expiration**.
3. Save the installation link when shown, then enable the connection.
4. Install the manifest URL as a custom addon in Stremio or Nuvio, or add it as a custom addon in AIOStreams. Use an address reachable by that application.

By default, Admin and Trusted playback follows the debrid API connection. Public players open debrid links directly. Adjust [Stremio playback routing](docs/NETWORK.md#stremio-playback) for each service and audience.

When AIOSources provides debrid playback, leave **Service Wrap** and **Reconfigure Service** disabled for this addon in AIOStreams. Keep installation links private: they grant access without your administrator password. You can disable, replace or delete each connection independently.

### Torznab-compatible applications

Open **Connections → Torznab**, create and enable an access, then copy its URL and API key into your client. Configure the sources, media types and optional filters for that connection. Your download client handles downloading. See the [Torznab guide](docs/TORZNAB.md).

## Search, share and manage

**Search** finds identified films, series, games, software, music and books. Open a title to compare releases, select a ready download or add one to your debrid service. **Sources → Files** searches imported source records directly. Both search your local catalog; they do not send your search text to TMDB, IGDB, NVD, WinGet, Homebrew, MusicBrainz, Open Library or your sources. Posters, icons and covers load from the providers’ image services without being stored on your instance. [Set up software](docs/SOFTWARE.md) · [Set up music](docs/MUSIC.md) · [Set up books](docs/BOOKS.md).

**Connections → Shared catalogs** lets you grant another instance access to selected data. **Sources → Remote catalogs** imports a catalog shared with you. Optional shared details, film and series information, and reusable cache observations require permission on both sides. Credentials and private announce URLs are never included. See [catalog sharing](docs/SHARING.md).

**Administration → Users → Public** lets you offer Search, Stremio, Torznab and Shared catalogs independently. Visitors cannot open administration. By default, visitors use personal credentials remembered in their encrypted browser configuration without server storage. The administrator can separately authorize instance debrid accounts or announce URLs. Public catalog sharing includes only the data you allow. Source names and filters are available in all enabled visitor features. See [public instances](docs/PUBLIC_INSTANCES.md) for privacy and hosting choices.

**Trusted users** can use the instance’s debrid accounts and private sources without administration access. Create their email and password under **Administration → Users → Trusted**, then choose its features and whether it uses instance or personal debrid accounts and announces. Accounts start disabled. The administrator replaces forgotten passwords; no email recovery is required. See the [trusted user guide](docs/TRUSTED_USERS.md).

Use **History** and **Logs** to follow work, **Storage** to see what takes space, and **Security** for secrets, sign-in settings and sessions. **Network** manages trusted incoming proxies and outgoing WARP or compatible proxies. The settings search takes you directly to a control, including options in collapsed sections.

## Update or try a preview

The example uses `:stable`, the recommended channel. To update:

```sh
docker compose pull
docker compose up -d
```

Back up both volumes before updating. Keep them when recreating containers; `docker compose down -v` deletes them.

To test a prerelease, replace `:stable` with `:preview` and run the same commands. Preview builds may contain unfinished changes. A `:sha-FULL_COMMIT_SHA` image pins an exact build. Back up before switching channels: an older image may not accept data already upgraded by a newer version.

**Upgrading to 2.7?** Install AIOSources 2.6 or later first. Earlier versions must go through the latest 2.6 build before installing 2.7. Keep your existing volumes and back up before upgrading; your sources, progress and settings are preserved. Fresh installations can start directly on 2.7.

**Moving from V1?** Back up your V1 volume and start V2 with fresh volumes. V1 data cannot be used directly by V2. Keep the original backup until you are satisfied with the migration.

## Environment settings

Most options are configured in the application. These are the supported AIOSources environment variables; source, metadata and debrid keys belong in **Secrets**.

| Variable | Purpose |
| --- | --- |
| `DATABASE_URL` | PostgreSQL connection address; required. |
| `PUBLIC_URL` | Address used by your apps and shared links, including scheme and port when needed. |
| `ADMIN_PASSWORD` | Administrator sign-in password. Set one explicitly for a Compose installation. |
| `DATA_DIR` | Persistent application data; `/data` in the image. |
| `PROVIDERS_DIR` | Source configuration folder; `/data/providers` in the image. |
| `BIND` | Listening address; `0.0.0.0:7000` in the image. |
| `MASTER_KEY` | Optional encryption key for deployments that manage their own key. Preserve the existing key when updating. |

See [installation settings](docs/SETTINGS.md) before changing paths, passwords or encryption keys.

## Documentation

- [Sources and schedules](docs/CONFIGURATION.md) · [HTML source setup](docs/HTML_SOURCES.md)
- [Games](docs/GAMES.md) · [Software](docs/SOFTWARE.md) · [Music](docs/MUSIC.md) · [Books and audiobooks](docs/BOOKS.md) · [Search, identification, history and storage](docs/OPERATIONS.md)
- [Debrid services and downloads](docs/DEBRID.md)
- [Stremio, Nuvio and public instances](docs/PUBLIC_INSTANCES.md) · [Torznab](docs/TORZNAB.md)
- [Shared and remote catalogs](docs/SHARING.md)
- [Network and proxies](docs/NETWORK.md) · [Installation and updates](docs/SETTINGS.md)

## Help and support

- [GitHub issues](https://github.com/theo-bnts/aiosources/issues) for reproducible bugs and suggestions. Remove keys, private links and personal data from reports.
- [Discord](https://discord.gg/BeWXEDsuQK) for community help **in French only**.
- [GitHub Sponsors](https://github.com/sponsors/theo-bnts) to support the project.

Contributions are welcome: see [Contributing](CONTRIBUTING.md). Report security issues [privately](SECURITY.md).

## License and acknowledgements

AIOSources is distributed under the [MIT license](LICENSE). Use it only with content and services you are authorized to access; see [usage and service terms](LEGAL.md).

[Licenses and third-party notices](web/public/THIRD-PARTY-NOTICES.txt). Original copyrights are preserved.

Film and series information and posters are provided by [TMDB](https://www.themoviedb.org). This product uses the TMDB API but is not endorsed or certified by TMDB. TMDB branding and data remain subject to their [terms](https://developer.themoviedb.org/docs/faq). Game information and covers are provided by [IGDB](https://www.igdb.com); software information and icons by [NIST NVD](https://nvd.nist.gov), [Microsoft WinGet](https://github.com/microsoft/winget-pkgs), [Homebrew](https://brew.sh) and [CaskFlow](https://github.com/alielsokary/CaskFlow) (MIT); music information and cover art by [MusicBrainz](https://musicbrainz.org) and the [Cover Art Archive](https://coverartarchive.org); book information and covers by [Open Library](https://openlibrary.org).

## Star History

<a href="https://www.star-history.com/?repos=theo-bnts%2Faiosources&type=date&legend=top-left">
 <picture>
   <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/chart?repos=theo-bnts/aiosources&type=date&theme=dark&legend=top-left" />
   <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/chart?repos=theo-bnts/aiosources&type=date&legend=top-left" />
   <img alt="Star History Chart" src="https://api.star-history.com/chart?repos=theo-bnts/aiosources&type=date&legend=top-left" />
 </picture>
</a>
