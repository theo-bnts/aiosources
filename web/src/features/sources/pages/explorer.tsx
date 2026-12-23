import { QUERY_KEYS } from '@/lib/query-keys'
import { PlugsConnectedIcon } from '@phosphor-icons/react'
import {
  ClearFiltersButton,
  ErrorNotice,
  ListEmpty,
  Loading,
  Pager,
  ResultCount,
} from '@/components/common'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { cn } from '@/lib/utils'
import { api } from '@/lib/api'
import type { Page, Torrent } from '@/lib/types'
import { resetListView } from '@/lib/list-view'
import { useURLPagination } from '@/lib/pagination'
import { useViewSearchParams } from '@/lib/use-view-search-params'
import { routes } from '@/app/navigation/routes'
import { Button } from '@/components/ui/button'
import { TorrentSearchForm } from '@/features/sources/components/torrents/torrent-filters'
import { TorrentTable } from '@/features/sources/components/torrents/torrent-table'
import {
  readTorrentFilters,
  torrentFilterParams,
  type TorrentFilters,
} from '@/features/sources/lib/torrent-filters'
import { decodeSearchJSON } from '@/features/sources/lib/lossless-json'

export function TorrentsPage() {
  const [search, setSearch] = useViewSearchParams()
  const filters = readTorrentFilters(search)
  const filterKey = torrentFilterParams(filters).toString()
  const pagination = useURLPagination()
  const { limit, offset } = pagination
  const query = torrentFilterParams(filters)
  query.set('limit', String(limit))
  query.set('offset', String(offset))
  const torrents = useQuery({
    queryKey: [...QUERY_KEYS.torrents, query.toString()],
    queryFn: ({ signal }) =>
      api<Page<Torrent>>(`/torrents?${query}`, { signal }, decodeSearchJSON<Page<Torrent>>),
    placeholderData: keepPreviousData,
  })
  const hasFilters = Object.entries(filters).some(([key, value]) =>
    key === 'sort' ? value !== 'recent' : Array.isArray(value) ? value.length > 0 : Boolean(value),
  )
  function applyFilters(nextFilters: TorrentFilters) {
    const next = torrentFilterParams(nextFilters)
    // Commit the applied form before accepting a new draft. A delayed navigation
    // must not replace text entered while the previous results are still loading.
    setSearch(next, { flushSync: true })
  }
  return (
    <div className="page">
      <TorrentSearchForm key={filterKey} filters={filters} onApply={applyFilters} />
      <ErrorNotice error={torrents.error} retry={() => void torrents.refetch()} />
      {torrents.isPending ? (
        <Loading label="Searching published occurrences" />
      ) : (
        torrents.data && (
          <div
            className={cn(
              'space-y-7 transition-opacity duration-150',
              torrents.isPlaceholderData && torrents.isFetching && 'opacity-70',
            )}
          >
            <ResultCount total={torrents.data.total} label="torrents" />
            {torrents.data.items?.length ? (
              <TorrentTable items={torrents.data.items} />
            ) : (
              <ListEmpty
                title={offset ? 'No torrents on this page' : 'No torrents in this view'}
                description="Import torrents from a source to search them here. Previews do not add published torrents."
                filtered={hasFilters}
                offset={offset}
                onFirstPage={() => setSearch(resetListView(search))}
                action={
                  hasFilters ? (
                    <ClearFiltersButton onClear={() => applyFilters({})} />
                  ) : (
                    <Button variant="outline" asChild>
                      <Link to={routes.sources.indexers.torrents.settings}>
                        <PlugsConnectedIcon aria-hidden="true" />
                        Choose a source
                      </Link>
                    </Button>
                  )
                }
              />
            )}
            <Pager
              total={torrents.data.total}
              limit={torrents.data.limit}
              offset={torrents.data.offset}
              busy={torrents.isFetching}
              onChange={pagination.setOffset}
            />
          </div>
        )
      )}
    </div>
  )
}
