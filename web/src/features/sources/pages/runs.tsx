import { DetailPageHeader } from '@/app/navigation/detail-page-header'
import { QUERY_KEYS } from '@/lib/query-keys'
import { useProviders } from '@/lib/use-shared-queries'
import { InfoTip } from '@/components/ui/info-tip'
import {
  ArrowRightIcon,
  FileTextIcon,
  GearSixIcon,
  GitDiffIcon,
  PauseIcon,
  PlayIcon,
  PulseIcon,
  StopIcon,
  TrashIcon,
} from '@phosphor-icons/react'
import { compareListNames, resetListView } from '@/lib/list-view'
import { rawPagePath, routes, runDetailPath } from '@/app/navigation/routes'
import { sourceSettingsPath } from '@/app/navigation/source-navigation'
import {
  ResultCount,
  ConfirmAction,
  ErrorNotice,
  Loading,
  PageHeader,
  Pager,
  RunStatusBadge,
  ClearFiltersButton,
  ListEmpty,
} from '@/components/common'
import { useRef } from 'react'
import { FilterSelect } from '@/components/filter-select'
import { keepPreviousData, useMutation, useQuery } from '@tanstack/react-query'
import { Link, Navigate, useLocation, useParams } from 'react-router-dom'
import { cn } from '@/lib/utils'

import {
  api,
  params,
  queryClient,
  refreshData,
  AUTO_REFRESH_INTERVAL,
  COLLECTION_REFRESH_INTERVAL,
} from '@/lib/api'
import { useSourceNames } from '@/lib/source-names'
import type { Page, Run, RunEvent } from '@/lib/types'
import { messageText, useDate, runModeLabel, number, percentage, statusLabels } from '@/lib/format'
import { chartColors } from '@/lib/charts'
import { ProgressMeter, TooltipMetric } from '@/components/charts'
import {
  formatIdentificationStatuses,
  formatMetadataFiltersSummary,
} from '@/features/metadata/lib/metadata-filters'
import { useURLPagination } from '@/lib/pagination'
import { useListViewState } from '@/app/navigation/detail-navigation'
import { useViewSearchParams } from '@/lib/use-view-search-params'
import { Button } from '@/components/ui/button'
import { Disclosure } from '@/components/ui/disclosure'
import { Badge } from '@/components/ui/badge'
import { Label } from '@/components/ui/label'
import { Tabs, TabsList, TabsTrigger, TabsContent } from '@/components/ui/tabs'
import {
  Table,
  TableHeader,
  TableRow,
  TableHead,
  TableBody,
  TableCell,
} from '@/components/ui/table'
import { RawTableView } from '@/features/sources/components/runs/raw-table-view'
import type { RunChanges } from '@/features/activity/lib/history-types'
import { decodeSearchJSON } from '@/features/sources/lib/search-json'
import { RunChangesList, RunPublicationCounts } from '@/features/sources/components/torrent-history'
import { RunFailureDiagnostic } from '@/features/sources/components/run-diagnostics'
import { Statistic } from '@/components/statistic'

