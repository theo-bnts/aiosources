/**
 * Centralized TanStack Query key registry and live-event invalidation mapping.
 *
 * Kept free of React/DOM dependencies and using explicit `.ts` relative imports
 * so Node unit tests under `web/tests/` can import it directly.
 */

export const QUERY_KEYS = {
  session: ['session'] as const,
  providers: ['providers'] as const,
  provider: (id: string) => ['provider', id] as const,
  remoteDocument: (id: string) => ['remote-document', id] as const,
  sourceTorrentStats: ['source-torrent-stats'] as const,
  debridStatistics: ['debrid-statistics'] as const,
  schedules: ['schedules'] as const,
  runs: ['runs'] as const,
  run: (id: string) => ['run', id] as const,
  operationHistory: ['operation-history'] as const,
  operation: (id: string) => ['operation', id] as const,
  operationEvents: (id: string) => ['operation-events', id] as const,
  events: ['events'] as const,
  raw: ['raw'] as const,
  rawRecord: (id: string) => ['raw-record', id] as const,
  torrents: ['torrents'] as const,
  secrets: ['secrets'] as const,
  logs: ['logs'] as const,
  shares: ['shares'] as const,
  remotes: ['remotes'] as const,
  torrentHistory: ['torrent-history'] as const,
  torrentRelated: ['torrent-related'] as const,
  runChanges: ['run-changes'] as const,
  systemHealth: ['system-health'] as const,
  aiosource: ['aiosource'] as const,
  aiosourceControls: ['aiosource', 'controls'] as const,
  aiosourceInformation: ['aiosource', 'information'] as const,
  aiosourceGames: ['aiosource', 'information', 'games'] as const,
  aiosourceSoftware: ['aiosource', 'information', 'software'] as const,
  aiosourceMusic: ['aiosource', 'information', 'music'] as const,
  aiosourceBooks: ['aiosource', 'information', 'books'] as const,
  debridControls: ['aiosource', 'debrid-controls'] as const,
  matchingDiagnostics: ['matching-diagnostics'] as const,
  releaseCorrespondences: ['release-correspondences'] as const,
  releaseCorrespondenceDetail: ['release-correspondence-detail'] as const,
  catalogSearch: ['catalog-search'] as const,
  catalogTrending: ['catalog-trending'] as const,
  catalogTitle: ['catalog-title'] as const,
  catalogReleases: ['catalog-releases'] as const,
  catalogTorrents: ['catalog-torrents'] as const,
  stremioStatistics: ['stremio-statistics'] as const,
  stremioRequests: ['stremio-requests'] as const,
  stremioRequest: (id: string) => ['stremio-request', id] as const,
  security: ['security'] as const,
  virustotalSettings: ['virustotal-settings'] as const,
  collectionSettings: ['collection-settings'] as const,
  networkSettings: ['network-settings'] as const,
  networkIncomingStatus: ['network-incoming-status'] as const,
  storageSettings: ['storage-settings'] as const,
  storageIndexes: ['storage-indexes'] as const,
  storageRetention: ['storage-retention'] as const,
  databaseBackup: ['database-backup'] as const,
  runtimeSettings: ['runtime-settings'] as const,
  publicAccess: ['public-access'] as const,
  publicCatalogPolicy: ['public-catalog-policy'] as const,
  trustedUsers: ['trusted-users'] as const,
  identificationReview: ['identification-review'] as const,
  alerts: ['alerts'] as const,
  notificationChannels: ['notification-channels'] as const,
  trustedAlerts: ['trusted-alerts'] as const,
  trustedNotificationChannels: ['trusted-notification-channels'] as const,
  settingsSearchEntities: ['settings-search-entities'] as const,
} as const

