import { Tooltip } from 'radix-ui'
import { IconContext } from '@phosphor-icons/react'
import React from 'react'
import ReactDOM from 'react-dom/client'
import { QueryClientProvider } from '@tanstack/react-query'
import { RouterProvider } from 'react-router/dom'
import { queryClient } from '@/lib/api'
import { QUERY_KEYS } from '@/lib/query-keys'
import { fetchSession } from '@/app/session-gate'
import { RootBoundary } from '@/app/shell/root-boundary'
import { NotificationProvider } from '@/components/notifications'
import { FileScanProvider } from '@/components/file-scan-provider'
import { prefetchRoute } from '@/app/navigation/route-prefetch'

import { createAppRouter } from '@/app/routes/router'
import './index.css'

prefetchRoute(window.location.pathname)
void queryClient.prefetchQuery({
  queryKey: QUERY_KEYS.session,
  queryFn: fetchSession,
  staleTime: 60_000,
})

const router = createAppRouter()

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
