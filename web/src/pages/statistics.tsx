import { useMemo, useState, type ReactNode } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link, Navigate, useLocation, useNavigate } from 'react-router-dom'
import {
  api,
  params,
  AUTO_REFRESH_INTERVAL,
  LIVE_REFRESH_INTERVAL,
  COLLECTION_REFRESH_INTERVAL,
} from '@/lib/api'
import { categoricalPalette, chartColors, groupTopSegments } from '@/lib/charts'
import { useListViewState } from '@/lib/detail-navigation'
import { routes } from '@/lib/routes'
import { filesExplorerPath, sourceSettingsPath } from '@/lib/source-navigation'
import type { Items, ProviderSummary } from '@/lib/types'
import type { CollectionOverview } from '@/lib/collection-types'
import type { Controls, InformationStatus } from '@/lib/aiosource-types'
import { DonutChart, ProgressMeter, SegmentedBar, TooltipMetric } from '@/components/charts'
import { Empty, ErrorNotice, Loading, PageHeader, ResultCount } from '@/components/common'
import { ListFilters, useListFilters } from '@/components/list-filters'
import { compareListNames } from '@/lib/list-view'
import {
  IdentificationLegend,
  SourceTorrentStats,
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
  const filters = useListFilters()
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
  const sourceDistribution = useMemo(() => {
    const entries = items
      .map((source) => ({
        id: source.id,
        label: source.name || source.id,
        value: counts.bySource.get(source.id)?.imported ?? 0,
      }))
      .filter((entry) => entry.value > 0)
    const sum = entries.reduce((acc, entry) => acc + entry.value, 0)
    return {
      count: entries.length,
      sum,
      ...groupTopSegments(entries, { maxItems: 7, otherLabel: 'Other sources' }),
    }
  }, [items, counts.bySource])
  const visible = items.filter(
    (source) =>
      filters.matchesItem(source.id, source.name, source.id, source.adapter) &&
      filters.matchesState(
        source.enabled ? 'enabled' : 'disabled',
        ...(!source.valid ? ['invalid'] : []),
      ),
  )
  const filtered = Boolean(filters.query || filters.selection || filters.state)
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
              sourceDistribution.count >= 2 && sourceDistribution.sum > 0 ? (
                <div className="space-y-2">
                  <p className="text-[11px] text-muted-foreground">Local source share</p>
                  <SegmentedBar
                    size="lg"
                    tooltipSide="bottom"
                    label="Imported torrents across local sources"
                    total={sourceDistribution.sum}
                    segments={sourceDistribution.segments.map((segment) => ({
                      id: segment.id,
                      label: segment.label,
                      inlineLabel: segment.source ? segment.label : 'Other sources',
                      value: segment.value,
                      color: segment.color,
                      detail: segment.source
                        ? `of ${number(sourceDistribution.sum)} local torrents · Click to browse`
                        : `of ${number(sourceDistribution.sum)} local torrents`,
                      onClick: segment.source
                        ? () =>
                            navigate(
                              `${filesExplorerPath}?${params({ provider: segment.source!.id })}`,
                            )
                        : undefined,
                    }))}
                  />
                </div>
              ) : undefined
            }
          >
            <StatisticItem
              label="Imported torrents"
              value={counts.totals ? counts.totals.imported : 'Not available'}
              loadingLabel={counts.isPending && !providers.isError ? 'Loading counts…' : undefined}
              to={filesExplorerPath}
            />
            <StatisticItem
              label="Awaiting completion"
              value={counts.totals ? counts.totals.awaiting_import : 'Not available'}
              loadingLabel={counts.isPending && !providers.isError ? 'Loading counts…' : undefined}
              to={routes.sources.indexers.torrents.history}
            />
          </StatisticGroup>
          <StatisticGroup
            title="Import activity"
            columns={2}
            footer={
              activityTotal > 0 ? (
                <SegmentedBar
                  size="sm"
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
              ) : undefined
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
      {providers.data && (items.length > 0 || filtered) && (
        <ListFilters
          filters={filters}
          entries={items}
          states={[
            { value: 'enabled', label: 'Enabled' },
            { value: 'disabled', label: 'Disabled' },
            { value: 'invalid', label: 'Needs fixing' },
          ]}
          count={visible.length}
          total={items.length}
        />
      )}
      {providers.data && !items.length && !filtered && <ResultCount total={0} label="sources" />}
      {providers.isPending ? (
        <Loading />
      ) : visible.length ? (
        <div className="space-y-3">
          {visible.some((source) => (counts.bySource.get(source.id)?.imported ?? 0) > 0) && (
            <IdentificationLegend
              activeStatus={activeCardStatus}
              onActiveChange={setActiveCardStatus}
            />
          )}
          <div className="grid items-stretch gap-4 md:grid-cols-2 xl:grid-cols-3">
            {visible.map((source) => (
              <section key={source.id} className="statistic-card flex h-full flex-col gap-3">
                <h2 className="section-title">
                  <Link className="data-link" to={sourceSettingsPath(source.id)} state={listState}>
                    {source.name || source.id}
                  </Link>
                </h2>
                <SourceTorrentStats
                  source={source.name || source.id}
                  counts={counts.bySource.get(source.id)}
                  unavailable={counts.isError}
                  totals={counts.totals}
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
            title={filtered ? 'No sources match these filters' : 'No sources configured'}
            description={
              filtered
                ? 'Clear the filters to see your other sources.'
                : 'Add a source to start importing.'
            }
            action={
              !filtered ? (
                <Button asChild variant="outline">
                  <Link to={routes.sources.indexers.torrents.settings}>
                    <GearSixIcon aria-hidden="true" />
                    Open Settings
                  </Link>
                </Button>
              ) : undefined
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
    queryKey: ['aiosource', 'information'],
    queryFn: ({ signal }) => api<InformationStatus>('/aiosource/information', { signal }),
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
  const automatic = Boolean(status?.config.auto_sync)
  const needsAttention = Boolean(
    status?.status.sync_error || status?.recovery_required || status?.status.recovery_started_at,
  )
  return (
    <CatalogStatisticsShell
      error={query.error}
      onRetry={() => void query.refetch()}
      isPending={query.isPending}
      ready={Boolean(status)}
    >
      {status && (
        <>
          <StatisticGroup title="Catalog overview" columns={2}>
            <StatisticItem label="Catalog entries" value={status.status.video_works} size="hero" />
            <StatisticItem
              label="Information pending"
              value={status.status.pending}
              size="hero"
              to={`${path}/history`}
            />
          </StatisticGroup>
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
              value={
                status.status.last_sync ? date(status.status.last_sync) : 'No completed update'
              }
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
                nextUpdate: status.automation.next_update,
              })}
              size="sm"
              to={`${path}/settings`}
            />
          </StatisticGroup>
        </>
      )}
    </CatalogStatisticsShell>
  )
}

function BookStatisticsPage() {
  const date = useDate()
  const [activeEntity, setActiveEntity] = useState<string | null>(null)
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
  const works = books?.works ?? 0
  const editions = books?.editions ?? 0
  const authors = books?.authors ?? 0
  const storedRecords = works + editions + authors
  const bookColors = {
    works: categoricalPalette[0],
    editions: categoricalPalette[1],
    authors: categoricalPalette[5],
  }
  return (
    <CatalogStatisticsShell
      error={query.error}
      onRetry={() => void query.refetch()}
      isPending={query.isPending}
      ready={Boolean(status)}
    >
      {status && (
        <>
          <StatisticGroup
            title="Catalog overview"
            columns={4}
            footer={
              storedRecords > 0 ? (
                <SegmentedBar
                  size="sm"
                  tooltipSide="bottom"
                  label="Stored Open Library records"
                  total={storedRecords}
                  activeId={activeEntity}
                  onActiveChange={setActiveEntity}
                  segments={[
                    {
                      id: 'works',
                      label: 'Catalog entries',
                      value: works,
                      color: bookColors.works,
                      detail: `of ${number(storedRecords)} stored records`,
                    },
                    {
                      id: 'editions',
                      label: 'Editions',
                      value: editions,
                      color: bookColors.editions,
                      detail: `of ${number(storedRecords)} stored records`,
                    },
                    {
                      id: 'authors',
                      label: 'Authors',
                      value: authors,
                      color: bookColors.authors,
                      detail: `of ${number(storedRecords)} stored records`,
                    },
                  ]}
                />
              ) : undefined
            }
          >
            <StatisticItem
              label="Catalog entries"
              value={works}
              indicator={storedRecords > 0 ? bookColors.works : undefined}
              dimmed={activeEntity !== null && activeEntity !== 'works'}
              onHighlight={
                works > 0 ? (active) => setActiveEntity(active ? 'works' : null) : undefined
              }
              tooltip={
                storedRecords > 0 ? (
                  <TooltipMetric
                    color={bookColors.works}
                    label="Catalog entries"
                    value={number(works)}
                    share={percentage(works, storedRecords)}
                    detail={`of ${number(storedRecords)} stored records`}
                  />
                ) : undefined
              }
            />
            <StatisticItem
              label="Editions"
              value={editions}
              indicator={storedRecords > 0 ? bookColors.editions : undefined}
              dimmed={activeEntity !== null && activeEntity !== 'editions'}
              onHighlight={
                editions > 0 ? (active) => setActiveEntity(active ? 'editions' : null) : undefined
              }
              tooltip={
                storedRecords > 0 ? (
                  <TooltipMetric
                    color={bookColors.editions}
                    label="Editions"
                    value={number(editions)}
                    share={percentage(editions, storedRecords)}
                    detail={`of ${number(storedRecords)} stored records`}
                  />
                ) : undefined
              }
            />
            <StatisticItem
              label="Authors"
              value={authors}
              indicator={storedRecords > 0 ? bookColors.authors : undefined}
              dimmed={activeEntity !== null && activeEntity !== 'authors'}
              onHighlight={
                authors > 0 ? (active) => setActiveEntity(active ? 'authors' : null) : undefined
              }
              tooltip={
                storedRecords > 0 ? (
                  <TooltipMetric
                    color={bookColors.authors}
                    label="Authors"
                    value={number(authors)}
                    share={percentage(authors, storedRecords)}
                    detail={`of ${number(storedRecords)} stored records`}
                  />
                ) : undefined
              }
            />
            <StatisticItem
              label="Information pending"
              value={books?.pending ?? 0}
              to={`${path}/history`}
            />
          </StatisticGroup>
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
  const [activeCleanup, setActiveCleanup] = useState<string | null>(null)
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
  const cleanupTotal = (status?.status.cleanup_pending ?? 0) + (status?.status.cleanup_failed ?? 0)
  return (
    <CatalogStatisticsShell
      error={query.error}
      onRetry={() => void query.refetch()}
      isPending={query.isPending}
      ready={Boolean(status)}
    >
      {status && (
        <>
          <DebridStatistics config={status.config} />
          {(Boolean(status.config.alldebrid_secret) || cleanupTotal > 0) && (
            <StatisticGroup
              title="AllDebrid temporary cleanup"
              columns={2}
              footer={
                cleanupTotal > 0 ? (
                  <SegmentedBar
                    size="sm"
                    tooltipSide="bottom"
                    label="AllDebrid temporary cleanup queue"
                    total={cleanupTotal}
                    activeId={activeCleanup}
                    onActiveChange={setActiveCleanup}
                    segments={[
                      {
                        id: 'pending',
                        label: 'Pending cleanup',
                        value: status.status.cleanup_pending,
                        color: chartColors.info,
                        detail: `of ${number(cleanupTotal)} tracked magnets`,
                      },
                      {
                        id: 'failed',
                        label: 'Needing attention',
                        value: status.status.cleanup_failed,
                        color: chartColors.danger,
                        detail: `of ${number(cleanupTotal)} tracked magnets`,
                      },
                    ]}
                  />
                ) : undefined
              }
            >
              <StatisticItem
                label="Pending cleanup"
                value={status.status.cleanup_pending}
                indicator={cleanupTotal > 0 ? chartColors.info : undefined}
                dimmed={activeCleanup !== null && activeCleanup !== 'pending'}
                onHighlight={
                  status.status.cleanup_pending > 0
                    ? (active) => setActiveCleanup(active ? 'pending' : null)
                    : undefined
                }
                tooltip={
                  cleanupTotal > 0 ? (
                    <TooltipMetric
                      color={chartColors.info}
                      label="Pending cleanup"
                      value={number(status.status.cleanup_pending)}
                      share={percentage(status.status.cleanup_pending, cleanupTotal)}
                    />
                  ) : undefined
                }
              />
              <StatisticItem
                label="Needing attention"
                value={status.status.cleanup_failed}
                indicator={cleanupTotal > 0 ? chartColors.danger : undefined}
                dimmed={activeCleanup !== null && activeCleanup !== 'failed'}
                onHighlight={
                  status.status.cleanup_failed > 0
                    ? (active) => setActiveCleanup(active ? 'failed' : null)
                    : undefined
                }
                tooltip={
                  cleanupTotal > 0 ? (
                    <TooltipMetric
                      color={chartColors.danger}
                      label="Needing attention"
                      value={number(status.status.cleanup_failed)}
                      share={percentage(status.status.cleanup_failed, cleanupTotal)}
                    />
                  ) : undefined
                }
              />
            </StatisticGroup>
          )}
          {status.status.cleanup_failed > 0 && (
            <p role="alert" className="notice notice-warning">
              Retry temporary magnet cleanup in{' '}
              <Link className="data-link" to={`${routes.debrid.settings}#maintenance`}>
                Settings
              </Link>
              .
            </p>
          )}
        </>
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
          <StatisticGroup
            title="Catalog overview"
            columns={games.processed > 0 ? 2 : 1}
            footer={
              games.processed > 0 && games.total > 0 ? (
                <ProgressMeter
                  label="Current update progress"
                  value={games.processed}
                  total={games.total}
                  color={chartColors.accent}
                />
              ) : undefined
            }
          >
            <StatisticItem label="Catalog entries" value={games.works} size="hero" />
            {games.processed > 0 && (
              <StatisticItem
                label="Processed in current update"
                value={games.processed}
                size="hero"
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
              />
            )}
          </StatisticGroup>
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
  const [activeIcon, setActiveIcon] = useState<string | null>(null)
  const [activeSource, setActiveSource] = useState<string | null>(null)
  const query = useCatalogControlsQuery((data) => Boolean(data?.software?.running))
  const status = query.data
  const software = status?.software
  const resetting =
    status?.maintenance?.status === 'running' &&
    (status.maintenance.scope === 'software' || status.maintenance.scope === 'metadata')
  const automatic = Boolean(status?.config.software_enabled)
  const needsAttention = Boolean(software?.error || software?.needs_full_import)
  const iconsMatched = software ? Math.min(software.icons, software.works) : 0
  const iconsMissing = software ? Math.max(0, software.works - iconsMatched) : 0
  const sourceEntriesTotal = software
    ? software.nvd_entries + software.winget_entries + software.homebrew_entries
    : 0
  const swColors = {
    nvd: categoricalPalette[0],
    winget: categoricalPalette[2],
    homebrew: categoricalPalette[3],
  }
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
            <StatisticGroup
              title="Catalog overview"
              columns={2}
              aside={
                software.works > 0 ? (
                  <DonutChart
                    label="Software icon coverage"
                    size={84}
                    strokeWidth={9}
                    total={software.works}
                    centerValue={percentage(iconsMatched, software.works)}
                    centerLabel="icons"
                    activeId={activeIcon}
                    onActiveChange={setActiveIcon}
                    segments={[
                      {
                        id: 'with-icon',
                        label: 'With icon',
                        shortLabel: 'icons',
                        value: iconsMatched,
                        color: chartColors.accent,
                        detail: `of ${number(software.works)} applications`,
                      },
                      {
                        id: 'without-icon',
                        label: 'Without icon',
                        shortLabel: 'no icon',
                        value: iconsMissing,
                        color: chartColors.neutralSoft,
                        detail: `of ${number(software.works)} applications`,
                      },
                    ]}
                  />
                ) : undefined
              }
            >
              <StatisticItem label="Applications" value={software.works} />
              <StatisticItem
                label="Software icons"
                value={software.icons}
                indicator={software.works > 0 ? chartColors.accent : undefined}
                dimmed={activeIcon !== null && activeIcon !== 'with-icon'}
                onHighlight={
                  iconsMatched > 0
                    ? (active) => setActiveIcon(active ? 'with-icon' : null)
                    : undefined
                }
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
              />
            </StatisticGroup>
            <StatisticGroup
              title="Source entries"
              columns={3}
              footer={
                sourceEntriesTotal > 0 ? (
                  <SegmentedBar
                    size="sm"
                    tooltipSide="bottom"
                    label="Software source entries breakdown"
                    total={sourceEntriesTotal}
                    activeId={activeSource}
                    onActiveChange={setActiveSource}
                    segments={[
                      {
                        id: 'nvd',
                        label: 'NVD CPE entries',
                        value: software.nvd_entries,
                        color: swColors.nvd,
                        detail: `of ${number(sourceEntriesTotal)} source entries`,
                      },
                      {
                        id: 'winget',
                        label: 'WinGet packages',
                        value: software.winget_entries,
                        color: swColors.winget,
                        detail: `of ${number(sourceEntriesTotal)} source entries`,
                      },
                      {
                        id: 'homebrew',
                        label: 'Homebrew Casks',
                        value: software.homebrew_entries,
                        color: swColors.homebrew,
                        detail: `of ${number(sourceEntriesTotal)} source entries`,
                      },
                    ]}
                  />
                ) : undefined
              }
            >
              <StatisticItem
                label="NVD CPE entries"
                value={software.nvd_entries}
                indicator={sourceEntriesTotal > 0 ? swColors.nvd : undefined}
                dimmed={activeSource !== null && activeSource !== 'nvd'}
                onHighlight={
                  software.nvd_entries > 0
                    ? (active) => setActiveSource(active ? 'nvd' : null)
                    : undefined
                }
                tooltip={
                  sourceEntriesTotal > 0 ? (
                    <TooltipMetric
                      color={swColors.nvd}
                      label="NVD CPE entries"
                      value={number(software.nvd_entries)}
                      share={percentage(software.nvd_entries, sourceEntriesTotal)}
                      detail={`of ${number(sourceEntriesTotal)} source entries`}
                    />
                  ) : undefined
                }
              />
              <StatisticItem
                label="WinGet packages"
                value={software.winget_entries}
                indicator={sourceEntriesTotal > 0 ? swColors.winget : undefined}
                dimmed={activeSource !== null && activeSource !== 'winget'}
                onHighlight={
                  software.winget_entries > 0
                    ? (active) => setActiveSource(active ? 'winget' : null)
                    : undefined
                }
                tooltip={
                  sourceEntriesTotal > 0 ? (
                    <TooltipMetric
                      color={swColors.winget}
                      label="WinGet packages"
                      value={number(software.winget_entries)}
                      share={percentage(software.winget_entries, sourceEntriesTotal)}
                      detail={`of ${number(sourceEntriesTotal)} source entries`}
                    />
                  ) : undefined
                }
              />
              <StatisticItem
                label="Homebrew Casks"
                value={software.homebrew_entries}
                indicator={sourceEntriesTotal > 0 ? swColors.homebrew : undefined}
                dimmed={activeSource !== null && activeSource !== 'homebrew'}
                onHighlight={
                  software.homebrew_entries > 0
                    ? (active) => setActiveSource(active ? 'homebrew' : null)
                    : undefined
                }
                tooltip={
                  sourceEntriesTotal > 0 ? (
                    <TooltipMetric
                      color={swColors.homebrew}
                      label="Homebrew Casks"
                      value={number(software.homebrew_entries)}
                      share={percentage(software.homebrew_entries, sourceEntriesTotal)}
                      detail={`of ${number(sourceEntriesTotal)} source entries`}
                    />
                  ) : undefined
                }
              />
            </StatisticGroup>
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
          <Disclosure title="Import details">
            <dl className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
              <div>
                <dt className="text-sm text-muted-foreground">Indexed selfh.st icons</dt>
                <dd className="mt-1 font-medium tabular-nums">{number(software.icons_indexed)}</dd>
              </div>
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
  const [activeCover, setActiveCover] = useState<string | null>(null)
  const query = useCatalogControlsQuery((data) => Boolean(data?.music?.running))
  const status = query.data
  const music = status?.music
  const resetting =
    status?.maintenance?.status === 'running' &&
    (status.maintenance.scope === 'music' || status.maintenance.scope === 'metadata')
  const automatic = Boolean(status?.config.musicbrainz_enabled)
  const needsAttention = Boolean(music?.error || music?.needs_export || music?.schema_unsupported)
  const coversMatched = music ? Math.min(music.covers, music.works) : 0
  const coversMissing = music ? Math.max(0, music.works - coversMatched) : 0
  return (
    <CatalogStatisticsShell
      error={query.error}
      onRetry={() => void query.refetch()}
      isPending={query.isPending}
      ready={Boolean(music)}
    >
      {music && (
        <>
          <StatisticGroup
            title="Catalog overview"
            columns={4}
            aside={
              music.works > 0 ? (
                <DonutChart
                  label="Cover art coverage"
                  size={88}
                  strokeWidth={9}
                  total={music.works}
                  centerValue={percentage(coversMatched, music.works)}
                  centerLabel="covered"
                  activeId={activeCover}
                  onActiveChange={setActiveCover}
                  segments={[
                    {
                      id: 'with-cover',
                      label: 'With cover art',
                      shortLabel: 'covered',
                      value: coversMatched,
                      color: chartColors.accent,
                      detail: `of ${number(music.works)} release groups`,
                    },
                    {
                      id: 'without-cover',
                      label: 'Without cover art',
                      shortLabel: 'no cover',
                      value: coversMissing,
                      color: chartColors.neutralSoft,
                      detail: `of ${number(music.works)} release groups`,
                    },
                  ]}
                />
              ) : undefined
            }
          >
            <StatisticItem label="Release groups" value={music.works} />
            <StatisticItem label="Releases" value={music.releases} />
            <StatisticItem label="Artists" value={music.artists} />
            <StatisticItem
              label="Cover Art Archive covers"
              value={music.covers}
              indicator={music.works > 0 ? chartColors.accent : undefined}
              dimmed={activeCover !== null && activeCover !== 'with-cover'}
              onHighlight={
                coversMatched > 0
                  ? (active) => setActiveCover(active ? 'with-cover' : null)
                  : undefined
              }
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
            />
          </StatisticGroup>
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
            <dl className="grid gap-4 sm:grid-cols-3">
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
              <div>
                <dt className="text-sm text-muted-foreground">Labels</dt>
                <dd className="mt-1 font-medium tabular-nums">{number(music.labels)}</dd>
              </div>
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
