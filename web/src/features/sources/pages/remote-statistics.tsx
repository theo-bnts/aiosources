import { CloudArrowDownIcon, GearSixIcon, MagnifyingGlassIcon } from '@phosphor-icons/react'
import { ProgressMeter, SegmentedBar, TooltipMetric } from '@/components/charts'
import { StatisticGroup, StatisticItem } from '@/components/statistic'
import { chartColors } from '@/lib/charts'
import { useState } from 'react'
import { Link } from 'react-router-dom'

import { number, percentage, useDate } from '@/lib/format'
import { routes } from '@/app/navigation/routes'
import { ListFilters } from '@/components/list-filters'
import {
  IdentificationLegend,
  SourceTorrentStats,
  useFileStatistics,
  useSourceBreakdown,
  useSourceTorrentStats,
} from '@/features/sources/components/source-torrent-stats'
import { Button } from '@/components/ui/button'
import { Empty, ErrorNotice, ResultCount } from '@/components/common'

import { sourceStates } from '@/features/sources/lib/provider-state'
import { useRemoteList } from '@/features/sources/lib/use-remote-list'

export function RemoteStatisticsPage() {
  const [activeCardStatus, setActiveCardStatus] = useState<string | null>(null)
  const { remotes, filters, items, visible, filtered } = useRemoteList()
  const date = useDate()
  const counts = useSourceTorrentStats(true)
  const files = useFileStatistics(true)
  const { totals, segments, filesPath, colorById } = useSourceBreakdown(
    items,
    counts,
    'remote',
    files,
  )
  const enabledCount = items.filter((item) => item.enabled).length
  const syncedCount = items.filter((item) => item.has_checkpoint).length
  const hasImportedCounts = Boolean(remotes.data && (counts.data || files.data || !items.length))
  const hasAwaitingCounts = Boolean(remotes.data && (counts.data || !items.length))
  const loadingImported =
    !remotes.isError &&
    !hasImportedCounts &&
    (remotes.isPending || (items.length > 0 && (files.isPending || counts.isPending)))
      ? 'Loading counts…'
      : undefined
  const loadingAwaiting =
    !remotes.isError &&
    !hasAwaitingCounts &&
    !counts.isError &&
    (remotes.isPending || (items.length > 0 && counts.isPending))
      ? 'Loading counts…'
      : undefined
  const loadingRemotes = remotes.isPending ? 'Loading remote catalogs' : undefined
  return (
    <div className="page">
      <ErrorNotice error={remotes.error} retry={() => void remotes.refetch()} />
      <ErrorNotice
        error={counts.error ?? (!counts.data ? files.error : null)}
        retry={() => {
          if (counts.isError) void counts.refetch()
          if (files.isError) void files.refetch()
        }}
      />
      <div className="grid gap-4 lg:grid-cols-2">
        <StatisticGroup
          title="Imported data"
          columns={2}
          footer={
            totals.imported > 0 ? (
              <div className="space-y-2">
                <p className="text-[11px] text-muted-foreground">Catalog share</p>
                <SegmentedBar
                  size="lg"
                  tooltipSide="bottom"
                  label="Imported torrents across remote catalogs"
                  total={totals.imported}
                  segments={segments}
                />
              </div>
            ) : undefined
          }
        >
          <StatisticItem
            label="Imported torrents"
            to={hasImportedCounts ? filesPath : undefined}
            value={hasImportedCounts ? totals.imported : 'Not available'}
            loadingLabel={loadingImported}
          />
          <StatisticItem
            label="Awaiting completion"
            value={hasAwaitingCounts ? totals.awaiting_import : 'Not available'}
            loadingLabel={loadingAwaiting}
            to={routes.sources.remoteCatalogs.history}
          />
        </StatisticGroup>
        <StatisticGroup title="Catalogs" columns={2}>
          <StatisticItem
            label="Enabled"
            value={remotes.data ? enabledCount : 'Not available'}
            loadingLabel={loadingRemotes}
            tooltip={
              remotes.data && items.length > 0 ? (
                <TooltipMetric
                  color={chartColors.positive}
                  label="Enabled catalogs"
                  value={`${number(enabledCount)} / ${number(items.length)}`}
                  share={percentage(enabledCount, items.length)}
                />
              ) : undefined
            }
            footer={
              remotes.data && items.length > 0 ? (
                <ProgressMeter
                  label="Enabled remote catalogs"
                  value={enabledCount}
                  total={items.length}
                  color={chartColors.positive}
                />
              ) : undefined
            }
          />
          <StatisticItem
            label="Synced"
            value={remotes.data ? syncedCount : 'Not available'}
            loadingLabel={loadingRemotes}
            tooltip={
              remotes.data && items.length > 0 ? (
                <TooltipMetric
                  color={chartColors.accent}
                  label="Synced catalogs"
                  value={`${number(syncedCount)} / ${number(items.length)}`}
                  share={percentage(syncedCount, items.length)}
                />
              ) : undefined
            }
            footer={
              remotes.data && items.length > 0 ? (
                <ProgressMeter
                  label="Synced remote catalogs"
                  value={syncedCount}
                  total={items.length}
                  color={chartColors.accent}
                />
              ) : undefined
            }
          />
        </StatisticGroup>
      </div>
      {remotes.data && (
        <>
          {items.length > 0 || filtered ? (
            <ListFilters
              kind="remote"
              filters={filters}
              entries={items}
              states={sourceStates}
              count={visible.length}
              total={items.length}
            />
          ) : (
            <ResultCount total={0} label="remote catalogs" />
          )}
          {visible.length ? (
            <div className="space-y-3">
              {visible.some((remote) => (counts.bySource.get(remote.id)?.imported ?? 0) > 0) && (
                <IdentificationLegend
                  activeStatus={activeCardStatus}
                  onActiveChange={setActiveCardStatus}
                />
              )}
              <div className="grid items-stretch gap-4 md:grid-cols-2 xl:grid-cols-3">
                {visible.map((remote) => (
                  <section
                    key={remote.id}
                    className="statistic-card flex h-full flex-col gap-3"
                    aria-label={`Remote catalog ${remote.name || remote.id}`}
                  >
                    <h2 className="section-title">{remote.name || remote.id}</h2>
                    <SourceTorrentStats
                      providerID={remote.id}
                      source={remote.name || remote.id}
                      sourceColor={colorById.get(remote.id)}
                      counts={counts.bySource.get(remote.id)}
                      imported={files.bySource.get(remote.id)}
                      unavailable={counts.isError}
                      totals={totals}
                      remote
                      activeStatus={activeCardStatus}
                      onActiveStatusChange={setActiveCardStatus}
                    />
                    <p className="help mt-auto">
                      Last successful sync:{' '}
                      {remote.last_synced_at ? date(remote.last_synced_at) : 'Never completed'}
                    </p>
                  </section>
                ))}
              </div>
            </div>
          ) : (
            !remotes.isError && (
              <Empty
                icon={filtered ? MagnifyingGlassIcon : CloudArrowDownIcon}
                title={filtered ? 'No remote catalogs match these filters' : 'No remote catalogs'}
                description={
                  filtered
                    ? 'Clear the filters to see your other remote catalogs.'
                    : 'Add a catalog in Settings to import a shared library.'
                }
                action={
                  !filtered ? (
                    <Button asChild variant="outline">
                      <Link to={routes.sources.remoteCatalogs.settings}>
                        <GearSixIcon aria-hidden="true" />
                        Open Settings
                      </Link>
                    </Button>
                  ) : undefined
                }
              />
            )
          )}
        </>
      )}
    </div>
  )
}
