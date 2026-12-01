import {
  ArrowLeftIcon,
  BellIcon,
  ChartBarIcon,
  ClockCounterClockwiseIcon,
  GearSixIcon,
  GlobeIcon,
  IconContext,
  ListChecksIcon,
  ListMagnifyingGlassIcon,
  PathIcon,
  UsersThreeIcon,
} from '@phosphor-icons/react'
import { OccurrenceNavigationProvider } from '@/lib/occurrence-navigation'
import { OccurrenceDialogHost } from '@/components/occurrence-dialog-host'
import React from 'react'
import ReactDOM from 'react-dom/client'
import { QueryClientProvider } from '@tanstack/react-query'
import {
  createBrowserRouter,
  createRoutesFromElements,
  RouterProvider,
  Route,
  Link,
  Outlet,
  Navigate,
  useLocation,
  useParams,
} from 'react-router-dom'
import { UnsavedChangesProvider } from '@/lib/unsaved-changes'

import { queryClient } from '@/lib/api'
import { AppShell, RootBoundary, SessionGate } from '@/app'
import { Empty } from '@/components/common'
import { IdentificationMatchesLayout } from '@/components/identification-matches'
import { SearchWorkspace } from '@/components/search-workspace'
import { WorkspaceLayout } from '@/components/workspace-layout'
import { Button } from '@/components/ui/button'
import { InterfacePreferences } from '@/components/interface-preferences'
import { AboutDialog } from '@/components/about-dialog'
import { NotificationProvider } from '@/components/notifications'
import { settingFromHash } from '@/lib/settings-catalog'
import { rawPagePath, rawRecordPath, routes, runDetailPath, stremioRequestPath } from '@/lib/routes'
import { filesExplorerPath, filesPath, sourceSettingsPath } from '@/lib/source-navigation'
import {
  identificationCorrespondencesPath,
  identificationResultsPath,
  legacyMetadataHistory,
  metadataSections,
} from '@/lib/metadata-navigation'
import {
  ActiveAlertsPage,
  AIOSourcePage,
  AIOStatisticsPage,
  CatalogSearchPage,
  CatalogTitlePage,
  CatalogTorrentsPage,
  CatalogTrendingPage,
  FilesStatisticsPage,
  HealthPage,
  IdentificationStatistics,
  IncomingNetworkPage,
  LogsPage,
  MatchingDiagnostics,
  NetworkPage,
  NetworkRoutingPage,
  NotificationChannelsPage,
  OperationDetailPage,
  OperationHistoryPage,
  ProviderEditor,
  ProvidersPage,
  PublicAccessPage,
  RawDetailPage,
  RawPageView,
  ReleaseCorrespondences,
  RemotesPage,
  RemoteStatisticsPage,
  RunDetailPage,
  RunsPage,
  SecurityLimitsPage,
  SecuritySecretsPage,
  SecuritySessionsPage,
  SharedCatalogStatisticsPage,
  SharingPage,
  SourceStatisticsPage,
  StorageSettingsPage,
  StremioHistoryPage,
  StremioRequestPage,
  StremioStatisticsPage,
  TorrentsPage,
  TorznabPage,
  TrustedUsersPage,
  prefetchRoute,
} from '@/lib/route-prefetch'
import './index.css'

prefetchRoute(window.location.pathname)

