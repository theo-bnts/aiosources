import { ShieldCheckIcon } from '@phosphor-icons/react'
import { Suspense, type ReactNode } from 'react'
import { Navigate, useLocation } from 'react-router-dom'
import { ActiveAlertsPage } from '@/lib/route-prefetch'
import { resolveVisitorSection, useVisitorConfig } from './public-connection-fields'
import { PublicDebridEntry } from './public-debrid-entry'
import { PublicSharedCatalogEntry } from './public-shared-catalog-entry'
import { PublicStremioEntry } from './public-entry'
import { PublicTorznabEntry } from './public-torznab-entry'
import { PublicSearchEntry } from './public-search-entry'
import { Empty, ErrorNotice, Loading } from './common'
export function TrustedEntry({ layout }: { layout: (children: ReactNode) => ReactNode }) {
  const location = useLocation()
  const info = useVisitorConfig(true)
  if (info.isPending)
    return (
      <main className="mx-auto max-w-sm px-6 py-24">
        <Loading label="Loading your access" />
      </main>
    )
  if (!info.data)
    return (
      <main className="mx-auto max-w-md px-6 py-24">
        <ErrorNotice error={info.error} retry={() => void info.refetch()} />
      </main>
    )
  const access = info.data
  const { section, available, validPath, fallbackTarget, canonicalPath } = resolveVisitorSection(
    access,
    location.pathname,
    '/trusted',
  )
  if (!fallbackTarget)
    return layout(
      <div className="page">
        <Empty
          icon={ShieldCheckIcon}
          title="No features enabled"
          description="Ask the administrator to enable the features you need for this account."
        />
      </div>,
    )
  if (!validPath || !available) return <Navigate to={fallbackTarget} replace />
  if (canonicalPath && canonicalPath !== location.pathname)
    return (
      <Navigate
        to={`${canonicalPath}${location.search}${location.hash}`}
        state={location.state}
        replace
      />
    )
  if (section === 'debrid') return layout(<PublicDebridEntry info={access} />)
  if (section === 'search' || section === 'trending')
    return layout(<PublicSearchEntry info={access} />)
  if (section === 'catalog')
    return layout(<PublicSharedCatalogEntry key={access.catalog_revision} trusted info={access} />)
  if (section === 'alerts')
    return layout(
      <Suspense
        fallback={
          <div className="page">
            <Loading label="Loading alerts" />
          </div>
        }
      >
        <ActiveAlertsPage trusted trustedInfo={access} />
      </Suspense>,
    )
  return layout(
    section === 'torznab' ? (
      <PublicTorznabEntry info={access} />
    ) : (
      <PublicStremioEntry info={access} />
    ),
  )
}
