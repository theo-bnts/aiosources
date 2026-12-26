import { QUERY_KEYS } from '@/lib/query-keys'
import { useProviders } from '@/lib/use-shared-queries'
import { InfoIcon, MagnifyingGlassIcon } from '@phosphor-icons/react'
import { DateTimeInput, useDateTimeZoneLabel } from '@/components/date-time-input'
import { FilterSelect } from '@/components/filter-select'
import { selectionValues } from '@/lib/filter-values'
import { ResultCount } from '@/components/common'
import { useRef, useState } from 'react'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { useViewSearchParams } from '@/lib/use-view-search-params'
import { cn } from '@/lib/utils'

import { api, params } from '@/lib/api'
import {
  activityLevels,
  activityServices,
  type LogEntry,
} from '@/features/activity/lib/activity-types'
import type { Page } from '@/lib/types'
import { messageText, dateTimeToISO, useDate } from '@/lib/format'
import { useURLPagination } from '@/lib/pagination'
import { resetListView, compareListNames } from '@/lib/list-view'
import { ActivityLinks, LevelBadge } from '@/features/activity/components/activity-common'
import { ClearFiltersButton, ListEmpty, ErrorNotice, Loading, Pager } from '@/components/common'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
} from '@/components/ui/dialog'
import {
  Table,
  TableHeader,
  TableRow,
  TableHead,
  TableBody,
  TableCell,
} from '@/components/ui/table'

