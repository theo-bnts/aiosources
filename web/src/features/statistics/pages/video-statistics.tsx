import { QUERY_KEYS } from '@/lib/query-keys'
import { useQuery } from '@tanstack/react-query'
import { api, LIVE_REFRESH_INTERVAL, COLLECTION_REFRESH_INTERVAL } from '@/lib/api'
import { routes } from '@/app/navigation/routes'
import type { VideoSchedule } from '@/features/metadata/lib/types'
import { ErrorNotice } from '@/components/common'
import { StatisticGroup, StatisticItem } from '@/components/statistic'
import { useDate } from '@/lib/format'
import { metadataSyncLabel } from '@/features/metadata/lib/information-sync'
import {
  nextUpdateText,
  CatalogActivityBadge,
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
  const scheduleLoading = query.isPending ? 'Loading video schedule' : undefined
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
      <StatisticGroup
        title="Synchronization & schedule"
        columns="meta"
        action={
          status ? (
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
            status
              ? resetting
                ? 'Resetting information'
                : metadataSyncLabel(status.status, running, automatic, status.recovery_required)
              : 'Not available'
          }
          loadingLabel={scheduleLoading}
          size="sm"
          to={status ? `${path}/settings` : undefined}
        />
        <StatisticItem
          label="Last successful update"
          value={
            status
              ? status.status.last_sync
                ? date(status.status.last_sync)
                : 'No completed update'
              : 'Not available'
          }
          loadingLabel={scheduleLoading}
          size="sm"
          to={status ? `${path}/history` : undefined}
        />
        <StatisticItem
          label="Changes applied through"
          value={
            status
              ? status.status.applied_through
                ? date(status.status.applied_through)
                : 'Not established'
              : 'Not available'
          }
          loadingLabel={scheduleLoading}
          size="sm"
          to={status ? `${path}/history` : undefined}
        />
        <StatisticItem
          label="Export date"
          value={
            status
              ? status.status.inventory_date
                ? date(status.status.inventory_date, 'date')
                : 'Not established'
              : 'Not available'
          }
          loadingLabel={scheduleLoading}
          size="sm"
        />
        <StatisticItem
          label="Next automatic update"
          value={
            status
              ? nextUpdateText(date, {
                  resetting,
                  running,
                  automatic,
                  nextUpdate: status.next_update,
                })
              : 'Not available'
          }
          loadingLabel={scheduleLoading}
          size="sm"
          to={status ? `${path}/settings` : undefined}
        />
      </StatisticGroup>
    </div>
  )
}
