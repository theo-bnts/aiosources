import { ChartBarIcon, GearSixIcon, GlobeIcon, PathIcon } from '@phosphor-icons/react'
import { Route } from 'react-router-dom'
import { WorkspaceLayout } from '@/app/navigation/workspace-layout'
import { routes } from '@/app/navigation/routes'
import {
  HealthPage,
  IncomingNetworkPage,
  LogsPage,
  NetworkPage,
  NetworkRoutingPage,
  SecurityAntivirusSettingsPage,
  SecurityAntivirusStatisticsPage,
  SecuritySecretsPage,
  SecuritySessionsPage,
  StorageSettingsPage,
  TrustedUsersPage,
} from '@/app/navigation/route-prefetch'
import { SecurityLimitsRoute } from '@/app/routes/legacy-redirects'

export const administrationRoutes = (
  <>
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
  </>
)
