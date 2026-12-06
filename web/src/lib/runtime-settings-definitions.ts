export type RuntimeField = readonly [
  key: string,
  label: string,
  min: number,
  max: number,
  defaultValue: number,
  help?: string,
]

export const runtimeSections = {
  debrid: {
    title: 'Operation capacity',
    help: 'Limits per application process. Active work finishes when a limit is reduced; new operations wait or remain available for retry. Each cache update checks a requested title and may make several provider calls. Provider request pacing is unchanged.',
    fields: [
      ['cache_jobs', 'Simultaneous cache updates', 1, 32, 4],
      ['download_jobs', 'Simultaneous download preparations', 1, 32, 4],
      ['cleanup_jobs', 'Simultaneous cleanup operations', 1, 32, 4],
      ['public_checks', 'Simultaneous public availability checks per service', 1, 16, 1],
    ],
  },
  outgoing: {
    title: 'Request timeouts',
    help: 'Maximum time for each outgoing request, including its response body. Source timeouts remain configurable in each source. Changes apply to new requests. The remaining time budget of an operation can be shorter.',
    fields: [
      ['metadata_seconds', 'Metadata request timeout (seconds)', 5, 600, 60],
      ['debrid_seconds', 'Debrid request timeout (seconds)', 5, 600, 60],
      ['inventory_seconds', 'Metadata inventory download timeout (seconds)', 30, 3600, 600],
    ],
  },
  connections: {
    title: 'Request timeouts',
    help: 'Maximum processing and delivery time for new incoming requests, across private, public and trusted connections. Each defaults to 5 seconds. Increase it for large catalogs or slower providers. A connection can use a shorter timeout in Filters. Browser file downloads have their own limits.',
    fields: [
      ['stremio_seconds', 'Stremio request timeout (seconds)', 1, 300, 5],
      ['torznab_seconds', 'Torznab request timeout (seconds)', 1, 300, 5],
      ['catalog_seconds', 'Shared catalog request timeout (seconds)', 1, 300, 5],
    ],
  },
  stremio: {
    title: 'Stream defaults',
    help: 'Default availability target for Stremio connections that leave Maximum cached results empty. Defaults to 10 cached results (0 = no limit). Combines with the Stremio request timeout and stops early once all candidates are checked. Any private, trusted or public connection can override this value in Filters.',
    fields: [
      [
        'max_cached',
        'Default maximum cached results',
        0,
        10000,
        10,
        'Use 0 for no limit. Defaults to 10 cached results.',
      ],
    ],
  },
  history: {
    title: 'History retention',
    help: 'Default retention and progressive cleanup. Per-history overrides and the Stremio request limit are available in Retention overrides. Published data and evidence needed to resume imports are preserved. Shortening retention permanently removes older history; increasing it cannot restore deleted history.',
    fields: [
      ['days', 'Keep history (days)', 1, 3650, 7],
      ['cleanup_seconds', 'Cleanup interval (seconds)', 5, 3600, 30],
      ['batch_size', 'Rows per table cleanup batch', 100, 20000, 5000],
      ['pass_seconds', 'Maximum cleanup pass (seconds)', 1, 60, 10],
    ],
  },
  identification: {
    title: 'Identification processing',
    help: 'Controls local identification, independently of the TMDB request rate. Use 0 workers for automatic capacity based on available database connections. Smaller batches reduce memory and checkpoint more often. Changes apply to the next batch; active batches finish.',
    fields: [
      [
        'workers',
        'Maximum identification workers',
        0,
        32,
        0,
        'Use 0 for automatic capacity based on available database connections.',
      ],
      ['queue_batch', 'Queued torrents per pass', 10, 2000, 250],
      ['transaction_batch', 'Torrents per saved batch', 1, 100, 25],
    ],
  },
  matching: {
    title: 'Matching reliability',
    help: 'Higher values make automatic identification more conservative. Saving rechecks automatic results; manual reviews are preserved. Conflicting identifiers, incompatible years and invalid numbering remain rejected. Pending rechecks run automatically when identification is enabled.',
    fields: [
      ['minimum_similarity', 'Minimum close-title similarity (%)', 92, 100, 92],
      ['ambiguity_margin', 'Ambiguity margin (%)', 8, 25, 8],
    ],
  },
  metadata: {
    title: 'Information processing',
    help: 'Controls concurrent information requests and bounded processing batches. The configured TMDB request rate still applies. Smaller saved batches reduce memory and commit progress more often. Changes apply to the next batch.',
    fields: [
      ['workers', 'Simultaneous information requests', 1, 32, 16],
      ['queue_batch', 'Information records per pass', 1, 1000, 100],
      ['publication_batch', 'Information records per saved batch', 1, 100, 16],
    ],
  },
  metadata_retries: {
    title: 'Information retries',
    help: 'Temporary provider errors use a limited number of immediate attempts, then a saved retry clock. Delays increase up to the configured maximum; provider quota deadlines are always respected. Authentication errors are not retried within the same request.',
    fields: [
      ['request_attempts', 'Attempts per information request', 1, 10, 4],
      ['request_retry_seconds', 'Initial request retry delay (seconds)', 1, 60, 1],
      ['sync_retry_seconds', 'Initial update retry delay (seconds)', 10, 3600, 60],
      ['sync_retry_max_seconds', 'Maximum update retry delay (seconds)', 60, 86400, 900],
      ['detail_retry_seconds', 'Initial deferred-record retry delay (seconds)', 10, 3600, 60],
      [
        'detail_retry_max_seconds',
        'Maximum deferred-record retry delay (seconds)',
        60,
        604800,
        86400,
      ],
    ],
  },
  debrid_retries: {
    title: 'Availability retries',
    help: 'Controls retries for incomplete availability checks. Delays increase up to the maximum; valid cached results remain usable. Temporary-item cleanup keeps its ownership checks and manual attention for failed deletions.',
    fields: [
      ['delay_minutes', 'Initial availability retry delay (minutes)', 1, 1440, 15],
      ['maximum_hours', 'Maximum availability retry delay (hours)', 1, 168, 48],
    ],
  },
  source_retries: {
    title: 'Temporary source errors',
    help: 'New imports capture these settings for temporary GET/HEAD failures, including HTTP 500, 502, 503, 504 and transient HTML responses. Existing imports keep their original retry policy across pauses and restarts. Source pacing, quota deadlines and separately configured HTTP 429 handling remain enforced. A retry count of 0 keeps the failed response for manual recovery.',
    fields: [
      ['retries', 'Automatic retries after a temporary source error', 0, 10, 3],
      ['initial_seconds', 'Initial source retry delay (seconds)', 1, 60, 2],
      ['maximum_seconds', 'Maximum source retry delay (seconds)', 1, 900, 8],
    ],
  },
  downloads: {
    title: 'Browser downloads',
    help: 'Applies to public and administrator downloads through this application. Transfer duration starts when a download begins. Link validity controls how long a newly generated link can be opened; existing links retain their expiry. Session revocation, public-access changes and destination checks still apply.',
    fields: [
      ['duration_hours', 'Maximum transfer duration (hours)', 1, 168, 24],
      ['ticket_minutes', 'New download link validity (minutes)', 1, 60, 10],
    ],
  },
  security: {
    title: 'Administrator limits',
    help: 'Session duration applies to new sign-ins. Reducing the session limit does not revoke existing sessions. Sign-in limits apply per minute across application replicas; global capacity must cover the per-address limit. Password and CSRF protections remain enforced.',
    fields: [
      ['session_hours', 'New administrator session duration (hours)', 1, 168, 24],
      ['session_limit', 'Maximum active administrator sessions', 1, 100, 10],
      ['login_per_minute', 'Sign-in attempts per address per minute', 1, 60, 10],
      ['login_global_per_minute', 'Total sign-in attempts per minute', 1, 600, 50],
    ],
  },
  trusted_security: {
    title: 'Trusted user limits',
    help: 'Session duration applies to new trusted user sign-ins. The session limit applies to each account and does not revoke existing sessions when reduced. Sign-in limits are shared across application replicas and are independent of administrator sign-ins. Total capacity must cover both per-address and per-account limits.',
    fields: [
      ['session_hours', 'New trusted user session duration (hours)', 1, 168, 24],
      ['session_limit', 'Maximum active sessions per trusted user', 1, 100, 10],
      ['login_per_minute', 'Sign-in attempts per address per minute', 1, 60, 10],
      ['login_account_per_minute', 'Sign-in attempts per account per minute', 1, 60, 10],
      ['login_global_per_minute', 'Total sign-in attempts per minute', 1, 600, 50],
    ],
  },
  payloads: {
    title: 'Configuration limits',
    help: 'Limits newly saved source definitions and newly generated public links. Existing definitions and links remain readable. Smaller limits reduce accepted configuration sizes; protocol ceilings, encryption, TLS validation and destination restrictions remain enforced.',
    fields: [
      ['source_kib', 'Source definition limit (KiB)', 16, 128, 128],
      [
        'public_stremio_bytes',
        'Public Search / Stremio configuration limit (bytes)',
        1024,
        8192,
        8192,
      ],
      ['public_torznab_bytes', 'Public Torznab configuration limit (bytes)', 1024, 6000, 6000],
    ],
  },
} as const

export type RuntimeSection = keyof typeof runtimeSections
