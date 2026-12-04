import { InfoTip } from '@/components/ui/info-tip'
import { ArrowRightIcon, GearSixIcon, MagnifyingGlassIcon } from '@phosphor-icons/react'
import { serviceNames } from '@/lib/debrid'
import { FilterSelect } from '@/components/filter-select'
import {
  ResultCount,
  ClearFiltersButton,
  Empty,
  ErrorNotice,
  Loading,
  ListEmpty,
  PageHeader,
  Pager,
} from '@/components/common'
import { useRef } from 'react'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { Link, useParams } from 'react-router-dom'
import { cn } from '@/lib/utils'

import { api, params, AUTO_REFRESH_INTERVAL } from '@/lib/api'
import { useSourceNames } from '@/lib/source-names'
import { number, bytes, percentage, useDate } from '@/lib/format'
import { useURLPagination } from '@/lib/pagination'
import { useListViewState, useViewSearchParams } from '@/lib/detail-navigation'
import { routes, stremioRequestPath } from '@/lib/routes'
import { filesExplorerPath } from '@/lib/source-navigation'
import { resetListView } from '@/lib/list-view'
import type { Page } from '@/lib/types'
import type { StremioRequest, StremioStatistics } from '@/lib/stremio-types'
import { providerSteps, providerErrors } from '@/lib/provider-call'
import { Button } from '@/components/ui/button'
import { Statistic } from '@/components/statistic'
import { Badge } from '@/components/ui/badge'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Disclosure } from '@/components/ui/disclosure'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'

const origins = { private: 'Private installation', public: 'Public installation' } as const
const kinds = { stream: 'Streams', manifest: 'Manifest', playback: 'Playback' } as const
const outcomes = {
  results: 'Results returned',
  empty: 'No results',
  invalid: 'Invalid resource',
  failed: 'Request failed',
  cancelled: 'Interrupted',
  busy: 'Too many active requests',
  pending: 'Playback pending',
} as const
const services = serviceNames
const cacheLabels = {
  direct: 'Direct',
  cached: 'Cached',
  download: 'Download required',
  unknown: 'Unknown',
} as const

function Outcome({ item }: { item: StremioRequest }) {
  return (
    <Badge
      variant={
        item.outcome === 'results'
          ? 'success'
          : item.outcome === 'failed'
            ? 'destructive'
            : item.outcome === 'empty' ||
                item.outcome === 'invalid' ||
                item.outcome === 'busy' ||
                item.outcome === 'pending'
              ? 'warning'
              : 'secondary'
      }
    >
      {item.outcome === 'results' && item.kind !== 'stream' ? 'Completed' : outcomes[item.outcome]}
    </Badge>
  )
}

export function StremioStatisticsPage() {
  const date = useDate()
  const query = useQuery({
    queryKey: ['stremio-statistics'],
    queryFn: ({ signal }) => api<StremioStatistics>('/stremio/statistics', { signal }),
    refetchInterval: AUTO_REFRESH_INTERVAL,
  })
  return (
    <div className="page">
      <ErrorNotice error={query.error} retry={() => void query.refetch()} />
      {query.isPending ? (
        <Loading label="Loading statistics" />
      ) : (
        query.data && (
          <>
            <dl className="grid grid-cols-2 gap-3 lg:grid-cols-4">
              <Statistic
                label="Results returned"
                value={query.data.results}
                to={`${routes.connections.stremio.history}?status=results`}
              />
              <Statistic
                label="Requests without results"
                value={query.data.empty}
                detail={`(${percentage(query.data.empty, query.data.requests)})`}
                to={`${routes.connections.stremio.history}?status=empty`}
              />
              <Statistic
                label="Failed or interrupted requests"
                value={query.data.failed}
                detail={`(${percentage(query.data.failed, query.data.requests)})`}
                to={`${routes.connections.stremio.history}?status=failed,cancelled,invalid,busy`}
              />
              <Statistic label="Average response time (ms)" value={query.data.average_ms} />
            </dl>
            <Disclosure
              title="History details"
              help="Statistics cover the retained history: up to 10,000 requests within the configured retention period. Request IDs continue increasing after older entries are removed."
            >
              <dl className="grid gap-3 sm:grid-cols-2">
                <Statistic
                  label="Retained requests"
                  value={query.data.requests}
                  to={routes.connections.stremio.history}
                />
                {query.data.since && (
                  <Statistic label="Oldest request" value={date(query.data.since)} size="sm" />
                )}
              </dl>
            </Disclosure>
            {query.data.requests === 0 && (
              <Empty
                title="No Stremio requests yet"
                description="Requests appear when Stremio or AIOStreams asks this instance for streams."
                action={
                  <Button asChild variant="outline">
                    <Link to={routes.connections.stremio.settings}>
                      <GearSixIcon aria-hidden="true" />
                      Open Settings
                    </Link>
                  </Button>
                }
              />
            )}
          </>
        )
      )}
    </div>
  )
}

