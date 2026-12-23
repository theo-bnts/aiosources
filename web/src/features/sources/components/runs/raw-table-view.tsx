import { FiltersDisclosure } from '@/components/filters-disclosure'
import { QUERY_KEYS } from '@/lib/query-keys'
import { ArrowRightIcon, MagnifyingGlassIcon } from '@phosphor-icons/react'
import { useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { cn } from '@/lib/utils'
import { api, params } from '@/lib/api'
import { chartColors } from '@/lib/charts'
import { ChartTooltip, LegendDot, SegmentedBar, TooltipMetric } from '@/components/charts'
import { useListViewState } from '@/app/navigation/detail-navigation'
import { useViewSearchParams } from '@/lib/use-view-search-params'
import { messageText, number, percentage, useDate } from '@/lib/format'
import { resetListView } from '@/lib/list-view'
import { identificationResultsPath } from '@/app/navigation/metadata-navigation'
import { useURLPagination } from '@/lib/pagination'
import { rawPagePath, rawRecordPath } from '@/app/navigation/routes'
import { decodeSearchJSON, exactField } from '@/features/sources/lib/search-json'
import type { Page, RawRecord } from '@/lib/types'
import {
  ClearFiltersButton,
  ErrorNotice,
  ListEmpty,
  Loading,
  Pager,
  ResultCount,
} from '@/components/common'
import { FilterSelect } from '@/components/filter-select'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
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

function ProcessedRecordFilters({
  q,
  processing,
  onFilter,
  onProcessingChange,
  onClear,
  compact,
}: {
  q: string
  processing: string
  onFilter: (q: string) => void
  onProcessingChange: (value: string, currentQ?: string) => void
  onClear: () => void
  compact: boolean
}) {
  const formRef = useRef<HTMLFormElement>(null)
  return (
    <form
      ref={formRef}
      className="filter-panel space-y-4"
      aria-label="Processed record filters"
      onSubmit={(event) => {
        event.preventDefault()
        onFilter(String(new FormData(event.currentTarget).get('q') ?? '').trim())
      }}
    >
      <div className="field">
        <Label htmlFor="raw-search">Search text</Label>
        <Input
          key={q}
          id="raw-search"
          name="q"
          defaultValue={q}
          placeholder="Search record data…"
        />
      </div>
      <FiltersDisclosure
        active={processing ? 1 : 0}
        help={
          <>
            {compact && (
              <p>
                Storage saving retains record errors here. Successful records are omitted; response
                errors remain in Events, and imported torrents remain in Files → Explorer.
              </p>
            )}
            <p>
              Errors and ignored records explain source import processing. Review torrent
              identification in{' '}
              <Link className="data-link" to={identificationResultsPath}>
                Identification
              </Link>
              .
            </p>
          </>
        }
      >
        <div className="field">
          <Label htmlFor="run-raw-processing">Processing result</Label>
          <FilterSelect
            id="run-raw-processing"
            label="Processing result"
            allLabel="All results"
            value={processing}
            onChange={(value) =>
              onProcessingChange(
                value,
                formRef.current
                  ? String(new FormData(formRef.current).get('q') ?? '').trim()
                  : undefined,
              )
            }
            options={[
              { value: 'error', label: 'Errors' },
              { value: 'ignored', label: 'Ignored' },
              { value: 'enrichment', label: 'Enrichment' },
              { value: 'accepted', label: 'Accepted' },
            ]}
          />
        </div>
      </FiltersDisclosure>
      <div className="flex flex-wrap gap-2">
        <Button id="raw-submit" type="submit">
          <MagnifyingGlassIcon aria-hidden="true" />
          Search
        </Button>
        <ClearFiltersButton onClear={onClear} />
      </div>
    </form>
  )
}

export function RawTableView({ runId, compact = false }: { runId: string; compact?: boolean }) {
  const listState = useListViewState()
  const date = useDate()
  const [activeBucket, setActiveBucket] = useState<string | null>(null)
  const [search, setSearch] = useViewSearchParams()
  const statusKey = 'raw_status'
  const processing = search.get(statusKey) ?? ''
  const qKey = 'raw_q'
  const offsetKey = 'raw_offset'
  const q = search.get(qKey) ?? ''
  const pagination = useURLPagination({ offsetKey, limitKey: 'raw_limit' })
  const { limit, offset } = pagination
  const run = runId
  const records = useQuery({
    queryKey: [...QUERY_KEYS.raw, { run, q, status: processing, offset, limit }],
    queryFn: ({ signal }) =>
      api<Page<RawRecord> & { counts: Record<string, number> }>(
        `/raw?${params({ run, q, status: processing, limit, offset })}`,
        { signal },
        decodeSearchJSON<Page<RawRecord> & { counts: Record<string, number> }>,
      ),
    placeholderData: (previousData, previousQuery) =>
      (previousQuery?.queryKey[1] as { run?: string } | undefined)?.run === run
        ? previousData
        : undefined,
  })
  return (
    <div className="space-y-5">
      <ProcessedRecordFilters
        compact={compact}
        q={q}
        processing={processing}
        onClear={() =>
          setSearch(resetListView(search, [qKey, statusKey], offsetKey), { flushSync: true })
        }
        onFilter={(nextQ) => {
          const next = new URLSearchParams(search)
          next.delete(offsetKey)
          nextQ ? next.set(qKey, nextQ) : next.delete(qKey)
          setSearch(next, { flushSync: true })
        }}
        onProcessingChange={(value, draftQ) => {
          const next = resetListView(search, [], offsetKey)
          if (draftQ !== undefined) {
            draftQ ? next.set(qKey, draftQ) : next.delete(qKey)
          }
          value ? next.set(statusKey, value) : next.delete(statusKey)
          setSearch(next, { flushSync: true })
        }}
      />
      {records.data?.counts &&
        !compact &&
        (() => {
          const c = records.data.counts
          const countTotal =
            (c.error ?? 0) + (c.ignored ?? 0) + (c.enrichment ?? 0) + (c.accepted ?? 0)
          const toggleProcessing = (value: string) => {
            const next = resetListView(search, [], offsetKey)
            if (processing === value) next.delete(statusKey)
            else next.set(statusKey, value)
            setSearch(next, { flushSync: true })
          }
          const buckets = [
            { id: 'error', label: 'Errors', value: c.error ?? 0, color: chartColors.danger },
            { id: 'ignored', label: 'Ignored', value: c.ignored ?? 0, color: chartColors.neutral },
            {
              id: 'enrichment',
              label: 'Enrichment',
              value: c.enrichment ?? 0,
              color: chartColors.info,
            },
            {
              id: 'accepted',
              label: 'Accepted',
              value: c.accepted ?? 0,
              color: chartColors.positive,
            },
          ] as const
          return (
            <div className="space-y-2">
              {countTotal > 0 ? (
                <>
                  <SegmentedBar
                    label="Processed records breakdown"
                    total={countTotal}
                    activeId={activeBucket}
                    onActiveChange={setActiveBucket}
                    segments={buckets.map((bucket) => ({
                      ...bucket,
                      detail: 'Click to filter',
                      onClick: () => toggleProcessing(bucket.id),
                    }))}
                  />
                  <div
                    role="status"
                    aria-label={`${number(c.error)} errors, ${number(c.ignored)} ignored, ${number(c.enrichment)} enrichment, ${number(c.accepted)} accepted across the current source, import and text filters.`}
                    className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground"
                    onPointerLeave={(event) => {
                      if (event.pointerType === 'mouse') setActiveBucket(null)
                    }}
                  >
                    {buckets.map((bucket) => (
                      <ChartTooltip
                        key={bucket.id}
                        side="bottom"
                        interactive
                        onTouchOpenChange={(open) => setActiveBucket(open ? bucket.id : null)}
                        content={
                          <TooltipMetric
                            color={bucket.color}
                            label={bucket.label}
                            value={number(bucket.value)}
                            share={percentage(bucket.value, countTotal)}
                            detail="Click to filter"
                          />
                        }
                      >
                        <button
                          type="button"
                          onClick={() => toggleProcessing(bucket.id)}
                          aria-pressed={processing === bucket.id}
                          className={cn(
                            'inline-flex cursor-pointer items-center gap-1.5 rounded-sm border-0 bg-transparent p-0 text-xs text-muted-foreground outline-none transition-opacity duration-200 hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring',
                            processing === bucket.id && 'font-medium text-foreground',
                            activeBucket !== null && activeBucket !== bucket.id && 'opacity-40',
                          )}
                          onPointerEnter={(event) => {
                            if (event.pointerType === 'mouse' && bucket.value > 0)
                              setActiveBucket(bucket.id)
                          }}
                        >
                          <LegendDot color={bucket.color} size="xs" />
                          <span>{bucket.label}</span>
                        </button>
                      </ChartTooltip>
                    ))}
                  </div>
                </>
              ) : (
                <p className="help" role="status">
                  No processed records across the current source, import and text filters.
                </p>
              )}
            </div>
          )
        })()}
      <ErrorNotice error={records.error} retry={() => void records.refetch()} />
      {records.isPending ? (
        <Loading />
      ) : (
        records.data && (
          <div
            className={cn(
              'space-y-5 transition-opacity duration-150',
              records.isPlaceholderData && records.isFetching && 'opacity-70',
            )}
          >
            <ResultCount total={records.data.total} label="processed records" />
            {records.data.items?.length ? (
              <div className="table-frame">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>Record / title</TableHead>
                      <TableHead>Format</TableHead>
                      <TableHead>Processing</TableHead>
                      <TableHead>Page</TableHead>
                      <TableHead>Observed</TableHead>
                      <TableHead>
                        <span className="sr-only">View</span>
                      </TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {records.data.items.map((record) => (
                      <TableRow key={record.id}>
                        <TableCell className="min-w-52 max-w-xl whitespace-normal">
                          <Link
                            className="font-medium leading-6 hover:text-primary"
                            to={rawRecordPath(record.id)}
                            state={listState}
                          >
                            {record.fields?.title != null
                              ? exactField(record.fields.title)
                              : record.source_id || 'Source ID missing'}
                          </Link>
                          <p className="mono mt-1 text-muted-foreground">
                            {`#${record.id}${record.source_id ? ` · ${record.source_id}` : ''}`}
                          </p>
                          {record.payload_retained === false && (
                            <p className="mt-1 text-xs text-muted-foreground">
                              Raw payload not stored
                            </p>
                          )}
                        </TableCell>
                        <TableCell className="font-mono text-xs text-muted-foreground">
                          {record.content_type || 'Not specified'}
                        </TableCell>
                        <TableCell>
                          {record.error ? (
                            <div className="max-w-sm whitespace-normal">
                              <Badge
                                variant="outline"
                                className="border-destructive/30 text-destructive"
                              >
                                Error
                              </Badge>
                              <p className="notice notice-error notice-compact mt-1.5 break-words">
                                {messageText(record.error)}
                              </p>
                            </div>
                          ) : record.auxiliary ? (
                            <Badge variant="outline">Enrichment</Badge>
                          ) : record.ignored ? (
                            <Badge variant="outline">Ignored</Badge>
                          ) : (
                            <span className="text-xs text-muted-foreground">Accepted</span>
                          )}
                        </TableCell>
                        <TableCell className="font-mono text-xs">
                          {record.page_id > 0 && record.payload_retained !== false ? (
                            <Link
                              className="data-link"
                              to={rawPagePath(record.page_id)}
                              state={listState}
                            >
                              {number(record.page)}
                            </Link>
                          ) : (
                            number(record.page)
                          )}
                        </TableCell>
                        <TableCell className="text-xs text-muted-foreground">
                          {date(record.created_at)}
                        </TableCell>
                        <TableCell>
                          <Button variant="ghost" size="icon-sm" asChild>
                            <Link
                              to={rawRecordPath(record.id)}
                              state={listState}
                              aria-label={`View record ${record.id}`}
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
                title="No processed records in this view"
                description="Source records will appear as imports or previews are processed."
                filtered={Boolean(q || processing)}
                offset={offset}
                onFirstPage={() => setSearch(resetListView(search, [], offsetKey))}
              />
            )}
            <Pager
              total={records.data.total}
              limit={records.data.limit}
              offset={offset}
              busy={records.isFetching}
              onChange={pagination.setOffset}
            />
          </div>
        )
      )}
    </div>
  )
}
