import { QUERY_KEYS } from '@/lib/query-keys'
import { useQuery } from '@tanstack/react-query'
import { api, LIVE_REFRESH_INTERVAL, COLLECTION_REFRESH_INTERVAL } from '@/lib/api'
import { routes } from '@/app/navigation/routes'
import type { VideoSchedule } from '@/features/metadata/lib/types'
import { ErrorNotice } from '@/components/common'
import { StatisticItem } from '@/components/statistic'
import { useDate } from '@/lib/format'
import { metadataSyncLabel } from '@/features/metadata/lib/information-sync'
import {
  CatalogSchedule,
  CatalogBreakdown,
} from '@/features/statistics/components/catalog-activity'

export function VideoStatisticsPage() {
  const date = useDate()
  const query = useQuery({
    queryKey: QUERY_KEYS.aiosourcesSchedule,
    gcTime: 0,
    queryFn: ({ signal }) => api<VideoSchedule>('/aiosources/information/schedule', { signal }),
    // A reset or active sync can finish between ordinary statistics refreshes. Follow it
    // at the control cadence, then return to the normal statistics interval.
    refetchInterval: (query) =>
      query.state.data?.maintenance?.status === 'running' || query.state.data?.syncing
        ? LIVE_REFRESH_INTERVAL()
        : COLLECTION_REFRESH_INTERVAL(),
  })
  const status = query.data
  const path = routes.metadata.catalogs.videos.base
  const running = Boolean(status?.syncing)
  const resetting =
    status?.maintenance?.status === 'running' &&
    (status.maintenance.scope === 'videos' || status.maintenance.scope === 'metadata')
  const automatic = Boolean(status?.auto_sync)
  const needsAttention = Boolean(
    status?.status.sync_error || status?.recovery_required || status?.status.recovery_started_at,
  )
  const counts = useQuery({
    queryKey: QUERY_KEYS.aiosourcesVideos,
    queryFn: ({ signal }) =>
      api<{ movies: number; series: number }>('/aiosources/information/videos', { signal }),
    gcTime: 0,
    refetchInterval: running || resetting ? LIVE_REFRESH_INTERVAL() : COLLECTION_REFRESH_INTERVAL(),
  })
  return (
    <div className="page">
      <ErrorNotice error={counts.error} retry={() => void counts.refetch()} />
      <ErrorNotice error={query.error} retry={() => void query.refetch()} />
      <CatalogBreakdown
        label="Video catalog by type"
        totalLabel="Catalog entries"
        loading={counts.isPending}
        segments={
          counts.data
            ? [
                { id: 'movie', label: 'Movies', value: counts.data.movies },
                { id: 'tv', label: 'Series', value: counts.data.series },
              ]
            : undefined
        }
      >
        <StatisticItem
          label="Information pending"
          value={status?.status.pending ?? 'Not available'}
          loadingLabel={query.isPending ? 'Loading pending information' : undefined}
          to={status ? `${path}/history` : undefined}
        />
      </CatalogBreakdown>
      <CatalogSchedule
        name="video"
        paths={routes.metadata.catalogs.videos}
        loading={query.isPending}
        resetting={resetting}
        status={
          status && {
            label: metadataSyncLabel(status.status, running, automatic, status.recovery_required),
            running,
            automatic,
            needsAttention,
            lastSync: status.status.last_sync,
            changesThrough: status.status.applied_through,
            nextUpdate: status.next_update,
          }
        }
        details={[
          {
            label: 'Export date',
            value: status?.status.inventory_date
              ? date(status.status.inventory_date, 'date')
              : undefined,
          },
        ]}
      />
    </div>
  )
}
