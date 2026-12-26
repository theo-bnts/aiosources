import { DetailPageHeader } from '@/app/navigation/detail-page-header'
import { QUERY_KEYS } from '@/lib/query-keys'
import { debridProviders, serviceNames } from '@/lib/debrid-providers'
import { FilterSelect } from '@/components/filter-select'
import {
  ResultCount,
  ClearFiltersButton,
  ListEmpty,
  ErrorNotice,
  Loading,
  Pager,
  RunStatusBadge,
} from '@/components/common'
import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link, Navigate, useLocation, useParams } from 'react-router'
import { ArrowRightIcon, GearSixIcon } from '@phosphor-icons/react'
import { cn } from '@/lib/utils'
import { api, AUTO_REFRESH_INTERVAL, params, LIVE_REFRESH_INTERVAL } from '@/lib/api'
import { chartColors } from '@/lib/charts'
import { identificationColors } from '@/lib/chart-categories'
import { messageText, number, percentage, statusLabels, useDate } from '@/lib/format'
import { SegmentedBar, TooltipMetric, type ChartSegment } from '@/components/charts'
import { useURLPagination } from '@/lib/pagination'
import { resetListView } from '@/lib/list-view'
import { useListViewState } from '@/app/navigation/detail-navigation'
import { useViewSearchParams } from '@/lib/use-view-search-params'
import type { Page } from '@/lib/types'
import type {
  OperationRun,
  OperationEvent,
  OperationStatus,
} from '@/features/activity/lib/operation-types'
import { providerSteps, providerErrors } from '@/lib/provider-call'
import { DownloadAction } from '@/features/catalog/components/catalog-download'
import {
  metadataHistoryPath,
  metadataOperationSection,
  metadataSections,
  type MetadataSection,
} from '@/app/navigation/metadata-navigation'
import { routes } from '@/app/navigation/routes'
import { Statistic } from '@/components/statistic'
import { Button } from '@/components/ui/button'
import { Badge } from '@/components/ui/badge'
import { Label } from '@/components/ui/label'
import {
  Table,
  TableHeader,
  TableRow,
  TableHead,
  TableBody,
  TableCell,
} from '@/components/ui/table'

type Section = 'metadata' | 'debrid'
const statuses: Record<OperationStatus, string> = {
  running: statusLabels.running,
  succeeded: statusLabels.succeeded,
  failed: statusLabels.failed,
  cancelled: statusLabels.cancelled,
  interrupted: 'Interrupted',
}
const kinds = {
  metadata: 'Information update',
  matching: 'Torrent identification',
  cache: 'Cache verification',
  cleanup: 'Temporary magnet cleanup',
  download: 'Download preparation',
}
const services: Record<string, string> = {
  igdb: 'IGDB',
  tmdb: 'TMDB',
  software: 'Software',
  openlibrary: 'Open Library',
  musicbrainz: 'MusicBrainz',
  local: 'Local identification',
  ...serviceNames,
}
const triggers = {
  manual: 'Manual',
  automatic: 'Automatic',
  playback: 'Playback request',
  trusted: 'Trusted user',
  public: 'Public visitor',
}
const phases: Record<string, string> = {
  ...providerSteps,

  configuration: 'Starting',
  changes: 'Downloading information changes',
  inventory: 'Importing film & series inventory',
  game_initial: 'Importing game information',
  game_changes: 'Updating game information',
  game_reconciliation: 'Reconciling game catalog',
  book_import: 'Importing book information',
  book_import_editions: 'Selecting book editions',
  book_import_redirects: 'Importing related redirects',
  book_import_works: 'Importing selected books',
  book_import_authors: 'Importing related authors',
  book_changes: 'Tracking book changes',
  book_details: 'Updating book information',
  book_reconciliation: 'Reconciling book catalog',
  music_snapshot: 'Checking latest MusicBrainz export',
  music_dump: 'Importing MusicBrainz core dump',
  music_covers: 'Importing Cover Art Archive index',
  music_projecting: 'Building music catalog',
  music_cleanup: 'Pruning obsolete music entries',
  music_replication: 'Applying Live Data Feed packets',
  software_nvd_meta: 'Checking NIST NVD CPE feed',
  software_nvd_dump: 'Importing NIST NVD CPE snapshot',
  software_nvd_incremental: 'Applying NIST NVD CPE updates',
  software_winget: 'Importing Microsoft WinGet packages',
  software_homebrew: 'Importing Homebrew Casks',
  software_winget_icons: 'Importing Microsoft WinGet icons',
  software_caskflow_icons: 'Importing CaskFlow icons',
  software_wikidata_icons: 'Importing Wikidata icons',
  // Kept for the history of versions up to 2.6.
  software_icons: 'Importing software icons index',
  software_merging: 'Merging software sources',
  software_projecting: 'Building software catalog',
  software_cleanup: 'Pruning obsolete software entries',
  up_to_date: 'Up to date',
  completed: 'Completed',
  details: 'Updating film & series information',
  identification: 'Identifying torrents',
  correspondences: 'Linking release correspondences',
  availability: 'Verifying cache availability',
  cleanup: 'Cleaning temporary magnets',
  storage: 'Saving information',
  download: 'Preparing download',
  waiting: 'Waiting for debrid',
  ready: 'Download ready',
  succeeded: statusLabels.succeeded,
  failed: statusLabels.failed,
  cancelled: statusLabels.cancelled,
  interrupted: 'Interrupted',
}
const resultLabels: Record<string, string> = {
  matched: 'Identified',
  ambiguous: 'Needs review',
  unmatched: 'Not identified',
  correspondence_groups: 'Correspondence groups',
  correspondence_enriched: 'Enriched torrents',
  packets_applied: 'Live Data Feed packets applied',
  export_checked: 'Export snapshot checked',
  nvd_checked: 'NVD feed checked',
  sources_synced: 'Software sources updated',
  nvd_incremental: 'NVD incremental update applied',
  full_import: 'Full NVD snapshot imported',
  cached: 'Cached',
  uncached: 'Not cached',
  cleaned: 'Cleaned up',
  snapshot_checked: 'Cleanup records checked',
}