export function StremioHistoryPage() {
  const date = useDate()
  const listState = useListViewState()
  const [search, setSearch] = useViewSearchParams()
  const q = search.get('q') ?? ''
  const status = search.get('status') ?? ''
  const origin = search.get('origin') ?? ''
  const kind = search.get('kind') ?? ''
  const pagination = useURLPagination()
  const { limit, offset } = pagination
  const query = useQuery({
    queryKey: ['stremio-requests', { q, status, origin, kind, limit, offset }],
    queryFn: ({ signal }) =>
      api<Page<StremioRequest>>(
        `/stremio/requests?${params({ q, status, origin, kind, limit, offset })}`,
        {
          signal,
        },
      ),
    refetchInterval: AUTO_REFRESH_INTERVAL,
    placeholderData: keepPreviousData,
  })
  const formRef = useRef<HTMLFormElement>(null)
  function filter(patch: Record<string, string>) {
    const next = new URLSearchParams(search)
    next.delete('offset')
    if (!('q' in patch) && formRef.current) {
      const draftQ = String(new FormData(formRef.current).get('q') ?? '').trim()
      draftQ ? next.set('q', draftQ) : next.delete('q')
    }
    for (const [key, value] of Object.entries(patch))
      value ? next.set(key, value) : next.delete(key)
    setSearch(next, { flushSync: true, preventScrollReset: true })
  }
  return (
    <div className="page">
      <form
        ref={formRef}
        className="toolbar items-end rounded-md border border-border p-4"
        onSubmit={(event) => {
          event.preventDefault()
          filter({ q: String(new FormData(event.currentTarget).get('q') ?? '').trim() })
        }}
      >
        <div className="field w-full">
          <Label htmlFor="stremio-resource">Resource identifier</Label>
          <Input
            id="stremio-resource"
            name="q"
            key={q}
            defaultValue={q}
            maxLength={160}
            placeholder="IMDb, TMDB, TVDB or episode"
          />
        </div>
        <div className="field filter-field">
          <Label htmlFor="stremio-outcome">Result</Label>
          <FilterSelect
            id="stremio-outcome"
            label="Result"
            allLabel="All results"
            value={status}
            onChange={(value) => filter({ status: value })}
            options={Object.entries(outcomes).map(([value, label]) => ({ value, label }))}
          />
        </div>
        {[
          { name: 'origin', label: 'Installation', value: origin, choices: origins },
          { name: 'kind', label: 'Request type', value: kind, choices: kinds },
        ].map((item) => (
          <div className="field filter-field" key={item.name}>
            <Label htmlFor={`stremio-${item.name}`}>{item.label}</Label>
            <FilterSelect
              id={`stremio-${item.name}`}
              label={item.label}
              allLabel="All"
              value={item.value}
              onChange={(value) => filter({ [item.name]: value })}
              options={Object.entries(item.choices).map(([value, label]) => ({ value, label }))}
            />
          </div>
        ))}
        <Button id="stremio-submit" variant="outline" type="submit" className="self-end">
          <MagnifyingGlassIcon aria-hidden="true" />
          Search
        </Button>
        <div className="self-end">
          <ClearFiltersButton
            onClear={() =>
              setSearch(resetListView(search, ['q', 'status', 'origin', 'kind']), {
                flushSync: true,
              })
            }
          />
        </div>
      </form>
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
            <ResultCount total={query.data.total} label="requests" />
            {query.data.items?.length ? (
              <div className="table-frame">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>Request</TableHead>
                      <TableHead>Result</TableHead>
                      <TableHead>Returned</TableHead>
                      <TableHead>Response time</TableHead>
                      <TableHead>Created</TableHead>
                      <TableHead>
                        <span className="sr-only">Open</span>
                      </TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {query.data.items.map((item) => (
                      <TableRow key={item.id}>
                        <TableCell>
                          <Link
                            className="data-link mono"
                            to={stremioRequestPath(item.id)}
                            state={listState}
                          >
                            {item.resource}
                          </Link>
                          <p className="help mt-1">
                            {kinds[item.kind]} · {origins[item.origin]} · #{item.id}
                            {item.service && ` · ${services[item.service]}`}
                          </p>
                        </TableCell>
                        <TableCell>
                          <Outcome item={item} />
                        </TableCell>
                        <TableCell className="mono">
                          {item.kind === 'stream' ? number(item.returned) : '—'}
                        </TableCell>
                        <TableCell className="mono">{number(item.duration_ms)} ms</TableCell>
                        <TableCell className="text-xs text-muted-foreground">
                          {date(item.created_at)}
                        </TableCell>
                        <TableCell>
                          <Button variant="ghost" size="icon-sm" asChild>
                            <Link
                              to={stremioRequestPath(item.id)}
                              state={listState}
                              aria-label={`Open request ${item.id}`}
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
                title="No requests in this view"
                description="Requests are recorded when the addon is used."
                filtered={Boolean(q || status || origin || kind)}
                offset={offset}
                onFirstPage={() => setSearch(resetListView(search))}
                action={
                  !(q || status || origin || kind) ? (
                    <Button asChild variant="outline">
                      <Link to={routes.connections.stremio.settings}>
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

export function StremioRequestPage() {
  const sourceName = useSourceNames()
  const { id = '' } = useParams(),
    date = useDate()
  const query = useQuery({
    queryKey: ['stremio-request', id],
    queryFn: ({ signal }) =>
      api<StremioRequest>(`/stremio/requests/${encodeURIComponent(id)}`, { signal }),
    refetchInterval: (query) =>
      query.state.status === 'success' ? false : AUTO_REFRESH_INTERVAL(),
    staleTime: Infinity,
  })
  const item = query.data
  return (
    <div className="page">
      <PageHeader
        title={item ? `Request #${item.id}` : 'Request details'}
        description={
          item
            ? `${kinds[item.kind]} · ${origins[item.origin]} · ${item.resource} · ${date(item.created_at)}`
            : undefined
        }
        back={{ to: routes.connections.stremio.history, label: 'Stremio history' }}
        actions={item && <Outcome item={item} />}
      />
      <ErrorNotice error={query.error} retry={() => void query.refetch()} />
      {query.isPending ? (
        <Loading />
      ) : (
        item && (
          <>
            {item.kind !== 'stream' ? (
              <section className="section-card">
                <h2 className="section-title">Request details</h2>
                <p className="help">
                  {number(item.duration_ms)} ms · {origins[item.origin]}
                  {item.service && ` · ${services[item.service]}`}
                </p>
                <p>
                  {item.outcome === 'results'
                    ? item.kind === 'playback'
                      ? 'Playback link resolved. The link is not stored in history.'
                      : 'Manifest returned.'
                    : item.outcome === 'pending'
                      ? 'The selected torrent is not ready for playback. Try again shortly.'
                      : 'The request could not complete. Check the related service entries in Logs.'}
                </p>
              </section>
            ) : (
              <>
                <dl className="grid grid-cols-2 gap-3 lg:grid-cols-4">
                  <Statistic label="Identified source records" value={item.matched} />
                  <Statistic label="Eligible torrents" value={item.eligible} />
                  <Statistic
                    label="Results returned"
                    value={item.returned}
                    help={
                      <>
                        A torrent can produce one result per configured debrid service. Provider
                        exclusions are counted separately.
                      </>
                    }
                  />
                  <Statistic label="Response time (ms)" value={item.duration_ms} />
                </dl>
                <section className="section-card">
                  <h2 className="section-title">Selection details</h2>
                  <dl className="grid gap-4 sm:grid-cols-2">
                    <div>
                      <dt className="help">Invalid or missing info hash</dt>
                      <dd className="mt-1 tabular-nums">{number(item.invalid_hash)}</dd>
                    </div>
                    <div>
                      <dt className="help">Excluded by language filter</dt>
                      <dd className="mt-1 tabular-nums">{number(item.language_excluded ?? 0)}</dd>
                    </div>
                    <div>
                      <dt className="help">Different episode</dt>
                      <dd className="mt-1 tabular-nums">{number(item.wrong_episode)}</dd>
                    </div>
                    <div>
                      <dt className="help">Private source unavailable for playback</dt>
                      <dd className="mt-1 tabular-nums">{number(item.private_unavailable)}</dd>
                    </div>
                    <div>
                      <dt className="help">No matching video in provider files</dt>
                      <dd className="mt-1 tabular-nums">{number(item.file_unavailable)}</dd>
                    </div>
                  </dl>

                  {item.outcome === 'empty' && (
                    <p role="status" className="notice notice-warning">
                      {item.matched === 0
                        ? 'No current identification was published for this resource.'
                        : (item.language_excluded ?? 0) > 0
                          ? 'The installed language filter excluded source records. Disable it or include more languages in the installation link.'
                          : item.eligible === 0
                            ? 'All source records were excluded by their info hash or episode.'
                            : 'The configured playback services returned no eligible results.'}
                    </p>
                  )}
                  {item.outcome === 'failed' && (
                    <p role="alert" className="notice notice-error">
                      The request could not complete. Check the related service entries in Logs.
                    </p>
                  )}
                </section>
                <section className="space-y-4">
                  <h2 className="section-title">Returned results</h2>
                  <ResultCount total={item.results?.length ?? 0} label="saved results" />
                  {item.results?.length ? (
                    <div className="table-frame">
                      <Table>
                        <TableHeader>
                          <TableRow>
                            <TableHead>Result / source</TableHead>
                            <TableHead>Service / cache</TableHead>
                            <TableHead>File</TableHead>
                            <TableHead>Size</TableHead>
                          </TableRow>
                        </TableHeader>
                        <TableBody>
                          {item.results.map((result, index) => (
                            <TableRow
                              key={`${result.provider}:${result.source_id}:${result.service}:${result.filename}:${index}`}
                            >
                              <TableCell className="max-w-lg whitespace-normal">
                                <p className="font-medium">{result.name}</p>
                                <p className="mt-1 whitespace-pre-wrap break-words text-sm">
                                  {result.title}
                                </p>
                                {result.source_id ? (
                                  <Link
                                    className="data-link mt-2 inline-block text-xs"
                                    to={`${filesExplorerPath}?${params({ provider: result.provider, q: result.source_id })}`}
                                  >
                                    {sourceName(result.provider, result.provider_name)} ·{' '}
                                    {result.source_id}
                                  </Link>
                                ) : (
                                  <p className="help mt-2">
                                    {sourceName(result.provider, result.provider_name)}
                                  </p>
                                )}
                              </TableCell>
                              <TableCell>
                                <p className="mb-1 text-sm">{services[result.service]}</p>
                                <Badge
                                  variant={
                                    result.cache === 'cached'
                                      ? 'success'
                                      : result.cache === 'unknown' || result.cache === 'download'
                                        ? 'warning'
                                        : 'secondary'
                                  }
                                >
                                  {cacheLabels[result.cache]}
                                </Badge>
                              </TableCell>
                              <TableCell className="max-w-md whitespace-normal break-words text-xs">
                                {result.filename}
                              </TableCell>
                              <TableCell className="text-xs">{bytes(result.size)}</TableCell>
                            </TableRow>
                          ))}
                        </TableBody>
                      </Table>
                    </div>
                  ) : (
                    <Empty
                      title={
                        item.returned > 0 ? 'Result details not retained' : 'No results returned'
                      }
                      description={
                        item.returned > 0
                          ? 'The request summary and result counts remain available.'
                          : 'This request did not return any playable result.'
                      }
                    />
                  )}
                  {item.truncated && (
                    <div
                      role="status"
                      className="notice notice-warning flex flex-wrap items-center gap-1.5"
                    >
                      <p>Result details limited. The total count is complete.</p>
                      <InfoTip label="Result details">
                        Result details were limited by the retention settings or the per-request
                        safety limit. The total count above is complete.
                      </InfoTip>
                    </div>
                  )}
                </section>
              </>
            )}
            {Boolean(item.calls?.length) && (
              <section className="space-y-4" aria-label="Provider calls">
                <h2 className="section-title">Provider calls</h2>
                <ResultCount total={item.calls?.length ?? 0} label="calls" />
                <div className="table-frame">
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead>Step</TableHead>
                        <TableHead>Result</TableHead>
                        <TableHead>Response time</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {item.calls!.map((call, index) => (
                        <TableRow
                          key={`${call.phase}:${call.http_status}:${call.error_code}:${index}`}
                        >
                          <TableCell>{providerSteps[call.phase] ?? 'Provider request'}</TableCell>
                          <TableCell>
                            <Badge variant={call.error_code ? 'warning' : 'success'}>
                              {call.error_code
                                ? (providerErrors[call.error_code] ?? 'Provider error')
                                : 'Completed'}
                            </Badge>
                            {call.http_status > 0 && (
                              <p className="help mt-1">HTTP {call.http_status}</p>
                            )}
                          </TableCell>
                          <TableCell className="mono">{number(call.duration_ms)} ms</TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </div>
              </section>
            )}
          </>
        )
      )}
    </div>
  )
}
