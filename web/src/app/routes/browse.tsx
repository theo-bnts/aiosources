import { Route } from 'react-router-dom'
import { SearchWorkspace } from '@/features/catalog/components/search-workspace'
import { routes } from '@/app/navigation/routes'
import {
  AIOSourcesPage,
  CatalogSearchPage,
  CatalogTitlePage,
  CatalogTorrentsPage,
  CatalogTrendingPage,
} from '@/app/navigation/route-prefetch'

export const browseRoutes = (
  <>
    {/* Browse */}
    <Route path={routes.browse.trending} element={<CatalogTrendingPage />} />
    <Route element={<SearchWorkspace />}>
      <Route path={routes.browse.search} element={<CatalogSearchPage />} />
      <Route path={routes.browse.searchTorrents} element={<CatalogTorrentsPage />} />
      <Route path={routes.browse.searchSettings} element={<AIOSourcesPage section="search" />} />
    </Route>
    <Route path={`${routes.browse.search}/:id`} element={<CatalogTitlePage />} />
  </>
)
