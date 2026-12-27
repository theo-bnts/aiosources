import {
  createElement,
  lazy,
  useEffect,
  useState,
  type ComponentProps,
  type ComponentType,
} from 'react'

import { Loading } from '@/components/common'
import {
  PRIMARY_ADMIN_ROUTE_CHUNKS,
  resolveRouteChunkKey,
  type RouteChunkKey,
} from '@/app/navigation/route-prefetch-paths'

type ModuleLoader<M extends Record<string, unknown>> = {
  get: () => M | null
  load: () => Promise<M>
  preload: () => void
}

function createModuleLoader<M extends Record<string, unknown>>(
  load: () => Promise<M>,
): ModuleLoader<M> {
  let resolved: M | null = null
  let pending: Promise<M> | null = null
  const loadOnce = () => {
    if (resolved) return Promise.resolve(resolved)
    if (!pending) {
      pending = load().then(
        (mod) => {
          resolved = mod
          return mod
        },
        (error) => {
          pending = null
          throw error
        },
      )
    }
    return pending
  }
  return {
    get: () => resolved,
    load: loadOnce,
    preload: () => {
      void loadOnce().catch(() => undefined)
    },
  }
}

const placeholder = createElement(
  'div',
  { className: 'page' },
  createElement(Loading, { label: 'Loading page' }),
)

// A Suspense fallback stays for at least 300 ms once shown, which also delays the
// first query. A local placeholder leaves as soon as the module arrives.
function preloadableComponent<
  M extends Record<string, unknown>,
  K extends keyof M,
  C extends ComponentType<any> = M[K] extends ComponentType<any> ? M[K] : ComponentType<any>,
>(loader: ModuleLoader<M>, exportName: K): ComponentType<ComponentProps<C>> {
  return function Preloadable(props: ComponentProps<C>) {
    const [mod, setMod] = useState(loader.get)
    useEffect(() => {
      if (mod) return
      void loader.load().then(setMod, (error) =>
        setMod(() => {
          throw error
        }),
      )
    }, [mod])
    return mod ? createElement(mod[exportName] as C, props) : placeholder
  }
}

const statisticsModule = createModuleLoader(() => import('@/features/statistics/pages/statistics'))
const providersModule = createModuleLoader(() => import('@/features/sources/pages/providers'))
const editorModule = createModuleLoader(() => import('@/features/sources/pages/provider-editor'))
const runDetailModule = createModuleLoader(() => import('@/features/sources/pages/run-detail'))
const runsModule = createModuleLoader(() => import('@/features/sources/pages/runs'))
const filesStatisticsModule = createModuleLoader(
  () => import('@/features/sources/pages/files-statistics'),
)
const explorerModule = createModuleLoader(() => import('@/features/sources/pages/explorer'))
const rawRecordModule = createModuleLoader(() => import('@/features/sources/pages/raw-record'))
const matchingDiagnosticsModule = createModuleLoader(
  () => import('@/features/metadata/components/matching-diagnostics'),
)
const releaseCorrespondencesModule = createModuleLoader(
  () => import('@/features/metadata/components/release-correspondences'),
)
const identificationStatisticsModule = createModuleLoader(
  () => import('@/features/metadata/components/identification-statistics'),
)
const stremioHistoryModule = createModuleLoader(
  () => import('@/features/connections/pages/stremio-history'),
)
const logsModule = createModuleLoader(() => import('@/features/activity/pages/logs'))
const networkModule = createModuleLoader(() => import('@/features/administration/pages/network'))
const incomingNetworkModule = createModuleLoader(
  () => import('@/features/administration/pages/incoming-network'),
)
const sharingModule = createModuleLoader(() => import('@/features/connections/pages/sharing'))
const remoteStatisticsModule = createModuleLoader(
  () => import('@/features/sources/pages/remote-statistics'),
)
const remotesModule = createModuleLoader(() => import('@/features/sources/pages/remotes'))
const trustedUsersModule = createModuleLoader(() => import('@/features/access/pages/trusted-users'))
const torznabModule = createModuleLoader(() => import('@/features/connections/pages/torznab'))
const healthModule = createModuleLoader(() => import('@/features/administration/pages/health'))
const securityModule = createModuleLoader(() => import('@/features/administration/pages/security'))
const aiosourcesModule = createModuleLoader(
  () => import('@/features/metadata/pages/source-settings'),
)
const catalogTitleModule = createModuleLoader(
  () => import('@/features/catalog/pages/catalog-title'),
)
const catalogSearchModule = createModuleLoader(
  () => import('@/features/catalog/pages/catalog-search'),
)
const catalogTrendingModule = createModuleLoader(
  () => import('@/features/catalog/pages/catalog-trending'),
)
const catalogTorrentsModule = createModuleLoader(
  () => import('@/features/catalog/pages/catalog-torrents'),
)
const operationHistoryModule = createModuleLoader(
  () => import('@/features/activity/pages/operation-history'),
)
const alertsModule = createModuleLoader(() => import('@/features/catalog/pages/alerts'))
const publicEntryModule = createModuleLoader(
  () => import('@/features/access/components/public-entry'),
)
const trustedEntryModule = createModuleLoader(
  () => import('@/features/access/components/trusted-entry'),
)

