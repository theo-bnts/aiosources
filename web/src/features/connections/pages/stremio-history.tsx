import { DetailPageHeader } from '@/app/navigation/detail-page-header'
import { QUERY_KEYS } from '@/lib/query-keys'
import { ArrowRightIcon, GearSixIcon, MagnifyingGlassIcon } from '@phosphor-icons/react'
import { serviceNames } from '@/lib/debrid-providers'
import { FilterSelect } from '@/components/filter-select'
import {
  ResultCount,
  ClearFiltersButton,
  Empty,
  ErrorNotice,
  Loading,
  ListEmpty,
  Pager,
} from '@/components/common'
import { useRef, useState } from 'react'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { Link, useNavigate, useParams } from 'react-router'
import { cn } from '@/lib/utils'

import { api, params, AUTO_REFRESH_INTERVAL } from '@/lib/api'
import { categoricalPalette, chartColors } from '@/lib/charts'
import { useSourceNames } from '@/lib/source-names'
import { number, bytes, percentage, useDate } from '@/lib/format'
import { useURLPagination } from '@/lib/pagination'
import { useListViewState } from '@/app/navigation/detail-navigation'
import { useViewSearchParams } from '@/lib/use-view-search-params'
import { routes, stremioRequestPath } from '@/app/navigation/routes'
import { filesExplorerPath } from '@/app/navigation/source-navigation'
import { resetListView } from '@/lib/list-view'
import type { Page } from '@/lib/types'
import type { StremioRequest, StremioStatistics } from '@/features/connections/lib/stremio-types'
import { providerSteps, providerErrors } from '@/lib/provider-call'
import {
  ChartTooltip,
  InlineBar,
  LegendDot,
  SegmentedBar,
  TooltipMetric,
} from '@/components/charts'
import { Button } from '@/components/ui/button'
import { Statistic, StatisticGroup, StatisticItem } from '@/components/statistic'
import { Badge } from '@/components/ui/badge'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'

