# App connectors

[Back to README](../README.md) · [Debrid & downloads](DEBRID.md) · [Metadata catalogs](METADATA.md) · [Network & proxies](NETWORK.md)

Connections under **Connections** expose your local catalog to external applications using independent, revocable credentials. Each connection can define its own source scope, media types, language filters, debrid caching rules, sorting priorities, rate limits, and expiration date.

## Stremio, Nuvio & AIOStreams

Under **Connections → Stremio**, create an access to generate a manifest URL for **films and series** playback, then install it as a custom addon in Stremio, Nuvio, or AIOStreams (non-video categories remain in Search, Torznab, and Alerts).

- **AIOStreams note:** When AIOSources handles debrid playback, leave **Service Wrap** and **Reconfigure Service** disabled for this addon inside AIOStreams.
- **Playback routing:** Administrator and Trusted connections default to the debrid API route, while Public connections default to direct player links; customize per service under [Stremio playback](NETWORK.md#stremio-playback).
- **Security:** Treat manifest URLs as private credentials—they grant access without your password and can be disabled, rotated, or deleted individually.

## Torznab

Under **Connections → Torznab**, create an access URL and API key to connect applications such as Prowlarr or Lidarr across **all six media categories**. These applications ask for the address and the path separately: copy **URL** and **API path** into their own fields, since the usual `/api` path is not enough. Torznab returns torrent records and magnets for your download client; it does **not** act as a debrid streaming or download proxy.

| Media filter | Torznab categories & search support |
| --- | --- |
| **Movies / Series** | Standard Movie (`2000`) and TV (`5000`) categories, without subcategories (`5030` or `5040` returns every series), with IMDb/TMDB/title search; episodes by number (`season=1&ep=2`) or air date (`season=2024&ep=05/12`) |
| **Games** | Console (`1000`) and PC-Games (`4050` reserved strictly for Games) |
| **Software** | PC (`4000`, `4010` 0day, `4020` ISO, `4030` Mac) and Mobile (`4040`, `4060` iOS, `4070` Android); excludes `4050` |
| **Music** | `t=music` (`artist`, `album`, `label`, `track`, `year`, `mbid`) and Audio (`3000`, `3010` MP3, `3040` Lossless, `3050` Other); excludes `3030` |
| **Books** | Books (`7000`), EBook (`7020`), Comics (`7030`), and Audiobook (`3030`) |

Private-source downloads require an authorized announce URL. Public Torznab connections carry options in the generated access without saving visitor keys on the server and perform no debrid account calls.

## Release alerts

Under **Connections → Alerts**, subscribe to release availability notifications for identified **movies, series (whole show, season, or episode), games, software, music, and books**, filtered optionally by source, language, file size, and cached-only status.

- **Lifetime:** An alert follows its title when two catalog entries are merged. It is deleted with the title when that information is reset or excluded by a catalog filter.
- **Notification channels:** Supports **Discord, ntfy, Gotify, Telegram, Slack, and custom webhooks**, with optional outgoing proxy routing.
- **Trusted user access:** Administrators choose which notification channels are available to trusted users. Waiting for cached results also requires access to the instance debrid accounts; without it, the alert stays paused.

## Common troubleshooting

- **Client cannot connect:** Verify that `PUBLIC_URL` is reachable from the client device (container-only hostnames fail on external devices) and use HTTPS over the internet.
- **No results returned:** Confirm the source's first full import finished publishing, then check connection source/media filters and client-side categories.
- **Rate limit reached:** Adjust that connection's request limits or wait for the retry window.
- **Auth failure:** Re-copy the active credential or create a new connection if the prior key expired or was rotated.