const routeLoaders: Record<RouteChunkKey, () => void> = {
  statistics: statisticsModule.preload,
  providers: () => {
    providersModule.preload()
    editorModule.preload()
  },
  runs: () => {
    runsModule.preload()
    runDetailModule.preload()
  },
  'files-statistics': filesStatisticsModule.preload,
  explorer: explorerModule.preload,
  'raw-record': rawRecordModule.preload,
  'matching-diagnostics': matchingDiagnosticsModule.preload,
  'release-correspondences': releaseCorrespondencesModule.preload,
  'identification-statistics': identificationStatisticsModule.preload,
  'stremio-history': stremioHistoryModule.preload,
  logs: logsModule.preload,
  network: networkModule.preload,
  'incoming-network': incomingNetworkModule.preload,
  sharing: sharingModule.preload,
  remotes: () => {
    remotesModule.preload()
    remoteStatisticsModule.preload()
  },
  'trusted-users': trustedUsersModule.preload,
  torznab: torznabModule.preload,
  health: healthModule.preload,
  security: securityModule.preload,
  aiosources: aiosourcesModule.preload,
  'catalog-search': () => {
    catalogSearchModule.preload()
    catalogTitleModule.preload()
  },
  'catalog-trending': catalogTrendingModule.preload,
  'catalog-torrents': catalogTorrentsModule.preload,
  'operation-history': operationHistoryModule.preload,
  alerts: alertsModule.preload,
}

export const SourceStatisticsPage = preloadableComponent(statisticsModule, 'SourceStatisticsPage')
export const ActiveAlertsPage = preloadableComponent(alertsModule, 'ActiveAlertsPage')
export const NotificationChannelsPage = preloadableComponent(
  alertsModule,
  'NotificationChannelsPage',
)
export const AIOStatisticsPage = preloadableComponent(statisticsModule, 'AIOStatisticsPage')
export const ProvidersPage = preloadableComponent(providersModule, 'ProvidersPage')
export const ProviderEditor = preloadableComponent(editorModule, 'ProviderEditor')
export const RunsPage = preloadableComponent(runsModule, 'RunsPage')
export const RunDetailPage = preloadableComponent(runDetailModule, 'RunDetailPage')
export const FilesStatisticsPage = preloadableComponent(filesStatisticsModule, 'default')
export const TorrentsPage = preloadableComponent(explorerModule, 'TorrentsPage')
export const RawDetailPage = preloadableComponent(rawRecordModule, 'RawDetailPage')
export const MatchingDiagnostics = preloadableComponent(
  matchingDiagnosticsModule,
  'MatchingDiagnostics',
)
export const ReleaseCorrespondences = preloadableComponent(
  releaseCorrespondencesModule,
  'ReleaseCorrespondences',
)
export const IdentificationStatistics = preloadableComponent(
  identificationStatisticsModule,
  'IdentificationStatistics',
)
export const StremioStatisticsPage = preloadableComponent(
  stremioHistoryModule,
  'StremioStatisticsPage',
)
export const StremioHistoryPage = preloadableComponent(stremioHistoryModule, 'StremioHistoryPage')
export const StremioRequestPage = preloadableComponent(stremioHistoryModule, 'StremioRequestPage')
export const LogsPage = preloadableComponent(logsModule, 'LogsPage')
export const NetworkPage = preloadableComponent(networkModule, 'NetworkPage')
export const NetworkRoutingPage = preloadableComponent(networkModule, 'NetworkRoutingPage')
export const IncomingNetworkPage = preloadableComponent(incomingNetworkModule, 'default')
export const SharingPage = preloadableComponent(sharingModule, 'default')
export const SharedCatalogStatisticsPage = preloadableComponent(
  sharingModule,
  'SharedCatalogStatisticsPage',
)
export const RemotesPage = preloadableComponent(remotesModule, 'default')
export const RemoteStatisticsPage = preloadableComponent(
  remoteStatisticsModule,
  'RemoteStatisticsPage',
)
export const TrustedUsersPage = preloadableComponent(trustedUsersModule, 'default')
export const TorznabPage = preloadableComponent(torznabModule, 'default')
export const HealthPage = preloadableComponent(healthModule, 'HealthPage')
export const StorageSettingsPage = preloadableComponent(healthModule, 'StorageSettingsPage')
export const SecuritySecretsPage = preloadableComponent(securityModule, 'SecuritySecretsPage')
export const SecurityAntivirusStatisticsPage = preloadableComponent(
  securityModule,
  'SecurityAntivirusStatisticsPage',
)
export const SecurityAntivirusSettingsPage = preloadableComponent(
  securityModule,
  'SecurityAntivirusSettingsPage',
)
export const SecurityLimitsPage = preloadableComponent(securityModule, 'SecurityLimitsPage')
export const SecuritySessionsPage = preloadableComponent(securityModule, 'SecuritySessionsPage')
export const AIOSourcesPage = preloadableComponent(aiosourcesModule, 'default')
export const CatalogSearchPage = preloadableComponent(catalogSearchModule, 'CatalogSearchPage')
export const CatalogTitlePage = preloadableComponent(catalogTitleModule, 'CatalogTitlePage')
export const CatalogTrendingPage = preloadableComponent(
  catalogTrendingModule,
  'CatalogTrendingPage',
)
export const CatalogTorrentsPage = preloadableComponent(
  catalogTorrentsModule,
  'CatalogTorrentsPage',
)
export const OperationHistoryPage = preloadableComponent(
  operationHistoryModule,
  'OperationHistoryPage',
)
export const OperationDetailPage = preloadableComponent(
  operationHistoryModule,
  'OperationDetailPage',
)
// These hold the whole shell, so the session gate shows their placeholder.
export const PublicEntry = lazy(() =>
  publicEntryModule.load().then((mod) => ({ default: mod.PublicEntry })),
)
export const TrustedEntry = lazy(() =>
  trustedEntryModule.load().then((mod) => ({ default: mod.TrustedEntry })),
)