export function RunsTable({ runs, remote = false }: { runs: Run[]; remote?: boolean }) {
  const sourceName = useSourceNames()
  const date = useDate()
  const listState = useListViewState()
  return (
    <div className="table-frame">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{remote ? 'Catalog / run' : 'Source / run'}</TableHead>
            <TableHead>Mode / trigger</TableHead>
            <TableHead>Status</TableHead>
            <TableHead>Pages</TableHead>
            <TableHead>Records</TableHead>
            <TableHead>Created</TableHead>
            <TableHead>
              <span className="sr-only">Open</span>
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {runs.map((run) => (
            <TableRow key={run.id}>
              <TableCell>
                <Link
                  className="data-link font-medium"
                  to={runDetailPath(run.id, remote)}
                  state={listState}
                >
                  {sourceName(run.provider_id, run.provider_name)}
                </Link>
                <p className="mono mt-1 text-muted-foreground">{run.id.slice(0, 8)}</p>
              </TableCell>
              <TableCell className="text-xs text-muted-foreground">
                {runModeLabel(run)}
                <p className="mt-1">{run.trigger === 'scheduled' ? 'Scheduled' : 'Manual'}</p>
              </TableCell>
              <TableCell>
                <RunStatusBadge run={run} />
              </TableCell>
              <TableCell className="font-mono text-xs">{number(run.pages)}</TableCell>
              <TableCell className="font-mono text-xs">
                {number(run.distinct_records)}
                {run.errors > 0 && (
                  <p className="mt-1 text-muted-foreground">
                    {number(run.errors)} historical error{run.errors > 1 ? 's' : ''}
                  </p>
                )}
              </TableCell>
              <TableCell className="text-xs text-muted-foreground">
                {date(run.created_at)}
              </TableCell>
              <TableCell>
                <Button variant="ghost" size="icon-sm" asChild>
                  <Link
                    to={runDetailPath(run.id, remote)}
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
  )
}

export function RunsPage({ remote = false }: { remote?: boolean }) {
  const [search, setSearch] = useViewSearchParams()
  const provider = search.get('provider') ?? ''
  const status = search.get('status') ?? ''
  const pagination = useURLPagination()
  const { limit, offset } = pagination
  const runs = useQuery({
    queryKey: [...QUERY_KEYS.runs, remote, provider, status, offset, limit],
    queryFn: ({ signal }) =>
      api<Page<Run>>(
        `/runs?${params({ source_kind: remote ? 'remote' : 'source', provider, status, offset, limit })}`,
        { signal },
      ),
    placeholderData: (previousData, previousQuery) =>
      previousQuery?.queryKey[1] === remote ? previousData : undefined,
  })
  const providers = useProviders()
  const sources = providers.data?.items
    ?.filter((item) => Boolean(item.remote_catalog) === remote)
    .sort(compareListNames)
  function filter(key: string, value: string) {
    const next = new URLSearchParams(search)
    value ? next.set(key, value) : next.delete(key)
    next.delete('offset')
    setSearch(next, { flushSync: true, preventScrollReset: true })
  }
  return (
    <div className="page">
      <PageHeader title="History" />
      <div className="filter-panel toolbar items-end">
        <div className="field filter-field">
          <Label htmlFor="run-provider">{remote ? 'Remote catalog' : 'Source'}</Label>
          <FilterSelect
            id="run-provider"
            label={remote ? 'Remote catalog' : 'Source'}
            allLabel={remote ? 'All remote catalogs' : 'All sources'}
            value={provider}
            onChange={(value) => filter('provider', value)}
            options={(sources ?? []).map((item) => ({
              value: item.id,
              label: item.name || item.id,
            }))}
          />
        </div>
        <div className="field filter-field">
          <Label htmlFor="run-status">Status</Label>
          <FilterSelect
            id="run-status"
            label="Status"
            allLabel="All statuses"
            value={status}
            onChange={(value) => filter('status', value)}
            options={Object.entries(statusLabels).map(([value, label]) => ({ value, label }))}
          />
        </div>
        <ClearFiltersButton
          active={Boolean(provider || status)}
          onClear={() => setSearch(resetListView(search, ['provider', 'status']))}
        />
      </div>
      <ErrorNotice error={providers.error} retry={() => void providers.refetch()} />
      <ErrorNotice error={runs.error} retry={() => void runs.refetch()} />
      {runs.isPending ? (
        <Loading />
      ) : (
        runs.data && (
          <div
            className={cn(
              'space-y-7 transition-opacity duration-150',
              runs.isPlaceholderData && runs.isFetching && 'opacity-70',
            )}
          >
            <ResultCount total={runs.data.total} label="runs" />
            {runs.data.items?.length ? (
              <RunsTable runs={runs.data.items} remote={remote} />
            ) : (
              <ListEmpty
                title="No runs in this view"
                description={
                  remote
                    ? 'Start an import from Remote catalogs → Settings.'
                    : 'Start a preview from an enabled source to inspect data before importing it.'
                }
                filtered={Boolean(provider || status)}
                offset={offset}
                onFirstPage={() => setSearch(resetListView(search))}
                action={
                  !provider && !status ? (
                    <Button asChild variant="outline">
                      <Link
                        to={
                          remote
                            ? routes.sources.remoteCatalogs.settings
                            : routes.sources.indexers.torrents.settings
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
              total={runs.data.total}
              limit={runs.data.limit}
              offset={runs.data.offset}
              busy={runs.isFetching}
              onChange={pagination.setOffset}
            />
          </div>
        )
      )}
    </div>
  )
}

type RunAction = 'pause' | 'cancel' | 'resume' | 'discard-preparation'

function requiresManualResume(run: Run) {
  return run.pause_requested || ['manual', 'quota', 'no_progress'].includes(run.pause_reason ?? '')
}

function RunControls({
  run,
  pending,
  onAction,
}: {
  run: Run
  pending?: RunAction
  onAction: (action: RunAction) => Promise<Run>
}) {
  const active = run.status === 'running' || run.status === 'queued'
  const resumable = ['paused', 'failed', 'cancelled'].includes(run.status)
  const pausing = run.pause_requested || pending === 'pause'
  const cancelling = run.cancel_requested || pending === 'cancel'
  const canHold =
    (run.status === 'paused' || (run.status === 'failed' && run.retry_failed)) &&
    !requiresManualResume(run) &&
    (run.trigger === 'scheduled' || run.pause_reason === 'interrupted')
  return (
    <>
      {(active || canHold || (run.status === 'paused' && pending === 'pause')) && (
        <Button
          variant="warning"
          disabled={pausing || cancelling || pending === 'resume'}
          loading={pending === 'pause'}
          title={
            canHold
              ? 'Prevent scheduled continuation until you explicitly resume this run.'
              : 'Finish and save the current page, then wait for you to resume.'
          }
          onClick={() => void onAction('pause').catch(() => undefined)}
        >
          <PauseIcon aria-hidden="true" />
          {run.pause_requested ? 'Pausing…' : canHold ? 'Keep paused' : 'Pause'}
        </Button>
      )}
      {(active ||
        run.status === 'paused' ||
        (run.status === 'failed' && (run.pause_requested || run.retry_failed))) && (
        <ConfirmAction
          title={
            active
              ? 'Cancel this run?'
              : run.status === 'failed'
                ? 'Cancel this scheduled retry?'
                : 'Cancel this held run?'
          }
          description={
            active
              ? 'The current request will be interrupted. Validated pages and the resume point will be preserved. Cancellation becomes final when the worker confirms it.'
              : 'The saved resume point and prepared catalog data are preserved. Cancelling releases this run’s hold, allowing future scheduled runs to use the current source configuration.'
          }
          label={active ? 'Request cancellation' : 'Cancel run'}
          variant="destructive"
          trigger={
            <Button
              variant="destructive"
              disabled={cancelling || pending === 'resume'}
              loading={pending === 'cancel'}
            >
              <StopIcon aria-hidden="true" />
              {run.cancel_requested ? 'Cancellation requested' : 'Cancel'}
            </Button>
          }
          action={() => onAction('cancel')}
        />
      )}
      {resumable && (
        <ConfirmAction
          title="Resume this run?"
          description="Resuming clears any manual hold, starts from the last validated point and adds a new page budget. It uses the original source snapshot, not later JSON changes. The current source must still be valid and enabled."
          label="Resume run"
          trigger={
            <Button disabled={Boolean(pending)} loading={pending === 'resume'}>
              <PlayIcon aria-hidden="true" />
              Resume
            </Button>
          }
          action={() => onAction('resume')}
        />
      )}
      {resumable && run.has_prepared_data && (
        <ConfirmAction
          title="Discard prepared data?"
          description="Prepared catalog records and resume data for this import will be removed, and it will no longer appear as awaiting import completion. Published torrents are not affected."
          label="Discard prepared data"
          variant="destructive"
          trigger={
            <Button
              variant="outline"
              disabled={Boolean(pending)}
              loading={pending === 'discard-preparation'}
            >
              <TrashIcon aria-hidden="true" />
              Discard prepared data
            </Button>
          }
          action={() => onAction('discard-preparation')}
        />
      )}
    </>
  )
}

function EventsView({ runId }: { runId: string }) {
  const date = useDate()
  const listState = useListViewState()
  const pagination = useURLPagination({ offsetKey: 'events_offset', limitKey: 'events_limit' })
  const { limit: pageSize, offset, setOffset } = pagination
  const page = offset / pageSize
  const events = useQuery({
    queryKey: [...QUERY_KEYS.events, runId, 'page', offset, pageSize],
    queryFn: ({ signal }) =>
      api<Page<RunEvent>>(
        `/runs/${encodeURIComponent(runId)}/events?${params({ limit: pageSize, offset })}`,
        { signal },
      ),
    placeholderData: keepPreviousData,
  })
  const items = events.data?.items ?? []
  const pageCount = Math.max(1, Math.ceil((events.data?.total ?? 0) / pageSize))
  const busy = events.isFetching
  return (
    <section className="space-y-3" aria-label="Run events">
      <ErrorNotice error={events.error} retry={() => void events.refetch()} />
      {events.data && (
        <ResultCount
          total={events.data.total}
          label="events"
          help="Events follow the history retention policy in Storage settings."
        />
      )}
      <p className="sr-only" role="status">
        {`Events page ${number(page + 1)}${events.data ? ` of ${number(pageCount)}` : ''}`}
      </p>
      {events.isPending ? (
        <Loading />
      ) : items.length ? (
        <div
          className={cn(
            'table-frame transition-opacity duration-150',
            events.isPlaceholderData && events.isFetching && 'opacity-70',
          )}
        >
          <Table className="table-fixed">
            <TableHeader>
              <TableRow>
                <TableHead className="w-32 sm:w-48">Time</TableHead>
                <TableHead className="hidden w-36 lg:table-cell">Type</TableHead>
                <TableHead>Event</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((event) => (
                <TableRow key={event.id}>
                  <TableCell className="align-top text-xs leading-5 whitespace-normal text-muted-foreground">
                    <time dateTime={event.created_at}>{date(event.created_at)}</time>
                    <p className="mono mt-1">#{event.id}</p>
                  </TableCell>
                  <TableCell className="hidden align-top lg:table-cell">
                    <Badge
                      variant="outline"
                      className="max-w-full font-mono break-all whitespace-normal"
                    >
                      {event.kind}
                    </Badge>
                  </TableCell>
                  <TableCell className="align-top whitespace-normal">
                    <Badge
                      variant="outline"
                      className="mb-1 max-w-full font-mono break-all whitespace-normal lg:hidden"
                    >
                      {event.kind}
                    </Badge>
                    <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1">
                      <p className="min-w-0 break-words leading-6">{messageText(event.message)}</p>
                      {event.kind === 'metadata_queued' &&
                        typeof event.data?.metadata_run_id === 'string' &&
                        event.data.metadata_run_id !== '' && (
                          <Link
                            className="data-link inline-flex items-center gap-2 text-xs leading-6"
                            to={runDetailPath(event.data.metadata_run_id)}
                            state={listState}
                          >
                            Open Metadata follow-up · new torrents only
                            <ArrowRightIcon aria-hidden="true" />
                          </Link>
                        )}
                      {typeof event.data?.page_id === 'number' &&
                        event.data.page_id > 0 &&
                        (event.data.payload_retained === false ? (
                          <span className="text-xs leading-6 text-muted-foreground">
                            Response body not stored
                          </span>
                        ) : (
                          <Link
                            className="data-link inline-flex items-center gap-2 text-xs leading-6"
                            to={rawPagePath(event.data.page_id)}
                            state={listState}
                          >
                            Open response
                            <ArrowRightIcon aria-hidden="true" />
                          </Link>
                        ))}
                    </div>
                    <RunFailureDiagnostic data={event.data} />
                    {event.data && Object.keys(event.data).length > 0 && (
                      <Disclosure title="Event data" variant="inline" className="mt-1">
                        <pre className="overflow-x-auto whitespace-pre-wrap break-all rounded-2xl bg-black/32 p-3 font-mono text-xs">
                          {JSON.stringify(event.data, null, 2)}
                        </pre>
                      </Disclosure>
                    )}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      ) : (
        !events.isError && (
          <ListEmpty
            title={events.data?.total ? 'No events on this page' : 'No retained events'}
            offset={offset}
            onFirstPage={() => setOffset(0)}
          />
        )
      )}
      <Pager
        total={events.data?.total ?? 0}
        limit={pageSize}
        offset={offset}
        busy={busy}
        onChange={setOffset}
      />
    </section>
  )
}

export function RunDetailPage({ remote = false }: { remote?: boolean }) {
  const location = useLocation()
  const historyPath = remote
    ? routes.sources.remoteCatalogs.history
    : routes.sources.indexers.torrents.history
  const sourceName = useSourceNames()
  const date = useDate()
  const changesPage = useURLPagination({ limitKey: 'changes_limit', offsetKey: 'changes_offset' })
  const { limit, offset: changesOffset } = changesPage
  const { id = '' } = useParams()
  const [search, setSearch] = useViewSearchParams()
  const actionsInFlight = useRef(new Map<string, Promise<Run>>())
  const actionSequence = useRef(0)
  const actionMutation = useMutation({
    mutationFn: async ({ runId, action }: { runId: string; action: RunAction; sequence: number }) =>
      api<Run>(`/runs/${encodeURIComponent(runId)}/${action}`, {
        method: 'POST',
      }),
    onSuccess: async (updated, { runId, sequence }) => {
      if (sequence === actionSequence.current) {
        // Discard pre-action polling responses before publishing the acknowledged state.
        await queryClient.cancelQueries({ queryKey: QUERY_KEYS.run(runId), exact: true })
        if (sequence === actionSequence.current) {
          queryClient.setQueryData(QUERY_KEYS.run(runId), updated)
        }
      }
      await refreshData()
    },
  })
  function runAction(action: RunAction) {
    const key = `${id}/${action}`
    const inFlight = actionsInFlight.current.get(key)
    if (inFlight) return inFlight
    const sequence = ++actionSequence.current
    const request = actionMutation
      .mutateAsync({ runId: id, action, sequence })
      .finally(() => actionsInFlight.current.delete(key))
    actionsInFlight.current.set(key, request)
    return request
  }
  const activeTab = ['events', 'raw', 'changes'].includes(search.get('tab') ?? '')
    ? search.get('tab')!
    : 'events'
  const listState = useListViewState()
  const runQuery = useQuery({
    queryKey: QUERY_KEYS.run(id),
    queryFn: ({ signal }) => api<Run>(`/runs/${encodeURIComponent(id)}`, { signal }),
    refetchInterval: (query) =>
      query.state.data?.status === 'running' || query.state.data?.status === 'queued'
        ? COLLECTION_REFRESH_INTERVAL()
        : AUTO_REFRESH_INTERVAL(),
  })
  const pendingAction =
    actionMutation.isPending && actionMutation.variables.runId === id
      ? actionMutation.variables.action
      : undefined
  const observedRun = runQuery.data
  // Keep request feedback independent of polling until the server acknowledges the action.
  const run =
    observedRun &&
    pendingAction === 'pause' &&
    !observedRun.cancel_requested &&
    ['queued', 'running', 'paused'].includes(observedRun.status)
      ? { ...observedRun, pause_requested: true }
      : observedRun
  const changes = useQuery({
    queryKey: [...QUERY_KEYS.runChanges, id, changesOffset, limit],
    queryFn: ({ signal }) =>
      api<RunChanges>(
        `/runs/${encodeURIComponent(id)}/changes?${params({ limit, offset: changesOffset })}`,
        { signal },
        decodeSearchJSON<RunChanges>,
      ),
    enabled: Boolean(run) && activeTab === 'changes',
    refetchInterval:
      run?.status === 'running' || run?.status === 'queued' ? COLLECTION_REFRESH_INTERVAL : false,
  })
  if (runQuery.isPending)
    return (
      <div className="page">
        <Loading />
      </div>
    )
  if (!run)
    return (
      <div className="page">
        <DetailPageHeader title="Run details" back={{ to: historyPath, label: 'History' }} />
        <ErrorNotice
          error={runQuery.error}
          retry={() => void runQuery.refetch()}
          scope="blocking"
        />
      </div>
    )
  if (Boolean(run.remote_catalog) !== remote)
    return (
      <Navigate
        to={`${runDetailPath(id, Boolean(run.remote_catalog))}${location.search}${location.hash}`}
        state={location.state}
        replace
      />
    )
  return (
    <div className="page">
      <DetailPageHeader
        title={sourceName(run.provider_id, run.provider_name)}
        description={`Run ${run.id}`}
        back={{ to: historyPath, label: 'History' }}
        actions={
          <>
            <RunStatusBadge run={run} />
            <RunControls run={run} pending={pendingAction} onAction={runAction} />
          </>
        }
      />
      <ErrorNotice error={runQuery.error} retry={() => void runQuery.refetch()} />
      <ErrorNotice
        error={
          actionMutation.variables?.runId === id && actionMutation.variables?.action === 'pause'
            ? actionMutation.error
            : null
        }
        scope="action"
      />
      {run.error && run.status === 'failed' && <ErrorNotice error={new Error(run.error)} />}
      {(run.status === 'paused' || (run.status === 'failed' && run.pause_requested)) && (
        <div role="status" className="notice notice-warning flex items-start gap-3">
          <PauseIcon aria-hidden="true" className="mt-1 size-4 shrink-0" />
          <p>
            <span className="font-medium">
              {run.status === 'failed'
                ? 'This run failed while a manual hold was requested.'
                : 'This run is paused, not complete.'}
            </span>{' '}
            {run.mode === 'full' && (
              <span>Torrents from this run do not replace the published dataset yet. </span>
            )}
            {pendingAction === 'pause' && !observedRun?.pause_requested ? (
              <span>Requesting a manual hold to prevent automatic continuation…</span>
            ) : requiresManualResume(run) ? (
              <span>
                {run.pause_reason === 'quota'
                  ? 'Source rate limits paused this run. It will not continue automatically. Choose Resume to retry from its checkpoint; the source’s waiting period is respected.'
                  : run.pause_reason === 'no_progress'
                    ? 'Responses stopped adding new source records. This run will not continue automatically. Review the source, then choose Resume to continue.'
                    : 'Manual hold: this run will not continue automatically. Choose Resume to continue.'}
              </span>
            ) : run.pause_reason === 'interrupted' ? (
              <span>
                Interrupted work resumes automatically when the source is valid and enabled. Choose
                Keep paused to require an explicit Resume.
              </span>
            ) : run.trigger === 'scheduled' ? (
              <span>
                {`This scheduled run can continue at the next scheduled tick if the source revision${
                  run.metadata_parent_run_id
                    ? ' and the originating Incremental schedule still match. '
                    : ' and mode still match. '
                }Choose Keep paused to require an explicit Resume instead. Otherwise, resolve the blocked run manually. `}
                <Link className="data-link" to={`${sourceSettingsPath(run.provider_id)}#schedules`}>
                  View source settings
                </Link>
              </span>
            ) : (
              <span>Resume it to continue.</span>
            )}
            {run.status === 'paused' && !run.pause_requested && run.error && (
              <span className="mt-2 block text-muted-foreground">{messageText(run.error)}</span>
            )}
          </p>
        </div>
      )}
      {run.pause_requested &&
        !run.cancel_requested &&
        (run.status === 'queued' || run.status === 'running') && (
          <p role="status" className="notice notice-warning">
            Pausing… The worker will finish and save the current page before stopping. This run will
            then wait for an explicit Resume; scheduled ticks will not continue it. You can still
            Cancel to interrupt the current request.
          </p>
        )}
      {run.cancel_requested && (run.status === 'queued' || run.status === 'running') && (
        <p role="status" className="notice notice-warning">
          Cancellation requested. The worker still needs to confirm the stop; resuming is
          unavailable during this transition.
        </p>
      )}
      {run.mode === 'preview' && (
        <div className="flex items-center gap-1.5">
          <Badge variant="secondary">Preview</Badge>
          <InfoTip label="Preview">
            Preview mode: a parsed sample is saved without publishing torrents or storing raw
            bodies. Reaching the budget is normal in this mode.
          </InfoTip>
        </div>
      )}
      {run.initial_full && (
        <div className="notice text-muted-foreground flex flex-wrap items-center gap-1.5">
          <p>Initial Full · publication after completion.</p>
          <InfoTip label="Initial Full">
            Initial Full: this Incremental request first builds a complete source catalog.
            Publication happens only after successful completion. Later requests use Incremental;
            attempt budgets and pause/resume controls still apply.
          </InfoTip>
        </div>
      )}
      {run.mode === 'metadata' && (
        <p className="notice text-muted-foreground">
          {run.metadata_parent_run_id ? (
            <>
              Automatic Metadata follow-up: fills configured missing fields only for native torrents
              newly inserted by{' '}
              <Link
                className="data-link"
                to={runDetailPath(run.metadata_parent_run_id)}
                state={listState}
              >
                the parent collection
              </Link>
              . Existing torrents encountered by that run are excluded. No torrents are discovered
              or removed.
            </>
          ) : (
            <>
              Metadata mode: fills missing configured fields throughout the native catalog that
              existed before this run, including old records.
              {formatMetadataFiltersSummary(run.metadata_filters).length > 0 && (
                <> Filters: {formatMetadataFiltersSummary(run.metadata_filters).join(' · ')}.</>
              )}{' '}
              No torrents are discovered or removed.
            </>
          )}
        </p>
      )}
      <section className="space-y-3" aria-label="Collection progress">
        <dl className="grid gap-3 sm:grid-cols-3">
          <Statistic
            label="Records"
            value={run.distinct_records}
            help="Records count distinct source IDs. Full collections publish only after successful completion."
          />
          <Statistic
            label="Validated pages"
            value={run.pages}
            detail={run.max_pages > 0 ? `/ ${number(run.max_pages)}` : undefined}
            tooltip={
              run.max_pages > 0 ? (
                <TooltipMetric
                  color={chartColors.accent}
                  label="Page budget"
                  value={`${number(run.pages)} / ${number(run.max_pages)}`}
                  share={percentage(Math.min(run.pages, run.max_pages), run.max_pages)}
                />
              ) : undefined
            }
            footer={
              run.max_pages > 0 ? (
                <ProgressMeter
                  label="Validated pages against attempt budget"
                  value={run.pages}
                  total={run.max_pages}
                  color={chartColors.accent}
                />
              ) : undefined
            }
          />
          <Statistic
            label="Historical errors"
            value={run.errors}
            help={
              run.errors > 0 && run.status === 'succeeded'
                ? 'This run succeeded. Retained errors describe earlier attempts or rejected records, not a current run failure; inspect Events and Processed records for unresolved record omissions.'
                : 'Errors are cumulative across attempts and rejected records. Current run health is shown by its status, not this history count.'
            }
          />
        </dl>
      </section>
      <Disclosure
        title={
          <>
            <span className="flex flex-wrap items-center gap-x-4 gap-y-1">
              <span>Run details</span>
              <span className="font-normal text-muted-foreground">{runModeLabel(run)}</span>
              <span className="font-normal text-muted-foreground">
                {run.trigger === 'scheduled' ? 'Scheduled trigger' : 'Manual trigger'}
              </span>
              <span className="font-normal text-muted-foreground">
                {run.started_at ? `Started ${date(run.started_at)}` : 'Not started'}
              </span>
            </span>
          </>
        }
      >
        <dl className="grid gap-x-8 gap-y-5 text-sm sm:grid-cols-2 xl:grid-cols-4">
          <div>
            <dt className="text-xs text-muted-foreground">Created</dt>
            <dd className="mt-1.5">{date(run.created_at)}</dd>
          </div>
          <div>
            <dt className="text-xs text-muted-foreground">Started</dt>
            <dd className="mt-1.5">{date(run.started_at)}</dd>
          </div>
          <div>
            <dt className="text-xs text-muted-foreground">Attempt finished</dt>
            <dd className="mt-1.5">
              {run.finished_at
                ? date(run.finished_at)
                : run.status === 'running'
                  ? 'In progress'
                  : 'Not recorded'}
            </dd>
          </div>
          <div>
            <dt className="text-xs text-muted-foreground">Budget per attempt</dt>
            <dd className="mt-1.5">
              {run.max_pages === 0 ? 'Unlimited' : `${number(run.max_pages)} pages`}
            </dd>
          </div>
          {run.metadata_filters?.identification_statuses?.length ? (
            <div>
              <dt className="text-xs text-muted-foreground">Identification filter</dt>
              <dd className="mt-1.5">
                {formatIdentificationStatuses(run.metadata_filters.identification_statuses)}
              </dd>
            </div>
          ) : null}
          {run.metadata_filters?.categories?.length ? (
            <div>
              <dt className="text-xs text-muted-foreground">Category filter</dt>
              <dd className="mt-1.5 break-words">{run.metadata_filters.categories.join(', ')}</dd>
            </div>
          ) : null}
        </dl>
      </Disclosure>
      <Tabs
        value={activeTab}
        onValueChange={(value) => {
          const next = new URLSearchParams(search)
          next.set('tab', value)
          setSearch(next, { replace: true, preventScrollReset: true })
        }}
      >
        <TabsList>
          <TabsTrigger value="events">
            <PulseIcon aria-hidden="true" />
            Events
          </TabsTrigger>
          <TabsTrigger value="changes">
            <GitDiffIcon aria-hidden="true" />
            Published changes
          </TabsTrigger>
          <TabsTrigger value="raw">
            <FileTextIcon aria-hidden="true" />
            Processed records
          </TabsTrigger>
        </TabsList>
        <TabsContent value="events" className="mt-4">
          <EventsView key={run.id} runId={run.id} />
        </TabsContent>
        <TabsContent value="changes" className="mt-5 space-y-6">
          <ErrorNotice error={changes.error} retry={() => void changes.refetch()} />
          {changes.isPending ? (
            <Loading label="Loading published changes" />
          ) : (
            changes.data && (
              <>
                <RunPublicationCounts data={changes.data} />
                <RunChangesList
                  data={changes.data}
                  busy={changes.isFetching}
                  onPage={changesPage.setOffset}
                />
              </>
            )
          )}
        </TabsContent>
        <TabsContent value="raw" className="mt-5">
          <RawTableView
            key={run.id}
            runId={run.id}
            compact={
              !(run.storage_options?.successful_records ?? run.storage_mode === 'full') &&
              run.mode !== 'preview'
            }
          />
        </TabsContent>
      </Tabs>
    </div>
  )
}
