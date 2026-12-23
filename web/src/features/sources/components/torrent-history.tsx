import { QUERY_KEYS } from '@/lib/query-keys'
import {
  ArrowRightIcon,
  ClockCounterClockwiseIcon,
  DatabaseIcon,
  LinkIcon,
} from '@phosphor-icons/react'
import { useState } from 'react'
import { ResultCount } from '@/components/common'
import { useQuery } from '@tanstack/react-query'
import { Link, useLocation } from 'react-router-dom'

import { api, params } from '@/lib/api'
import { chartColors } from '@/lib/charts'
import { useSourceNames } from '@/lib/source-names'
import type { CatalogOrigin, Page, Torrent } from '@/lib/types'
import type {
  OccurrenceHistory,
  RunChanges,
  TorrentChange,
} from '@/features/activity/lib/history-types'
import { OccurrenceLink } from '@/app/navigation/occurrence-navigation'
import {
  decodeSearchJSON,
  exactField,
  exactJSON,
  fieldChanges,
} from '@/features/sources/lib/search-json'
import { bytes, number, percentage, useDate } from '@/lib/format'
import { useURLPagination } from '@/lib/pagination'
import { useListViewState } from '@/app/navigation/detail-navigation'
import { useViewSearchParams } from '@/lib/use-view-search-params'
import { rawRecordPath, routes, runDetailPath } from '@/app/navigation/routes'
import { SegmentedBar, TooltipMetric } from '@/components/charts'
import { Badge } from '@/components/ui/badge'
import { StatisticGroup, StatisticItem } from '@/components/statistic'
import { Button } from '@/components/ui/button'
import { Disclosure } from '@/components/ui/disclosure'
import { InfoTip } from '@/components/ui/info-tip'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { CodeEditor } from '@/components/lazy-code-editor'
import { ListEmpty, ErrorNotice, Loading, Pager } from '@/components/common'

