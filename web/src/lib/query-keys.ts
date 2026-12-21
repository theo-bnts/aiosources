/**
 * Centralized TanStack Query key registry and live-event invalidation mapping.
 *
 * Kept free of React/DOM dependencies and using explicit `.ts` relative imports
 * so Node unit tests under `web/tests/` can import it directly.
 */

// Only mutable data participates in full refreshes and live invalidation.
const dataKeys = {
  providers: ['providers'],
  provider: ['provider'],
  remoteDocument: ['remote-document'],
  sourceTorrentStats: ['source-torrent-stats'],
  debridStatistics: ['debrid-statistics'],
  schedules: ['schedules'],
  runs: ['runs'],
  run: ['run'],
  operationHistory: ['operation-history'],
  operation: ['operation'],
  operationEvents: ['operation-events'],
  events: ['events'],
  raw: ['raw'],
  rawRecord: ['raw-record'],
  torrents: ['torrents'],
  secrets: ['secrets'],
  logs: ['logs'],
  shares: ['shares'],
  remotes: ['remotes'],
  torrentHistory: ['torrent-history'],
  torrentRelated: ['torrent-related'],
  runChanges: ['run-changes'],
  systemHealth: ['system-health'],
  aiosources: ['aiosources'],
  matchingDiagnostics: ['matching-diagnostics'],
  releaseCorrespondences: ['release-correspondences'],
  releaseCorrespondenceDetail: ['release-correspondence-detail'],
  catalogSearch: ['catalog-search'],
  catalogTrending: ['catalog-trending'],
  catalogTitle: ['catalog-title'],
  catalogReleases: ['catalog-releases'],
  catalogTorrents: ['catalog-torrents'],
  stremioStatistics: ['stremio-statistics'],
  stremioRequests: ['stremio-requests'],
  stremioRequest: ['stremio-request'],
  security: ['security'],
  virustotalSettings: ['virustotal-settings'],
  collectionSettings: ['collection-settings'],
  networkSettings: ['network-settings'],
  networkIncomingStatus: ['network-incoming-status'],
  storageSettings: ['storage-settings'],
  storageIndexes: ['storage-indexes'],
  storageRetention: ['storage-retention'],
  databaseBackup: ['database-backup'],
  runtimeSettings: ['runtime-settings'],
  publicAccess: ['public-access'],
  publicCatalogPolicy: ['public-catalog-policy'],
  trustedCatalogPolicy: ['trusted-catalog-policy'],
  trustedUsers: ['trusted-users'],
  identificationReview: ['identification-review'],
  alerts: ['alerts'],
  notificationChannels: ['notification-channels'],
  trustedAlerts: ['trusted-alerts'],
  trustedNotificationChannels: ['trusted-notification-channels'],
  settingsSearchEntities: ['settings-search-entities'],
} as const

export const ALL_DATA_QUERY_KEYS = Object.values(dataKeys).map(([root]) => root)

export const QUERY_KEYS = {
  ...dataKeys,
  session: ['session'],
  adapters: ['adapters'],
  rawPage: ['raw-page'],
  publicConfig: ['public-config'],
  trustedConfig: ['trusted-config'],
  publicCatalog: ['public-catalog'],
  reviewCandidates: ['review-candidates'],
  provider: (id: string | undefined) => [...dataKeys.provider, id] as const,
  remoteDocument: (id: string | undefined) => [...dataKeys.remoteDocument, id] as const,
  run: (id: string | undefined) => [...dataKeys.run, id] as const,
  operation: (id: string | undefined) => [...dataKeys.operation, id] as const,
  operationEvents: (id: string | undefined) => [...dataKeys.operationEvents, id] as const,
  rawRecord: (id: string | undefined) => [...dataKeys.rawRecord, id] as const,
  stremioRequest: (id: string | undefined) => [...dataKeys.stremioRequest, id] as const,
  aiosourcesControls: [...dataKeys.aiosources, 'controls'],
  aiosourcesInformation: [...dataKeys.aiosources, 'information'],
  aiosourcesGames: [...dataKeys.aiosources, 'information', 'games'],
  aiosourcesSoftware: [...dataKeys.aiosources, 'information', 'software'],
  aiosourcesMusic: [...dataKeys.aiosources, 'information', 'music'],
  aiosourcesBooks: [...dataKeys.aiosources, 'information', 'books'],
  debridControls: [...dataKeys.aiosources, 'debrid-controls'],
  aiosourcesSchedule: [...dataKeys.aiosources, 'information', 'schedule'],
  aiosourcesVideos: [...dataKeys.aiosources, 'information', 'videos'],
  aiosourcesIdentification: [...dataKeys.aiosources, 'identification'],
  aiosourcesCoverage: [...dataKeys.aiosources, 'identification', 'coverage'],
} as const

const catalogKeys = {
  search: QUERY_KEYS.catalogSearch,
  trending: QUERY_KEYS.catalogTrending,
  title: QUERY_KEYS.catalogTitle,
  releases: QUERY_KEYS.catalogReleases,
  torrents: QUERY_KEYS.catalogTorrents,
}

export function catalogQueryKey(
  visitor: { scope: string } | null,
  resource: keyof typeof catalogKeys,
  ...rest: unknown[]
) {
  return visitor
    ? [...QUERY_KEYS.publicCatalog, visitor.scope, resource, ...rest]
    : [...catalogKeys[resource], ...rest]
}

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
  'aiosources',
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
  'trusted-catalog-policy',
  'shares',
]

const SECRET_LIVE_KEYS: readonly DataQueryKey[] = [
  'secrets',
  'providers',
  'notification-channels',
  'aiosources',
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
