import { QUERY_KEYS } from '@/lib/query-keys'
import { useQuery } from '@tanstack/react-query'
import { api, LIVE_REFRESH_INTERVAL, COLLECTION_REFRESH_INTERVAL } from '@/lib/api'
import { chartColors } from '@/lib/charts'
import { routes } from '@/app/navigation/routes'
import type { MusicInformationStatus } from '@/features/metadata/lib/types'
import { ProgressMeter, TooltipMetric } from '@/components/charts'
import { ErrorNotice } from '@/components/common'
import { Disclosure } from '@/components/ui/disclosure'
import { StatisticGroup, StatisticItem } from '@/components/statistic'
import { number, percentage, useDate } from '@/lib/format'
import { musicSyncLabel } from '@/features/metadata/lib/information-sync'
import {
  nextUpdateText,
  CatalogActivityBadge,
  CatalogBreakdown,
} from '@/features/statistics/components/catalog-activity'

export function MusicStatisticsPage() {
  const date = useDate()
  const query = useQuery({
    queryKey: QUERY_KEYS.aiosourcesMusic,
    gcTime: 0,
    queryFn: ({ signal }) =>
      api<MusicInformationStatus>('/aiosources/information/music', { signal }),
    refetchInterval: (current) =>
      current.state.data?.maintenance?.status === 'running' || current.state.data?.music?.running
        ? LIVE_REFRESH_INTERVAL()
        : COLLECTION_REFRESH_INTERVAL(),
  })
  const status = query.data
  const music = status?.music
  const resetting =
    status?.maintenance?.status === 'running' &&
    (status.maintenance.scope === 'music' || status.maintenance.scope === 'metadata')
  const automatic = Boolean(status?.musicbrainz_enabled)
  const needsAttention = Boolean(music?.error || music?.needs_export || music?.schema_unsupported)
  const coversMatched = music ? Math.min(music.covers, music.works) : 0
  const scheduleLoading = query.isPending ? 'Loading music schedule' : undefined
  return (
    <div className="page">
      <ErrorNotice error={query.error} retry={() => void query.refetch()} />
      <CatalogBreakdown
        label="Stored MusicBrainz records"
        loading={query.isPending}
        segments={
          music
            ? [
                {
                  id: 'works',
                  label: 'Release groups',
                  value: music.works,
                },
                {
                  id: 'releases',
                  label: 'Releases',
                  value: music.releases,
                },
                {
                  id: 'artists',
                  label: 'Artists',
                  value: music.artists,
                },
                {
                  id: 'labels',
                  label: 'Labels',
                  value: music.labels,
                },
              ]
            : undefined
        }
      >
        <StatisticItem
          label="Cover Art Archive covers"
          value={music?.covers ?? 'Not available'}
          loadingLabel={query.isPending ? 'Loading cover art coverage' : undefined}
          tooltip={
            music && music.works > 0 ? (
              <TooltipMetric
                color={chartColors.accent}
                label="Cover art coverage"
                value={number(music.covers)}
                share={percentage(coversMatched, music.works)}
                detail={`of ${number(music.works)} release groups`}
              />
            ) : undefined
          }
          footer={
            music && music.works > 0 ? (
              <ProgressMeter
                label="Cover art coverage"
                value={coversMatched}
                total={music.works}
                color={chartColors.accent}
                detail={`of ${number(music.works)} release groups`}
              />
            ) : undefined
          }
        />
      </CatalogBreakdown>
      <StatisticGroup
        title="Synchronization & schedule"
        columns="meta"
        action={
          music ? (
            <CatalogActivityBadge
              historyTo={routes.metadata.catalogs.music.history}
              resetting={resetting}
              running={music.running}
              needsAttention={needsAttention}
            />
          ) : undefined
        }
      >
        <StatisticItem
          label="Synchronization"
          value={
            music
              ? resetting
                ? 'Resetting information'
                : musicSyncLabel(music, automatic)
              : 'Not available'
          }
          loadingLabel={scheduleLoading}
          size="sm"
          to={music ? routes.metadata.catalogs.music.settings : undefined}
        />
        <StatisticItem
          label="Update feed"
          value={
            music
              ? music.live_enabled
                ? music.replication_sequence > 0
                  ? `Live Data Feed (#${number(music.replication_sequence)})`
                  : 'Live Data Feed (waiting for dump)'
                : 'Full exports (CC0)'
              : 'Not available'
          }
          loadingLabel={scheduleLoading}
          size="sm"
          to={music ? routes.metadata.catalogs.music.settings : undefined}
        />
        <StatisticItem
          label="Last successful update"
          value={
            music
              ? music.last_sync
                ? date(music.last_sync)
                : 'No completed update'
              : 'Not available'
          }
          loadingLabel={scheduleLoading}
          size="sm"
          to={music ? routes.metadata.catalogs.music.history : undefined}
        />
        <StatisticItem
          label="Changes applied through"
          value={
            music
              ? music.changes_through
                ? date(music.changes_through)
                : 'Not established'
              : 'Not available'
          }
          loadingLabel={scheduleLoading}
          size="sm"
          to={music ? routes.metadata.catalogs.music.history : undefined}
        />
        <StatisticItem
          label="Export date"
          value={
            music
              ? music.snapshot_at
                ? date(music.snapshot_at, 'date')
                : 'Not established'
              : 'Not available'
          }
          loadingLabel={scheduleLoading}
          size="sm"
        />
        <StatisticItem
          label="Next automatic update"
          value={
            music
              ? nextUpdateText(date, {
                  resetting,
                  running: music.running,
                  automatic,
                  nextUpdate: music.next_update,
                })
              : 'Not available'
          }
          loadingLabel={scheduleLoading}
          size="sm"
          to={music ? routes.metadata.catalogs.music.settings : undefined}
        />
      </StatisticGroup>
      {music && (
        <Disclosure title="Import details">
          <dl className="grid gap-4 sm:grid-cols-2">
            <div>
              <dt className="text-sm text-muted-foreground">Export snapshot</dt>
              <dd className="mt-1 font-medium mono">{music.snapshot || 'Not established'}</dd>
            </div>
            <div>
              <dt className="text-sm text-muted-foreground">MusicBrainz schema</dt>
              <dd className="mt-1 font-medium tabular-nums">
                {music.schema_sequence > 0 ? `#${music.schema_sequence}` : 'Not established'}
              </dd>
            </div>
          </dl>
          <dl className="grid gap-4 sm:grid-cols-3">
            <div>
              <dt className="text-sm text-muted-foreground">Rows read from exports</dt>
              <dd className="mt-1 font-medium tabular-nums">{number(music.position)}</dd>
            </div>
            <div>
              <dt className="text-sm text-muted-foreground">Excluded by catalog filters</dt>
              <dd className="mt-1 font-medium tabular-nums">{number(music.filtered)}</dd>
            </div>
            <div>
              <dt className="text-sm text-muted-foreground">Unreadable records</dt>
              <dd className="mt-1 font-medium tabular-nums">{number(music.skipped)}</dd>
            </div>
          </dl>
        </Disclosure>
      )}
    </div>
  )
}