function prefetchChunk(key: RouteChunkKey) {
  routeLoaders[key]()
}

export function prefetchRoute(path: string) {
  if (path === '/public' || path.startsWith('/public/')) publicEntryModule.preload()
  else if (path === '/trusted' || path.startsWith('/trusted/')) trustedEntryModule.preload()
  const key = resolveRouteChunkKey(path)
  if (key) prefetchChunk(key)
}

type ConnectionHint = {
  saveData?: boolean
  effectiveType?: string
}

function shouldSkipBackgroundPrefetch(): boolean {
  if (typeof navigator === 'undefined') return true
  const connection = (navigator as Navigator & { connection?: ConnectionHint }).connection
  if (connection?.saveData) return true
  return connection?.effectiveType === '2g' || connection?.effectiveType === 'slow-2g'
}

export function schedulePrimaryRoutePrefetch(): () => void {
  if (typeof window === 'undefined' || shouldSkipBackgroundPrefetch()) {
    return () => undefined
  }
  let cancelled = false
  let index = 0
  let timeoutHandle: number | undefined
  let idleHandle: number | undefined
  const useIdle = typeof window.requestIdleCallback === 'function'

  const runBatch = () => {
    idleHandle = undefined
    if (cancelled) return
    const end = Math.min(index + 2, PRIMARY_ADMIN_ROUTE_CHUNKS.length)
    for (; index < end; index++) {
      prefetchChunk(PRIMARY_ADMIN_ROUTE_CHUNKS[index])
    }
    if (index < PRIMARY_ADMIN_ROUTE_CHUNKS.length) {
      scheduleNext(600)
    }
  }

  const scheduleNext = (delayMs: number) => {
    timeoutHandle = window.setTimeout(() => {
      timeoutHandle = undefined
      if (cancelled) return
      if (useIdle) {
        idleHandle = window.requestIdleCallback(runBatch, { timeout: 1500 })
      } else {
        runBatch()
      }
    }, delayMs)
  }

  // Wait for the initial route's critical chunks and API calls to finish before
  // warming secondary navigation chunks so HTTP/1.1 sockets stay clear.
  scheduleNext(2000)

  return () => {
    cancelled = true
    if (timeoutHandle !== undefined) window.clearTimeout(timeoutHandle)
    if (idleHandle !== undefined && typeof window.cancelIdleCallback === 'function') {
      window.cancelIdleCallback(idleHandle)
    }
  }
}
