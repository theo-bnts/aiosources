import { QUERY_KEYS } from '@/lib/query-keys'
import { useQuery } from '@tanstack/react-query'
import { api, LIVE_REFRESH_INTERVAL, COLLECTION_REFRESH_INTERVAL } from '@/lib/api'
import { routes } from '@/app/navigation/routes'
import type { BookInformation } from '@/features/metadata/lib/types'
import { ErrorNotice } from '@/components/common'
import { Disclosure } from '@/components/ui/disclosure'
import { StatisticGroup, StatisticItem } from '@/components/statistic'
import { number, useDate } from '@/lib/format'
import { bookSyncLabel } from '@/features/metadata/lib/information-sync'
import {
  nextUpdateText,
  CatalogActivityBadge,
  CatalogBreakdown,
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
  const scheduleLoading = query.isPending ? 'Loading book schedule' : undefined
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
      <StatisticGroup
        title="Synchronization & schedule"
        columns="meta"
        action={
          books ? (
            <CatalogActivityBadge
              historyTo={`${path}/history`}
              resetting={resetting}
              running={running}
              needsAttention={needsAttention}
            />
          ) : undefined
        }
      >
        <StatisticItem
          label="Synchronization"
          value={
            books
              ? resetting
                ? 'Resetting information'
                : bookSyncLabel(books, automatic)
              : 'Not available'
          }
          loadingLabel={scheduleLoading}
          size="sm"
          to={books ? `${path}/settings` : undefined}
        />
        <StatisticItem
          label="Last successful update"
          value={
            books
              ? books.last_sync
                ? date(books.last_sync)
                : 'No completed update'
              : 'Not available'
          }
          loadingLabel={scheduleLoading}
          size="sm"
          to={books ? `${path}/history` : undefined}
        />
        <StatisticItem
          label="Changes applied through"
          value={
            books
              ? books.changes_through
                ? date(books.changes_through)
                : 'Not established'
              : 'Not available'
          }
          loadingLabel={scheduleLoading}
          size="sm"
          to={books ? `${path}/history` : undefined}
        />
        <StatisticItem
          label="Export date"
          value={
            books
              ? books.snapshot_at
                ? date(books.snapshot_at, 'date')
                : 'Not established'
              : 'Not available'
          }
          loadingLabel={scheduleLoading}
          size="sm"
        />
        <StatisticItem
          label="Next automatic update"
          value={
            books
              ? nextUpdateText(date, {
                  resetting,
                  running,
                  automatic,
                  nextUpdate: books.next_update,
                })
              : 'Not available'
          }
          loadingLabel={scheduleLoading}
          size="sm"
          to={books ? `${path}/settings` : undefined}
        />
      </StatisticGroup>
      {books && books.position > 0 && (
        <Disclosure title="Import details">
          <dl className="grid gap-4 sm:grid-cols-3">
            <div>
              <dt className="text-sm text-muted-foreground">Records read from exports</dt>
              <dd className="mt-1 font-medium tabular-nums">{number(books.position)}</dd>
            </div>
            <div>
              <dt className="text-sm text-muted-foreground">Excluded by catalog filters</dt>
              <dd className="mt-1 font-medium tabular-nums">{number(books.filtered ?? 0)}</dd>
            </div>
            <div>
              <dt className="text-sm text-muted-foreground">Unreadable records</dt>
              <dd className="mt-1 font-medium tabular-nums">{number(books.skipped)}</dd>
            </div>
          </dl>
        </Disclosure>
      )}
    </div>
  )
}