const staticRedirects: readonly (readonly [string, string])[] = [
  ['sources', routes.sources.indexers.torrents.statistics],
  ['sources/indexers', routes.sources.indexers.torrents.statistics],
  ['sources/indexers/torrents', routes.sources.indexers.torrents.statistics],
  ['sources/remote-catalogs', routes.sources.remoteCatalogs.statistics],
  ['sources/files', routes.sources.files.statistics],
  ['sources/files/results', routes.sources.files.explorer],
  ['metadata/catalogs', routes.metadata.catalogs.videos.statistics],
  ['metadata/identification/matches', identificationResultsPath],
  ['debrid', routes.debrid.statistics],
  ['browse', routes.browse.trending],
  ['connections', routes.connections.torznab],
  ['connections/stremio', routes.connections.stremio.statistics],
  ['connections/shared-catalogs', routes.connections.sharedCatalogs.statistics],
  ['connections/alerts', routes.connections.alerts.active],
  ['alerts', routes.connections.alerts.active],
  ['administration', routes.administration.security.secrets],
  ['administration/security/sessions', routes.administration.security.activeSessions],
  ['administration/network', routes.administration.network.incoming],
  ['administration/network/outgoing', routes.administration.network.outgoing.proxies],
  ['administration/users', routes.administration.users.trusted],
  ['administration/storage', routes.administration.storage.statistics],
  // Legacy bookmark redirects
  ['indexers', routes.sources.indexers.torrents.statistics],
  ['providers', routes.sources.indexers.torrents.statistics],
  ['providers/settings', routes.sources.indexers.torrents.settings],
  ['providers/new', routes.sources.indexers.torrents.newSource],
  ['runs', routes.sources.indexers.torrents.history],
  ['remotes', routes.sources.remoteCatalogs.statistics],
  ['remotes/settings', routes.sources.remoteCatalogs.settings],
  ['remotes/history', routes.sources.remoteCatalogs.history],
  ['sharing/remotes', routes.sources.remoteCatalogs.settings],
  ['files', routes.sources.files.statistics],
  ['files/results', routes.sources.files.explorer],
  ['torrents', routes.sources.files.explorer],
  ['trending', routes.browse.trending],
  ['search', routes.browse.search],
  ['search/torrents', routes.browse.searchTorrents],
  ['torznab', routes.connections.torznab],
  ['addon', routes.connections.stremio.statistics],
  ['addon/settings', routes.connections.stremio.settings],
  ['addon/history', routes.connections.stremio.history],
  ['sharing', routes.connections.sharedCatalogs.statistics],
  ['sharing/settings', routes.connections.sharedCatalogs.settings],
  ['health', routes.administration.storage.statistics],
  ['health/settings', routes.administration.storage.settings],
  ['security/secrets', routes.administration.security.secrets],
  ['security/verification', routes.administration.security.limits],
  ['security/sessions', routes.administration.security.activeSessions],
  ['users', routes.administration.users.trusted],
  ['trusted-users', routes.administration.users.trusted],
  ['public-access', routes.administration.users.public],
  ['network', routes.administration.network.incoming],
  ['network/incoming', routes.administration.network.incoming],
  ['network/outgoing', routes.administration.network.outgoing.proxies],
  ['network/outgoing/routing', routes.administration.network.outgoing.routing],
  ['network/proxies', routes.administration.network.outgoing.proxies],
  ['network/routing', routes.administration.network.outgoing.routing],
  ['logs', routes.administration.logs],
  ['schedules', routes.sources.indexers.torrents.settings],
  ['settings', routes.sources.indexers.torrents.settings],
]

const paramRedirects: readonly (readonly [string, (id: string) => string])[] = [
  ['providers/id/:id', sourceSettingsPath],
  ['providers/:id', sourceSettingsPath],
  ['runs/:id', (id) => runDetailPath(id)],
  ['raw/:id', rawRecordPath],
  ['pages/:id', rawPagePath],
  ['remotes/history/:id', (id) => runDetailPath(id, true)],
  ['search/:id', (id) => `${routes.browse.search}/${encodeURIComponent(id)}`],
  ['addon/history/:id', stremioRequestPath],
]

function PreserveRedirect({ to }: { to: string }) {
  const { search, hash, state } = useLocation()
  return <Navigate to={`${to}${search}${hash}`} state={state} replace />
}

function LegacyParamRedirect({ build }: { build: (id: string) => string }) {
  const { id = '' } = useParams()
  const { search, hash, state } = useLocation()
  return <Navigate to={`${build(id)}${search}${hash}`} state={state} replace />
}

function LegacySecuritySettings() {
  const location = useLocation()
  const setting = settingFromHash(location.hash)
  const target = setting?.route.startsWith(`${routes.administration.security.base}/`)
    ? setting.route
    : location.hash === '#sessions'
      ? routes.administration.security.activeSessions
      : location.hash === '#verification' || location.hash.startsWith('#runtime-security')
        ? routes.administration.security.limits
        : routes.administration.security.secrets
  return (
    <Navigate to={`${target}${location.search}${location.hash}`} state={location.state} replace />
  )
}

