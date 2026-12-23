import { QUERY_KEYS } from '@/lib/query-keys'
import { useProviders } from '@/lib/use-shared-queries'
import { ArrowRightIcon, GearSixIcon } from '@phosphor-icons/react'
import { compareListNames, resetListView } from '@/lib/list-view'
import { routes, runDetailPath } from '@/app/navigation/routes'
import {
  ResultCount,
  ErrorNotice,
  Loading,
  PageHeader,
  Pager,
  RunStatusBadge,
  ClearFiltersButton,
  ListEmpty,
} from '@/components/common'
import { FilterSelect } from '@/components/filter-select'
import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { cn } from '@/lib/utils'

import { api, params } from '@/lib/api'
import { useSourceNames } from '@/lib/source-names'
import type { Page, Run } from '@/lib/types'
import { useDate, runModeLabel, number, statusLabels } from '@/lib/format'
import { useURLPagination } from '@/lib/pagination'
import { useListViewState } from '@/app/navigation/detail-navigation'
import { useViewSearchParams } from '@/lib/use-view-search-params'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import {
  Table,
  TableHeader,
  TableRow,
  TableHead,
  TableBody,
  TableCell,
} from '@/components/ui/table'

function RunsTable({ runs, remote = false }: { runs: Run[]; remote?: boolean }) {
  const sourceName = useSourceNames()
  const date = useDate()
  const listState = useListViewState()
  return (
    <div className="table-frame">
      <Table stacked>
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
              <TableCell className="min-w-52 max-w-xl wrap-anywhere whitespace-normal">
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
              <TableCell label="Pages" className="font-mono text-xs">
                {number(run.pages)}
              </TableCell>
              <TableCell label="Records" className="font-mono text-xs">
                {number(run.distinct_records)}
                {run.errors > 0 && (
                  <p className="mt-1 text-muted-foreground">
                    {number(run.errors)} historical error{run.errors > 1 ? 's' : ''}
                  </p>
                )}
              </TableCell>
              <TableCell label="Created" className="text-xs text-muted-foreground">
                {date(run.created_at)}
              </TableCell>
              <TableCell className="max-md:hidden">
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
