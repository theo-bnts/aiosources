import { QUERY_KEYS } from '@/lib/query-keys'
import { useQuery } from '@tanstack/react-query'
import { api, LIVE_REFRESH_INTERVAL, COLLECTION_REFRESH_INTERVAL } from '@/lib/api'
import { chartColors } from '@/lib/charts'
import { routes } from '@/app/navigation/routes'
import type { GameInformation } from '@/features/metadata/lib/types'
import { ProgressMeter, TooltipMetric } from '@/components/charts'
import { ErrorNotice } from '@/components/common'
import { StatisticGroup, StatisticItem } from '@/components/statistic'
import { number, percentage, useDate } from '@/lib/format'
import { gameSyncLabel } from '@/features/metadata/lib/information-sync'
import { nextUpdateText, CatalogBreakdown } from '@/features/statistics/components/catalog-activity'

export function GameStatisticsPage() {
  const date = useDate()
  const query = useQuery({
    queryKey: QUERY_KEYS.aiosourcesGames,
    gcTime: 0,
    queryFn: ({ signal }) => api<GameInformation>('/aiosources/information/games', { signal }),
    refetchInterval: (current) =>
      current.state.data?.maintenance?.status === 'running' || current.state.data?.games?.running
        ? LIVE_REFRESH_INTERVAL()
        : COLLECTION_REFRESH_INTERVAL(),
  })
  const status = query.data
  const games = status?.games
  const resetting =
    status?.maintenance?.status === 'running' &&
    (status.maintenance.scope === 'games' || status.maintenance.scope === 'metadata')
  const sync = games ? gameSyncLabel(games, resetting) : 'Not available'
  const scheduleLoading = query.isPending ? 'Loading game schedule' : undefined
  return (
    <div className="page">
      <ErrorNotice error={query.error} retry={() => void query.refetch()} />
      <CatalogBreakdown
        label="Game catalog by type"
        totalLabel="Catalog entries"
        loading={query.isPending}
        segments={
          games
            ? [
                {
                  id: 'main',
                  label: 'Main games',
                  value: games.main_games,
                },
                { id: 'dlc', label: 'DLC', value: games.dlc },
                {
                  id: 'expansion',
                  label: 'Expansions',
                  value: games.expansions,
                },
                {
                  id: 'other',
                  label: 'Other',
                  value: Math.max(0, games.works - games.main_games - games.dlc - games.expansions),
                  color: chartColors.neutral,
                },
              ]
            : undefined
        }
      >
        {games && games.processed > 0 && (
          <StatisticItem
            label="Processed in current update"
            value={games.processed}
            tooltip={
              games.total > 0 ? (
                <TooltipMetric
                  color={chartColors.accent}
                  label="Current update progress"
                  value={`${number(games.processed)} / ${number(games.total)}`}
                  share={percentage(Math.min(games.processed, games.total), games.total)}
                />
              ) : undefined
            }
            footer={
              games.total > 0 ? (
                <ProgressMeter
                  label="Current update progress"
                  value={games.processed}
                  total={games.total}
                  color={chartColors.accent}
                />
              ) : undefined
            }
          />
        )}
      </CatalogBreakdown>
      <StatisticGroup title="Synchronization & schedule" columns="meta">
        <StatisticItem
          label="Synchronization"
          value={sync}
          loadingLabel={scheduleLoading}
          size="sm"
          to={games ? routes.metadata.catalogs.games.settings : undefined}
        />
        <StatisticItem
          label="Last successful update"
          value={
            games
              ? games.last_sync
                ? date(games.last_sync)
                : 'No completed update'
              : 'Not available'
          }
          loadingLabel={scheduleLoading}
          size="sm"
          to={games ? routes.metadata.catalogs.games.history : undefined}
        />
        <StatisticItem
          label="Changes applied through"
          value={
            games
              ? games.changes_through
                ? date(games.changes_through)
                : 'Not established'
              : 'Not available'
          }
          loadingLabel={scheduleLoading}
          size="sm"
          to={games ? routes.metadata.catalogs.games.history : undefined}
        />
        <StatisticItem
          label="Last full reconciliation"
          value={
            games
              ? games.last_reconciliation
                ? date(games.last_reconciliation)
                : 'Not established'
              : 'Not available'
          }
          loadingLabel={scheduleLoading}
          size="sm"
        />
        <StatisticItem
          label="Next automatic update"
          value={
            games
              ? nextUpdateText(date, {
                  resetting,
                  running: games.running,
                  automatic: Boolean(status?.igdb_enabled),
                  nextUpdate: games.next_update,
                })
              : 'Not available'
          }
          loadingLabel={scheduleLoading}
          size="sm"
          to={games ? routes.metadata.catalogs.games.settings : undefined}
        />
      </StatisticGroup>
    </div>
  )
}
