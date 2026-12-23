import { QUERY_KEYS } from '@/lib/query-keys'
import { Suspense, type ReactNode } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useLocation, Navigate } from 'react-router-dom'
import { routes } from '@/app/navigation/routes'
import { api, queryClient, setCSRF, AUTO_REFRESH_INTERVAL } from '@/lib/api'
import type { Session } from '@/lib/types'
import { ErrorNotice, Loading } from '@/components/common'
import { Login } from '@/features/access/components/login'
import { useSessionExpired } from '@/lib/session-events'
import { PublicEntry, TrustedEntry } from '@/app/navigation/route-prefetch'
import { AppShell } from './shell/app-shell'

export async function fetchSession({ signal }: { signal?: AbortSignal } = {}) {
  const value = await api<Session>('/session', { signal })
  setCSRF(value.csrf_token)
  return value
}

export function SessionGate({ children }: { children: ReactNode }) {
  const location = useLocation()
  const session = useQuery({
    queryKey: QUERY_KEYS.session,
    queryFn: fetchSession,
    staleTime: 60_000,
    refetchInterval: AUTO_REFRESH_INTERVAL,
    retry: false,
  })
  useSessionExpired(() => {
    setCSRF()
    queryClient.setQueryData<Session>(QUERY_KEYS.session, { authenticated: false })
    queryClient.removeQueries({ predicate: (query) => query.queryKey[0] !== QUERY_KEYS.session[0] })
    queryClient.getMutationCache().clear()
    void queryClient.cancelQueries()
  })
  if (session.isPending)
    return (
      <div className="mx-auto max-w-lg px-6 py-24">
        <Loading label="Checking session" />
      </div>
    )
  if (!session.data)
    return (
      <div className="mx-auto max-w-lg space-y-6 px-6 py-24">
        <h1 className="page-title">Connect to the server</h1>
        <ErrorNotice error={session.error} retry={() => void session.refetch()} scope="blocking" />
      </div>
    )
  const visitorFallback = (
    <div className="mx-auto max-w-lg px-6 py-24">
      <Loading label="Loading page" />
    </div>
  )
  const loginView = (
    <AppShell loginMode>
      <Login />
    </AppShell>
  )
  if (location.pathname === '/user-login') return <Navigate to={routes.login} replace />
  if (session.data.role === 'trusted' && location.pathname === routes.login) return loginView
  if (session.data.role === 'trusted' && location.pathname !== routes.login)
    return (
      <Suspense fallback={visitorFallback}>
        <TrustedEntry
          layout={(content) => (
            <AppShell publicMode trustedMode>
              {content}
            </AppShell>
          )}
        />
      </Suspense>
    )
  if (location.pathname === '/trusted' || location.pathname.startsWith('/trusted/')) {
    if (!session.data.authenticated) return loginView
    return <Navigate to={routes.administration.users} replace />
  }
  if (location.pathname === '/public' || location.pathname.startsWith('/public/'))
    return (
      <Suspense fallback={visitorFallback}>
        <PublicEntry
          layout={(content) => (
            <AppShell publicMode authenticated={session.data.authenticated}>
              {content}
            </AppShell>
          )}
          loginFallback={loginView}
        />
      </Suspense>
    )
  // Any other address belongs to the administrator: sign in without losing it.
  if (!session.data.authenticated)
    return location.pathname === '/' ? (
      <Suspense fallback={visitorFallback}>
        <PublicEntry
          layout={(content) => <AppShell publicMode>{content}</AppShell>}
          loginFallback={loginView}
        />
      </Suspense>
    ) : (
      loginView
    )
  if (location.pathname === routes.login)
    return <Navigate to={routes.sources.indexers.torrents.statistics} replace />
  return (
    <>
      <ErrorNotice error={session.error} retry={() => void session.refetch()} />
      {children}
    </>
  )
}
