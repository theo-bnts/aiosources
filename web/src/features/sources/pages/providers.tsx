import { QUERY_KEYS } from '@/lib/query-keys'
import { useProviders } from '@/lib/use-shared-queries'
import {
  MagnifyingGlassIcon,
  PencilSimpleIcon,
  PlayIcon,
  PlusIcon,
  TrashIcon,
} from '@phosphor-icons/react'
import { ImportLastRun } from '@/features/sources/components/import-last-run'
import { toggleProvider } from '@/features/sources/lib/provider-state'
import {
  ResultCount,
  ConfirmAction,
  Empty,
  ErrorNotice,
  Loading,
  PageHeader,
} from '@/components/common'
import { useMutation, useQuery } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { routes, runDetailPath } from '@/app/navigation/routes'
import { filesExplorerPath, sourceSettingsPath } from '@/app/navigation/source-navigation'

import { api, params, refreshData, COLLECTION_REFRESH_INTERVAL } from '@/lib/api'
import { requiresManualResume } from '@/features/sources/components/runs/run-controls'
import type { Items, ProviderSummary, ScheduleSummary } from '@/lib/types'
import { messageText } from '@/lib/format'
import { frequencyLabel } from '@/features/sources/lib/schedule-input'
import { Button } from '@/components/ui/button'
import { Spinner } from '@/components/ui/spinner'
import { Badge } from '@/components/ui/badge'
import { Switch } from '@/components/ui/switch'
import { CollectDialog } from '@/features/sources/components/collect-dialog'
import { ListFilters, useListFilters } from '@/components/list-filters'
import { compareListNames } from '@/lib/list-view'
import { SourceImportSettings } from '@/features/sources/components/source-import-settings'
import { useListViewState } from '@/app/navigation/detail-navigation'

export function ProvidersPage() {
  const listState = useListViewState()
  const filters = useListFilters()
  const providers = useProviders()
  const items = (providers.data?.items ?? [])
    .filter((source) => !source.remote_catalog)
    .sort(compareListNames)
  const schedules = useQuery({
    queryKey: QUERY_KEYS.schedules,
    queryFn: ({ signal }) => api<Items<ScheduleSummary>>('/schedules', { signal }),
    refetchInterval: COLLECTION_REFRESH_INTERVAL,
  })
  const bySource = new Map((schedules.data?.items ?? []).map((item) => [item.provider_id, item]))
  const visible = items.filter(
    (source) =>
      filters.matchesItem(source.id, source.name, source.id, source.adapter) &&
      filters.matchesState(
        source.enabled ? 'enabled' : 'disabled',
        ...(!source.valid ? ['invalid'] : []),
      ),
  )
  const filtered = Boolean(filters.query || filters.selection || filters.state)
  const toggle = useMutation({
    mutationFn: toggleProvider,
    onSuccess: refreshData,
  })
  return (
    <div className="page">
      <PageHeader
        title="Sources"
        actions={
          <Button asChild>
            <Link to={routes.sources.indexers.torrents.newSource} state={listState}>
              <PlusIcon aria-hidden="true" />
              Add source
            </Link>
          </Button>
        }
      />
      <ErrorNotice
        error={toggle.error}
        retryLabel="Reload sources"
        retry={() => {
          void providers.refetch().then((result) => {
            if (!result.isError) toggle.reset()
          })
        }}
      />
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
      <ErrorNotice error={providers.error} retry={() => void providers.refetch()} />
      <ErrorNotice error={schedules.error} retry={() => void schedules.refetch()} />
      {providers.isPending ? (
        <Loading />
      ) : visible.length ? (
        <div className="grid items-stretch gap-4 2xl:grid-cols-2">
          {visible.map((source) => (
            <SourceCard
              key={source.id}
              source={source}
              schedule={bySource.get(source.id)}
              listState={listState}
              scheduleUnavailable={schedules.isError}
              toggling={toggle.isPending}
              onToggle={() => toggle.mutate(source)}
            />
          ))}
        </div>
      ) : (
        !providers.isError && (
          <Empty
            title={filtered ? 'No sources match these filters' : 'No sources configured'}
            description={
              filtered
                ? 'Clear the filters to see your other sources.'
                : 'Add a source connection, check its settings, then preview the returned data before importing.'
            }
          />
        )
      )}
      <SourceImportSettings />
    </div>
  )
}

