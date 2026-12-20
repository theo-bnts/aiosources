import { useMemo, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link, Navigate, useLocation, useNavigate } from 'react-router-dom'
import { api, COLLECTION_REFRESH_INTERVAL } from '@/lib/api'
import { chartColors } from '@/lib/charts'
import { useListViewState } from '@/app/navigation/detail-navigation'
import { routes } from '@/app/navigation/routes'
import { sourceSettingsPath } from '@/app/navigation/source-navigation'
import type { Items, ProviderSummary } from '@/lib/types'
import type { CollectionOverview } from '@/features/sources/lib/collection-types'
import { ProgressMeter, SegmentedBar, TooltipMetric } from '@/components/charts'
import { Empty, ErrorNotice, PageHeader } from '@/components/common'
import { Spinner } from '@/components/ui/spinner'
import { compareListNames } from '@/lib/list-view'
import {
  IdentificationLegend,
  SourceTorrentStats,
  useFileStatistics,
  useSourceBreakdown,
  useSourceTorrentStats,
} from '@/features/sources/components/source-torrent-stats'
import { StatisticGroup, StatisticItem } from '@/components/statistic'
import { Button } from '@/components/ui/button'
import { GearSixIcon } from '@phosphor-icons/react'
import { number, percentage } from '@/lib/format'

