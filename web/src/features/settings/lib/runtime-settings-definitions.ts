import { runtimeFields } from '../../../lib/contracts.generated.ts'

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
    help: 'Limits per application process. Active work finishes when a limit is reduced; new operations wait or remain available for retry. Background checks stop when a request needs their place. Each cache update checks a requested title and may make several provider calls. Provider request pacing is unchanged.',
    fields: [
      ['cache_jobs', 'Simultaneous cache updates', ...runtimeFields.debrid.cache_jobs],
      [
        'download_jobs',
        'Simultaneous download preparations',
        ...runtimeFields.debrid.download_jobs,
      ],
      ['cleanup_jobs', 'Simultaneous cleanup operations', ...runtimeFields.debrid.cleanup_jobs],
      [
        'public_checks',
        'Simultaneous public availability checks per service',
        ...runtimeFields.debrid.public_checks,
      ],
    ],
  },
  outgoing: {
    title: 'Request timeouts',
    help: 'Maximum time for each outgoing request, including its response body. Source timeouts remain configurable in each source. Changes apply to new requests. The remaining time budget of an operation can be shorter.',
    fields: [
      [
        'metadata_seconds',
        'Metadata request timeout (seconds)',
        ...runtimeFields.outgoing.metadata_seconds,
      ],
      [
        'debrid_seconds',
        'Debrid request timeout (seconds)',
        ...runtimeFields.outgoing.debrid_seconds,
      ],
      [
        'inventory_seconds',
        'Metadata inventory download timeout (seconds)',
        ...runtimeFields.outgoing.inventory_seconds,
      ],
    ],
  },
  connections: {
    title: 'Request timeouts',
    help: 'Maximum processing and delivery time for private, public and trusted requests. Each defaults to 25 seconds. Leave time for the response to reach the client before its own timeout. A connection can use a shorter timeout in Filters. Browser file downloads have their own limits.',
    fields: [
      [
        'stremio_seconds',
        'Stremio request timeout (seconds)',
        ...runtimeFields.connections.stremio_seconds,
      ],
      [
        'torznab_seconds',
        'Torznab request timeout (seconds)',
        ...runtimeFields.connections.torznab_seconds,
      ],
      [
        'catalog_seconds',
        'Shared catalog request timeout (seconds)',
        ...runtimeFields.connections.catalog_seconds,
      ],
    ],
  },
  stremio: {
    title: 'Stream defaults',
    help: 'For Stremio connections that leave these fields empty. Any private, trusted or public connection can override them in Filters. Each request checks releases until it knows enough cached results, all are checked or the time allowed ends, then answers.',
    fields: [
      [
        'max_cached',
        'Default cached results target',
        ...runtimeFields.stremio.max_cached,
        'New checks stop once this many cached results are known. The list still shows every known one. Use 0 to check as many releases as the time allows. Defaults to 10.',
      ],
      [
        'extra_checks',
        'Default extra checks after the response',
        ...runtimeFields.stremio.extra_checks,
        'Releases each debrid service still checks in the background, so that later requests know more cached results. They use the same account as the request: a visitor’s own key, which is never stored, or yours if you share your accounts. Use 0 to stop at the response. Defaults to 50.',
      ],
    ],
  },
  history: {
    title: 'History retention',
    help: 'Default retention and progressive cleanup. Per-history overrides and the Stremio request limit are available in Retention overrides. Published data and evidence needed to resume imports are preserved. Shortening retention permanently removes older history; increasing it cannot restore deleted history.',
    fields: [
      ['days', 'Keep history (days)', ...runtimeFields.history.days],
      ['cleanup_seconds', 'Cleanup interval (seconds)', ...runtimeFields.history.cleanup_seconds],
      ['batch_size', 'Rows per table cleanup batch', ...runtimeFields.history.batch_size],
      ['pass_seconds', 'Maximum cleanup pass (seconds)', ...runtimeFields.history.pass_seconds],
    ],
  },
  identification: {
    title: 'Identification processing',
    help: 'Controls local identification, independently of the TMDB request rate. Use 0 workers for automatic capacity based on available database connections. Smaller batches reduce memory and checkpoint more often. Changes apply to the next batch; active batches finish.',
    fields: [
      [
        'workers',
        'Maximum identification workers',
        ...runtimeFields.identification.workers,
        'Use 0 for automatic capacity based on available database connections.',
      ],
      ['queue_batch', 'Queued torrents per pass', ...runtimeFields.identification.queue_batch],
      [
        'transaction_batch',
        'Torrents per saved batch',
        ...runtimeFields.identification.transaction_batch,
      ],
    ],
  },
  matching: {
    title: 'Matching reliability',
    help: 'Higher values make automatic identification more conservative. Saving rechecks automatic results; manual reviews are preserved. Conflicting identifiers, incompatible years and invalid numbering remain rejected. Pending rechecks run automatically when identification is enabled.',
    fields: [
      [
        'minimum_similarity',
        'Minimum close-title similarity (%)',
        ...runtimeFields.matching.minimum_similarity,
      ],
      ['ambiguity_margin', 'Ambiguity margin (%)', ...runtimeFields.matching.ambiguity_margin],
    ],
  },
  metadata: {
    title: 'Information processing',
    help: 'Controls concurrent information requests and bounded processing batches. The configured TMDB request rate still applies. Smaller saved batches reduce memory and commit progress more often. Changes apply to the next batch.',
    fields: [
      ['workers', 'Simultaneous information requests', ...runtimeFields.metadata.workers],
      ['queue_batch', 'Information records per pass', ...runtimeFields.metadata.queue_batch],
      [
        'publication_batch',
        'Information records per saved batch',
        ...runtimeFields.metadata.publication_batch,
      ],
    ],
  },
  metadata_retries: {
    title: 'Information retries',
    help: 'Temporary provider errors use a limited number of immediate attempts, then a saved retry clock. Delays increase up to the configured maximum; provider quota deadlines are always respected. Authentication errors are not retried within the same request. Deferred-record delays also apply to source details.',
    fields: [
      [
        'request_attempts',
        'Attempts per information request',
        ...runtimeFields.metadata_retries.request_attempts,
      ],
      [
        'request_retry_seconds',
        'Initial request retry delay (seconds)',
        ...runtimeFields.metadata_retries.request_retry_seconds,
      ],
      [
        'sync_retry_seconds',
        'Initial update retry delay (seconds)',
        ...runtimeFields.metadata_retries.sync_retry_seconds,
      ],
      [
        'sync_retry_max_seconds',
        'Maximum update retry delay (seconds)',
        ...runtimeFields.metadata_retries.sync_retry_max_seconds,
      ],
      [
        'detail_retry_seconds',
        'Initial deferred-record retry delay (seconds)',
        ...runtimeFields.metadata_retries.detail_retry_seconds,
      ],
      [
        'detail_retry_max_seconds',
        'Maximum deferred-record retry delay (seconds)',
        ...runtimeFields.metadata_retries.detail_retry_max_seconds,
      ],
    ],
  },
  debrid_retries: {
    title: 'Availability retries',
    help: 'Spaces the retries of checks that gave no answer, and the checks of alerts that wait for a cached release. Delays increase up to the maximum; valid results remain usable. Temporary-item cleanup keeps its ownership checks and manual attention for failed deletions.',
    fields: [
      [
        'delay_minutes',
        'Initial availability retry delay (minutes)',
        ...runtimeFields.debrid_retries.delay_minutes,
      ],
      [
        'maximum_hours',
        'Maximum availability retry delay (hours)',
        ...runtimeFields.debrid_retries.maximum_hours,
      ],
    ],
  },
  source_retries: {
    title: 'Temporary source errors',
    help: 'New imports capture these settings for temporary GET/HEAD failures, including request timeouts, network errors, HTTP 500, 502, 503, 504, transient HTML responses and empty remote catalog responses. Existing imports keep their original retry policy across pauses and restarts. Source pacing, quota deadlines and separately configured HTTP 429 handling remain enforced. Set retries to 0 to require manual recovery.',
    fields: [
      [
        'retries',
        'Automatic retries after a temporary source error',
        ...runtimeFields.source_retries.retries,
      ],
      [
        'initial_seconds',
        'Initial source retry delay (seconds)',
        ...runtimeFields.source_retries.initial_seconds,
      ],
      [
        'maximum_seconds',
        'Maximum source retry delay (seconds)',
        ...runtimeFields.source_retries.maximum_seconds,
      ],
    ],
  },
  downloads: {
    title: 'Browser downloads',
    help: 'The transfer duration applies to browser downloads and Stremio playback relayed through this server. Link validity controls how long a new browser download link can be opened. Existing links retain their expiry. Session revocation, public-access changes and destination checks still apply.',
    fields: [
      [
        'duration_hours',
        'Maximum transfer duration (hours)',
        ...runtimeFields.downloads.duration_hours,
      ],
      [
        'ticket_minutes',
        'New download link validity (minutes)',
        ...runtimeFields.downloads.ticket_minutes,
      ],
    ],
  },
  security: {
    title: 'Administrator limits',
    help: 'Session duration applies to new sign-ins. At the session limit, a new sign-in closes the session opened first. Sign-in limits apply per minute across application replicas; an IPv6 /64 network counts as one address. The total must cover the per-address limit and never refuses the first attempt of an address, so that strangers cannot lock you out. Password and CSRF protections remain enforced.',
    fields: [
      [
        'session_hours',
        'New administrator session duration (hours)',
        ...runtimeFields.security.session_hours,
      ],
      [
        'session_limit',
        'Maximum active administrator sessions',
        ...runtimeFields.security.session_limit,
      ],
      [
        'login_per_minute',
        'Sign-in attempts per address per minute',
        ...runtimeFields.security.login_per_minute,
      ],
      [
        'login_global_per_minute',
        'Total sign-in attempts per minute',
        ...runtimeFields.security.login_global_per_minute,
      ],
    ],
  },
  trusted_security: {
    title: 'Trusted user limits',
    help: 'Session duration applies to new trusted user sign-ins. The session limit applies to each account: at the limit, a new sign-in closes the session opened first. Sign-in limits are shared across application replicas and are independent of administrator sign-ins; an IPv6 /64 network counts as one address. The total must cover both per-address and per-account limits. The account and total limits never refuse the first attempt of an address.',
    fields: [
      [
        'session_hours',
        'New trusted user session duration (hours)',
        ...runtimeFields.trusted_security.session_hours,
      ],
      [
        'session_limit',
        'Maximum active sessions per trusted user',
        ...runtimeFields.trusted_security.session_limit,
      ],
      [
        'login_per_minute',
        'Sign-in attempts per address per minute',
        ...runtimeFields.trusted_security.login_per_minute,
      ],
      [
        'login_account_per_minute',
        'Sign-in attempts per account per minute',
        ...runtimeFields.trusted_security.login_account_per_minute,
      ],
      [
        'login_global_per_minute',
        'Total sign-in attempts per minute',
        ...runtimeFields.trusted_security.login_global_per_minute,
      ],
    ],
  },
  payloads: {
    title: 'Configuration limits',
    help: 'Limits newly saved source definitions and newly generated public links. Existing definitions and links remain readable. Smaller limits reduce accepted configuration sizes; protocol ceilings, encryption, TLS validation and destination restrictions remain enforced.',
    fields: [
      ['source_kib', 'Source definition limit (KiB)', ...runtimeFields.payloads.source_kib],
      [
        'public_stremio_bytes',
        'Public Search / Stremio configuration limit (bytes)',
        ...runtimeFields.payloads.public_stremio_bytes,
      ],
      [
        'public_torznab_bytes',
        'Public Torznab configuration limit (bytes)',
        ...runtimeFields.payloads.public_torznab_bytes,
      ],
    ],
  },
} as const

export type RuntimeSection = keyof typeof runtimeSections
