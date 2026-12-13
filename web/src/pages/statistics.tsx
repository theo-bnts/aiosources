import { useMemo, useState, type ReactNode } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link, Navigate, useLocation, useNavigate } from 'react-router-dom'
import {
  api,
  AUTO_REFRESH_INTERVAL,
  LIVE_REFRESH_INTERVAL,
  COLLECTION_REFRESH_INTERVAL,
} from '@/lib/api'
import { chartColors, softwareSourceColors } from '@/lib/charts'
import { useListViewState } from '@/lib/detail-navigation'
import { routes } from '@/lib/routes'
import { sourceSettingsPath } from '@/lib/source-navigation'
import type { Items, ProviderSummary } from '@/lib/types'
import type { CollectionOverview } from '@/lib/collection-types'
import type { Controls, VideoSchedule } from '@/lib/aiosource-types'
import { ProgressMeter, SegmentedBar, TooltipMetric, type ChartSegment } from '@/components/charts'
import { Empty, ErrorNotice, Loading, PageHeader } from '@/components/common'
import { compareListNames } from '@/lib/list-view'
import {
  IdentificationLegend,
  SourceTorrentStats,
  useSourceBreakdown,
  useSourceTorrentStats,
} from '@/components/source-torrent-stats'
import { Badge } from '@/components/ui/badge'
import { Disclosure } from '@/components/ui/disclosure'
import { StatisticGroup, StatisticItem } from '@/components/statistic'
import { Button } from '@/components/ui/button'
import { GearSixIcon } from '@phosphor-icons/react'
import { DebridStatistics } from '@/components/debrid-statistics'
import { number, percentage, useDate } from '@/lib/format'
import {
  bookSyncLabel,
  gameSyncLabel,
  metadataSyncLabel,
  musicSyncLabel,
  softwareSyncLabel,
} from '@/lib/information-sync'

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
  const { totals, segments, filesPath, colorById } = useSourceBreakdown(items, counts, 'local')
  const hasCounts = providers.data && counts.data
  const loadingCounts =
    (providers.isPending || counts.isPending) && !providers.isError && !counts.isError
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
  const activityTotal = (overview.data?.source_running ?? 0) + (overview.data?.source_queued ?? 0)
  return (
    <div className="page">
      <PageHeader title="Statistics" />
      <ErrorNotice error={providers.error} retry={() => void providers.refetch()} />
      <ErrorNotice error={overview.error} retry={() => void overview.refetch()} />
      <ErrorNotice error={counts.error} retry={() => void counts.refetch()} />
      {overview.data && (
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
              value={hasCounts ? totals.imported : 'Not available'}
              loadingLabel={loadingCounts ? 'Loading counts…' : undefined}
              to={hasCounts ? filesPath : undefined}
            />
            <StatisticItem
              label="Awaiting completion"
              value={hasCounts ? totals.awaiting_import : 'Not available'}
              loadingLabel={loadingCounts ? 'Loading counts…' : undefined}
              to={routes.sources.indexers.torrents.history}
            />
          </StatisticGroup>
          <StatisticGroup
            title="Import activity"
            columns={2}
            footer={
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
            }
          >
            <StatisticItem
              label="Running"
              value={overview.data.source_running}
              indicator={activityTotal > 0 ? chartColors.info : undefined}
              dimmed={activeActivity !== null && activeActivity !== 'running'}
              onHighlight={
                overview.data.source_running > 0
                  ? (active) => setActiveActivity(active ? 'running' : null)
                  : undefined
              }
              tooltip={
                activityTotal > 0 ? (
                  <TooltipMetric
                    color={chartColors.info}
                    label="Running"
                    value={number(overview.data.source_running)}
                    share={percentage(overview.data.source_running, activityTotal)}
                    detail={`of ${number(activityTotal)} active runs`}
                  />
                ) : undefined
              }
              to={`${routes.sources.indexers.torrents.history}?status=running`}
            />
            <StatisticItem
              label="Queued"
              value={overview.data.source_queued}
              indicator={activityTotal > 0 ? chartColors.warning : undefined}
              dimmed={activeActivity !== null && activeActivity !== 'queued'}
              onHighlight={
                overview.data.source_queued > 0
                  ? (active) => setActiveActivity(active ? 'queued' : null)
                  : undefined
              }
              tooltip={
                activityTotal > 0 ? (
                  <TooltipMetric
                    color={chartColors.warning}
                    label="Queued"
                    value={number(overview.data.source_queued)}
                    share={percentage(overview.data.source_queued, activityTotal)}
                    detail={`of ${number(activityTotal)} active runs`}
                  />
                ) : undefined
              }
              to={`${routes.sources.indexers.torrents.history}?status=queued`}
            />
          </StatisticGroup>
        </div>
      )}
      {providers.isPending ? (
        <Loading />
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
                  source={source.name || source.id}
                  sourceColor={colorById.get(source.id)}
                  counts={counts.bySource.get(source.id)}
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

export function AIOStatisticsPage({
  section,
}: {
  section: 'videos' | 'games' | 'software' | 'music' | 'books' | 'debrid'
}) {
  if (section === 'games') return <GameStatisticsPage />
  if (section === 'software') return <SoftwareStatisticsPage />
  if (section === 'music') return <MusicStatisticsPage />
  if (section === 'books') return <BookStatisticsPage />
  return section === 'debrid' ? <DebridStatisticsPage /> : <VideoStatisticsPage />
}

function useCatalogControlsQuery(isActive: (data: Controls | undefined) => boolean) {
  return useQuery({
    queryKey: ['aiosource', 'controls'],
    queryFn: ({ signal }) => api<Controls>('/aiosource/controls', { signal }),
    refetchInterval: (query) =>
      query.state.data?.maintenance?.status === 'running' || isActive(query.state.data)
        ? LIVE_REFRESH_INTERVAL()
        : COLLECTION_REFRESH_INTERVAL(),
  })
}

function nextUpdateText(
  date: ReturnType<typeof useDate>,
  {
    resetting,
    running,
    automatic,
    nextUpdate,
  }: { resetting: boolean; running: boolean; automatic: boolean; nextUpdate?: string | null },
) {
  if (resetting) return 'Waiting for reset'
  if (running) return 'Running'
  if (!automatic) return 'Disabled'
  return nextUpdate ? date(nextUpdate) : 'Waiting'
}

function CatalogActivityBadge({
  historyTo,
  resetting,
  running,
  needsAttention,
}: {
  historyTo: string
  resetting: boolean
  running: boolean
  needsAttention: boolean
}) {
  return (
    <Link to={historyTo} aria-label="View update history">
      <Badge variant={running || resetting ? 'info' : needsAttention ? 'warning' : 'secondary'}>
        {resetting
          ? 'Reset in progress'
          : running
            ? 'Update running'
            : needsAttention
              ? 'Update needs attention'
              : 'Update idle'}
      </Badge>
    </Link>
  )
}

function CatalogStatisticsShell({
  error,
  onRetry,
  isPending,
  ready,
  children,
}: {
  error: unknown
  onRetry: () => void
  isPending: boolean
  ready: boolean
  children: ReactNode
}) {
  return (
    <div className="page">
      <ErrorNotice error={error} retry={onRetry} />
      {isPending ? <Loading label="Loading statistics" /> : ready && children}
    </div>
  )
}

function VideoStatisticsPage() {
  const date = useDate()
  const query = useQuery({
    queryKey: ['aiosource', 'information', 'schedule'],
    gcTime: 0,
    queryFn: ({ signal }) => api<VideoSchedule>('/aiosource/information/schedule', { signal }),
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
    queryKey: ['aiosource', 'information', 'videos'],
    queryFn: ({ signal }) =>
      api<{ movies: number; series: number }>('/aiosource/information/videos', { signal }),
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
      {query.isPending && <Loading label="Loading video schedule" />}
      {status && (
        <StatisticGroup
          title="Synchronization & schedule"
          columns="meta"
          action={
            <CatalogActivityBadge
              historyTo={`${path}/history`}
              resetting={resetting}
              running={running}
              needsAttention={needsAttention}
            />
          }
        >
          <StatisticItem
            label="Synchronization"
            value={
              resetting
                ? 'Resetting information'
                : metadataSyncLabel(status.status, running, automatic, status.recovery_required)
            }
            size="sm"
            to={`${path}/settings`}
          />
          <StatisticItem
            label="Last successful update"
            value={status.status.last_sync ? date(status.status.last_sync) : 'No completed update'}
            size="sm"
            to={`${path}/history`}
          />
          <StatisticItem
            label="Changes applied through"
            value={
              status.status.applied_through
                ? date(status.status.applied_through)
                : 'Not established'
            }
            size="sm"
            to={`${path}/history`}
          />
          <StatisticItem
            label="Export date"
            value={
              status.status.inventory_date
                ? date(status.status.inventory_date, 'date')
                : 'Not established'
            }
            size="sm"
          />
          <StatisticItem
            label="Next automatic update"
            value={nextUpdateText(date, {
              resetting,
              running,
              automatic,
              nextUpdate: status.next_update,
            })}
            size="sm"
            to={`${path}/settings`}
          />
        </StatisticGroup>
      )}
    </div>
  )
}

function CatalogBreakdown({
  title = 'Catalog overview',
  totalLabel = 'Stored records',
  label,
  segments,
  loading,
  children,
}: {
  title?: string
  totalLabel?: string
  label: string
  segments?: ChartSegment[]
  loading?: boolean
  children?: ReactNode
}) {
  const total = segments?.reduce((sum, segment) => sum + segment.value, 0) ?? 0
  const detail = `of ${number(total)} ${totalLabel.toLowerCase()}`
  return (
    <StatisticGroup
      title={title}
      columns={children ? 2 : 1}
      footer={
        loading ? (
          <div className="h-8" aria-hidden="true" />
        ) : segments && total > 0 ? (
          <SegmentedBar
            size="lg"
            tooltipSide="bottom"
            label={label}
            total={total}
            segments={segments.map((segment) => ({ ...segment, detail }))}
          />
        ) : undefined
      }
    >
      <StatisticItem
        label={totalLabel}
        value={segments ? total : 'Not available'}
        loadingLabel={loading ? `Loading ${totalLabel.toLowerCase()}` : undefined}
      />
      {children}
    </StatisticGroup>
  )
}

function BookStatisticsPage() {
  const date = useDate()
  const query = useCatalogControlsQuery((data) => Boolean(data?.books?.running))
  const status = query.data
  const books = status?.books
  const path = routes.metadata.catalogs.books.base
  const running = Boolean(books?.running)
  const resetting =
    status?.maintenance?.status === 'running' &&
    (status.maintenance.scope === 'books' || status.maintenance.scope === 'metadata')
  const automatic = Boolean(status?.config.openlibrary_enabled)
  const needsAttention = Boolean(books?.error || books?.needs_export)
  return (
    <CatalogStatisticsShell
      error={query.error}
      onRetry={() => void query.refetch()}
      isPending={query.isPending}
      ready={Boolean(status)}
    >
      {status && (
        <>
          <CatalogBreakdown
            label="Stored Open Library records"
            segments={[
              {
                id: 'works',
                label: 'Catalog entries',
                value: books?.works ?? 0,
              },
              {
                id: 'editions',
                label: 'Editions',
                value: books?.editions ?? 0,
              },
              {
                id: 'authors',
                label: 'Authors',
                value: books?.authors ?? 0,
              },
            ]}
          >
            <StatisticItem
              label="Information pending"
              value={books?.pending ?? 0}
              to={`${path}/history`}
            />
          </CatalogBreakdown>
          <StatisticGroup
            title="Synchronization & schedule"
            columns="meta"
            action={
              <CatalogActivityBadge
                historyTo={`${path}/history`}
                resetting={resetting}
                running={running}
                needsAttention={needsAttention}
              />
            }
          >
            <StatisticItem
              label="Synchronization"
              value={
                resetting
                  ? 'Resetting information'
                  : books
                    ? bookSyncLabel(books, automatic)
                    : 'Not started'
              }
              size="sm"
              to={`${path}/settings`}
            />
            <StatisticItem
              label="Last successful update"
              value={books?.last_sync ? date(books.last_sync) : 'No completed update'}
              size="sm"
              to={`${path}/history`}
            />
            <StatisticItem
              label="Changes applied through"
              value={books?.changes_through ? date(books.changes_through) : 'Not established'}
              size="sm"
              to={`${path}/history`}
            />
            <StatisticItem
              label="Export date"
              value={books?.snapshot_at ? date(books.snapshot_at, 'date') : 'Not established'}
              size="sm"
            />
            <StatisticItem
              label="Next automatic update"
              value={nextUpdateText(date, {
                resetting,
                running,
                automatic,
                nextUpdate: books?.next_update,
              })}
              size="sm"
              to={`${path}/settings`}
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
        </>
      )}
    </CatalogStatisticsShell>
  )
}

function DebridStatisticsPage() {
  const query = useQuery({
    queryKey: ['aiosource', 'controls'],
    queryFn: ({ signal }) => api<Controls>('/aiosource/controls', { signal }),
    refetchInterval: (current) =>
      current.state.data?.syncing ||
      current.state.data?.matching ||
      current.state.data?.maintenance?.status === 'running'
        ? LIVE_REFRESH_INTERVAL()
        : AUTO_REFRESH_INTERVAL(),
  })
  const status = query.data
  return (
    <CatalogStatisticsShell
      error={query.error}
      onRetry={() => void query.refetch()}
      isPending={query.isPending}
      ready={Boolean(status)}
    >
      {status && (
        <DebridStatistics
          config={status.config}
          allDebridCleanup={{
            pending: status.status.cleanup_pending,
            failed: status.status.cleanup_failed,
          }}
        />
      )}
    </CatalogStatisticsShell>
  )
}

function GameStatisticsPage() {
  const date = useDate()
  const query = useCatalogControlsQuery((data) => Boolean(data?.games?.running))
  const status = query.data
  const games = status?.games
  const resetting =
    status?.maintenance?.status === 'running' &&
    (status.maintenance.scope === 'games' || status.maintenance.scope === 'metadata')
  const sync = gameSyncLabel(games, resetting)
  return (
    <CatalogStatisticsShell
      error={query.error}
      onRetry={() => void query.refetch()}
      isPending={query.isPending}
      ready={Boolean(games)}
    >
      {games && (
        <>
          <CatalogBreakdown
            label="Game catalog by type"
            totalLabel="Catalog entries"
            segments={[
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
            ]}
          >
            {games.processed > 0 && (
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
              size="sm"
              to={routes.metadata.catalogs.games.settings}
            />
            <StatisticItem
              label="Last successful update"
              value={games.last_sync ? date(games.last_sync) : 'No completed update'}
              size="sm"
              to={routes.metadata.catalogs.games.history}
            />
            <StatisticItem
              label="Changes applied through"
              value={games.changes_through ? date(games.changes_through) : 'Not established'}
              size="sm"
              to={routes.metadata.catalogs.games.history}
            />
            <StatisticItem
              label="Last full reconciliation"
              value={
                games.last_reconciliation ? date(games.last_reconciliation) : 'Not established'
              }
              size="sm"
            />
            <StatisticItem
              label="Next automatic update"
              value={nextUpdateText(date, {
                resetting,
                running: games.running,
                automatic: Boolean(status?.config.igdb_enabled),
                nextUpdate: games.next_update,
              })}
              size="sm"
              to={routes.metadata.catalogs.games.settings}
            />
          </StatisticGroup>
        </>
      )}
    </CatalogStatisticsShell>
  )
}

function SoftwareStatisticsPage() {
  const date = useDate()
  const query = useCatalogControlsQuery((data) => Boolean(data?.software?.running))
  const status = query.data
  const software = status?.software
  const resetting =
    status?.maintenance?.status === 'running' &&
    (status.maintenance.scope === 'software' || status.maintenance.scope === 'metadata')
  const automatic = Boolean(status?.config.software_enabled)
  const needsAttention = Boolean(software?.error || software?.needs_full_import)
  const iconsMatched = software ? Math.min(software.icons, software.works) : 0
  return (
    <CatalogStatisticsShell
      error={query.error}
      onRetry={() => void query.refetch()}
      isPending={query.isPending}
      ready={Boolean(software)}
    >
      {software && (
        <>
          <div className="grid gap-4 lg:grid-cols-2">
            <StatisticGroup title="Catalog overview" columns={2}>
              <StatisticItem label="Applications" value={software.works} />
              <StatisticItem
                label="Software icons"
                value={software.icons}
                tooltip={
                  software.works > 0 ? (
                    <TooltipMetric
                      color={chartColors.accent}
                      label="Icon coverage"
                      value={number(software.icons)}
                      share={percentage(iconsMatched, software.works)}
                      detail={`of ${number(software.works)} applications`}
                    />
                  ) : undefined
                }
                footer={
                  software.works > 0 ? (
                    <ProgressMeter
                      label="Software icon coverage"
                      value={iconsMatched}
                      total={software.works}
                      color={chartColors.accent}
                      detail={`of ${number(software.works)} applications`}
                    />
                  ) : undefined
                }
              />
            </StatisticGroup>
            <CatalogBreakdown
              title="Source entries"
              totalLabel="Total entries"
              label="Software source entries breakdown"
              segments={[
                {
                  id: 'nvd',
                  label: 'NVD CPE entries',
                  value: software.nvd_entries,
                  color: softwareSourceColors.nvd,
                },
                {
                  id: 'winget',
                  label: 'WinGet packages',
                  value: software.winget_entries,
                  color: softwareSourceColors.winget,
                },
                {
                  id: 'homebrew',
                  label: 'Homebrew Casks',
                  value: software.homebrew_entries,
                  color: softwareSourceColors.homebrew,
                },
              ]}
            />
          </div>
          <StatisticGroup
            title="Synchronization & schedule"
            columns="meta"
            action={
              <CatalogActivityBadge
                historyTo={routes.metadata.catalogs.software.history}
                resetting={resetting}
                running={software.running}
                needsAttention={needsAttention}
              />
            }
          >
            <StatisticItem
              label="Synchronization"
              value={resetting ? 'Resetting information' : softwareSyncLabel(software, automatic)}
              size="sm"
              to={routes.metadata.catalogs.software.settings}
            />
            <StatisticItem
              label="NVD update mode"
              value={
                software.nvd_key_configured
                  ? 'Incremental API (API key)'
                  : 'Incremental API (public rate)'
              }
              size="sm"
              to={routes.metadata.catalogs.software.settings}
            />
            <StatisticItem
              label="Last successful update"
              value={software.last_sync ? date(software.last_sync) : 'No completed update'}
              size="sm"
              to={routes.metadata.catalogs.software.history}
            />
            <StatisticItem
              label="NVD changes applied through"
              value={
                software.nvd_changes_through
                  ? date(software.nvd_changes_through)
                  : 'Not established'
              }
              size="sm"
              to={routes.metadata.catalogs.software.history}
            />
            <StatisticItem
              label="NVD snapshot date"
              value={
                software.nvd_snapshot_at
                  ? date(software.nvd_snapshot_at, 'date')
                  : 'Not established'
              }
              size="sm"
            />
            <StatisticItem
              label="Next automatic update"
              value={nextUpdateText(date, {
                resetting,
                running: software.running,
                automatic,
                nextUpdate: software.next_update,
              })}
              size="sm"
              to={routes.metadata.catalogs.software.settings}
            />
          </StatisticGroup>
          <Disclosure title="Import details" lazy>
            <dl>
              <div>
                <dt className="text-sm text-muted-foreground">Total icons indexed</dt>
                <dd className="mt-1 font-medium tabular-nums">{number(software.icons_indexed)}</dd>
              </div>
            </dl>
            {software.icons_indexed > 0 && (
              <SegmentedBar
                size="lg"
                label="Indexed icons by source"
                total={software.icons_indexed}
                segments={[
                  {
                    id: 'winget',
                    label: 'WinGet',
                    value: software.winget_icons_indexed,
                    color: softwareSourceColors.winget,
                    detail: `of ${number(software.icons_indexed)} indexed icons`,
                  },
                  {
                    id: 'caskflow',
                    label: 'CaskFlow',
                    value: software.caskflow_icons_indexed,
                    color: softwareSourceColors.caskflow,
                    detail: `of ${number(software.icons_indexed)} indexed icons`,
                  },
                ]}
              />
            )}
            <dl className="grid gap-4 sm:grid-cols-3">
              <div>
                <dt className="text-sm text-muted-foreground">Rows processed</dt>
                <dd className="mt-1 font-medium tabular-nums">{number(software.position)}</dd>
              </div>
              <div>
                <dt className="text-sm text-muted-foreground">Excluded by catalog filters</dt>
                <dd className="mt-1 font-medium tabular-nums">{number(software.filtered)}</dd>
              </div>
              <div>
                <dt className="text-sm text-muted-foreground">Skipped records</dt>
                <dd className="mt-1 font-medium tabular-nums">{number(software.skipped)}</dd>
              </div>
            </dl>
          </Disclosure>
        </>
      )}
    </CatalogStatisticsShell>
  )
}

function MusicStatisticsPage() {
  const date = useDate()
  const query = useCatalogControlsQuery((data) => Boolean(data?.music?.running))
  const status = query.data
  const music = status?.music
  const resetting =
    status?.maintenance?.status === 'running' &&
    (status.maintenance.scope === 'music' || status.maintenance.scope === 'metadata')
  const automatic = Boolean(status?.config.musicbrainz_enabled)
  const needsAttention = Boolean(music?.error || music?.needs_export || music?.schema_unsupported)
  const coversMatched = music ? Math.min(music.covers, music.works) : 0
  return (
    <CatalogStatisticsShell
      error={query.error}
      onRetry={() => void query.refetch()}
      isPending={query.isPending}
      ready={Boolean(music)}
    >
      {music && (
        <>
          <CatalogBreakdown
            label="Stored MusicBrainz records"
            segments={[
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
            ]}
          >
            <StatisticItem
              label="Cover Art Archive covers"
              value={music.covers}
              tooltip={
                music.works > 0 ? (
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
                music.works > 0 ? (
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
              <CatalogActivityBadge
                historyTo={routes.metadata.catalogs.music.history}
                resetting={resetting}
                running={music.running}
                needsAttention={needsAttention}
              />
            }
          >
            <StatisticItem
              label="Synchronization"
              value={resetting ? 'Resetting information' : musicSyncLabel(music, automatic)}
              size="sm"
              to={routes.metadata.catalogs.music.settings}
            />
            <StatisticItem
              label="Update feed"
              value={
                music.live_enabled
                  ? music.replication_sequence > 0
                    ? `Live Data Feed (#${number(music.replication_sequence)})`
                    : 'Live Data Feed (waiting for dump)'
                  : 'Full exports (CC0)'
              }
              size="sm"
              to={routes.metadata.catalogs.music.settings}
            />
            <StatisticItem
              label="Last successful update"
              value={music.last_sync ? date(music.last_sync) : 'No completed update'}
              size="sm"
              to={routes.metadata.catalogs.music.history}
            />
            <StatisticItem
              label="Changes applied through"
              value={music.changes_through ? date(music.changes_through) : 'Not established'}
              size="sm"
              to={routes.metadata.catalogs.music.history}
            />
            <StatisticItem
              label="Export date"
              value={music.snapshot_at ? date(music.snapshot_at, 'date') : 'Not established'}
              size="sm"
            />
            <StatisticItem
              label="Next automatic update"
              value={nextUpdateText(date, {
                resetting,
                running: music.running,
                automatic,
                nextUpdate: music.next_update,
              })}
              size="sm"
              to={routes.metadata.catalogs.music.settings}
            />
          </StatisticGroup>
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
        </>
      )}
    </CatalogStatisticsShell>
  )
}