export function SourceStatisticsPage() {
  const location = useLocation()
  const navigate = useNavigate()
  const listState = useListViewState()
  const [activeActivity, setActiveActivity] = useState<string | null>(null)
  const [activeCardStatus, setActiveCardStatus] = useState<string | null>(null)
  const providers = useQuery({
    queryKey: ['providers'],
    queryFn: ({ signal }) => api<Items<ProviderSummary>>('/providers', { signal }),
  })
  const overview = useQuery({
    queryKey: ['collection-settings'],
    queryFn: ({ signal }) => api<CollectionOverview>('/settings/collections', { signal }),
    refetchInterval: COLLECTION_REFRESH_INTERVAL,
  })
  const items = useMemo(
    () =>
      (providers.data?.items ?? [])
        .filter((source) => !source.remote_catalog)
        .sort(compareListNames),
    [providers.data],
  )
  const counts = useSourceTorrentStats(true)
  const files = useFileStatistics(true)
  const { totals, segments, filesPath, colorById } = useSourceBreakdown(
    items,
    counts,
    'local',
    files,
  )
  const hasImportedCounts = Boolean(providers.data && (counts.data || files.data))
  const hasAwaitingCounts = Boolean(providers.data && counts.data)
  const loadingImported =
    !providers.isError &&
    !hasImportedCounts &&
    (providers.isPending || files.isPending || counts.isPending)
  const loadingAwaiting =
    !providers.isError &&
    !hasAwaitingCounts &&
    !counts.isError &&
    (providers.isPending || counts.isPending)
  const slots = overview.data ? Math.min(overview.data.settings.workers, overview.data.capacity) : 0
  // Keep existing bookmarks to advanced settings useful after separating views.
  if (new URLSearchParams(location.search).get('settings') === 'advanced')
    return (
      <Navigate
        to={`${routes.sources.indexers.torrents.settings}${location.search}${location.hash}`}
        state={location.state}
        replace
      />
    )
  const activityTotal = overview.data
    ? overview.data.source_running + overview.data.source_queued
    : 0
  return (
    <div className="page">
      <PageHeader title="Statistics" />
      <ErrorNotice error={providers.error} retry={() => void providers.refetch()} />
      <ErrorNotice error={overview.error} retry={() => void overview.refetch()} />
      <ErrorNotice
        error={counts.error ?? (!counts.data ? files.error : null)}
        retry={() => {
          if (counts.isError) void counts.refetch()
          if (files.isError) void files.refetch()
        }}
      />
      <div className="grid gap-4 lg:grid-cols-2">
        <StatisticGroup
          title="Catalog"
          columns={2}
          footer={
            totals.imported > 0 ? (
              <div className="space-y-2">
                <p className="text-[11px] text-muted-foreground">Local source share</p>
                <SegmentedBar
                  size="lg"
                  tooltipSide="bottom"
                  label="Imported torrents across local sources"
                  total={totals.imported}
                  segments={segments}
                />
              </div>
            ) : undefined
          }
        >
          <StatisticItem
            label="Imported torrents"
            value={hasImportedCounts ? totals.imported : 'Not available'}
            loadingLabel={loadingImported ? 'Loading counts…' : undefined}
            to={hasImportedCounts ? filesPath : undefined}
          />
          <StatisticItem
            label="Awaiting completion"
            value={hasAwaitingCounts ? totals.awaiting_import : 'Not available'}
            loadingLabel={loadingAwaiting ? 'Loading counts…' : undefined}
            to={routes.sources.indexers.torrents.history}
          />
        </StatisticGroup>
        <StatisticGroup
          title="Import activity"
          columns={2}
          footer={
            overview.data && (activityTotal > 0 || slots > 0) ? (
              <div className="space-y-4">
                {activityTotal > 0 && (
                  <SegmentedBar
                    tooltipSide="bottom"
                    label="Active import runs"
                    total={activityTotal}
                    activeId={activeActivity}
                    onActiveChange={setActiveActivity}
                    segments={[
                      {
                        id: 'running',
                        label: 'Running',
                        value: overview.data.source_running,
                        color: chartColors.info,
                        detail: `of ${number(activityTotal)} active runs`,
                        onClick: () =>
                          navigate(`${routes.sources.indexers.torrents.history}?status=running`),
                      },
                      {
                        id: 'queued',
                        label: 'Queued',
                        value: overview.data.source_queued,
                        color: chartColors.warning,
                        detail: `of ${number(activityTotal)} active runs`,
                        onClick: () =>
                          navigate(`${routes.sources.indexers.torrents.history}?status=queued`),
                      },
                    ]}
                  />
                )}
                {slots > 0 && (
                  <div className="space-y-2">
                    <div className="flex items-center justify-between gap-2 text-xs text-muted-foreground">
                      <span>Import slots across all sources</span>
                      <span className="tabular-nums">
                        {number(overview.data.running)} / {number(slots)}
                      </span>
                    </div>
                    <ProgressMeter
                      label="Import slots across all sources"
                      value={overview.data.running}
                      total={slots}
                      detail="Includes remote catalog syncs"
                    />
                  </div>
                )}
              </div>
            ) : undefined
          }
        >
          <StatisticItem
            label="Running"
            value={overview.data ? overview.data.source_running : 'Not available'}
            loadingLabel={overview.isPending ? 'Loading import activity' : undefined}
            indicator={activityTotal > 0 ? chartColors.info : undefined}
            dimmed={activeActivity !== null && activeActivity !== 'running'}
            onHighlight={
              overview.data && overview.data.source_running > 0
                ? (active) => setActiveActivity(active ? 'running' : null)
                : undefined
            }
            tooltip={
              overview.data && activityTotal > 0 ? (
                <TooltipMetric
                  color={chartColors.info}
                  label="Running"
                  value={number(overview.data.source_running)}
                  share={percentage(overview.data.source_running, activityTotal)}
                  detail={`of ${number(activityTotal)} active runs`}
                />
              ) : undefined
            }
            to={
              overview.data
                ? `${routes.sources.indexers.torrents.history}?status=running`
                : undefined
            }
          />
          <StatisticItem
            label="Queued"
            value={overview.data ? overview.data.source_queued : 'Not available'}
            loadingLabel={overview.isPending ? 'Loading import activity' : undefined}
            indicator={activityTotal > 0 ? chartColors.warning : undefined}
            dimmed={activeActivity !== null && activeActivity !== 'queued'}
            onHighlight={
              overview.data && overview.data.source_queued > 0
                ? (active) => setActiveActivity(active ? 'queued' : null)
                : undefined
            }
            tooltip={
              overview.data && activityTotal > 0 ? (
                <TooltipMetric
                  color={chartColors.warning}
                  label="Queued"
                  value={number(overview.data.source_queued)}
                  share={percentage(overview.data.source_queued, activityTotal)}
                  detail={`of ${number(activityTotal)} active runs`}
                />
              ) : undefined
            }
            to={
              overview.data
                ? `${routes.sources.indexers.torrents.history}?status=queued`
                : undefined
            }
          />
        </StatisticGroup>
      </div>
      {providers.isPending ? (
        <div className="flex py-6 text-muted-foreground">
          <Spinner label="Loading sources" />
        </div>
      ) : items.length ? (
        <div className="space-y-3">
          {items.some((source) => (counts.bySource.get(source.id)?.imported ?? 0) > 0) && (
            <IdentificationLegend
              activeStatus={activeCardStatus}
              onActiveChange={setActiveCardStatus}
            />
          )}
          <div className="grid items-stretch gap-4 md:grid-cols-2 xl:grid-cols-3">
            {items.map((source) => (
              <section key={source.id} className="statistic-card flex h-full flex-col gap-3">
                <h2 className="section-title">
                  <Link className="data-link" to={sourceSettingsPath(source.id)} state={listState}>
                    {source.name || source.id}
                  </Link>
                </h2>
                <SourceTorrentStats
                  providerID={source.id}
                  source={source.name || source.id}
                  sourceColor={colorById.get(source.id)}
                  counts={counts.bySource.get(source.id)}
                  imported={files.bySource.get(source.id)}
                  unavailable={counts.isError}
                  totals={totals}
                  activeStatus={activeCardStatus}
                  onActiveStatusChange={setActiveCardStatus}
                />
              </section>
            ))}
          </div>
        </div>
      ) : (
        !providers.isError && (
          <Empty
            title="No sources configured"
            description="Add a source to start importing."
            action={
              <Button asChild variant="outline">
                <Link to={routes.sources.indexers.torrents.settings}>
                  <GearSixIcon aria-hidden="true" />
                  Open Settings
                </Link>
              </Button>
            }
          />
        )
      )}
    </div>
  )
}