export function LogsPage() {
  const date = useDate()
  const dateZone = useDateTimeZoneLabel()
  const pagination = useURLPagination()
  const { limit, offset } = pagination
  const [search, setSearch] = useViewSearchParams()
  const [inspecting, setInspecting] = useState<LogEntry | null>(null)
  const returnFocus = useRef<HTMLElement | null>(null)
  const [filterError, setFilterError] = useState<Error | null>(null)
  const [clearVersion, setClearVersion] = useState(0)
  const level = search.get('level') ?? 'info,warn,error'
  const provider = search.get('provider') ?? ''
  const service = search.get('service') ?? ''
  const scope = search.get('scope') ?? ''
  const selectedScopes =
    scope ||
    [
      ...selectionValues(service).map((id) => `service:${id}`),
      ...selectionValues(provider).map((id) => `source:${id}`),
    ].join(',')
  const run = search.get('run') ?? ''
  const q = search.get('q') ?? ''
  const from = search.get('from') ?? ''
  const to = search.get('to') ?? ''
  const filterKey = params({ level, provider, service, scope, run, q, from, to })
  const query = params({ level, provider, service, scope, run, q, from, to, limit, offset })
  const logs = useQuery({
    queryKey: [...QUERY_KEYS.logs, query],
    queryFn: ({ signal }) => api<Page<LogEntry>>(`/logs?${query}`, { signal }),
    placeholderData: keepPreviousData,
  })
  const providers = useProviders()
  return (
    <div className="page">
      <form
        key={`${filterKey}:${clearVersion}`}
        className="filter-panel space-y-4"
        onSubmit={(event) => {
          event.preventDefault()
          const form = new FormData(event.currentTarget)
          const next = resetListView(search, [
            'level',
            'provider',
            'service',
            'scope',
            'run',
            'q',
            'from',
            'to',
          ])
          const selected = form.getAll('level').map(String)
          if (selected.length === 0) {
            setFilterError(new Error('Select at least one log level.'))
            return
          }
          if (selected.join(',') !== 'info,warn,error') next.set('level', selected.join(','))
          const scope = String(form.get('scope') ?? '')
          if (scope.includes(',')) next.set('scope', scope)
          else if (scope.startsWith('service:')) next.set('service', scope.slice(8))
          else if (scope.startsWith('source:')) next.set('provider', scope.slice(7))
          for (const key of ['run', 'q']) {
            const value = String(form.get(key) ?? '').trim()
            if (value) next.set(key, value)
          }
          for (const key of ['from', 'to']) {
            const value = String(form.get(key) ?? '')
            if (value) {
              const instant = dateTimeToISO(value, search.get(key))
              if (!instant) {
                setFilterError(new Error('Enter a valid date and time.'))
                return
              }
              next.set(key, instant)
            }
          }
          if (
            next.has('from') &&
            next.has('to') &&
            Date.parse(next.get('from')!) > Date.parse(next.get('to')!)
          ) {
            setFilterError(new Error('The start time must be before the end time.'))
            return
          }
          setFilterError(null)
          setSearch(next, { flushSync: true })
        }}
      >
        <fieldset className="flex flex-wrap gap-x-5">
          <legend className="text-sm font-medium">Log levels</legend>
          {activityLevels.map((item) => (
            <label
              key={item}
              className="flex min-h-(--control-height) cursor-pointer items-center gap-2 text-sm"
            >
              <input
                type="checkbox"
                name="level"
                value={item}
                defaultChecked={!level || level.split(',').includes(item)}
                className="size-4 accent-primary"
              />
              <LevelBadge level={item} />
            </label>
          ))}
        </fieldset>
        <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3">
          <div className="field">
            <Label htmlFor="log-provider">Source or service</Label>
            <FilterSelect
              id="log-provider"
              name="scope"
              label="Source or service"
              allLabel="All sources and service activity"
              defaultValue={selectedScopes}
              options={[
                ...activityServices.map((item) => ({
                  value: `service:${item.id}`,
                  label: item.name,
                  group: 'Services',
                })),
                ...[...(providers.data?.items ?? [])].sort(compareListNames).map((item) => ({
                  value: `source:${item.id}`,
                  label: item.name || item.id,
                  group: 'Sources',
                })),
                ...selectionValues(selectedScopes)
                  .filter(
                    (value) =>
                      value.startsWith('source:') &&
                      !providers.data?.items?.some((item) => `source:${item.id}` === value),
                  )
                  .map((value) => ({ value, label: value.slice(7), group: 'Sources' })),
              ]}
            />
          </div>
          <div className="field">
            <Label htmlFor="log-run">Run ID</Label>
            <Input id="log-run" name="run" defaultValue={run} placeholder="Any run" />
          </div>
          <div className="field">
            <Label htmlFor="log-query">Search text</Label>
            <Input id="log-query" name="q" defaultValue={q} placeholder="Search event messages" />
          </div>
          <div className="field">
            <Label htmlFor="log-from">From ({dateZone})</Label>
            <DateTimeInput id="log-from" name="from" defaultValue={from} />
          </div>
          <div className="field">
            <Label htmlFor="log-to">To ({dateZone})</Label>
            <DateTimeInput id="log-to" name="to" defaultValue={to} />
          </div>
          <div className="flex flex-wrap items-end gap-2">
            <Button id="log-submit" type="submit">
              <MagnifyingGlassIcon aria-hidden="true" />
              Apply filters
            </Button>
            <ClearFiltersButton
              onClear={() => {
                setFilterError(null)
                setClearVersion((value) => value + 1)
                setSearch(
                  resetListView(search, [
                    'level',
                    'provider',
                    'service',
                    'scope',
                    'run',
                    'q',
                    'from',
                    'to',
                  ]),
                  { flushSync: true },
                )
              }}
            />
          </div>
        </div>
        <ErrorNotice error={filterError} />
      </form>
      <ErrorNotice error={providers.error} retry={() => void providers.refetch()} />
      <ErrorNotice error={logs.error} retry={() => void logs.refetch()} />
      {logs.isPending ? (
        <Loading label="Loading logs" />
      ) : (
        logs.data && (
          <div
            className={cn(
              'space-y-7 transition-opacity duration-150',
              logs.isPlaceholderData && logs.isFetching && 'opacity-70',
            )}
          >
            <ResultCount total={logs.data.total} label="log entries" />
            {logs.data.items?.length ? (
              <div className="table-frame">
                <Table stacked>
                  <TableHeader>
                    <TableRow>
                      <TableHead>Time / level</TableHead>
                      <TableHead>Event / message</TableHead>
                      <TableHead>Context</TableHead>
                      <TableHead>
                        <span className="sr-only">Metadata</span>
                      </TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {logs.data.items.map((entry) => (
                      <TableRow key={entry.id}>
                        <TableCell className="align-top">
                          <time
                            className="mb-2 block text-xs text-muted-foreground"
                            dateTime={entry.created_at}
                            title={entry.created_at}
                          >
                            {date(entry.created_at)}
                          </time>
                          <LevelBadge level={entry.level} />
                        </TableCell>
                        <TableCell className="min-w-64 max-w-xl whitespace-normal align-top">
                          {entry.title && <p className="font-medium">{entry.title}</p>}
                          <p className="mono text-muted-foreground">{entry.kind}</p>
                          <p className="mt-1 break-words leading-6">{messageText(entry.message)}</p>
                        </TableCell>
                        <TableCell className="min-w-40 max-w-xs whitespace-normal align-top">
                          <ActivityLinks {...entry} />
                        </TableCell>
                        <TableCell className="align-top">
                          {entry.data && Object.keys(entry.data).length > 0 && (
                            <Button
                              variant="ghost"
                              size="sm"
                              onClick={(event) => {
                                returnFocus.current = event.currentTarget
                                setInspecting(entry)
                              }}
                            >
                              <InfoIcon aria-hidden="true" />
                              Metadata<span className="sr-only"> for log {entry.id}</span>
                            </Button>
                          )}
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>
            ) : (
              <ListEmpty
                title="No logs match these filters"
                description="Source and service activity will appear here."
                filtered={Boolean(
                  (level && level !== 'info,warn,error') ||
                  provider ||
                  service ||
                  scope ||
                  run ||
                  q ||
                  from ||
                  to,
                )}
                offset={offset}
                onFirstPage={() => setSearch(resetListView(search))}
              />
            )}
            <Pager
              total={logs.data.total}
              limit={logs.data.limit}
              offset={logs.data.offset}
              busy={logs.isFetching}
              onChange={pagination.setOffset}
            />
          </div>
        )
      )}
      <Dialog
        open={Boolean(inspecting)}
        onOpenChange={(open) => {
          if (!open) setInspecting(null)
        }}
      >
        <DialogContent
          onCloseAutoFocus={(event) => {
            event.preventDefault()
            if (returnFocus.current?.isConnected) returnFocus.current.focus()
            else document.getElementById('log-query')?.focus()
          }}
        >
          <DialogHeader>
            <DialogTitle>Event metadata</DialogTitle>
            <DialogDescription>
              {inspecting?.kind} · {date(inspecting?.created_at)}.
            </DialogDescription>
          </DialogHeader>
          <pre className="max-h-96 overflow-auto rounded-2xl bg-black/32 p-4 font-mono text-xs whitespace-pre-wrap break-words">
            {JSON.stringify(inspecting?.data, null, 2)}
          </pre>
        </DialogContent>
      </Dialog>
    </div>
  )
}