function resultLabel(service: OperationRun['service'], key: string) {
  if (key === 'snapshot_checked' && service === 'software') return 'NVD feed checked'
  return resultLabels[key] || key
}

function isProviderCallEvent(event: OperationEvent) {
  return (
    event.phase.startsWith('provider_') ||
    Boolean(event.http_status || event.duration_ms || event.error_code)
  )
}

function OperationBadge({ run }: { run: OperationRun }) {
  return run.kind === 'download' && run.phase === 'waiting' && run.status === 'succeeded' ? (
    <Badge variant="info">Preparing</Badge>
  ) : run.status === 'interrupted' ? (
    <Badge variant="warning">Interrupted</Badge>
  ) : (
    <RunStatusBadge run={{ status: run.status, cancel_requested: false, pause_requested: false }} />
  )
}

export function OperationHistoryPage({
  section,
  metadataSection,
}:
  | { section: 'metadata'; metadataSection: MetadataSection }
  | {
      section: 'debrid'
      metadataSection?: never
    }) {
  const listState = useListViewState()
  const [search, setSearch] = useViewSearchParams()
  const pagination = useURLPagination()
  const { limit, offset } = pagination
  const kind = metadataSection
    ? metadataSection === 'identification'
      ? 'matching'
      : 'metadata'
    : search.get('kind') || ''
  const service = metadataSection
    ? metadataSections[metadataSection].service
    : search.get('service') || ''
  const status = search.get('status') || ''
  const historyPath = metadataSection ? metadataHistoryPath(metadataSection) : routes.debrid.history
  const filtered = Boolean(status || (!metadataSection && (kind || service)))
  const date = useDate()
  const query = useQuery({
    queryKey: [...QUERY_KEYS.operationHistory, section, kind, service, status, offset, limit],
    queryFn: ({ signal }) =>
      api<Page<OperationRun>>(
        `/operations?${params({ group: section, kind, service, status, offset, limit })}`,
        { signal },
      ),
    refetchInterval: (current) =>
      current.state.data?.items?.some((item) => item.status === 'running')
        ? LIVE_REFRESH_INTERVAL()
        : AUTO_REFRESH_INTERVAL(),
    placeholderData: (previousData, previousQuery) =>
      previousQuery?.queryKey[1] === section &&
      (!metadataSection ||
        (previousQuery?.queryKey[2] === kind && previousQuery?.queryKey[3] === service))
        ? previousData
        : undefined,
  })
  function filter(key: string, value: string) {
    const next = new URLSearchParams(search)
    value ? next.set(key, value) : next.delete(key)
    next.delete('offset')
    setSearch(next, { flushSync: true, preventScrollReset: true })
  }
  return (
    <div className="page">
      <div className="filter-panel toolbar items-end">
        {!metadataSection && (
          <div className="field filter-field">
            <Label htmlFor="operation-type">Service</Label>
            <FilterSelect
              id="operation-type"
              label="Service"
              allLabel="All services"
              value={service}
              onChange={(value) => filter('service', value)}
              options={debridProviders.map((provider) => ({
                value: provider.id,
                label: provider.name,
              }))}
            />
          </div>
        )}
        {section === 'debrid' && (
          <div className="field filter-field">
            <Label htmlFor="debrid-operation-kind">Operation</Label>
            <FilterSelect
              id="debrid-operation-kind"
              label="Operation"
              allLabel="All operations"
              value={kind}
              onChange={(value) => filter('kind', value)}
              options={[
                { value: 'cache', label: 'Cache verifications' },
                { value: 'download', label: 'Download preparations' },
                { value: 'cleanup', label: 'Temporary magnet cleanup' },
              ]}
            />
          </div>
        )}
        <div className="field filter-field">
          <Label htmlFor="operation-status">Status</Label>
          <FilterSelect
            id="operation-status"
            label="Status"
            allLabel="All statuses"
            value={status}
            onChange={(value) => filter('status', value)}
            options={Object.entries(statuses).map(([value, label]) => ({ value, label }))}
          />
        </div>
        <ClearFiltersButton
          active={filtered}
          onClear={() => setSearch(resetListView(search, ['kind', 'service', 'status']))}
        />
      </div>
      <ErrorNotice error={query.error} retry={() => void query.refetch()} />
      {query.isPending ? (
        <Loading />
      ) : (
        query.data && (
          <div
            className={cn(
              'space-y-7 transition-opacity duration-150',
              query.isPlaceholderData && query.isFetching && 'opacity-70',
            )}
          >
            <ResultCount total={query.data.total} label="operations" />
            {query.data.items?.length ? (
              <div className="table-frame">
                <Table stacked>
                  <TableHeader>
                    <TableRow>
                      <TableHead>Operation / run</TableHead>
                      <TableHead>Service / trigger</TableHead>
                      <TableHead>Status</TableHead>
                      <TableHead>Records</TableHead>
                      <TableHead>Errors</TableHead>
                      <TableHead>Created</TableHead>
                      <TableHead>
                        <span className="sr-only">Open</span>
                      </TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {query.data.items.map((run) => (
                      <TableRow key={run.id}>
                        <TableCell className="min-w-52 max-w-xl wrap-anywhere whitespace-normal">
                          <Link
                            className="data-link font-medium"
                            to={`${historyPath}/${encodeURIComponent(run.id)}`}
                            state={listState}
                          >
                            {kinds[run.kind]}
                          </Link>
                          <p className="mono mt-1 text-muted-foreground">{run.id.slice(0, 8)}</p>
                          {run.resource && (
                            <p className="mt-1 text-xs text-muted-foreground">{run.resource}</p>
                          )}
                        </TableCell>
                        <TableCell className="text-xs text-muted-foreground">
                          {services[run.service]}
                          <p className="mt-1">{triggers[run.trigger]}</p>
                        </TableCell>
                        <TableCell className="whitespace-normal">
                          <OperationBadge run={run} />
                          {run.error && (
                            <p
                              className={`notice notice-compact mt-2 max-w-sm ${run.status === 'failed' ? 'notice-error' : 'notice-warning'}`}
                            >
                              {messageText(run.error)}
                            </p>
                          )}
                        </TableCell>
                        <TableCell label="Records" className="font-mono text-xs">
                          {number(run.processed)}
                        </TableCell>
                        <TableCell label="Errors" className="font-mono text-xs">
                          {number(run.errors)}
                        </TableCell>
                        <TableCell label="Created" className="text-xs text-muted-foreground">
                          {date(run.created_at)}
                        </TableCell>
                        <TableCell className="max-md:hidden">
                          <Button variant="ghost" size="icon" asChild>
                            <Link
                              to={`${historyPath}/${encodeURIComponent(run.id)}`}
                              state={listState}
                              aria-label={`Open run ${run.id}`}
                            >
                              <ArrowRightIcon aria-hidden="true" />
                            </Link>
                          </Button>
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>
            ) : (
              <ListEmpty
                title="No runs in this view"
                description="New operations will appear here."
                filtered={filtered}
                offset={offset}
                onFirstPage={() => setSearch(resetListView(search))}
                action={
                  !filtered ? (
                    <Button asChild variant="outline">
                      <Link
                        to={
                          metadataSection
                            ? metadataSections[metadataSection].settings
                            : routes.debrid.settings
                        }
                      >
                        <GearSixIcon aria-hidden="true" />
                        Open Settings
                      </Link>
                    </Button>
                  ) : undefined
                }
              />
            )}
            <Pager
              total={query.data.total}
              limit={query.data.limit}
              offset={query.data.offset}
              busy={query.isFetching}
              onChange={pagination.setOffset}
            />
          </div>
        )
      )}
    </div>
  )
}

export function OperationDetailPage({
  section,
  metadataSection,
}: {
  section: Section
  metadataSection?: MetadataSection
}) {
  const { id } = useParams()
  const location = useLocation()
  const currentHistoryPath = metadataSection
    ? metadataHistoryPath(metadataSection)
    : section === 'debrid'
      ? routes.debrid.history
      : '/metadata/history'
  const backHistoryPath = metadataSection
    ? metadataHistoryPath(metadataSection)
    : section === 'debrid'
      ? routes.debrid.history
      : routes.metadata.catalogs.videos.history
  const pagination = useURLPagination()
  const { limit, offset } = pagination
  const date = useDate()
  const run = useQuery({
    queryKey: QUERY_KEYS.operation(id),
    enabled: Boolean(id),
    queryFn: ({ signal }) =>
      api<OperationRun>(`/operations/${encodeURIComponent(id!)}`, { signal }),
    refetchInterval: (current) =>
      current.state.data?.status === 'running' ? LIVE_REFRESH_INTERVAL() : false,
  })
  const targetHistory = run.data
    ? run.data.kind === 'metadata' || run.data.kind === 'matching'
      ? metadataHistoryPath(metadataOperationSection(run.data.kind, run.data.service))
      : routes.debrid.history
    : currentHistoryPath
  const events = useQuery({
    // The end of the operation asks once more: its last events carry the reason.
    queryKey: [...QUERY_KEYS.operationEvents(id), run.data?.status === 'running', offset, limit],
    queryFn: ({ signal }) =>
      api<Page<OperationEvent>>(
        `/operations/${encodeURIComponent(id!)}/events?${params({ offset, limit })}`,
        { signal },
      ),
    refetchInterval: () => (run.data?.status === 'running' ? LIVE_REFRESH_INTERVAL() : false),
    enabled: Boolean(id && run.data && targetHistory === currentHistoryPath),
    placeholderData: (previousData, previousQuery) =>
      previousQuery?.queryKey[1] === id ? previousData : undefined,
  })
  const [activeOutcome, setActiveOutcome] = useState<string | null>(null)
  const result = run.data
  const breakdown: {
    label: string
    segments: ChartSegment[]
    total: number
    colorByLabel: Map<string, { id: string; color: string }>
  } | null = (() => {
    if (!result) return null
    const r = result.results
    if (result.kind === 'matching') {
      const matched = r.matched ?? 0
      const ambiguous = r.ambiguous ?? 0
      const unmatched = r.unmatched ?? 0
      const total = matched + ambiguous + unmatched
      if (total <= 0) return null
      const colorByLabel = new Map<string, { id: string; color: string }>([
        ['Identified', { id: 'matched', color: identificationColors.matched }],
        ['Needs review', { id: 'ambiguous', color: identificationColors.ambiguous }],
        ['Not identified', { id: 'unmatched', color: identificationColors.unmatched }],
      ])
      return {
        label: 'Identification operation results',
        total,
        colorByLabel,
        segments: [
          {
            id: 'matched',
            label: 'Identified',
            value: matched,
            color: identificationColors.matched,
          },
          {
            id: 'ambiguous',
            label: 'Needs review',
            value: ambiguous,
            color: identificationColors.ambiguous,
          },
          {
            id: 'unmatched',
            label: 'Not identified',
            value: unmatched,
            color: identificationColors.unmatched,
          },
        ],
      }
    }
    if (result.kind === 'cache') {
      const cached = r.cached ?? 0
      const uncached = r.uncached ?? 0
      const total = cached + uncached
      if (total <= 0) return null
      const colorByLabel = new Map<string, { id: string; color: string }>([
        ['Cached', { id: 'cached', color: chartColors.positive }],
        ['Not cached', { id: 'uncached', color: chartColors.neutral }],
      ])
      return {
        label: 'Cache verification results',
        total,
        colorByLabel,
        segments: [
          { id: 'cached', label: 'Cached', value: cached, color: chartColors.positive },
          { id: 'uncached', label: 'Not cached', value: uncached, color: chartColors.neutral },
        ],
      }
    }
    return null
  })()
  if (result && targetHistory !== currentHistoryPath)
    return (
      <Navigate
        to={`${targetHistory}/${encodeURIComponent(result.id)}${location.search}${location.hash}`}
        state={location.state}
        replace
      />
    )
  return (
    <div className="page">
      <DetailPageHeader
        title={result ? kinds[result.kind] : 'Operation'}
        back={{ to: backHistoryPath, label: 'History' }}
      />
      <ErrorNotice
        error={run.error}
        retry={() => void run.refetch()}
        scope={result ? 'form' : 'blocking'}
      />
      {run.isPending ? (
        <Loading />
      ) : (
        result && (
          <>
            <div className="flex flex-wrap items-center gap-3">
              <OperationBadge run={result} />
              <span className="text-sm text-muted-foreground">
                {services[result.service]} · {triggers[result.trigger]}
              </span>
              <span className="mono text-muted-foreground">{result.id}</span>
            </div>
            {result.error && (
              <p
                role={result.status === 'failed' ? 'alert' : 'status'}
                className={`notice ${result.status === 'failed' ? 'notice-error' : 'notice-warning'}`}
              >
                {messageText(result.error)}
              </p>
            )}
            {result.download && (
              <section className="section-card" aria-label="Download">
                <h2 className="section-title">Download</h2>
                <DownloadAction
                  key={result.id}
                  workID={String(result.download.work_id)}
                  selection={result.download.input}
                  service={{
                    service: result.download.input.service,
                    state: 'unknown',
                    can_add: false,
                  }}
                  release={{
                    occurrence_id: result.download.input.occurrence_id,
                    fingerprint: result.download.input.fingerprint,
                    title: '',
                    provider: '',
                    size: 0,
                    languages: [],
                    services: [],
                  }}
                  operationID={result.id}
                  preparing={result.phase === 'waiting' && result.status === 'succeeded'}
                />
              </section>
            )}
            <dl className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
              {Object.entries({
                'Records processed': result.processed,
                Errors: result.errors,
                Created: date(result.created_at),
                Finished: result.finished_at ? date(result.finished_at) : 'In progress',
                'Last recorded step': phases[result.phase] || result.phase,
                'Last checkpoint': date(result.updated_at),
                ...Object.fromEntries(
                  Object.entries(result.results).map(([key, value]) => [
                    resultLabel(result.service, key),
                    value,
                  ]),
                ),
                ...(result.resource ? { Resource: result.resource } : {}),
              }).map(([label, value]) => {
                const match = breakdown?.colorByLabel.get(label)
                const numericValue = typeof value === 'number' ? value : 0
                return (
                  <Statistic
                    key={label}
                    label={label}
                    value={value}
                    size={typeof value === 'number' ? 'default' : 'sm'}
                    indicator={match?.color}
                    dimmed={Boolean(match && activeOutcome !== null && activeOutcome !== match.id)}
                    onHighlight={
                      match && numericValue > 0
                        ? (active) => setActiveOutcome(active ? match.id : null)
                        : undefined
                    }
                    tooltip={
                      match && breakdown ? (
                        <TooltipMetric
                          color={match.color}
                          label={label}
                          value={number(numericValue)}
                          share={percentage(numericValue, breakdown.total)}
                          detail={`of ${number(breakdown.total)} checked`}
                        />
                      ) : undefined
                    }
                    help={
                      label === 'Errors' ? (
                        <>
                          {' '}
                          Counts show the last recorded progress for this attempt. Unidentified
                          torrents and uncached torrents are results, not errors. Stopping or
                          restarting preserves saved data; pending work follows the existing
                          automatic retry settings.{' '}
                        </>
                      ) : undefined
                    }
                  />
                )
              })}
            </dl>
            {breakdown && (
              <SegmentedBar
                tooltipSide="bottom"
                label={breakdown.label}
                total={breakdown.total}
                activeId={activeOutcome}
                onActiveChange={setActiveOutcome}
                segments={breakdown.segments.map((segment) => ({
                  ...segment,
                  detail: `of ${number(breakdown.total)} checked`,
                }))}
              />
            )}

            {result.kind === 'metadata' && result.errors > 0 && result.status === 'succeeded' && (
              <p className="notice notice-warning" role="status">
                {result.service === 'openlibrary'
                  ? 'Some book records were invalid or too large to import. Other book information remains available.'
                  : 'The pass completed with deferred work. Failed information requests remain available for a later retry.'}
              </p>
            )}
            <section className="space-y-4" aria-label="Operation events">
              <h2 className="section-title">Events</h2>
              <ErrorNotice error={events.error} retry={() => void events.refetch()} />
              {events.isPending ? (
                <Loading />
              ) : (
                events.data && (
                  <div
                    className={cn(
                      'space-y-4 transition-opacity duration-150',
                      events.isPlaceholderData && events.isFetching && 'opacity-70',
                    )}
                  >
                    <ResultCount total={events.data.total} label="events" />
                    {events.data.items?.length ? (
                      <div className="table-frame">
                        <Table>
                          <TableHeader>
                            <TableRow>
                              <TableHead>Time</TableHead>
                              <TableHead>Step</TableHead>
                              <TableHead>Records</TableHead>
                              <TableHead>Errors</TableHead>
                            </TableRow>
                          </TableHeader>
                          <TableBody>
                            {events.data.items?.map((event) => {
                              const providerCall = isProviderCallEvent(event)
                              return (
                                <TableRow key={event.id}>
                                  <TableCell className="text-xs text-muted-foreground">
                                    {date(event.created_at)}
                                  </TableCell>
                                  <TableCell>
                                    {providerCall
                                      ? providerSteps[event.phase] ||
                                        phases[event.phase] ||
                                        event.phase
                                      : phases[event.phase] ||
                                        providerSteps[event.phase] ||
                                        event.phase}
                                    {providerCall && (
                                      <p className="help mt-1">
                                        {number(event.duration_ms || 0)} ms
                                        {event.http_status ? ` · HTTP ${event.http_status}` : ''}
                                        {event.error_code
                                          ? ` · ${providerErrors[event.error_code] ?? 'Provider error'}`
                                          : ''}
                                      </p>
                                    )}
                                  </TableCell>
                                  <TableCell className="font-mono text-xs">
                                    {providerCall && event.processed === 0
                                      ? '—'
                                      : number(event.processed)}
                                  </TableCell>
                                  <TableCell className="font-mono text-xs">
                                    {number(event.errors)}
                                  </TableCell>
                                </TableRow>
                              )
                            })}
                          </TableBody>
                        </Table>
                      </div>
                    ) : (
                      <ListEmpty
                        title={offset ? 'No events on this page' : 'No events recorded yet'}
                        description="Events appear as progress is recorded. Older operations may have no retained events."
                        offset={offset}
                        onFirstPage={() => pagination.setOffset(0)}
                      />
                    )}
                    <Pager
                      total={events.data.total}
                      limit={events.data.limit}
                      offset={events.data.offset}
                      busy={events.isFetching}
                      onChange={pagination.setOffset}
                    />
                  </div>
                )
              )}
            </section>
          </>
        )
      )}
    </div>
  )
}
