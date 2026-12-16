import { Tooltip } from 'radix-ui'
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
} from 'react-router-dom'
import { UnsavedChangesProvider } from '@/components/unsaved-changes-provider'

import { queryClient } from '@/lib/api'
import { QUERY_KEYS } from '@/lib/query-keys'
import { AppShell, fetchSession, RootBoundary, SessionGate } from '@/app'
import { Empty } from '@/components/common'
import { IdentificationMatchesLayout } from '@/components/identification-matches'
import { SearchWorkspace } from '@/components/search-workspace'
import { WorkspaceLayout } from '@/components/workspace-layout'
import { Button } from '@/components/ui/button'
import { NotificationProvider } from '@/components/notifications'
import { FileScanProvider } from '@/components/file-scan-provider'
import { routes } from '@/lib/routes'
import { filesExplorerPath, filesPath } from '@/lib/source-navigation'
import {
  identificationCorrespondencesPath,
  identificationResultsPath,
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
  RawDetailPage,
  RawPageView,
  ReleaseCorrespondences,
  RemotesPage,
  RemoteStatisticsPage,
  RunDetailPage,
  RunsPage,
  SecurityAntivirusSettingsPage,
  SecurityAntivirusStatisticsPage,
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
void queryClient.prefetchQuery({
  queryKey: QUERY_KEYS.session,
  queryFn: fetchSession,
  staleTime: 60_000,
})

import {
  IdentificationStatisticsRoute,
  LegacyActivity,
  LegacyIdentificationRoot,
  LegacyImportSettings,
  LegacyMetadata,
  LegacyParamRedirect,
  LegacyPublicLimits,
  LegacyRawHistory,
  LegacySecurityLimits,
  LegacySecuritySettings,
  PreserveRedirect,
  SecurityLimitsRoute,
  paramRedirects,
  staticRedirects,
} from '@/routes/legacy-redirects'

const router = createBrowserRouter(
  createRoutesFromElements(
    <Route
      element={
        <UnsavedChangesProvider>
          <SessionGate>
            <Outlet />
          </SessionGate>
        </UnsavedChangesProvider>
      }
      errorElement={
        <div className="page">
          <Empty
            title="Unable to open this page"
            description="Reload the page to try again."
            action={
              <Button variant="outline" onClick={() => window.location.reload()}>
                Reload page
              </Button>
            }
          />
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
          <Route path={routes.browse.searchSettings} element={<AIOSourcePage section="search" />} />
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
        <Route
          element={
            <WorkspaceLayout
              title="Antivirus"
              tabs={[
                {
                  path: routes.administration.security.antivirus.statistics,
                  label: 'Statistics',
                  icon: ChartBarIcon,
                },
                {
                  path: routes.administration.security.antivirus.settings,
                  label: 'Settings',
                  icon: GearSixIcon,
                },
              ]}
            />
          }
        >
          <Route
            path={routes.administration.security.antivirus.statistics}
            element={<SecurityAntivirusStatisticsPage />}
          />
          <Route
            path={routes.administration.security.antivirus.settings}
            element={<SecurityAntivirusSettingsPage />}
          />
        </Route>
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
        <Route path={routes.administration.users} element={<TrustedUsersPage />} />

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
        <Tooltip.Provider delayDuration={60} skipDelayDuration={120}>
          <QueryClientProvider client={queryClient}>
            <NotificationProvider>
              <FileScanProvider>
                <RouterProvider router={router} />
              </FileScanProvider>
            </NotificationProvider>
          </QueryClientProvider>
        </Tooltip.Provider>
      </IconContext.Provider>
    </React.StrictMode>
  </RootBoundary>,
)
