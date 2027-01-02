# Users & public access

[Back to README](../README.md) · [Debrid & downloads](DEBRID.md) · [Network & proxies](NETWORK.md) · [Security policy](../.github/SECURITY.md)

AIOSources separates **Administrators**, **Trusted users**, and **Public visitors**. The last two are managed under **Administration → Users**: the **Public access** card, then the trusted accounts. Neither trusted accounts nor public visitors can access administration, logs, storage, or Secrets.

## Using a public instance

Public instances let visitors browse Search and Trending, or generate Stremio, Torznab, and Shared catalog links without Docker or an administrator account:

1. Open the host's public URL and enter personal debrid keys under **Debrid** (unless the administrator authorized instance accounts).
2. Configure optional filters and sorting, then search directly or generate connection links under **Connections**.
3. Keep generated Stremio manifests, Torznab keys, and sharing links private—they carry your configuration and act as credentials even when encrypted.

**Privacy & browser storage:** AIOSources never saves visitor debrid keys or personal announce URLs on the server. They remain in an encrypted browser configuration (use **Forget saved credentials** on shared devices). Because the host's server processes submitted credentials to contact debrid providers during searches and playback, use only a host you trust.

## Hosting a public instance

To open visitor access safely:

1. Set an external HTTPS `PUBLIC_URL` and turn on **Public access** under **Administration → Users**.
2. Choose allowed features under **Permissions** (Search, Stremio, Torznab, Shared catalogs). Source names and filters remain visible in enabled visitor features, while source definitions and admin secrets stay hidden.
3. Configure **Credentials** independently: visitors default to personal debrid keys and personal announce URLs. Enabling **Use instance debrid accounts** keeps admin keys server-side, while **Use instance announce URLs** permits Torznab to return private announce URLs (including passkeys) to clients. Changing either policy revokes existing public configurations.
4. Configure **Administration → Security → Limits** and [trusted incoming proxies](NETWORK.md#incoming-proxies) so visitors behind Cloudflare or a reverse proxy are rate-limited individually rather than grouped as one IP.

**Seeder checks:** Under **Permissions**, **Allow seeder checks** defaults to **off** for public visitors (hiding seeder counts and tracker checks) and **on** for trusted accounts. When permitted, trackers are checked only after confirmation when sorting by seeders, unless **Automatically check seeders** (off by default) is turned on under **Browse → Search → Settings**.

## Trusted users

Trusted accounts let specific users sign in with email and password (minimum 12 characters, hashed with Argon2id; no email server required—the administrator resets forgotten passwords). New accounts start **disabled** with instance debrid accounts and instance announce URLs enabled by default.

- **Per-account isolation:** Permissions (Search, Torznab, Stremio, Shared catalogs, seeder checks) and credential policies are configured per account.
- **Separate catalog data ceilings:** **Public shared catalog data** and **Trusted shared catalog data** are configured independently under **Administration → Users**, so public visitors can be restricted (for example, to debrid cache observations only, optionally scoped to specific services) while trusted users keep broader catalog access.
- **Immediate revocation:** Editing an account's email address, permissions, credential policy, or password, or disabling it, immediately revokes its active browser sessions, connection links and saved keys (re-enabling never restores them). Signing out ends only the browser session.

## Private sources across audiences

Without an authorized personal or instance announce URL, private-source results in Search, Stremio, and Torznab are limited to cached playback when a debrid account supports it. Uncached private-source downloads always require an authorized announce URL.
