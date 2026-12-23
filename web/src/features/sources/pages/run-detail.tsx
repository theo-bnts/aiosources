import { DetailPageHeader } from '@/app/navigation/detail-page-header'
import { QUERY_KEYS } from '@/lib/query-keys'
import { InfoTip } from '@/components/ui/info-tip'
import { FileTextIcon, GitDiffIcon, PauseIcon, PulseIcon } from '@phosphor-icons/react'
import { routes, runDetailPath } from '@/app/navigation/routes'
import { sourceSettingsPath } from '@/app/navigation/source-navigation'
import { ErrorNotice, Loading, RunStatusBadge } from '@/components/common'
import { useQuery } from '@tanstack/react-query'
import { Link, Navigate, useLocation, useParams } from 'react-router-dom'

import { api, params, AUTO_REFRESH_INTERVAL, COLLECTION_REFRESH_INTERVAL } from '@/lib/api'
import { useSourceNames } from '@/lib/source-names'
import type { Run } from '@/lib/types'
import { messageText, useDate, runModeLabel, number, percentage } from '@/lib/format'
import { chartColors } from '@/lib/charts'
import { ProgressMeter, TooltipMetric } from '@/components/charts'
import {
  formatIdentificationStatuses,
  formatMetadataFiltersSummary,
} from '@/features/sources/lib/metadata-filters'
import { useURLPagination } from '@/lib/pagination'
import { useListViewState } from '@/app/navigation/detail-navigation'
import { useViewSearchParams } from '@/lib/use-view-search-params'
import { Disclosure } from '@/components/ui/disclosure'
import { Badge } from '@/components/ui/badge'
import { Tabs, TabsList, TabsTrigger, TabsContent } from '@/components/ui/tabs'
import { RawTableView } from '@/features/sources/components/runs/raw-table-view'
import type { RunChanges } from '@/features/activity/lib/history-types'
import { decodeSearchJSON } from '@/features/sources/lib/lossless-json'
import {
  RunChangesList,
  RunPublicationCounts,
} from '@/features/sources/components/runs/run-changes'
import { Statistic } from '@/components/statistic'

import { useRunActions } from '@/features/sources/lib/use-run-actions'
import { RunControls, requiresManualResume } from '@/features/sources/components/runs/run-controls'
import { RunEvents } from '@/features/sources/components/runs/run-events'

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
  const { runAction, pendingAction, pauseError } = useRunActions(id)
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
    placeholderData: (previousData, previousQuery) =>
      previousQuery?.queryKey[1] === id ? previousData : undefined,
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
      <ErrorNotice error={pauseError} scope="action" />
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
                    ? ' and the originating Update schedule still match. '
                    : ' and mode still match. '
                }Choose Keep paused to require an explicit Resume instead. Otherwise, resolve the blocked run manually. `}
                <Link
                  className="data-link"
                  to={
                    remote
                      ? `${routes.sources.remoteCatalogs.settings}?${params({ configure: run.provider_id })}#setting=remote.interval`
                      : `${sourceSettingsPath(run.provider_id)}#schedules`
                  }
                >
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
          <p>First (Re)build · publication after completion.</p>
          <InfoTip label="First (Re)build">
            This first Update builds a complete source catalog. Publication happens only after
            successful completion. Later updates import new torrents; attempt budgets and
            pause/resume controls still apply.
          </InfoTip>
        </div>
      )}
      {run.mode === 'metadata' && (
        <p className="notice text-muted-foreground">
          {run.metadata_parent_run_id ? (
            <>
              Automatic source-details follow-up: fills configured missing fields only for native
              torrents newly inserted by{' '}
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
              Fetch source details: fills missing configured fields throughout the native catalog
              that existed before this run, including old records.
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
            help="Records count distinct source IDs. A (Re)build publishes only after successful completion."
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
          <RunEvents key={run.id} runId={run.id} />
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