function LegacyPublicLimits() {
  const location = useLocation()
  return (
    <Navigate
      to={`${routes.administration.security.limits}${location.search}${location.hash || '#public-request-limits'}`}
      state={location.state}
      replace
    />
  )
}

function resolveSecurityLimitsHashTarget(hash: string) {
  const setting = settingFromHash(hash)
  return setting?.route.startsWith(`${routes.administration.security.base}/`)
    ? setting.route
    : hash === '#secrets'
      ? routes.administration.security.secrets
      : hash === '#sessions'
        ? routes.administration.security.activeSessions
        : ''
}

function LegacySecurityLimits() {
  const location = useLocation()
  const target =
    resolveSecurityLimitsHashTarget(location.hash) || routes.administration.security.limits
  return (
    <Navigate to={`${target}${location.search}${location.hash}`} state={location.state} replace />
  )
}

function SecurityLimitsRoute() {
  const location = useLocation()
  const target = resolveSecurityLimitsHashTarget(location.hash)
  if (target && target !== routes.administration.security.limits)
    return (
      <Navigate to={`${target}${location.search}${location.hash}`} state={location.state} replace />
    )
  return <SecurityLimitsPage />
}

function LegacyImportSettings() {
  const location = useLocation()
  const search = new URLSearchParams(location.search)
  search.set('settings', 'advanced')
  return (
    <Navigate
      to={`${routes.sources.indexers.torrents.settings}?${search}#advanced-import-settings`}
      state={location.state}
      replace
    />
  )
}

function LegacyActivity() {
  const location = useLocation()
  const search = new URLSearchParams(location.search)
  search.delete('unread')
  search.delete('include_deleted')
  if (location.pathname === '/webhooks') search.set('q', 'external_notification')
  return (
    <Navigate
      to={`${routes.administration.logs}${search.size ? '?' + search : ''}`}
      state={location.state}
      replace
    />
  )
}

function LegacyRawHistory() {
  const location = useLocation()
  const search = new URLSearchParams(location.search)
  const rawRun = search.get('run') || search.get('run_id')
  const run = rawRun && /^[A-Za-z0-9_-]{1,128}$/.test(rawRun) ? rawRun : null
  const target = new URLSearchParams()
  if (run) {
    target.set('tab', 'raw')
    for (const key of ['q', 'status', 'offset', 'limit']) {
      const value = search.get(key)
      if (value) target.set('raw_' + key, value)
    }
  } else if (search.get('provider')) target.set('provider', search.get('provider')!)
  return (
    <Navigate
      to={`${run ? runDetailPath(run) : routes.sources.indexers.torrents.history}${target.size ? '?' + target : ''}`}
      replace
      state={location.state}
    />
  )
}

function legacyIdentificationResults(search: string, hash: string) {
  const params = new URLSearchParams(search)
  const hasFilters = [
    'match_status',
    'match_provider',
    'match_q',
    'match_limit',
    'match_offset',
  ].some((key) => params.has(key))
  return hasFilters || hash === '#matching-results' ? identificationResultsPath + search + hash : ''
}

function IdentificationStatisticsRoute() {
  const location = useLocation()
  const results = legacyIdentificationResults(location.search, location.hash)
  return results ? (
    <Navigate to={results} state={location.state} replace />
  ) : (
    <IdentificationStatistics />
  )
}

function LegacyIdentificationRoot() {
  const location = useLocation()
  const results = legacyIdentificationResults(location.search, location.hash)
  return (
    <Navigate
      to={
        results || `${routes.metadata.identification.statistics}${location.search}${location.hash}`
      }
      state={location.state}
      replace
    />
  )
}

function LegacyMetadata({ view }: { view: 'statistics' | 'settings' | 'history' }) {
  const location = useLocation()
  const identification = legacyIdentificationResults(location.search, location.hash)
  const settingRoute = settingFromHash(location.hash)?.route
  const settingsPath = settingRoute?.startsWith('/metadata/')
    ? settingRoute
    : routes.metadata.catalogs.videos.settings
  const to =
    identification ||
    (view === 'history'
      ? legacyMetadataHistory(location.search)
      : view === 'settings'
        ? `${settingsPath}${location.search}${location.hash}`
        : `${routes.metadata.catalogs.videos.statistics}${location.search}${location.hash}`)
  return <Navigate to={to} state={location.state} replace />
}