export const ALL_DATA_QUERY_KEYS = [
  'providers',
  'source-torrent-stats',
  'debrid-statistics',
  'provider',
  'remote-document',
  'schedules',
  'runs',
  'run',
  'operation-history',
  'operation',
  'operation-events',
  'events',
  'raw',
  'raw-record',
  'torrents',
  'secrets',
  'logs',
  'shares',
  'remotes',
  'torrent-history',
  'torrent-related',
  'run-changes',
  'system-health',
  'aiosource',
  'matching-diagnostics',
  'release-correspondences',
  'release-correspondence-detail',
  'catalog-search',
  'catalog-trending',
  'catalog-title',
  'catalog-releases',
  'catalog-torrents',
  'stremio-statistics',
  'stremio-requests',
  'stremio-request',
  'security',
  'virustotal-settings',
  'collection-settings',
  'network-settings',
  'network-incoming-status',
  'storage-settings',
  'storage-indexes',
  'storage-retention',
  'database-backup',
  'runtime-settings',
  'public-access',
  'public-catalog-policy',
  'trusted-users',
  'identification-review',
  'alerts',
  'notification-channels',
  'trusted-alerts',
  'trusted-notification-channels',
  'settings-search-entities',
] as const

export type DataQueryKey = (typeof ALL_DATA_QUERY_KEYS)[number]

const RUN_LIVE_KEYS: readonly DataQueryKey[] = [
  'providers',
  'remotes',
  'schedules',
  'runs',
  'run',
  'operation-history',
  'operation',
  'operation-events',
  'events',
  'raw',
  'raw-record',
  'torrents',
  'logs',
  'torrent-history',
  'torrent-related',
  'run-changes',
  'source-torrent-stats',
  'debrid-statistics',
  'system-health',
  'aiosource',
  'matching-diagnostics',
  'release-correspondences',
  'release-correspondence-detail',
  'catalog-search',
  'catalog-trending',
  'catalog-title',
  'catalog-releases',
  'catalog-torrents',
  'alerts',
  'trusted-alerts',
]

const PROVIDER_LIVE_KEYS: readonly DataQueryKey[] = [
  'providers',
  'provider',
  'remote-document',
  'remotes',
  'schedules',
  'source-torrent-stats',
  'system-health',
  'settings-search-entities',
  'public-catalog-policy',
  'shares',
]

const SECRET_LIVE_KEYS: readonly DataQueryKey[] = [
  'secrets',
  'providers',
  'notification-channels',
  'aiosource',
  'virustotal-settings',
]

const SHARE_LIVE_KEYS: readonly DataQueryKey[] = ['shares', 'settings-search-entities']

const PUBLIC_ACCESS_LIVE_KEYS: readonly DataQueryKey[] = ['public-access']

const VIRUSTOTAL_LIVE_KEYS: readonly DataQueryKey[] = ['virustotal-settings']

const LIVE_KEYS_BY_KIND: Record<string, readonly DataQueryKey[]> = {
  run: RUN_LIVE_KEYS,
  provider: PROVIDER_LIVE_KEYS,
  providers: PROVIDER_LIVE_KEYS,
  secret: SECRET_LIVE_KEYS,
  secrets: SECRET_LIVE_KEYS,
  shares: SHARE_LIVE_KEYS,
  'public-access': PUBLIC_ACCESS_LIVE_KEYS,
  virustotal: VIRUSTOTAL_LIVE_KEYS,
}

/**
 * Resolves the query keys affected by one or more backend SSE notice kinds.
 * Unknown, empty, or `'database'` kinds fall back to the full invalidation set.
 */
export function liveInvalidationKeys(kinds?: Iterable<string>): readonly DataQueryKey[] {
  if (!kinds) return ALL_DATA_QUERY_KEYS
  const selected = new Set<DataQueryKey>()
  let sawAny = false
  for (const kind of kinds) {
    sawAny = true
    const mapped = LIVE_KEYS_BY_KIND[kind]
    if (!mapped) return ALL_DATA_QUERY_KEYS
    for (const key of mapped) selected.add(key)
  }
  return sawAny ? [...selected] : ALL_DATA_QUERY_KEYS
}
