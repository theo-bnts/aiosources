import {
  createElement,
  lazy,
  useEffect,
  useState,
  type ComponentProps,
  type ComponentType,
} from 'react'

import { Spinner } from '@/components/ui/spinner'
import {
  PRIMARY_ADMIN_ROUTE_CHUNKS,
  resolveRouteChunkKey,
  type RouteChunkKey,
} from '@/lib/route-prefetch-paths'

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

function preloadableComponent<
  M extends Record<string, unknown>,
  K extends keyof M,
  C extends ComponentType<any> = M[K] extends ComponentType<any> ? M[K] : ComponentType<any>,
>(loader: ModuleLoader<M>, exportName: K): ComponentType<ComponentProps<C>> {
  const Lazy = lazy(() => loader.load().then((mod) => ({ default: mod[exportName] as C })))
  function Preloadable(props: ComponentProps<C>) {
    const mod = loader.get()
    if (mod) return createElement(mod[exportName] as C, props)
    return createElement(Lazy, props)
  }
  Preloadable.displayName = `Preloadable(${String(exportName)})`
  return Preloadable
}

// When the session resolves just before the statistics chunk, a second
// Suspense fallback can delay the first query by about 300 ms. Keep the
// placeholder local so the query starts as soon as the module arrives.
function statisticsPage<
  M extends Record<string, unknown>,
  K extends keyof M,
  C extends ComponentType<any> = M[K] extends ComponentType<any> ? M[K] : ComponentType<any>,
>(loader: ModuleLoader<M>, exportName: K): ComponentType<ComponentProps<C>> {
  return function StatisticsPage(props: ComponentProps<C>) {
    const [mod, setMod] = useState(loader.get)
    useEffect(() => {
      if (mod) return
      void loader.load().then(setMod, (error) =>
        setMod(() => {
          throw error
        }),
      )
    }, [mod])
    return mod
      ? createElement(mod[exportName] as C, props)
      : createElement(
          'div',
          { className: 'flex min-h-32 items-center justify-center text-muted-foreground' },
          createElement(Spinner, { label: 'Loading view' }),
        )
  }
}

const statisticsModule = createModuleLoader(() => import('@/pages/statistics'))
const providersModule = createModuleLoader(() => import('@/pages/providers'))
const runsModule = createModuleLoader(() => import('@/pages/runs'))
const filesStatisticsModule = createModuleLoader(() => import('@/pages/files-statistics'))
const libraryModule = createModuleLoader(() => import('@/pages/library'))
const matchingDiagnosticsModule = createModuleLoader(
  () => import('@/components/matching-diagnostics'),
)
const releaseCorrespondencesModule = createModuleLoader(
  () => import('@/components/release-correspondences'),
)
const identificationStatisticsModule = createModuleLoader(
  () => import('@/components/identification-statistics'),
)
const stremioHistoryModule = createModuleLoader(() => import('@/pages/stremio-history'))
const logsModule = createModuleLoader(() => import('@/pages/logs'))
const networkModule = createModuleLoader(() => import('@/pages/network'))
const incomingNetworkModule = createModuleLoader(() => import('@/pages/incoming-network'))
const sharingModule = createModuleLoader(() => import('@/pages/sharing'))
const remotesModule = createModuleLoader(() => import('@/pages/remotes'))
const trustedUsersModule = createModuleLoader(() => import('@/pages/trusted-users'))
const torznabModule = createModuleLoader(() => import('@/pages/torznab'))
const healthModule = createModuleLoader(() => import('@/pages/health'))
const securityModule = createModuleLoader(() => import('@/pages/security'))
const aiosourceModule = createModuleLoader(() => import('@/pages/aiosource'))
const catalogSearchModule = createModuleLoader(() => import('@/pages/catalog-search'))
const catalogTrendingModule = createModuleLoader(() => import('@/pages/catalog-trending'))
const catalogTorrentsModule = createModuleLoader(() => import('@/pages/catalog-torrents'))
const operationHistoryModule = createModuleLoader(() => import('@/pages/operation-history'))
const alertsModule = createModuleLoader(() => import('@/pages/alerts'))
const publicEntryModule = createModuleLoader(() => import('@/components/public-entry'))
const trustedEntryModule = createModuleLoader(() => import('@/components/trusted-entry'))