const router = createBrowserRouter(
  createRoutesFromElements(
    <Route
      element={
        <>
          <div className="fixed top-[calc(1.5rem+var(--safe-top))] right-[calc(1.5rem+var(--safe-right)+var(--removed-body-scroll-bar-size,0px))] z-(--layer-header-actions) flex items-center gap-2 md:right-[calc(1.75rem+var(--safe-right)+var(--removed-body-scroll-bar-size,0px))]">
            <InterfacePreferences />
            <AboutDialog />
          </div>
          <UnsavedChangesProvider>
            <SessionGate>
              <Outlet />
            </SessionGate>
          </UnsavedChangesProvider>
        </>
      }
      errorElement={
        <div className="page">
          <Empty title="Unable to open this page" description="Reload the page to try again." />
        </div>
      }
    >
      <Route
        element={
          <OccurrenceNavigationProvider>
            <AppShell />
            <OccurrenceDialogHost />
          </OccurrenceNavigationProvider>
        }
      >
        <Route
          index
          element={<PreserveRedirect to={routes.sources.indexers.torrents.statistics} />}
        />

        {/* Sources -> Indexers -> Torrents */}
        <Route
          element={
            <WorkspaceLayout
              title="Torrents"
              tabs={[
                {
                  path: routes.sources.indexers.torrents.statistics,
                  label: 'Statistics',
                  icon: ChartBarIcon,
                },
                {
                  path: routes.sources.indexers.torrents.settings,
                  label: 'Settings',
                  icon: GearSixIcon,
                },
                {
                  path: routes.sources.indexers.torrents.history,
                  label: 'History',
                  icon: ClockCounterClockwiseIcon,
                },
              ]}
            />
          }
        >
          <Route
            path={routes.sources.indexers.torrents.statistics}
            element={<SourceStatisticsPage />}
          />
          <Route path={routes.sources.indexers.torrents.settings} element={<ProvidersPage />} />
          <Route
            path={routes.sources.indexers.torrents.newSource}
            element={<ProviderEditor key="new" />}
          />
          <Route
            path={`${routes.sources.indexers.torrents.settings}/id/:id`}
            element={<ProviderEditor />}
          />
          <Route
            path={`${routes.sources.indexers.torrents.settings}/:id`}
            element={<ProviderEditor />}
          />
          <Route path={routes.sources.indexers.torrents.history} element={<RunsPage />} />
          <Route
            path={`${routes.sources.indexers.torrents.history}/:id`}
            element={<RunDetailPage />}
          />
          <Route path={`${routes.sources.indexers.torrents.raw}/:id`} element={<RawDetailPage />} />
          <Route path={`${routes.sources.indexers.torrents.pages}/:id`} element={<RawPageView />} />
        </Route>

        {/* Sources -> Remote catalogs */}
        <Route
          element={
            <WorkspaceLayout
              title="Remote catalogs"
              tabs={[
                {
                  path: routes.sources.remoteCatalogs.statistics,
                  label: 'Statistics',
                  icon: ChartBarIcon,
                },
                {
                  path: routes.sources.remoteCatalogs.settings,
                  label: 'Settings',
                  icon: GearSixIcon,
                },
                {
                  path: routes.sources.remoteCatalogs.history,
                  label: 'History',
                  icon: ClockCounterClockwiseIcon,
                },
              ]}
            />
          }
        >
          <Route
            path={routes.sources.remoteCatalogs.statistics}
            element={<RemoteStatisticsPage />}
          />
          <Route path={routes.sources.remoteCatalogs.settings} element={<RemotesPage />} />
          <Route path={routes.sources.remoteCatalogs.history} element={<RunsPage remote />} />
          <Route
            path={`${routes.sources.remoteCatalogs.history}/:id`}
            element={<RunDetailPage remote />}
          />
        </Route>

        {/* Sources -> Files */}
        <Route
          element={
            <WorkspaceLayout
              title="Files"
              tabs={[
                { path: filesPath, label: 'Statistics', icon: ChartBarIcon },
                { path: filesExplorerPath, label: 'Explorer', icon: ListMagnifyingGlassIcon },
              ]}
            />
          }
        >
          <Route path={filesPath} element={<FilesStatisticsPage />} />
          <Route path={filesExplorerPath} element={<TorrentsPage />} />
        </Route>

        {/* Metadata -> Catalogs */}
        {(['videos', 'games', 'software', 'music', 'books'] as const).map((section) => {
          const { label, statistics, settings, history } = metadataSections[section]
          return (
            <Route
              key={section}
              element={
                <WorkspaceLayout
                  title={label}
                  tabs={[
                    { path: statistics, label: 'Statistics', icon: ChartBarIcon },
                    { path: settings, label: 'Settings', icon: GearSixIcon },
                    { path: history, label: 'History', icon: ClockCounterClockwiseIcon },
                  ]}
                />
              }
            >
              <Route path={statistics} element={<AIOStatisticsPage section={section} />} />
              <Route path={settings} element={<AIOSourcePage key={section} section={section} />} />
              <Route
                path={history}
                element={<OperationHistoryPage section="metadata" metadataSection={section} />}
              />
              <Route
                path={`${history}/:id`}
                element={<OperationDetailPage section="metadata" metadataSection={section} />}
              />
            </Route>
          )
        })}

        {/* Metadata -> Identification */}
        <Route
          element={
            <WorkspaceLayout
              title="Identification"
              tabs={[
                {
                  path: routes.metadata.identification.statistics,
                  label: 'Statistics',
                  icon: ChartBarIcon,
                },
                {
                  path: identificationResultsPath,
                  matches: [identificationResultsPath, identificationCorrespondencesPath],
                  label: 'Matches',
                  icon: ListChecksIcon,
                },
                {
                  path: routes.metadata.identification.settings,
                  label: 'Settings',
                  icon: GearSixIcon,
                },
                {
                  path: routes.metadata.identification.history,
                  label: 'History',
                  icon: ClockCounterClockwiseIcon,
                },
              ]}
            />
          }
        >
          <Route
            path={routes.metadata.identification.statistics}
            element={<IdentificationStatisticsRoute />}
          />
          <Route
            path={identificationResultsPath}
            element={
              <IdentificationMatchesLayout view="results">
                <MatchingDiagnostics />
              </IdentificationMatchesLayout>
            }
          />
          <Route
            path={identificationCorrespondencesPath}
            element={
              <IdentificationMatchesLayout view="correspondences">
                <ReleaseCorrespondences />
              </IdentificationMatchesLayout>
            }
          />
          <Route
            path={routes.metadata.identification.settings}
            element={<AIOSourcePage key="identification" section="identification" />}
          />
          <Route
            path={routes.metadata.identification.history}
            element={<OperationHistoryPage section="metadata" metadataSection="identification" />}
          />
          <Route
            path={`${routes.metadata.identification.history}/:id`}
            element={<OperationDetailPage section="metadata" metadataSection="identification" />}
          />
        </Route>

        {/* Debrid */}
        <Route
          element={
            <WorkspaceLayout
              title="Debrid"
              tabs={[
                { path: routes.debrid.statistics, label: 'Statistics', icon: ChartBarIcon },
                { path: routes.debrid.settings, label: 'Settings', icon: GearSixIcon },
                { path: routes.debrid.history, label: 'History', icon: ClockCounterClockwiseIcon },
              ]}
            />
          }
        >
          <Route path={routes.debrid.statistics} element={<AIOStatisticsPage section="debrid" />} />
          <Route
            path={routes.debrid.settings}
            element={<AIOSourcePage key="debrid" section="debrid" />}
          />
          <Route
            path={routes.debrid.history}
            element={<OperationHistoryPage key="debrid-history" section="debrid" />}
          />
          <Route
            path={`${routes.debrid.history}/:id`}
            element={<OperationDetailPage section="debrid" />}
          />
        </Route>

        {/* Browse */}
        <Route path={routes.browse.trending} element={<CatalogTrendingPage />} />
        <Route element={<SearchWorkspace />}>
          <Route path={routes.browse.search} element={<CatalogSearchPage />} />
          <Route path={routes.browse.searchTorrents} element={<CatalogTorrentsPage />} />
        </Route>
        <Route path={`${routes.browse.search}/:id`} element={<CatalogTitlePage />} />

        {/* Connections */}
        <Route path={routes.connections.torznab} element={<TorznabPage />} />
        <Route
          element={
            <WorkspaceLayout
              title="Stremio"
              tabs={[
                {
                  path: routes.connections.stremio.statistics,
                  label: 'Statistics',
                  icon: ChartBarIcon,
                },
                {
                  path: routes.connections.stremio.settings,
                  label: 'Settings',
                  icon: GearSixIcon,
                },
                {
                  path: routes.connections.stremio.history,
                  label: 'History',
                  icon: ClockCounterClockwiseIcon,
                },
              ]}
            />
          }
        >
          <Route path={routes.connections.stremio.statistics} element={<StremioStatisticsPage />} />
          <Route
            path={routes.connections.stremio.settings}
            element={<AIOSourcePage key="stremio" section="stremio" />}
          />
          <Route path={routes.connections.stremio.history} element={<StremioHistoryPage />} />
          <Route
            path={`${routes.connections.stremio.history}/:id`}
            element={<StremioRequestPage />}
          />
        </Route>
        <Route
          element={
            <WorkspaceLayout
              title="Shared catalogs"
              tabs={[
                {
                  path: routes.connections.sharedCatalogs.statistics,
                  label: 'Statistics',
                  icon: ChartBarIcon,
                },
                {
                  path: routes.connections.sharedCatalogs.settings,
                  label: 'Settings',
                  icon: GearSixIcon,
                },
              ]}
            />
          }
        >
          <Route
            path={routes.connections.sharedCatalogs.statistics}
            element={<SharedCatalogStatisticsPage />}
          />
          <Route path={routes.connections.sharedCatalogs.settings} element={<SharingPage />} />
        </Route>
        <Route
          element={
            <WorkspaceLayout
              title="Alerts"
              tabs={[
                {
                  path: routes.connections.alerts.active,
                  label: 'Active alerts',
                  icon: BellIcon,
                },
                {
                  path: routes.connections.alerts.settings,
                  label: 'Settings',
                  icon: GearSixIcon,
                },
              ]}
            />
          }
        >
          <Route path={routes.connections.alerts.active} element={<ActiveAlertsPage />} />
          <Route path={routes.connections.alerts.settings} element={<NotificationChannelsPage />} />
        </Route>

        {/* Administration -> Security */}
        <Route path={routes.administration.security.secrets} element={<SecuritySecretsPage />} />
        <Route path={routes.administration.security.limits} element={<SecurityLimitsRoute />} />
        <Route
          path={routes.administration.security.activeSessions}
          element={<SecuritySessionsPage />}
        />

        {/* Administration -> Network */}
        <Route path={routes.administration.network.incoming} element={<IncomingNetworkPage />} />
        <Route
          element={
            <WorkspaceLayout
              title="Outgoing"
              tabs={[
                {
                  path: routes.administration.network.outgoing.proxies,
                  label: 'Proxies',
                  icon: GlobeIcon,
                },
                {
                  path: routes.administration.network.outgoing.routing,
                  label: 'Routing',
                  icon: PathIcon,
                },
              ]}
            />
          }
        >
          <Route path={routes.administration.network.outgoing.proxies} element={<NetworkPage />} />
          <Route
            path={routes.administration.network.outgoing.routing}
            element={<NetworkRoutingPage />}
          />
        </Route>

        {/* Administration -> Users */}
        <Route
          element={
            <WorkspaceLayout
              title="Users"
              tabs={[
                {
                  path: routes.administration.users.trusted,
                  label: 'Trusted',
                  icon: UsersThreeIcon,
                },
                {
                  path: routes.administration.users.public,
                  label: 'Public',
                  icon: GlobeIcon,
                },
              ]}
            />
          }
        >
          <Route path={routes.administration.users.trusted} element={<TrustedUsersPage />} />
          <Route path={routes.administration.users.public} element={<PublicAccessPage />} />
        </Route>

        {/* Administration -> Storage */}
        <Route
          element={
            <WorkspaceLayout
              title="Storage"
              tabs={[
                {
                  path: routes.administration.storage.statistics,
                  label: 'Statistics',
                  icon: ChartBarIcon,
                },
                {
                  path: routes.administration.storage.settings,
                  label: 'Settings',
                  icon: GearSixIcon,
                },
              ]}
            />
          }
        >
          <Route path={routes.administration.storage.statistics} element={<HealthPage />} />
          <Route path={routes.administration.storage.settings} element={<StorageSettingsPage />} />
        </Route>

        {/* Administration -> Logs */}
        <Route path={routes.administration.logs} element={<LogsPage />} />

        {/* Canonical group/section entry redirects */}
        {/* Canonical root redirects and legacy bookmark redirects (preserving search, hash, and state) */}
        {staticRedirects.map(([path, to]) => (
          <Route key={`redirect-${path}`} path={path} element={<PreserveRedirect to={to} />} />
        ))}
        {paramRedirects.map(([path, build]) => (
          <Route
            key={`param-redirect-${path}`}
            path={path}
            element={<LegacyParamRedirect build={build} />}
          />
        ))}
        {(['videos', 'games', 'software', 'music', 'books'] as const).map((section) => (
          <React.Fragment key={`metadata-redirects-${section}`}>
            <Route
              path={`metadata/catalogs/${section}`}
              element={<PreserveRedirect to={metadataSections[section].statistics} />}
            />
            <Route
              path={`metadata/${section}`}
              element={<PreserveRedirect to={metadataSections[section].statistics} />}
            />
            <Route
              path={`metadata/${section}/settings`}
              element={<PreserveRedirect to={metadataSections[section].settings} />}
            />
            <Route
              path={`metadata/${section}/history`}
              element={<PreserveRedirect to={metadataSections[section].history} />}
            />
            <Route
              path={`metadata/${section}/history/:id`}
              element={
                <LegacyParamRedirect
                  build={(id) => `${metadataSections[section].history}/${encodeURIComponent(id)}`}
                />
              }
            />
          </React.Fragment>
        ))}
        <Route path="metadata/identification" element={<LegacyIdentificationRoot />} />
        <Route path="administration/security" element={<LegacySecuritySettings />} />
        <Route path="raw" element={<LegacyRawHistory />} />
        <Route path="metadata" element={<LegacyMetadata view="statistics" />} />
        <Route path="metadata/settings" element={<LegacyMetadata view="settings" />} />
        <Route path="metadata/history" element={<LegacyMetadata view="history" />} />
        <Route path="metadata/history/:id" element={<OperationDetailPage section="metadata" />} />
        <Route path="security" element={<LegacySecuritySettings />} />
        <Route path="secrets" element={<LegacySecuritySettings />} />
        <Route path="security/limits" element={<LegacySecurityLimits />} />
        <Route path="security/settings" element={<LegacySecurityLimits />} />
        <Route path="public-access/limits" element={<LegacyPublicLimits />} />
        <Route path="network/limits" element={<LegacyPublicLimits />} />
        <Route path="notifications" element={<LegacyActivity />} />
        <Route path="webhooks" element={<LegacyActivity />} />
        <Route path="import-settings" element={<LegacyImportSettings />} />

        <Route
          path="*"
          element={
            <div className="page">
              <Empty
                title="Page not found"
                description="This address does not match a console page."
                action={
                  <Button asChild>
                    <Link to={routes.sources.indexers.torrents.statistics}>
                      <ArrowLeftIcon aria-hidden="true" />
                      Back to Sources
                    </Link>
                  </Button>
                }
              />
            </div>
          }
        />
      </Route>
    </Route>,
  ),
)

ReactDOM.createRoot(document.getElementById('root')!).render(
  <RootBoundary>
    <React.StrictMode>
      <IconContext.Provider value={{ weight: 'regular', size: 18 }}>
        <QueryClientProvider client={queryClient}>
          <NotificationProvider>
            <RouterProvider router={router} />
          </NotificationProvider>
        </QueryClientProvider>
      </IconContext.Provider>
    </React.StrictMode>
  </RootBoundary>,
)
