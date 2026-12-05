import type { ReactNode } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link, Navigate, useLocation } from 'react-router-dom'
import {
  api,
  AUTO_REFRESH_INTERVAL,
  LIVE_REFRESH_INTERVAL,
  COLLECTION_REFRESH_INTERVAL,
} from '@/lib/api'
import { useListViewState } from '@/lib/detail-navigation'
import { routes } from '@/lib/routes'
import { filesExplorerPath, sourceSettingsPath } from '@/lib/source-navigation'
import type { Items, ProviderSummary } from '@/lib/types'
import type { CollectionOverview } from '@/lib/collection-types'
import type { Controls, InformationStatus } from '@/lib/aiosource-types'
import { Empty, ErrorNotice, Loading, PageHeader, ResultCount } from '@/components/common'
import { ListFilters, useListFilters } from '@/components/list-filters'
import { compareListNames } from '@/lib/list-view'
import { SourceTorrentStats, useSourceTorrentStats } from '@/components/source-torrent-stats'
import { Badge } from '@/components/ui/badge'
import { Disclosure } from '@/components/ui/disclosure'
import { StatisticGroup, StatisticItem } from '@/components/statistic'
import { Button } from '@/components/ui/button'
import { GearSixIcon } from '@phosphor-icons/react'
import { DebridStatistics } from '@/components/debrid-statistics'
import { number, useDate } from '@/lib/format'
import {
  bookSyncLabel,
  gameSyncLabel,
  metadataSyncLabel,
  musicSyncLabel,
  softwareSyncLabel,
} from '@/lib/information-sync'

export function SourceStatisticsPage() {
  const location = useLocation()
  const listState = useListViewState()
  const filters = useListFilters()
  const providers = useQuery({
    queryKey: ['providers'],
    queryFn: ({ signal }) => api<Items<ProviderSummary>>('/providers', { signal }),
  })
  const overview = useQuery({
    queryKey: ['collection-settings'],
    queryFn: ({ signal }) => api<CollectionOverview>('/settings/collections', { signal }),
    refetchInterval: COLLECTION_REFRESH_INTERVAL,
  })
  const items = (providers.data?.items ?? [])
    .filter((source) => !source.remote_catalog)
    .sort(compareListNames)
  const counts = useSourceTorrentStats(true)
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
  return (
    <div className="page">
      <PageHeader title="Statistics" />
      <ErrorNotice error={providers.error} retry={() => void providers.refetch()} />
      <ErrorNotice error={overview.error} retry={() => void overview.refetch()} />
      <ErrorNotice error={counts.error} retry={() => void counts.refetch()} />
      {overview.data && (
        <div className="grid gap-4 lg:grid-cols-2">
          <StatisticGroup title="Catalog" columns={2}>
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
          <StatisticGroup title="Import activity" columns={2}>
            <StatisticItem
              label="Running"
              value={overview.data.source_running}
              to={`${routes.sources.indexers.torrents.history}?status=running`}
            />
            <StatisticItem
              label="Queued"
              value={overview.data.source_queued}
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
        <div className="grid items-stretch gap-4 md:grid-cols-2 xl:grid-cols-3">
          {visible.map((source) => (
            <section key={source.id} className="statistic-card flex h-full flex-col gap-4">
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
              />
            </section>
          ))}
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
          <StatisticGroup title="Catalog overview" columns={4}>
            <StatisticItem label="Catalog entries" value={books?.works ?? 0} />
            <StatisticItem label="Editions" value={books?.editions ?? 0} />
            <StatisticItem label="Authors" value={books?.authors ?? 0} />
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
        <>
          <DebridStatistics config={status.config} />
          {(Boolean(status.config.alldebrid_secret) ||
            status.status.cleanup_pending > 0 ||
            status.status.cleanup_failed > 0) && (
            <StatisticGroup title="AllDebrid temporary cleanup" columns={2}>
              <StatisticItem label="Pending cleanup" value={status.status.cleanup_pending} />
              <StatisticItem label="Needing attention" value={status.status.cleanup_failed} />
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
          <StatisticGroup title="Catalog overview" columns={games.processed > 0 ? 2 : 1}>
            <StatisticItem label="Catalog entries" value={games.works} size="hero" />
            {games.processed > 0 && (
              <StatisticItem
                label="Processed in current update"
                value={games.processed}
                size="hero"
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
  const query = useCatalogControlsQuery((data) => Boolean(data?.software?.running))
  const status = query.data
  const software = status?.software
  const resetting =
    status?.maintenance?.status === 'running' &&
    (status.maintenance.scope === 'software' || status.maintenance.scope === 'metadata')
  const automatic = Boolean(status?.config.software_enabled)
  const needsAttention = Boolean(software?.error || software?.needs_full_import)
  return (
    <CatalogStatisticsShell
      error={query.error}
      onRetry={() => void query.refetch()}
      isPending={query.isPending}
      ready={Boolean(software)}
    >
      {software && (
        <>
          <StatisticGroup title="Catalog overview" columns={4}>
            <StatisticItem label="Applications" value={software.works} />
            <StatisticItem label="NVD CPE entries" value={software.nvd_entries} />
            <StatisticItem
              label="WinGet & Homebrew"
              value={software.winget_entries + software.homebrew_entries}
            />
            <StatisticItem label="Software icons" value={software.icons} />
          </StatisticGroup>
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
            <dl className="grid gap-4 sm:grid-cols-3">
              <div>
                <dt className="text-sm text-muted-foreground">WinGet packages</dt>
                <dd className="mt-1 font-medium tabular-nums">{number(software.winget_entries)}</dd>
              </div>
              <div>
                <dt className="text-sm text-muted-foreground">Homebrew Casks</dt>
                <dd className="mt-1 font-medium tabular-nums">
                  {number(software.homebrew_entries)}
                </dd>
              </div>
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
  const query = useCatalogControlsQuery((data) => Boolean(data?.music?.running))
  const status = query.data
  const music = status?.music
  const resetting =
    status?.maintenance?.status === 'running' &&
    (status.maintenance.scope === 'music' || status.maintenance.scope === 'metadata')
  const automatic = Boolean(status?.config.musicbrainz_enabled)
  const needsAttention = Boolean(music?.error || music?.needs_export || music?.schema_unsupported)
  return (
    <CatalogStatisticsShell
      error={query.error}
      onRetry={() => void query.refetch()}
      isPending={query.isPending}
      ready={Boolean(music)}
    >
      {music && (
        <>
          <StatisticGroup title="Catalog overview" columns={4}>
            <StatisticItem label="Release groups" value={music.works} />
            <StatisticItem label="Releases" value={music.releases} />
            <StatisticItem label="Artists" value={music.artists} />
            <StatisticItem label="Cover Art Archive covers" value={music.covers} />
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
