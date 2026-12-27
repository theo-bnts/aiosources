import crypto from 'node:crypto'
import fs from 'node:fs/promises'
import { createRequire } from 'node:module'
import path from 'node:path'
import type * as Pg from 'pg'

const require = createRequire(new URL('../../web/package.json', import.meta.url))
const { Client } = require('pg') as typeof Pg

interface ProviderConfig {
  id: string
  enabled?: boolean
  schedule?: { enabled?: boolean }
  catalog_sync?: { enabled?: boolean }
  [key: string]: unknown
}

interface TrackerConfig {
  announce?: unknown
  passkey_secret?: unknown
  announce_secret?: string
  [key: string]: unknown
}

interface AppConfig {
  auto_sync?: boolean
  auto_match?: boolean
  auto_seeders?: boolean
  auto_cache?: boolean
  openlibrary_enabled?: boolean
  igdb_enabled?: boolean
  software_enabled?: boolean
  musicbrainz_enabled?: boolean
  trackers?: Record<string, TrackerConfig>
  [key: string]: unknown
}

const root = process.env.PERFORMANCE_WORKSPACE
if (!root || !process.env.PERFORMANCE_DATABASE_URL || process.env.CI)
  throw new Error('Local performance workspace required')
const db = new Client({
  connectionString: process.env.PERFORMANCE_DATABASE_URL,
})
db.on('error', () => {})
try {
  await db.connect()
  const namespaces = await db.query<{ current: boolean }>(
    "SELECT to_regclass('aiosources.runs') IS NOT NULL AS current",
  )
  if (!namespaces.rows[0]?.current) throw new Error('Application snapshot is missing')
  // Sanitize the original dump before starting either application version.
  const query = <T extends Pg.QueryResultRow = Pg.QueryResultRow>(
    sql: string,
    values?: unknown[],
  ) => db.query<T>(sql, values)
  await query('BEGIN')
  const definitions = await query<{ config: ProviderConfig }>(
    `SELECT DISTINCT ON(provider_id) config FROM aiosources.runs
    WHERE config->>'id'<>'' ORDER BY provider_id,created_at DESC`,
  )
  const providers = path.join(root, 'providers')
  const state = path.join(root, 'state')
  await fs.mkdir(providers, { recursive: true, mode: 0o700 })
  await fs.mkdir(state, { recursive: true, mode: 0o700 })
  for (const { config } of definitions.rows) {
    if (!/^[a-zA-Z0-9_.-]+$/.test(config.id)) throw new Error('Source identity is invalid')
    // Keep the exact editor shape. Jobs are disabled and the global outgoing
    // route is replaced below; the browser runner also denies remote resources.
    config.enabled = false
    if (config.schedule) config.schedule.enabled = false
    if (config.catalog_sync) config.catalog_sync.enabled = false
    await fs.writeFile(path.join(providers, config.id + '.json'), JSON.stringify(config), {
      mode: 0o600,
    })
  }
  const row = (
    await query<{ value: string }>(
      `SELECT value FROM aiosources.settings WHERE key='aiosources.config.v2'`,
    )
  ).rows[0]
  if (row) {
    const config = JSON.parse(row.value) as AppConfig
    config.auto_sync =
      config.auto_match =
      config.auto_seeders =
      config.auto_cache =
      config.openlibrary_enabled =
      config.igdb_enabled =
      config.software_enabled =
      config.musicbrainz_enabled =
        false
    for (const key of Object.keys(config)) if (key.endsWith('_secret')) config[key] = ''
    for (const tracker of Object.values(config.trackers ?? {})) {
      delete tracker.announce
      delete tracker.passkey_secret
      tracker.announce_secret = ''
    }
    await query(`UPDATE aiosources.settings SET value=$1 WHERE key='aiosources.config.v2'`, [
      JSON.stringify(config),
    ])
  }
  // Keep the synthetic public policy and tracking flag consistent. Otherwise
  // creating the first test connection seeds a duplicate bulk sharing journal.
  await query(`UPDATE aiosources.collection_settings SET auto_resume_interrupted=false,workers=1;
    UPDATE aiosources.runs SET status='paused',pause_reason='manual' WHERE status IN('queued','running');
    UPDATE aiosources.operation_runs SET status='cancelled',finished_at=now() WHERE status IN('queued','running');
    ALTER TABLE aiosources.aio_public_access DISABLE TRIGGER USER;
    UPDATE aiosources.aio_public_access SET enabled=true,
      stremio_enabled=true,torznab_enabled=true,search_enabled=true,catalog_enabled=true;
    ALTER TABLE aiosources.aio_public_access ENABLE TRIGGER USER;
    UPDATE aiosources.catalog_tracking SET enabled=true WHERE singleton;
    UPDATE aiosources.runtime_settings SET values=values || '{"days":3650,"cleanup_seconds":3600}'::jsonb WHERE section='history';
    UPDATE aiosources.admin_security SET password_hash=NULL;
    DELETE FROM aiosources.admin_sessions; DELETE FROM aiosources.security_attempts;
    UPDATE aiosources.network_settings SET default_route='performance-offline',
      proxies='[{"id":"performance-offline","name":"Offline measurement","url":"http://127.0.0.1:9","enabled":true}]',
      overrides='{}',incoming='{"enabled":false,"ip_header":"X-Forwarded-For","format":"chain","trusted_proxies":[]}';`)
  if (
    (
      await query<{ name: string | null }>(
        `SELECT to_regclass('aiosources.remote_catalogs') AS name`,
      )
    ).rows[0]?.name
  )
    await query('UPDATE aiosources.remote_catalogs SET enabled=false')
  // These routes name proxies removed above, or bypass the offline one.
  if (
    (
      await query<{ present: boolean }>(
        `SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema='aiosources'
          AND table_name='network_settings' AND column_name='role_routing') AS present`,
      )
    ).rows[0]?.present
  )
    await query("UPDATE aiosources.network_settings SET role_routing='{}',user_routing='{}'")
  for (const [table, sql] of [
    ['aiosources.trusted_sessions', 'DELETE FROM aiosources.trusted_sessions'],
    ['aiosources.trusted_users', 'DELETE FROM aiosources.trusted_users'],
    ['aiosources.release_alerts', 'DELETE FROM aiosources.release_alerts'],
    ['aiosources.notification_channels', 'DELETE FROM aiosources.notification_channels'],
  ] as const) {
    if (
      (await query<{ name: string | null }>('SELECT to_regclass($1) AS name', [table])).rows[0]
        ?.name
    )
      await query(sql)
  }
  const key = crypto.randomBytes(32)
  await fs.writeFile(path.join(state, 'vault.key'), key.toString('base64') + '\n', { mode: 0o600 })
  const fingerprint = crypto
    .createHash('sha256')
    .update('scraper/vault/master-key-fingerprint/v1\0')
    .update(key)
    .digest('hex')
  await query(
    `UPDATE aiosources.settings SET value=$1 WHERE key='vault.master_key_fingerprint.v1'`,
    [fingerprint],
  )
  for (const { name } of (await query<{ name: string }>('SELECT name FROM aiosources.secrets'))
    .rows) {
    const nonce = crypto.randomBytes(12)
    const cipher = crypto.createCipheriv('aes-256-gcm', key, nonce)
    cipher.setAAD(Buffer.from(name))
    const value = /announce|passkey/.test(name)
      ? 'https://announce.example.invalid/synthetic/announce'
      : 'synthetic-performance-value'
    const ciphertext = Buffer.concat([
      Buffer.from([1]),
      nonce,
      cipher.update(value),
      cipher.final(),
      cipher.getAuthTag(),
    ])
    await query('UPDATE aiosources.secrets SET ciphertext=$2 WHERE name=$1', [name, ciphertext])
  }
  await query('COMMIT')
  await fs.writeFile(path.join(root, 'prepared.json'), JSON.stringify({ complete: true }), {
    mode: 0o600,
  })
  console.log(JSON.stringify({ prepared: true }))
} catch (error: unknown) {
  await db.query('ROLLBACK').catch(() => {})
  await fs
    .writeFile(
      path.join(root, 'isolation-error-private.json'),
      JSON.stringify({
        message: String(error),
        stack: error instanceof Error ? error.stack : undefined,
      }),
      { mode: 0o600 },
    )
    .catch(() => {})
  console.error('The private snapshot could not be isolated. No application was started.')
  process.exitCode = 1
} finally {
  await db.end().catch(() => {})
}
