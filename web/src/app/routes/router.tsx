import { ArrowLeftIcon } from '@phosphor-icons/react'
import { OccurrenceNavigationProvider } from '@/app/navigation/occurrence-navigation'
import { OccurrenceDialogHost } from '@/app/shell/occurrence-dialog-host'
import {
  createBrowserRouter,
  createRoutesFromElements,
  Route,
  Link,
  Outlet,
  useRouteError,
} from 'react-router-dom'
import { UnsavedChangesProvider } from '@/app/unsaved-changes-provider'
import { SessionGate } from '@/app/session-gate'
import { AppShell } from '@/app/shell/app-shell'
import { Empty, ErrorNotice } from '@/components/common'
import { Button } from '@/components/ui/button'
import { routes } from '@/app/navigation/routes'
import { PreserveRedirect } from '@/app/routes/legacy-redirects'

import { sourceRoutes } from './sources'
import { metadataRoutes } from './metadata'
import { debridRoutes } from './debrid'
import { browseRoutes } from './browse'
import { connectionRoutes } from './connections'
import { administrationRoutes } from './administration'
import { redirectRoutes } from './redirects'

function RouteErrorFallback() {
  const routeError = useRouteError()
  return (
    <div className="page">
      <Empty
        title="Unable to open this page"
        description="Reload the page to try again."
        action={
          <div className="space-y-4">
            {routeError instanceof Error && <ErrorNotice error={routeError} scope="blocking" />}
            <Button variant="outline" onClick={() => window.location.reload()}>
              Reload page
            </Button>
          </div>
        }
      />
    </div>
  )
}

export function createAppRouter() {
  return createBrowserRouter(
    createRoutesFromElements(
      <Route
        element={
          <UnsavedChangesProvider>
            <SessionGate>
              <Outlet />
            </SessionGate>
          </UnsavedChangesProvider>
        }
        errorElement={<RouteErrorFallback />}
      >
        <Route
          element={
            <OccurrenceNavigationProvider>
              <AppShell />
              <OccurrenceDialogHost />
            </OccurrenceNavigationProvider>
          }
        >
          {/* A page that fails to open leaves the menu usable. */}
          <Route errorElement={<RouteErrorFallback />}>
            <Route
              index
              element={<PreserveRedirect to={routes.sources.indexers.torrents.statistics} />}
            />

            {sourceRoutes}
            {metadataRoutes}
            {debridRoutes}
            {browseRoutes}
            {connectionRoutes}
            {administrationRoutes}
            {redirectRoutes}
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
        </Route>
      </Route>,
    ),
  )
}
