import {
  ChartBarIcon,
  ClockCounterClockwiseIcon,
  GearSixIcon,
  ListMagnifyingGlassIcon,
} from '@phosphor-icons/react'
import { Route } from 'react-router-dom'
import { WorkspaceLayout } from '@/app/navigation/workspace-layout'
import { routes } from '@/app/navigation/routes'
import { filesExplorerPath, filesPath } from '@/app/navigation/source-navigation'
import {
  FilesStatisticsPage,
  ProviderEditor,
  ProvidersPage,
  RawDetailPage,
  RawPageView,
  RemotesPage,
  RemoteStatisticsPage,
  RunDetailPage,
  RunsPage,
  SourceStatisticsPage,
  TorrentsPage,
} from '@/app/navigation/route-prefetch'

export const sourceRoutes = (
  <>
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
      <Route path={`${routes.sources.indexers.torrents.history}/:id`} element={<RunDetailPage />} />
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
      <Route path={routes.sources.remoteCatalogs.statistics} element={<RemoteStatisticsPage />} />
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
  </>
)
