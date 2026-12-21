import { ChartBarIcon, ClockCounterClockwiseIcon, GearSixIcon } from '@phosphor-icons/react'
import { Route } from 'react-router-dom'
import { WorkspaceLayout } from '@/app/navigation/workspace-layout'
import { routes } from '@/app/navigation/routes'
import {
  AIOSourcesPage,
  AIOStatisticsPage,
  OperationDetailPage,
  OperationHistoryPage,
} from '@/app/navigation/route-prefetch'

export const debridRoutes = (
  <>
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
        element={<AIOSourcesPage key="debrid" section="debrid" />}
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
  </>
)
