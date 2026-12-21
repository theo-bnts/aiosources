import {
  BellIcon,
  ChartBarIcon,
  ClockCounterClockwiseIcon,
  GearSixIcon,
} from '@phosphor-icons/react'
import { Route } from 'react-router-dom'
import { WorkspaceLayout } from '@/app/navigation/workspace-layout'
import { routes } from '@/app/navigation/routes'
import {
  ActiveAlertsPage,
  AIOSourcesPage,
  NotificationChannelsPage,
  SharedCatalogStatisticsPage,
  SharingPage,
  StremioHistoryPage,
  StremioRequestPage,
  StremioStatisticsPage,
  TorznabPage,
} from '@/app/navigation/route-prefetch'

export const connectionRoutes = (
  <>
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
        element={<AIOSourcesPage key="stremio" section="stremio" />}
      />
      <Route path={routes.connections.stremio.history} element={<StremioHistoryPage />} />
      <Route path={`${routes.connections.stremio.history}/:id`} element={<StremioRequestPage />} />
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
  </>
)
