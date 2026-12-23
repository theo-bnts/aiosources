import { QUERY_KEYS } from '@/lib/query-keys'
import { useQuery } from '@tanstack/react-query'
import { api, LIVE_REFRESH_INTERVAL, COLLECTION_REFRESH_INTERVAL } from '@/lib/api'
import { chartColors } from '@/lib/charts'
import { routes } from '@/app/navigation/routes'
import type { GameInformation } from '@/features/metadata/lib/types'
import { ProgressMeter, TooltipMetric } from '@/components/charts'
import { ErrorNotice } from '@/components/common'
import { StatisticItem } from '@/components/statistic'
import { number, percentage, useDate } from '@/lib/format'
import { gameSyncLabel } from '@/features/metadata/lib/information-sync'
import {
  CatalogBreakdown,
  CatalogSchedule,
} from '@/features/statistics/components/catalog-activity'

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
  const automatic = Boolean(status?.igdb_enabled)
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
      <CatalogSchedule
        name="game"
        paths={routes.metadata.catalogs.games}
        loading={query.isPending}
        resetting={resetting}
        status={
          games && {
            label: gameSyncLabel(games, automatic),
            running: games.running,
            automatic,
            needsAttention: Boolean(games.error),
            lastSync: games.last_sync,
            changesThrough: games.changes_through,
            nextUpdate: games.next_update,
          }
        }
        details={[
          {
            label: 'Last full reconciliation',
            value: games?.last_reconciliation ? date(games.last_reconciliation) : undefined,
          },
        ]}
      />
    </div>
  )
}
