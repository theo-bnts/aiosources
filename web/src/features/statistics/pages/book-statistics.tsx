import { QUERY_KEYS } from '@/lib/query-keys'
import { useQuery } from '@tanstack/react-query'
import { api, LIVE_REFRESH_INTERVAL, COLLECTION_REFRESH_INTERVAL } from '@/lib/api'
import { routes } from '@/app/navigation/routes'
import type { BookInformation } from '@/features/metadata/lib/types'
import { ErrorNotice } from '@/components/common'
import { Disclosure } from '@/components/ui/disclosure'
import { StatisticItem } from '@/components/statistic'
import { useDate } from '@/lib/format'
import { bookSyncLabel } from '@/features/metadata/lib/information-sync'
import {
  CatalogBreakdown,
  CatalogImportCounts,
  CatalogSchedule,
} from '@/features/statistics/components/catalog-activity'

export function BookStatisticsPage() {
  const date = useDate()
  const query = useQuery({
    queryKey: QUERY_KEYS.aiosourcesBooks,
    gcTime: 0,
    queryFn: ({ signal }) => api<BookInformation>('/aiosources/information/books', { signal }),
    refetchInterval: (current) =>
      current.state.data?.maintenance?.status === 'running' || current.state.data?.books?.running
        ? LIVE_REFRESH_INTERVAL()
        : COLLECTION_REFRESH_INTERVAL(),
  })
  const status = query.data
  const books = status?.books
  const path = routes.metadata.catalogs.books.base
  const running = Boolean(books?.running)
  const resetting =
    status?.maintenance?.status === 'running' &&
    (status.maintenance.scope === 'books' || status.maintenance.scope === 'metadata')
  const automatic = Boolean(status?.openlibrary_enabled)
  const needsAttention = Boolean(books?.error || books?.needs_export)
  return (
    <div className="page">
      <ErrorNotice error={query.error} retry={() => void query.refetch()} />
      <CatalogBreakdown
        label="Stored Open Library records"
        loading={query.isPending}
        segments={
          books
            ? [
                {
                  id: 'works',
                  label: 'Catalog entries',
                  value: books.works,
                },
                {
                  id: 'editions',
                  label: 'Editions',
                  value: books.editions,
                },
                {
                  id: 'authors',
                  label: 'Authors',
                  value: books.authors,
                },
              ]
            : undefined
        }
      >
        <StatisticItem
          label="Information pending"
          value={books?.pending ?? 'Not available'}
          loadingLabel={query.isPending ? 'Loading pending information' : undefined}
          to={books ? `${path}/history` : undefined}
        />
      </CatalogBreakdown>
      <CatalogSchedule
        name="book"
        paths={routes.metadata.catalogs.books}
        loading={query.isPending}
        resetting={resetting}
        status={
          books && {
            label: bookSyncLabel(books, automatic),
            running,
            automatic,
            needsAttention,
            lastSync: books.last_sync,
            changesThrough: books.changes_through,
            nextUpdate: books.next_update,
          }
        }
        details={[
          {
            label: 'Export date',
            value: books?.snapshot_at ? date(books.snapshot_at, 'date') : undefined,
          },
        ]}
      />
      {books && (
        <Disclosure title="Import details">
          <CatalogImportCounts
            read={books.position}
            filtered={books.filtered ?? 0}
            unreadable={books.skipped}
          />
        </Disclosure>
      )}
    </div>
  )
}