const routeLoaders: Record<RouteChunkKey, () => void> = {
  statistics: statisticsModule.preload,
  providers: providersModule.preload,
  runs: runsModule.preload,
  'files-statistics': filesStatisticsModule.preload,
  library: libraryModule.preload,
  'matching-diagnostics': matchingDiagnosticsModule.preload,
  'release-correspondences': releaseCorrespondencesModule.preload,
  'identification-statistics': identificationStatisticsModule.preload,
  'stremio-history': stremioHistoryModule.preload,
  logs: logsModule.preload,
  network: networkModule.preload,
  'incoming-network': incomingNetworkModule.preload,
  sharing: sharingModule.preload,
  remotes: remotesModule.preload,
  'trusted-users': trustedUsersModule.preload,
  torznab: torznabModule.preload,
  health: healthModule.preload,
  security: securityModule.preload,
  aiosource: aiosourceModule.preload,
  'catalog-search': catalogSearchModule.preload,
  'catalog-trending': catalogTrendingModule.preload,
  'catalog-torrents': catalogTorrentsModule.preload,
  'operation-history': operationHistoryModule.preload,
  alerts: alertsModule.preload,
}

export const SourceStatisticsPage = statisticsPage(statisticsModule, 'SourceStatisticsPage')
export const ActiveAlertsPage = preloadableComponent(alertsModule, 'ActiveAlertsPage')
export const NotificationChannelsPage = preloadableComponent(
  alertsModule,
  'NotificationChannelsPage',
)
export const AIOStatisticsPage = statisticsPage(statisticsModule, 'AIOStatisticsPage')
export const ProvidersPage = preloadableComponent(providersModule, 'ProvidersPage')
export const ProviderEditor = preloadableComponent(providersModule, 'ProviderEditor')
export const RunsPage = preloadableComponent(runsModule, 'RunsPage')
export const RunDetailPage = preloadableComponent(runsModule, 'RunDetailPage')
export const FilesStatisticsPage = statisticsPage(filesStatisticsModule, 'default')
export const TorrentsPage = preloadableComponent(libraryModule, 'TorrentsPage')
export const RawDetailPage = preloadableComponent(libraryModule, 'RawDetailPage')
export const RawPageView = preloadableComponent(libraryModule, 'RawPageView')
export const MatchingDiagnostics = preloadableComponent(
  matchingDiagnosticsModule,
  'MatchingDiagnostics',
)
export const ReleaseCorrespondences = preloadableComponent(
  releaseCorrespondencesModule,
  'ReleaseCorrespondences',
)
export const IdentificationStatistics = statisticsPage(
  identificationStatisticsModule,
  'IdentificationStatistics',
)
export const StremioStatisticsPage = statisticsPage(stremioHistoryModule, 'StremioStatisticsPage')
export const StremioHistoryPage = preloadableComponent(stremioHistoryModule, 'StremioHistoryPage')
export const StremioRequestPage = preloadableComponent(stremioHistoryModule, 'StremioRequestPage')
export const LogsPage = preloadableComponent(logsModule, 'LogsPage')
export const NetworkPage = preloadableComponent(networkModule, 'NetworkPage')
export const NetworkRoutingPage = preloadableComponent(networkModule, 'NetworkRoutingPage')
export const IncomingNetworkPage = preloadableComponent(incomingNetworkModule, 'default')
export const SharingPage = preloadableComponent(sharingModule, 'default')
export const SharedCatalogStatisticsPage = statisticsPage(
  sharingModule,
  'SharedCatalogStatisticsPage',
)
export const RemotesPage = preloadableComponent(remotesModule, 'default')
export const RemoteStatisticsPage = statisticsPage(remotesModule, 'RemoteStatisticsPage')
export const TrustedUsersPage = preloadableComponent(trustedUsersModule, 'default')
export const TorznabPage = preloadableComponent(torznabModule, 'default')
export const HealthPage = statisticsPage(healthModule, 'HealthPage')
export const StorageSettingsPage = preloadableComponent(healthModule, 'StorageSettingsPage')
export const SecuritySecretsPage = preloadableComponent(securityModule, 'SecuritySecretsPage')
export const SecurityAntivirusStatisticsPage = statisticsPage(
  securityModule,
  'SecurityAntivirusStatisticsPage',
)
export const SecurityAntivirusSettingsPage = preloadableComponent(
  securityModule,
  'SecurityAntivirusSettingsPage',
)
export const SecurityLimitsPage = preloadableComponent(securityModule, 'SecurityLimitsPage')
export const SecuritySessionsPage = preloadableComponent(securityModule, 'SecuritySessionsPage')
export const AIOSourcePage = preloadableComponent(aiosourceModule, 'default')
export const CatalogSearchPage = preloadableComponent(catalogSearchModule, 'CatalogSearchPage')
export const CatalogTitlePage = preloadableComponent(catalogSearchModule, 'CatalogTitlePage')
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
export const PublicEntry = preloadableComponent(publicEntryModule, 'PublicEntry')
export const TrustedEntry = preloadableComponent(trustedEntryModule, 'TrustedEntry')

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