const origins = {
  private: 'Private installation',
  trusted: 'Trusted installation',
  public: 'Public installation',
} as const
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
const outcomeNotes: Partial<Record<StremioRequest['outcome'], string>> = {
  invalid:
    'The player asked for a title or an episode in a format this instance does not recognize.',
  failed: 'The request could not complete. Check the related service entries in Logs.',
  cancelled: 'The player closed the connection before the answer was ready.',
  busy: 'Too many requests were running at the same time. This limit is fixed. The player can try again shortly.',
  pending: 'The selected torrent is not ready for playback. Try again shortly.',
}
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
  const navigate = useNavigate()
  const [activeOutcome, setActiveOutcome] = useState<string | null>(null)
  const query = useQuery({
    queryKey: QUERY_KEYS.stremioStatistics,
    gcTime: 0,
    queryFn: ({ signal }) => api<StremioStatistics>('/stremio/statistics', { signal }),
    refetchInterval: AUTO_REFRESH_INTERVAL,
  })
  const stats = query.data
  const notice = <ErrorNotice error={query.error} retry={() => void query.refetch()} />
  const requestCount = stats
    ? `${number(stats.requests)} ${stats.requests === 1 ? 'request' : 'requests'}`
    : undefined
  const detail = requestCount ? `of ${requestCount}` : ''
  const history = routes.connections.stremio.history
  const loadingLabel = query.isPending ? 'Loading request statistics' : undefined
  const statuses = [
    {
      id: 'results',
      label: 'Completed',
      value: stats?.completed ?? 0,
      color: chartColors.positive,
      to: `${history}?status=results`,
      linkLabel: 'View completed requests',
    },
    {
      id: 'empty',
      label: 'Without results',
      value: stats?.empty ?? 0,
      color: chartColors.warning,
      to: `${history}?status=empty`,
      linkLabel: 'View requests without results',
    },
    {
      id: 'failed',
      label: 'Failed or interrupted',
      value: stats?.failed ?? 0,
      color: chartColors.danger,
      to: `${history}?status=failed,cancelled,invalid,busy`,
      linkLabel: 'View failed or interrupted requests',
    },
    {
      id: 'pending',
      label: 'Pending',
      value: stats ? stats.requests - stats.completed - stats.empty - stats.failed : 0,
      color: chartColors.info,
      to: `${history}?status=pending`,
      linkLabel: 'View pending requests',
    },
  ]
  return (
    <div className="page">
      {notice}
      <div className="grid gap-4 xl:grid-cols-3">
        <StatisticGroup
          title="Request outcomes"
          action={
            requestCount ? (
              <span className="text-sm text-muted-foreground tabular-nums">
                {requestCount}
                {stats?.since && ` since ${date(stats.since)}`}
              </span>
            ) : undefined
          }
          columns={4}
          className="xl:col-span-2"
          footer={
            stats && stats.requests > 0 ? (
              <SegmentedBar
                tooltipSide="bottom"
                label="Stremio request outcomes"
                total={stats.requests}
                activeId={activeOutcome}
                onActiveChange={setActiveOutcome}
                segments={statuses.map((status) => ({
                  ...status,
                  detail,
                  onClick: () => navigate(status.to),
                }))}
              />
            ) : undefined
          }
        >
          {statuses.map(({ id, label, value, color, to, linkLabel }) => (
            <StatisticItem
              key={id}
              label={label}
              value={stats ? value : 'Not available'}
              loadingLabel={loadingLabel}
              indicator={color}
              dimmed={activeOutcome !== null && activeOutcome !== id}
              onHighlight={
                stats && value > 0 ? (active) => setActiveOutcome(active ? id : null) : undefined
              }
              tooltip={
                stats && stats.requests > 0 ? (
                  <TooltipMetric
                    color={color}
                    label={label}
                    value={number(value)}
                    share={percentage(value, stats.requests)}
                    detail={detail}
                  />
                ) : undefined
              }
              to={stats ? to : undefined}
              linkLabel={stats ? linkLabel : undefined}
            />
          ))}
        </StatisticGroup>
        <StatisticGroup title="Performance" columns={2}>
          <StatisticItem
            label="Streams returned"
            value={stats ? stats.results : 'Not available'}
            loadingLabel={loadingLabel}
          />
          <StatisticItem
            label="Avg. response time"
            value={stats ? stats.average_ms : 'Not available'}
            loadingLabel={loadingLabel}
            detail={stats ? 'ms' : undefined}
          />
        </StatisticGroup>
      </div>
      {stats && stats.requests > 0 && (
        <div className="grid gap-4 lg:grid-cols-2">
          <StatisticGroup
            title="Requests by installation"
            footer={
              <SegmentedBar
                size="lg"
                label="Stremio requests by installation"
                total={stats.requests}
                segments={[
                  {
                    id: 'private',
                    label: origins.private,
                    inlineLabel: 'Private',
                    value: stats.requests - stats.trusted_requests - stats.public_requests,
                    detail,
                    onClick: () => navigate(`${history}?origin=private`),
                  },
                  {
                    id: 'trusted',
                    label: origins.trusted,
                    inlineLabel: 'Trusted',
                    value: stats.trusted_requests,
                    detail,
                    onClick: () => navigate(`${history}?origin=trusted`),
                  },
                  {
                    id: 'public',
                    label: origins.public,
                    inlineLabel: 'Public',
                    value: stats.public_requests,
                    detail,
                    onClick: () => navigate(`${history}?origin=public`),
                  },
                ]}
              />
            }
          />
          <StatisticGroup
            title="Requests by type"
            footer={
              <SegmentedBar
                size="lg"
                label="Stremio requests by type"
                total={stats.requests}
                segments={[
                  {
                    id: 'stream',
                    label: kinds.stream,
                    value: stats.stream_requests,
                    detail,
                    onClick: () => navigate(`${history}?kind=stream`),
                  },
                  {
                    id: 'manifest',
                    label: kinds.manifest,
                    value: stats.manifest_requests,
                    detail,
                    onClick: () => navigate(`${history}?kind=manifest`),
                  },
                  {
                    id: 'playback',
                    label: kinds.playback,
                    value: stats.requests - stats.stream_requests - stats.manifest_requests,
                    detail,
                    onClick: () => navigate(`${history}?kind=playback`),
                  },
                ]}
              />
            }
          />
        </div>
      )}
      {stats && stats.requests === 0 && (
        <Empty
          title="No Stremio requests yet"
          description="Requests appear when Stremio, Nuvio, or AIOStreams asks this instance for streams."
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
    queryKey: [...QUERY_KEYS.stremioRequests, { q, status, origin, kind, limit, offset }],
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
        className="filter-panel toolbar items-end"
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
                <Table stacked>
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
                        <TableCell className="min-w-52 max-w-xl wrap-anywhere whitespace-normal">
                          <Link
                            className="data-link mono"
                            to={stremioRequestPath(item.id)}
                            state={listState}
                          >
                            {item.resource}
                          </Link>
                          <p className="help mt-1">
                            {[
                              kinds[item.kind],
                              origins[item.origin],
                              `#${item.id}`,
                              item.service ? services[item.service] : null,
                            ]
                              .filter(Boolean)
                              .join(' · ')}
                          </p>
                        </TableCell>
                        <TableCell>
                          <Outcome item={item} />
                        </TableCell>
                        <TableCell label="Returned" className="mono">
                          {item.kind === 'stream' ? number(item.returned) : '—'}
                        </TableCell>
                        <TableCell label="Response time" className="mono">
                          {number(item.duration_ms)} ms
                        </TableCell>
                        <TableCell label="Created" className="text-xs text-muted-foreground">
                          {date(item.created_at)}
                        </TableCell>
                        <TableCell className="max-md:hidden">
                          <Button variant="ghost" size="icon" asChild>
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
  const [activeExclusion, setActiveExclusion] = useState<string | null>(null)
  const query = useQuery({
    queryKey: QUERY_KEYS.stremioRequest(id),
    queryFn: ({ signal }) =>
      api<StremioRequest>(`/stremio/requests/${encodeURIComponent(id)}`, { signal }),
    refetchInterval: (query) =>
      query.state.status === 'success' ? false : AUTO_REFRESH_INTERVAL(),
    staleTime: Infinity,
  })
  const item = query.data
  const exclusions = item
    ? [
        {
          id: 'invalid_hash',
          label: 'Invalid or missing info hash',
          value: item.invalid_hash,
          color: chartColors.danger,
        },
        {
          id: 'language_excluded',
          label: 'Excluded by language filter',
          value: item.language_excluded ?? 0,
          color: categoricalPalette[0],
        },
        {
          id: 'wrong_episode',
          label: 'Different episode',
          value: item.wrong_episode,
          color: chartColors.warning,
        },
        {
          id: 'private_unavailable',
          label: 'Private source unavailable for playback',
          value: item.private_unavailable,
          color: categoricalPalette[1],
        },
        {
          id: 'file_unavailable',
          label: 'No matching video in provider files',
          value: item.file_unavailable,
          color: chartColors.neutral,
        },
      ]
    : []
  const exclusionTotal = exclusions.reduce((sum, entry) => sum + Math.max(0, entry.value), 0)
  const maxCallDuration =
    item?.calls && item.calls.length >= 2
      ? Math.max(...item.calls.map((call) => Math.max(0, call.duration_ms)))
      : 0
  return (
    <div className="page">
      <DetailPageHeader
        title={item ? `Request #${item.id}` : 'Request details'}
        description={
          item
            ? `${kinds[item.kind]} · ${origins[item.origin]} · ${item.resource} · ${date(item.created_at)}`
            : undefined
        }
        back={{ to: routes.connections.stremio.history, label: 'Stremio history' }}
        actions={item && <Outcome item={item} />}
      />
      <ErrorNotice
        error={query.error}
        retry={() => void query.refetch()}
        scope={item ? 'form' : 'blocking'}
      />
      {query.isPending ? (
        <Loading />
      ) : (
        item && (
          <>
            {item.kind !== 'stream' ? (
              <section className="section-card">
                <h2 className="section-title">Request details</h2>
                <p className="help">
                  {[
                    `${number(item.duration_ms)} ms`,
                    origins[item.origin],
                    item.service ? services[item.service] : null,
                  ]
                    .filter(Boolean)
                    .join(' · ')}
                </p>
                <p>
                  {item.outcome === 'results'
                    ? item.kind === 'playback'
                      ? 'Playback link resolved. The link is not stored in history.'
                      : 'Manifest returned.'
                    : item.kind === 'playback' && item.outcome === 'invalid'
                      ? 'The player used a link to a release that was removed or that the current filters exclude. Reopen the stream list to get a new one.'
                      : outcomeNotes[item.outcome]}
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
                  {exclusionTotal > 0 && (
                    <SegmentedBar
                      label="Excluded source records by reason"
                      total={exclusionTotal}
                      activeId={activeExclusion}
                      onActiveChange={setActiveExclusion}
                      segments={exclusions.map((entry) => ({
                        ...entry,
                        detail: `of ${number(exclusionTotal)} excluded`,
                      }))}
                    />
                  )}
                  <dl className="grid gap-4 sm:grid-cols-2">
                    {exclusions.map((entry) => (
                      <div
                        key={entry.id}
                        className={cn(
                          'transition-opacity duration-200',
                          exclusionTotal > 0 &&
                            activeExclusion !== null &&
                            activeExclusion !== entry.id &&
                            'opacity-40',
                        )}
                        onPointerEnter={(event) => {
                          if (event.pointerType === 'mouse' && entry.value > 0)
                            setActiveExclusion(entry.id)
                        }}
                        onPointerLeave={(event) => {
                          if (event.pointerType === 'mouse') setActiveExclusion(null)
                        }}
                      >
                        <dt className="help flex items-center gap-1.5">
                          {exclusionTotal > 0 && <LegendDot color={entry.color} size="xs" />}
                          <span>{entry.label}</span>
                        </dt>
                        <dd className="mt-1 tabular-nums">
                          {exclusionTotal > 0 ? (
                            <ChartTooltip
                              onTouchOpenChange={(open) =>
                                setActiveExclusion(open ? entry.id : null)
                              }
                              content={
                                <TooltipMetric
                                  color={entry.color}
                                  label={entry.label}
                                  value={number(entry.value)}
                                  share={percentage(entry.value, exclusionTotal)}
                                  detail={`of ${number(exclusionTotal)} excluded`}
                                />
                              }
                            >
                              <span className="cursor-default">{number(entry.value)}</span>
                            </ChartTooltip>
                          ) : (
                            number(entry.value)
                          )}
                        </dd>
                      </div>
                    ))}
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
                      {outcomeNotes.failed}
                    </p>
                  )}
                  {(item.outcome === 'invalid' ||
                    item.outcome === 'cancelled' ||
                    item.outcome === 'busy') && (
                    <p role="status" className="notice notice-warning">
                      {outcomeNotes[item.outcome]}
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
                    <p role="status" className="notice notice-warning">
                      Result details limited by retention or safety limits. The total count above is
                      complete.
                    </p>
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
                          <TableCell className="mono">
                            <div className="flex items-center gap-3">
                              <span className="shrink-0 sm:min-w-16">
                                {number(call.duration_ms)} ms
                              </span>
                              {maxCallDuration > 0 && (
                                <InlineBar
                                  value={call.duration_ms}
                                  max={maxCallDuration}
                                  color={
                                    call.error_code ? chartColors.warning : chartColors.positive
                                  }
                                  className="hidden max-w-36 flex-1 sm:block"
                                />
                              )}
                            </div>
                          </TableCell>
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
