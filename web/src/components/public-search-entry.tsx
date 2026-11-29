import { CloudCheckIcon } from '@phosphor-icons/react'
import { Suspense, useMemo } from 'react'
import { Link, useLocation } from 'react-router-dom'
import { usePublicCredential } from '@/lib/public-credentials'
import { randomID } from '@/lib/random-id'
import { PublicSearchContext } from '@/lib/public-search'
import { visitorRoutes } from '@/lib/routes'
import {
  CatalogSearchPage,
  CatalogTitlePage,
  CatalogTorrentsPage,
  CatalogTrendingPage,
} from '@/lib/route-prefetch'
import { Button } from './ui/button'
import { Loading } from './common'
import { SearchWorkspace } from './search-workspace'
import type { PublicInfo } from './public-connection-fields'

export function PublicSearchEntry({ info }: { info: PublicInfo }) {
  const saved = usePublicCredential(info.credential_scope)
  const location = useLocation()
  const configuration =
    saved && (saved.services.length || info.use_instance_debrid) ? saved.credential : ''
  const canSearch = Boolean(configuration || info.use_instance_debrid)
  const sourceScope = (info.sources ?? []).map((s) => s.id).join(',')
  const scope = useMemo(
    () => randomID(),
    [
      configuration,
      info.credential_scope,
      info.use_instance_debrid,
      info.use_instance_announces,
      sourceScope,
    ],
  )
  const r = visitorRoutes(info.trusted ? '/trusted' : '/public')
  const id = new RegExp(`^${r.search}/([0-9]+)$`).exec(location.pathname)?.[1]
  const isTrending = location.pathname === r.trending
  const credential = saved?.credential ?? ''
  const contextValue = useMemo(
    () => ({
      trusted: info.trusted,
      configuration,
      credential,
      scope,
      info,
    }),
    [info, configuration, credential, scope],
  )
  if (!canSearch)
    return (
      <div className="page">
        <section className="section-card">
          <h2 className="section-title">Connect your debrid services</h2>
          <p className="text-sm text-muted-foreground">
            Add at least one debrid API key in Debrid to{' '}
            {isTrending ? 'browse trending titles' : 'search the catalog'} and download releases.
            Your keys stay encrypted on this browser and are shared across tabs.
          </p>
          <div>
            <Button asChild>
              <Link to={r.debrid}>
                <CloudCheckIcon aria-hidden="true" />
                Configure Debrid
              </Link>
            </Button>
          </div>
        </section>
      </div>
    )
  return (
    <PublicSearchContext value={contextValue}>
      {isTrending || id ? (
        <div className="page">
          <Suspense
            fallback={<Loading label={isTrending ? 'Loading Trending' : 'Loading Search'} />}
          >
            {isTrending ? <CatalogTrendingPage /> : <CatalogTitlePage publicID={id} />}
          </Suspense>
        </div>
      ) : (
        <SearchWorkspace>
          {location.pathname === r.searchTorrents ? <CatalogTorrentsPage /> : <CatalogSearchPage />}
        </SearchWorkspace>
      )}
    </PublicSearchContext>
  )
}