export function TorrentTable({
  items,
  onOpen,
}: {
  items: Torrent[]
  onOpen?: (torrent: Torrent, target: HTMLElement) => void
}) {
  const date = useDate()
  const sourceName = useSourceNames()
  const listState = useListViewState()
  return (
    <div className="table-frame">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>Title / source ID</TableHead>
            <TableHead>Source</TableHead>
            <TableHead>Size</TableHead>
            <TableHead>Last seen</TableHead>
            <TableHead>
              <span className="sr-only">Open processed record</span>
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {items.map((torrent) => (
            <TableRow key={torrent.occurrence_id}>
              <TableCell className="min-w-64 max-w-lg whitespace-normal">
                <OccurrenceLink
                  className="data-link text-left font-medium leading-6"
                  occurrenceId={torrent.occurrence_id}
                  torrent={torrent}
                  onClick={(event) => {
                    if (
                      onOpen &&
                      !event.ctrlKey &&
                      !event.metaKey &&
                      !event.shiftKey &&
                      !event.altKey &&
                      event.button === 0
                    ) {
                      event.preventDefault()
                      onOpen(torrent, event.currentTarget)
                    }
                  }}
                >
                  {torrent.fields?.title != null ? exactField(torrent.fields.title) : 'Untitled'}
                </OccurrenceLink>
                <p className="mono mt-1 break-all text-muted-foreground">{torrent.source_id}</p>
              </TableCell>
              <TableCell className="text-xs">
                {sourceName(torrent.provider_id)}
                {torrent.origin && <p className="mt-1 text-muted-foreground">Remote · read-only</p>}
              </TableCell>
              <TableCell
                className="font-mono text-xs"
                title={
                  torrent.fields?.size != null
                    ? `${exactField(torrent.fields.size)} bytes`
                    : undefined
                }
              >
                {bytes(torrent.fields?.size)}
              </TableCell>
              <TableCell className="text-xs text-muted-foreground">
                {date(torrent.last_seen_at)}
              </TableCell>
              <TableCell>
                {torrent.raw_id != null ? (
                  <Button asChild variant="ghost" size="icon-sm">
                    <Link
                      to={rawRecordPath(torrent.raw_id)}
                      state={listState}
                      aria-label={`Open processed record for ${torrent.source_id}`}
                    >
                      <ArrowRightIcon aria-hidden="true" />
                    </Link>
                  </Button>
                ) : (
                  <InfoTip label="Processed record unavailable">
                    The processed record is not available for this occurrence. Open its title to
                    view the retained torrent information.
                  </InfoTip>
                )}
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </div>
  )
}

function Provenance({
  origin,
  title = 'Original provenance',
}: {
  origin?: CatalogOrigin
  title?: string
}) {
  if (!origin) return null
  return (
    <section className="notice space-y-3">
      <div className="flex min-w-0 items-center gap-1.5">
        <h3 className="font-medium">{title}</h3>
        <InfoTip label={title}>
          Read-only imported values. The original identity is preserved independently of every other
          source occurrence.
        </InfoTip>
      </div>

      <dl className="grid gap-3 text-xs sm:grid-cols-3">
        {(
          [
            ['Origin instance', origin.instance_id],
            ['Origin provider', origin.provider_id],
            ['Origin record', origin.source_id],
          ] as const
        ).map(([label, value]) => (
          <div className="min-w-0" key={label}>
            <dt className="text-muted-foreground">{label}</dt>
            <dd className="mono mt-1 break-all">{value}</dd>
          </div>
        ))}
      </dl>
    </section>
  )
}

function ChangeFieldDiff({ change }: { change: TorrentChange }) {
  const differences = fieldChanges(change.before, change.after)
  const provenanceChanged =
    change.before_origin?.instance_id !== change.origin?.instance_id ||
    change.before_origin?.provider_id !== change.origin?.provider_id ||
    change.before_origin?.source_id !== change.origin?.source_id
  return (
    <div className="space-y-4">
      {differences.length ? (
        <div className="glass-surface divide-y divide-white/[0.05] rounded-2xl">
          {differences.map((difference) => (
            <div className="space-y-3 p-3" key={difference.key}>
              <div className="flex flex-wrap items-center gap-2">
                <code className="break-all text-xs">{difference.key}</code>
                <Badge variant="outline">{difference.kind}</Badge>
              </div>
              <div className="grid gap-3 md:grid-cols-2">
                <div className="min-w-0">
                  <p className="mb-1 text-xs text-muted-foreground">Before</p>
                  {difference.had ? (
                    <pre className="max-h-64 overflow-auto whitespace-pre-wrap break-all rounded bg-muted/40 p-3 font-mono text-xs">
                      {exactJSON(difference.before)}
                    </pre>
                  ) : (
                    <p className="rounded-2xl bg-black/25 p-3 text-xs text-muted-foreground">
                      Field absent
                    </p>
                  )}
                </div>
                <div className="min-w-0">
                  <p className="mb-1 text-xs text-muted-foreground">After</p>
                  {difference.has ? (
                    <pre className="max-h-64 overflow-auto whitespace-pre-wrap break-all rounded bg-muted/40 p-3 font-mono text-xs">
                      {exactJSON(difference.after)}
                    </pre>
                  ) : (
                    <p className="rounded-2xl bg-black/25 p-3 text-xs text-muted-foreground">
                      Field absent
                    </p>
                  )}
                </div>
              </div>
            </div>
          ))}
        </div>
      ) : (
        <p className="help">
          No mapped field differences. This transition may change the occurrence’s publication state
          or provenance.
        </p>
      )}
      <Disclosure title="Complete before / after snapshots" variant="inline" lazy>
        <div className="grid gap-3 md:grid-cols-2">
          {(['before', 'after'] as const).map((key) => (
            <div className="min-w-0" key={key}>
              <p className="mb-1 text-xs text-muted-foreground">
                {key === 'before' ? 'Before' : 'After'}
              </p>
              {change[key] === null ? (
                <p className="help">Occurrence not published in this state.</p>
              ) : (
                <pre className="max-h-96 overflow-auto whitespace-pre-wrap break-all rounded bg-muted/40 p-3 font-mono text-xs">
                  {exactJSON(change[key])}
                </pre>
              )}
            </div>
          ))}
        </div>
      </Disclosure>
      {provenanceChanged ? (
        <div className="space-y-3">
          {change.before_origin ? (
            <Provenance origin={change.before_origin} title="Provenance before publication" />
          ) : (
            <p className="notice">
              {change.before === null
                ? 'Before: no published occurrence.'
                : 'Before: local source provenance.'}
            </p>
          )}
          {change.origin ? (
            <Provenance origin={change.origin} title="Provenance after publication" />
          ) : (
            <p className="notice">
              {change.after === null
                ? 'After: no published occurrence.'
                : 'After: local source provenance.'}
            </p>
          )}
        </div>
      ) : (
        <Provenance origin={change.origin} />
      )}
    </div>
  )
}

function ChangeEntry({ change }: { change: TorrentChange }) {
  const date = useDate()
  const location = useLocation()
  const listState = useListViewState()
  const isRemote = location.pathname.startsWith(routes.sources.remoteCatalogs.history)
  return (
    <Disclosure
      title={
        <>
          <span className="flex flex-wrap items-center gap-x-3 gap-y-2">
            <Badge
              variant="outline"
              className={change.kind === 'deleted' ? 'border-destructive/30 text-destructive' : ''}
            >
              {change.kind === 'added'
                ? 'Added'
                : change.kind === 'deleted'
                  ? 'Deleted'
                  : 'Updated'}
            </Badge>
            <span>{date(change.occurred_at)}</span>
            <span className="text-xs text-muted-foreground">View field differences</span>
          </span>
        </>
      }
    >
      {change.run_id ? (
        <Link
          className="data-link inline-flex items-center gap-2 break-all text-xs"
          to={`${runDetailPath(change.run_id, isRemote)}?tab=changes`}
          state={listState}
        >
          Run {change.run_id}
          <ArrowRightIcon aria-hidden="true" className="shrink-0" />
        </Link>
      ) : (
        <p className="help">No run attribution recorded for this publication.</p>
      )}
      <ChangeFieldDiff change={change} />
    </Disclosure>
  )
}

export function OccurrenceDialog({
  id,
  torrent: initialTorrent,
  onClose,
  onOpen,
  onReturnFocus,
}: {
  id: string
  torrent?: Torrent
  onClose: () => void
  onOpen: (torrent: Torrent, target: HTMLElement) => void
  onReturnFocus: () => void
}) {
  const date = useDate()
  const sourceName = useSourceNames()
  const listState = useListViewState()
  const historyPage = useURLPagination({
    limitKey: 'history_limit',
    offsetKey: 'history_offset',
    replace: true,
  })
  const relatedPage = useURLPagination({
    limitKey: 'related_limit',
    offsetKey: 'related_offset',
    replace: true,
  })
  const [search, setSearch] = useViewSearchParams()
  const valid = /^[a-f0-9]{64}$/.test(id)
  const historyOffset = historyPage.offset
  const relatedOffset = relatedPage.offset
  const requestedTab = search.get('occurrence_tab')
  const history = useQuery({
    queryKey: [...QUERY_KEYS.torrentHistory, id, historyOffset, historyPage.limit],
    queryFn: ({ signal }) =>
      api<OccurrenceHistory>(
        `/torrents/${encodeURIComponent(id)}/history?${params({ limit: historyPage.limit, offset: historyOffset })}`,
        { signal },
        decodeSearchJSON<OccurrenceHistory>,
      ),
    enabled: valid,
    placeholderData: (previousData, previousQuery) =>
      previousQuery?.queryKey[1] === id ? previousData : undefined,
  })
  const torrent = history.data ? history.data.current : initialTorrent
  const showFields =
    Boolean(torrent) ||
    (history.isPending &&
      !history.isError &&
      requestedTab !== 'history' &&
      requestedTab !== 'related')
  const activeTab =
    requestedTab === 'related' ||
    requestedTab === 'history' ||
    (requestedTab === 'fields' && showFields)
      ? requestedTab
      : showFields
        ? 'fields'
        : 'history'
  const related = useQuery({
    queryKey: [...QUERY_KEYS.torrentRelated, id, relatedOffset, relatedPage.limit],
    queryFn: ({ signal }) =>
      api<Page<Torrent>>(
        `/torrents/${encodeURIComponent(id)}/related?${params({ limit: relatedPage.limit, offset: relatedOffset })}`,
        { signal },
        decodeSearchJSON<Page<Torrent>>,
      ),
    enabled: valid && activeTab === 'related',
    placeholderData: (previousData, previousQuery) =>
      previousQuery?.queryKey[1] === id ? previousData : undefined,
  })
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
    >
      <DialogContent
        aria-describedby={torrent || history.data ? 'occurrence-description' : undefined}
        className="min-w-0 sm:max-w-5xl"
        onCloseAutoFocus={(event) => {
          event.preventDefault()
          onReturnFocus()
        }}
      >
        <DialogHeader>
          <div className="flex min-w-0 items-center gap-1.5">
            <DialogTitle>Source occurrence</DialogTitle>
            <InfoTip label="Source occurrence">
              Every source occurrence is independent. Matching info hashes do not merge records or
              remove them from search.
            </InfoTip>
          </div>
          {(torrent || history.data) && (
            <DialogDescription
              id="occurrence-description"
              className="break-all"
            >{`${sourceName(torrent?.provider_id ?? history.data?.provider_id)} · ${torrent?.source_id ?? history.data?.source_id}`}</DialogDescription>
          )}
        </DialogHeader>
        {!valid ? (
          <ErrorNotice
            error={
              new Error(
                'This occurrence ID is invalid. Open a record from the torrent list or run changes.',
              )
            }
          />
        ) : (
          <>
            <Tabs
              value={activeTab}
              onValueChange={(value) => {
                const next = new URLSearchParams(search)
                next.set('occurrence_tab', value)
                setSearch(next, { replace: true, preventScrollReset: true })
              }}
            >
              <TabsList>
                {showFields && (
                  <TabsTrigger value="fields">
                    <DatabaseIcon aria-hidden="true" />
                    Published fields
                  </TabsTrigger>
                )}
                <TabsTrigger value="history">
                  <ClockCounterClockwiseIcon aria-hidden="true" />
                  Change history
                </TabsTrigger>
                <TabsTrigger value="related">
                  <LinkIcon aria-hidden="true" />
                  Related occurrences
                </TabsTrigger>
              </TabsList>
              {showFields && (
                <TabsContent value="fields" className="mt-5 space-y-4">
                  {torrent ? (
                    <>
                      <dl className="grid grid-cols-2 gap-4 text-xs">
                        <div>
                          <dt className="text-muted-foreground">First seen</dt>
                          <dd className="mt-1">{date(torrent.first_seen_at)}</dd>
                        </div>
                        <div>
                          <dt className="text-muted-foreground">Last seen</dt>
                          <dd className="mt-1">{date(torrent.last_seen_at)}</dd>
                        </div>
                      </dl>
                      <Provenance origin={torrent.origin} />
                      {torrent.historical && (
                        <div className="notice flex flex-wrap items-center gap-1.5">
                          <p>Imported history.</p>
                          <InfoTip label="Imported history">
                            Imported normalized history. No raw original was fabricated for this
                            data.
                          </InfoTip>
                        </div>
                      )}
                      <CodeEditor
                        label="Interpreted torrent fields"
                        value={exactJSON(torrent.fields ?? {})}
                        language="json"
                        readOnly
                        height="400px"
                      />
                      {torrent.raw_id != null && (
                        <Button asChild>
                          <Link to={rawRecordPath(torrent.raw_id)} state={listState}>
                            View processed record
                            <ArrowRightIcon aria-hidden="true" />
                          </Link>
                        </Button>
                      )}
                    </>
                  ) : (
                    <Loading />
                  )}
                </TabsContent>
              )}
              <TabsContent value="history" className="mt-5 space-y-4">
                <ErrorNotice error={history.error} retry={() => void history.refetch()} />
                {history.isPending ? (
                  <Loading label="Loading occurrence history" />
                ) : (
                  history.data && (
                    <>
                      <div className="flex items-center gap-1.5 text-sm font-medium">
                        <span>Published changes</span>
                        <InfoTip label="Change history">
                          Semantic publication changes, newest first. Processed records without
                          changed values are not updates. Missing fields and explicit null values
                          remain distinct.
                        </InfoTip>
                      </div>
                      <Provenance origin={history.data.origin} />
                      {history.data.history_since && (
                        <p className="help">History since {date(history.data.history_since)}.</p>
                      )}
                      {history.data.baseline && (
                        <Disclosure
                          title={
                            <>
                              Pre-existing{' '}
                              {history.data.baseline.deleted ? 'retired occurrence' : 'snapshot'} ·
                              baseline
                            </>
                          }
                          className="bg-muted/50"
                        >
                          <div className="space-y-3">
                            <div className="help flex flex-wrap items-center gap-1.5">
                              <p>Baseline · {date(history.data.baseline.recorded_at)}.</p>
                              <InfoTip label="Baseline">
                                Baseline recorded {date(history.data.baseline.recorded_at)} when
                                history tracking began. This is not an addition attributed to an
                                earlier run; older field transitions may not be available.
                              </InfoTip>
                            </div>
                            <Provenance origin={history.data.baseline.origin} />
                            {history.data.baseline.fields === null ? (
                              <p className="help">
                                No previous mapped field snapshot is available.
                              </p>
                            ) : (
                              <pre className="max-h-96 overflow-auto whitespace-pre-wrap break-all font-mono text-xs">
                                {exactJSON(history.data.baseline.fields)}
                              </pre>
                            )}
                          </div>
                        </Disclosure>
                      )}
                      <ResultCount total={history.data.total} label="changes" />
                      {history.data.items?.length ? (
                        history.data.items.map((change) => (
                          <ChangeEntry key={change.id} change={change} />
                        ))
                      ) : (
                        <ListEmpty
                          title={
                            historyOffset
                              ? 'No changes on this page'
                              : 'No tracked publication changes'
                          }
                          description={
                            history.data.baseline
                              ? 'The retained baseline is available above. No semantic transitions are recorded in this view.'
                              : 'No semantic transitions are recorded in this view. Retained legacy identities may not have earlier field snapshots.'
                          }
                          offset={historyOffset}
                          onFirstPage={() => historyPage.setOffset(0)}
                        />
                      )}
                      <Pager
                        total={history.data.total}
                        limit={history.data.limit}
                        offset={history.data.offset}
                        busy={history.isFetching}
                        onChange={historyPage.setOffset}
                      />
                    </>
                  )
                )}
              </TabsContent>
              <TabsContent value="related" className="mt-5 space-y-4">
                <ErrorNotice error={related.error} retry={() => void related.refetch()} />
                {related.isPending ? (
                  <Loading label="Loading related occurrences" />
                ) : (
                  related.data && (
                    <>
                      <ResultCount
                        total={related.data.total}
                        label="related torrents"
                        help={
                          <>
                            Other live occurrences with the same nonempty info hash. Each source
                            record is listed separately, including multiple records from one source.
                          </>
                        }
                      />
                      {related.data.items?.length ? (
                        <TorrentTable items={related.data.items} onOpen={onOpen} />
                      ) : (
                        <ListEmpty
                          title="No related occurrences"
                          description="There are no other live records with this info hash in the current page. Records without a usable info hash have no related matches."
                          offset={relatedOffset}
                          onFirstPage={() => relatedPage.setOffset(0)}
                        />
                      )}
                      <Pager
                        total={related.data.total}
                        limit={related.data.limit}
                        offset={related.data.offset}
                        busy={related.isFetching}
                        onChange={relatedPage.setOffset}
                      />
                    </>
                  )
                )}
              </TabsContent>
            </Tabs>
          </>
        )}
      </DialogContent>
    </Dialog>
  )
}

export function RunPublicationCounts({ data }: { data: RunChanges }) {
  const date = useDate()
  const [activeKind, setActiveKind] = useState<string | null>(null)
  const total = data.counts.added + data.counts.updated + data.counts.deleted
  const meta = {
    added: { label: 'Added', color: chartColors.positive },
    updated: { label: 'Updated', color: chartColors.info },
    deleted: { label: 'Deleted', color: chartColors.danger },
  } as const
  const kinds = ['added', 'updated', 'deleted'] as const
  return (
    <section className="space-y-3" aria-labelledby="publication-counts-title">
      <h2 id="publication-counts-title" className="section-title">
        Published changes
      </h2>
      {!data.history_complete && (
        <div className="notice flex flex-wrap items-center gap-1.5">
          <p>Partial history{data.history_since ? ` since ${date(data.history_since)}` : ''}.</p>
          <InfoTip label="Partial history">
            This run predates complete history tracking
            {data.history_since ? ` (${date(data.history_since)})` : ''}. The values below show only
            recorded changes, not a reconstructed total for the run.
          </InfoTip>
        </div>
      )}
      <StatisticGroup
        title={data.history_complete ? 'Change breakdown' : 'Recorded changes'}
        columns={3}
        footer={
          total > 0 ? (
            <SegmentedBar
              tooltipSide="bottom"
              label="Published change breakdown"
              total={total}
              activeId={activeKind}
              onActiveChange={setActiveKind}
              segments={kinds.map((kind) => ({
                id: kind,
                label: meta[kind].label,
                value: data.counts[kind],
                color: meta[kind].color,
                detail: `of ${number(total)} ${data.history_complete ? 'changes' : 'recorded changes'}`,
              }))}
            />
          ) : undefined
        }
      >
        {kinds.map((kind) => {
          const count = data.counts[kind]
          const { label, color } = meta[kind]
          return (
            <StatisticItem
              key={kind}
              label={`${label}${!data.history_complete ? ' (recorded)' : ''}`}
              value={count}
              indicator={total > 0 ? color : undefined}
              dimmed={activeKind !== null && activeKind !== kind}
              onHighlight={count > 0 ? (active) => setActiveKind(active ? kind : null) : undefined}
              tooltip={
                total > 0 ? (
                  <TooltipMetric
                    color={color}
                    label={label}
                    value={number(count)}
                    share={percentage(count, total)}
                    detail={`of ${number(total)} ${data.history_complete ? 'changes' : 'recorded changes'}`}
                  />
                ) : undefined
              }
            />
          )
        })}
      </StatisticGroup>
    </section>
  )
}

export function RunChangesList({
  data,
  busy,
  onPage,
}: {
  data: RunChanges
  busy: boolean
  onPage: (offset: number) => void
}) {
  const sourceName = useSourceNames()
  return (
    <div className="space-y-4">
      <ResultCount total={data.total} label="changes" />
      {data.items?.length ? (
        data.items.map((change) => (
          <section className="space-y-3" key={change.id}>
            <div className="flex flex-wrap items-start justify-between gap-3">
              <div className="min-w-0 flex-1">
                <h3 className="break-words text-sm font-medium">
                  {(change.after ?? change.before)?.title == null
                    ? 'Untitled occurrence'
                    : exactField((change.after ?? change.before)?.title)}
                </h3>
                <p className="mono mt-1 break-all text-muted-foreground">
                  {sourceName(change.provider_id)} · {change.source_id}
                </p>
              </div>
              <Button variant="outline" size="sm" asChild>
                <OccurrenceLink occurrenceId={change.occurrence_id} tab="history">
                  Occurrence history
                  <ArrowRightIcon aria-hidden="true" />
                </OccurrenceLink>
              </Button>
            </div>
            <ChangeEntry change={change} />
          </section>
        ))
      ) : (
        <ListEmpty
          title={
            data.offset
              ? 'No changes on this page'
              : data.history_complete
                ? 'No published changes'
                : 'No tracked changes for this run'
          }
          description={
            data.history_complete
              ? 'This run has not committed any additions, field updates, or deletions. Processed records are shown separately.'
              : 'Earlier publications were not fully tracked. No change totals have been inferred from processed record counts.'
          }
          offset={data.offset}
          onFirstPage={() => onPage(0)}
        />
      )}
      <Pager
        total={data.total}
        limit={data.limit}
        offset={data.offset}
        busy={busy}
        onChange={onPage}
      />
    </div>
  )
}
