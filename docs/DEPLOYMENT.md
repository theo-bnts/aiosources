# Deployment & maintenance

[Back to README](../README.md) · [Network & proxies](NETWORK.md) · [Security policy](../SECURITY.md)

For an instance running all metadata catalogs, automatic identification, sources, and search indexes, **4 vCPU, 4 GB RAM, and 50 GB of storage** is the minimum baseline.

## Addresses & HTTPS

Set `PUBLIC_URL` to the exact origin reachable by your apps and devices (for example `http://192.0.2.10:7000` on a trusted LAN or `https://catalog.example` over the internet), without paths, queries, or credentials. Container-only hostnames will not resolve from external TVs or phones.

AIOSources serves HTTP on `BIND` (`0.0.0.0:7000`). For internet exposure, terminate HTTPS in front of it with a trusted reverse proxy or tunnel (setting `PUBLIC_URL` does not enable TLS) and keep PostgreSQL unexposed. Catalog sharing requires external HTTPS.

## Environment variables & secrets

- **`ADMIN_PASSWORD`:** Must be 12–72 bytes. If omitted on first startup, AIOSources generates a password and prints its location inside `DATA_DIR`.
- **`DATABASE_URL` & `POSTGRES_PASSWORD`:** Changing `POSTGRES_PASSWORD` in Compose does not update the password inside an already-initialized PostgreSQL volume; update both PostgreSQL and `DATABASE_URL` together.
- **`MASTER_KEY` & `vault.key`:** Never rotate or replace an existing encryption key as routine maintenance—stored Secrets will become unreadable.
- **Secrets belong in the UI:** Source credentials, metadata tokens, and debrid keys belong in **Administration → Security → Secrets**, not environment variables.

## Storage, retention & indexes

Under **Administration → Storage**, inspect disk allocation across imported sources, each metadata catalog, identification tables, and shared debrid caches:

- **Retained torrent data:** Required search, identification, and playback fields are always kept; extra source fields and raw-record retention are configurable and apply to newly started imports (disabling a field does not rewrite older rows).
- **Optional search indexes:** Disabling optional accelerators saves space without deleting data, at the cost of slower matching/search queries; re-enabling rebuilds indexes in the background.
- **History retention:** Defaults to 7 days with per-workspace overrides. Retention prunes diagnostic logs and histories, never your published catalog. Removing rows lets PostgreSQL reuse space internally without immediately shrinking the volume size on disk.

## Backups & restore

Always back up **both** PostgreSQL and `DATA_DIR` (`vault.key` + `providers`) together. Never copy a running PostgreSQL data directory as plain files; either stop the stack first or use **Administration → Storage → Settings → Database backup** to export a consistent `pg_dump -Fc` archive directly from the browser (validating `pg_restore` with automatic rollback on failure). Keep `vault.key` / `MASTER_KEY` and `providers` alongside every database dump, and avoid `docker compose down -v`, which deletes named volumes.

## Upgrades & channels

Images are published under `:stable`, `:preview`, and the full 40-character commit SHA. To pin a build, use `ghcr.io/theo-bnts/aiosources:<full-commit-sha>` with the SHA copied from GitHub. Select the build ID in **About AIOSources** to open the corresponding commit. Only stable versions have a GitHub release. Back up before updating or downgrading, and update any replicas sharing a database together.

- **Upgrading to 2.7:** Instances older than 2.6 must upgrade to the latest 2.6 build before moving to 2.7 (the database guard blocks unsupported skips). Fresh deployments start directly on 2.7.
- **Upgrading PostgreSQL 18 to 19:** PostgreSQL 19 stores cluster files in `/var/lib/postgresql/19/docker` under the mounted `/var/lib/postgresql` volume (`pg_ctlcluster` convention), so changing the image tag on an existing PostgreSQL 18 volume will fail to start until data is migrated. Back up first and use one of two paths:
  1. Export a backup via **Administration → Storage → Settings → Database backup** (`pg_dump -Fc` — the PostgreSQL 19 client tools bundled in the AIOSources image remain compatible with PostgreSQL 18 servers), start PostgreSQL 19 with a fresh volume, and import the backup (this rebuilds `pg_trgm`/full-text indexes cleanly and applies PostgreSQL 19 defaults such as LZ4 TOAST compression to restored data).
  2. Run `pg_upgrade` (`--link` is supported inside the single `/var/lib/postgresql` mount) using PostgreSQL 18 and 19 binaries, then reindex `pg_trgm` / full-text indexes if the cluster uses a non-libc locale provider (ICU or `builtin`) whose character classification changed in PostgreSQL 19.
- **Migrating from V1:** V1 volumes are incompatible with V2; keep a backup of V1 and deploy V2 with fresh volumes.

## Logs & troubleshooting

Use **Administration → Logs** and per-workspace **History** views to diagnose runtime activity:

| State | What it indicates & next step |
| --- | --- |
| **Queued / Paused by budget** | Waiting for a worker slot or hit a page/duration limit; resumes on schedule or manually. |
| **HTTP 429 / Auth error** | Upstream rate limit or invalid secret; verify spacing and selected credential in **Secrets**. |
| **Unexpected response** | Upstream returned an error, challenge, or login page instead of the expected listing. |
| **Advertised total changed** | Live catalog shifted mid-import; adjust the source's pagination strictness policy. |