function SourceCard({
  source,
  schedule,
  listState,
  scheduleUnavailable,
  toggling,
  onToggle,
}: {
  source: ProviderSummary
  schedule?: ScheduleSummary
  listState: ReturnType<typeof useListViewState>
  scheduleUnavailable: boolean
  toggling: boolean
  onToggle: () => void
}) {
  const name = source.name || source.id
  const run = schedule?.last_run ?? source.last_run
  const active =
    schedule?.state === 'running' || run?.status === 'running' || run?.status === 'queued'
  const next =
    !active &&
    source.enabled &&
    source.valid &&
    schedule?.enabled &&
    (schedule.state === 'waiting' || schedule.state === 'paused') &&
    schedule.next_run_at
  const blocked = schedule?.state === 'blocked'
  const scheduleError =
    !active && !blocked && schedule?.last_error ? messageText(schedule.last_error) : ''
  const scheduleState = schedule?.state === 'invalid' ? 'Source needs review' : ''
  return (
    <section className="section-card flex h-full flex-col" aria-label={`Source ${name}`}>
      <div className="flex items-center justify-between gap-3">
        <h2 className="section-title min-w-0 flex-1 break-words">
          <Link className="data-link" to={sourceSettingsPath(source.id)} state={listState}>
            {name}
          </Link>
        </h2>
        <div className="flex shrink-0 items-center gap-3">
          {!source.valid && <Badge variant="warning">Needs fixing</Badge>}
          <Switch
            aria-label={`${source.enabled ? 'Disable' : 'Enable'} ${name}`}
            checked={source.enabled}
            disabled={!source.valid || toggling}
            onCheckedChange={onToggle}
          />
        </div>
      </div>
      <dl className="grid gap-4 text-sm md:grid-cols-2">
        <div>
          <dt className="text-muted-foreground">Schedule</dt>
          <dd className="mt-1">
            <Link
              className="data-link"
              to={`${sourceSettingsPath(source.id)}#schedules`}
              state={listState}
            >
              {schedule || scheduleUnavailable ? (
                <span>
                  {schedule
                    ? frequencyLabel(schedule.schedule.every, schedule.schedule.cron)
                    : 'Schedule unavailable'}
                </span>
              ) : (
                <Spinner label="Loading schedule" />
              )}
            </Link>
            {schedule &&
              !schedule.enabled &&
              (schedule.schedule.every || schedule.schedule.cron) && (
                <span className="ml-2 text-muted-foreground">Automatic imports disabled</span>
              )}
          </dd>
          {blocked && (
            <p className="notice notice-warning notice-compact mt-1.5">
              <Link
                className="data-link"
                to={
                  run && (run.status === 'paused' || requiresManualResume(run))
                    ? runDetailPath(run.id)
                    : `${routes.sources.indexers.torrents.history}?${params({ provider: source.id })}`
                }
                state={listState}
              >
                Existing run needs review in History
              </Link>
            </p>
          )}
          {scheduleState && (
            <p className="notice notice-warning notice-compact mt-1.5">{scheduleState}</p>
          )}
          {scheduleError &&
            scheduleError !== scheduleState &&
            (!run ||
              !['failed', 'paused'].includes(run.status) ||
              scheduleError !== messageText(run.error || '')) && (
              <p className="notice notice-error notice-compact mt-1.5 break-words">
                {scheduleError}
              </p>
            )}
        </div>
        <ImportLastRun
          run={run}
          next={next || undefined}
          state={listState}
          hint={
            schedule?.state === 'paused' && !run?.error
              ? 'Budget reached · continues on the next tick'
              : undefined
          }
        />
      </dl>
      <div className="card-actions mt-auto">
        <CollectDialog
          providerId={source.id}
          trigger={
            <Button size="sm" disabled={!source.valid || !source.enabled || active}>
              <PlayIcon aria-hidden="true" />
              Run manual import
            </Button>
          }
        />
        <Button size="sm" variant="outline" asChild>
          <Link to={sourceSettingsPath(source.id)} state={listState}>
            <PencilSimpleIcon aria-hidden="true" />
            Edit
          </Link>
        </Button>
        <Button size="sm" variant="outline" asChild>
          <Link
            to={`${filesExplorerPath}?provider=${encodeURIComponent(source.id)}`}
            state={listState}
          >
            <MagnifyingGlassIcon aria-hidden="true" />
            View imported data
          </Link>
        </Button>
        <ConfirmAction
          title={`Delete source “${name}”?`}
          description="The source, imported torrents, import history and identifications will be permanently deleted. Stored secrets and shared metadata and debrid caches are kept. Access configured only for this source is revoked. This cannot be undone."
          label="Delete source"
          variant="destructive"
          trigger={
            <Button size="sm" variant="destructive" disabled={active}>
              <TrashIcon aria-hidden="true" />
              Delete
            </Button>
          }
          action={async () => {
            await api<void>(`/providers/${encodeURIComponent(source.id)}`, {
              method: 'DELETE',
              body: JSON.stringify({ revision: source.revision }),
            })
            await refreshData()
          }}
        />
      </div>
    </section>
  )
}
