import { QUERY_KEYS } from '@/lib/query-keys'
import { ArrowRightIcon } from '@phosphor-icons/react'
import { rawPagePath, runDetailPath } from '@/app/navigation/routes'
import { ResultCount, ErrorNotice, Loading, Pager, ListEmpty } from '@/components/common'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { cn } from '@/lib/utils'

import { api, params } from '@/lib/api'
import type { Page, RunEvent } from '@/lib/types'
import { messageText, useDate, number } from '@/lib/format'
import { useURLPagination } from '@/lib/pagination'
import { useListViewState } from '@/app/navigation/detail-navigation'
import { Disclosure } from '@/components/ui/disclosure'
import { Badge } from '@/components/ui/badge'
import {
  Table,
  TableHeader,
  TableRow,
  TableHead,
  TableBody,
  TableCell,
} from '@/components/ui/table'
import { RunFailureDiagnostic } from '@/features/sources/components/run-diagnostics'

export function RunEvents({ runId }: { runId: string }) {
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
                            Open source-details follow-up · new torrents only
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
