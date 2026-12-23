import { ShieldCheckIcon } from '@phosphor-icons/react'
import { Suspense, useState, type ReactNode } from 'react'
import { Navigate, useLocation } from 'react-router-dom'
import { ActiveAlertsPage } from '@/app/navigation/route-prefetch'
import { resolveVisitorSection } from '@/features/connections/lib/public-types'
import { useVisitorConfig } from '@/features/connections/components/public-connection-fields'
import { PublicDebridEntry } from '@/features/access/components/public-debrid-entry'
import { PublicSharedCatalogEntry } from '@/features/access/components/public-shared-catalog-entry'
import { PublicStremioEntry } from '@/features/access/components/public-stremio-entry'
import { PublicTorznabEntry } from '@/features/access/components/public-torznab-entry'
import { PublicSearchEntry } from '@/features/access/components/public-search-entry'
import type { TorznabOptions } from '@/features/connections/components/torznab-filters'
import type { InstallationOptions } from '@/lib/language-preferences'
import { Login } from '@/features/access/components/login'
import { Empty, ErrorNotice, Loading } from '@/components/common'

export function VisitorEntry({
  trusted,
  layout = (content) => content,
  loginFallback = <Login />,
}: {
  trusted: boolean
  layout?: (children: ReactNode) => ReactNode
  loginFallback?: ReactNode
}) {
  const location = useLocation()
  const info = useVisitorConfig(trusted)
  // The filters of a link not created yet survive a detour through Debrid.
  const [torznabOptions, setTorznabOptions] = useState<TorznabOptions>({})
  const [stremioOptions, setStremioOptions] = useState<InstallationOptions>({})
  if (info.isPending)
    return (
      <main className="mx-auto max-w-lg px-6 py-24">
        <Loading label={trusted ? 'Loading your access' : 'Checking public access'} />
      </main>
    )
  if (!info.data && (trusted || info.error))
    return (
      <main className="mx-auto max-w-lg px-6 py-24">
        <ErrorNotice error={info.error} retry={() => void info.refetch()} scope="blocking" />
      </main>
    )
  if (!trusted && !info.data?.enabled) return loginFallback
  const access = info.data!
  const { section, available, validPath, fallbackTarget, canonicalPath } = resolveVisitorSection(
    access,
    location.pathname,
    trusted ? '/trusted' : '/public',
  )
  if (!fallbackTarget) {
    if (!trusted) return loginFallback
    return layout(
      <div className="page">
        <Empty
          icon={ShieldCheckIcon}
          title="No features enabled"
          description="Ask the administrator to enable the features you need for this account."
        />
      </div>,
    )
  }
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
    return layout(
      <PublicSharedCatalogEntry key={access.catalog_revision} trusted={trusted} info={access} />,
    )
  if (section === 'alerts' && trusted)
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
      <PublicTorznabEntry info={access} options={torznabOptions} setOptions={setTorznabOptions} />
    ) : (
      <PublicStremioEntry info={access} options={stremioOptions} setOptions={setStremioOptions} />
    ),
  )
}
