import { InfoTip } from '@/components/ui/info-tip'
import { useNotification } from '@/lib/notifications'
import { ConfirmAction, RunStatusBadge } from '@/components/common'
import { useEffect, useMemo, useState } from 'react'
import { Link, useLocation, useNavigate } from 'react-router'
import { ArrowRightIcon, TrashIcon } from '@phosphor-icons/react'
import { api, refreshData } from '@/lib/api'
import { groupTopSegments } from '@/lib/charts'
import { metadataCatalogColor, storageCategoryColor } from '@/lib/chart-categories'
import { bytes, number, percentage, useDate } from '@/lib/format'
import { useListViewState } from '@/app/navigation/detail-navigation'
import { routes, runDetailPath } from '@/app/navigation/routes'
import { useSourceDirectory } from '@/lib/source-names'
import type { SystemHealth, StorageCategory } from '@/features/administration/lib/health-types'
import { ChartTooltip, LegendDot, SegmentedBar, TooltipMetric } from '@/components/charts'
import { Button } from '@/components/ui/button'
import { Badge } from '@/components/ui/badge'
import { Spinner } from '@/components/ui/spinner'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { cn } from '@/lib/utils'

const OTHER_SOURCE_STORAGE_ID = '__other_source_storage__'

const labels: Record<string, string> = {
  sources: 'Sources',
  metadata: 'Metadata',
  debrid: 'Debrid',
  stremio: 'Stremio',
  sharing: 'Shared catalogs',
  access: 'Security',
  logs: 'Logs and operation history',
  other: 'Settings and database state',
  overhead: 'Database overhead',
  published: 'Published torrents',
  imports: 'Prepared imports and resume state',
  'source-history': 'Source history',
  information: 'Information catalog',
  identification: 'Identification and reviews',
  'information-queue': 'Information inventory and pending updates',
  availability: 'Availability cache',
  'debrid-operations': 'Temporary cleanup and service state',
  'shared-snapshots': 'Shared catalog snapshots and changes',
  'stream-history': 'Stream request history',
  'activity-history': 'Activity logs',
  'operation-history': 'Operation history',
  state: 'Settings and working state',
}

const explanations: Partial<Record<string, string>> = {
  imports:
    'Unpublished data and checkpoints used to complete or resume imports. Successful publication releases that run’s preparation data.',
  'source-history':
    'Collection diagnostics and published changes. Diagnostic content follows the history retention policy; evidence needed to resume unfinished work can remain.',
  'information-queue': 'The information inventory and durable work waiting for an update.',
  availability:
    'Reusable availability observations and account-specific checks. Expired entries are cleaned automatically.',
  'debrid-operations':
    'Temporary resource ownership and cleanup state, retained until handled safely.',
  'shared-snapshots':
    'Snapshots and changes needed by enabled catalog shares. Imported remote records are counted under Sources.',
}

function purposeNotes(category: StorageCategory) {
  return (category.details ?? [])
    .filter((part) => Boolean(explanations[part.key]))
    .map((part) => ({
      key: part.key,
      label: labels[part.key] || part.key,
      text: explanations[part.key]!,
    }))
}

function AllocationDetails({
  category,
  showHeading,
}: {
  category: StorageCategory
  showHeading: boolean
}) {
  const [active, setActive] = useState<string | null>(null)
  if (!category.details || category.details.length <= 1) return null
  const details = [...category.details].sort(
    (a, b) => b.bytes - a.bytes || a.key.localeCompare(b.key),
  )
  const detailsTotal = details.reduce((sum, part) => sum + Math.max(0, part.bytes), 0)
  if (detailsTotal <= 0) return null
  const notes = purposeNotes(category)
  return (
    <div className="space-y-2.5">
      {showHeading && (
        <div className="flex min-w-0 items-center gap-1.5">
          <h4 className="text-xs font-medium text-muted-foreground">By purpose</h4>
          {notes.length > 0 && (
            <InfoTip label={`${labels[category.key] || category.key} by purpose`} size="sm">
              {notes.map((note) => (
                <p key={note.key}>
                  <strong className="font-medium text-foreground">{note.label}:</strong> {note.text}
                </p>
              ))}
            </InfoTip>
          )}
        </div>
      )}
      <SegmentedBar
        size="lg"
        label={`${labels[category.key] || category.key} allocation by purpose`}
        total={detailsTotal}
        formatValue={bytes}
        activeId={active}
        onActiveChange={setActive}
        segments={details.map((part) => ({
          id: part.key,
          label: labels[part.key] || part.key,
          value: Math.max(0, part.bytes),
          detail: `Data ${bytes(part.table_bytes)} · Indexes ${bytes(part.index_bytes)}`,
        }))}
      />
    </div>
  )
}

const metadataCatalogOrder = ['videos', 'games', 'software', 'music', 'books'] as const

const metadataCatalogLabels: Record<string, string> = {
  videos: 'Videos',
  games: 'Games',
  software: 'Software',
  music: 'Music',
  books: 'Books',
}

const metadataCatalogPaths: Record<string, string> = {
  videos: routes.metadata.catalogs.videos.statistics,
  games: routes.metadata.catalogs.games.statistics,
  software: routes.metadata.catalogs.software.statistics,
  music: routes.metadata.catalogs.music.statistics,
  books: routes.metadata.catalogs.books.statistics,
}

function metadataCatalogOrderIndex(kind: string) {
  const index = metadataCatalogOrder.indexOf(kind as (typeof metadataCatalogOrder)[number])
  return index >= 0 ? index : metadataCatalogOrder.length
}

function MetadataStorageDetails({ report }: { report: SystemHealth }) {
  const navigate = useNavigate()
  const [active, setActive] = useState<string | null>(null)
  const items = [...(report.metadata_storage ?? [])].sort(
    (a, b) =>
      b.bytes - a.bytes ||
      metadataCatalogOrderIndex(a.type) - metadataCatalogOrderIndex(b.type) ||
      a.type.localeCompare(b.type),
  )
  if (!items.length) return null
  const totalBytes = items.reduce((sum, item) => sum + Math.max(0, item.bytes), 0)
  return (
    <div className="space-y-2.5">
      <div className="flex min-w-0 items-center gap-1.5">
        <h4 className="text-xs font-medium text-muted-foreground">By metadata type</h4>
        <InfoTip label="By metadata type" size="sm">
          Dedicated catalog tables are measured directly. Shared work and title tables are
          apportioned from PostgreSQL statistics once analyzed. Identification decisions and global
          state remain counted separately above.
        </InfoTip>
      </div>
      {totalBytes > 0 ? (
        <SegmentedBar
          size="lg"
          label="Metadata storage by catalog type"
          total={totalBytes}
          formatValue={bytes}
          activeId={active}
          onActiveChange={setActive}
          segments={items.map((item) => {
            const path = metadataCatalogPaths[item.type]
            return {
              id: item.type,
              label: metadataCatalogLabels[item.type] || item.type,
              value: Math.max(0, item.bytes),
              color: metadataCatalogColor(item.type),
              detail: `Data ${bytes(item.table_bytes)} · Indexes ${bytes(item.index_bytes)}`,
              to: path,
              onClick: path ? () => navigate(path) : undefined,
            }
          })}
        />
      ) : (
        <p className="help">No metadata catalog storage measured yet.</p>
      )}
    </div>
  )
}

function SourceStorageDetails({ report }: { report: SystemHealth }) {
  const { names, sourceName } = useSourceDirectory()
  const date = useDate()
  const listState = useListViewState()
  const [activeSource, setActiveSource] = useState<string | null>(null)
  const sources = useMemo(
    () =>
      [...(report.source_storage ?? [])].sort(
        (a, b) => b.bytes - a.bytes || a.provider_id.localeCompare(b.provider_id),
      ),
    [report.source_storage],
  )
  const totalSourceBytes = sources.reduce((sum, source) => sum + Math.max(0, source.bytes), 0)
  const grouped = useMemo(
    () =>
      groupTopSegments(
        sources.map((source) => ({
          id: source.provider_id,
          label: sourceName(source.provider_id),
          value: Math.max(0, source.bytes),
        })),
        {
          maxItems: 10,
          otherLabel: 'Other sources',
          otherId: OTHER_SOURCE_STORAGE_ID,
          categoryIds: names.keys(),
        },
      ),
    [sources, names, sourceName],
  )
  // The report is measured again after a discard: hide the import until then.
  const [discarded, setDiscarded] = useState<string[]>([])
  const notify = useNotification()
  const retainedImports = report.retained_imports?.filter((run) => !discarded.includes(run.run_id))
  const hidden = report.retained_imports?.filter((run) => discarded.includes(run.run_id)) ?? []
  const retainedCount = (report.retained_import_count ?? 0) - hidden.length
  const cancelledCount =
    (report.cancelled_import_count ?? 0) - hidden.filter((run) => run.status === 'cancelled').length
  const showPreparedImports = !report.import_storage_available || retainedCount > 0
  return (
    <div className="space-y-4">
      <div className="space-y-2.5">
        <div className="flex min-w-0 items-center gap-1.5">
          <h4 className="text-xs font-medium text-muted-foreground">By source (estimated)</h4>
          <InfoTip label="By source (estimated)" size="sm">
            Includes source records, preparation data, retained history and indexes. Estimates use
            PostgreSQL statistics and can lag recent imports. Shared metadata and caches are
            separate.
          </InfoTip>
        </div>
        {report.source_storage_available === false ? (
          <p className="notice notice-warning" role="status">
            Source storage estimates are currently unavailable.
          </p>
        ) : totalSourceBytes > 0 ? (
          <SegmentedBar
            size="lg"
            label="Estimated storage allocation by source"
            total={totalSourceBytes}
            formatValue={bytes}
            activeId={activeSource}
            onActiveChange={setActiveSource}
            segments={grouped.segments.map((segment) => ({
              id: segment.id,
              label: segment.label,
              inlineLabel: segment.source ? segment.label : 'Other sources',
              value: segment.value,
              color: segment.color,
              detail: `of ${bytes(totalSourceBytes)} estimated source storage`,
              overflowChildren: segment.groupedItems?.map((entry) => ({
                id: entry.id,
                label: entry.label,
                value: entry.value,
                detail: `of ${bytes(totalSourceBytes)} estimated source storage`,
              })),
            }))}
          />
        ) : (
          <p className="help">
            Source estimates appear when PostgreSQL has analyzed the stored data.
          </p>
        )}
      </div>
      {showPreparedImports && (
        <div className="space-y-3 border-t border-white/[0.06] pt-4">
          <div className="flex flex-wrap items-center gap-2">
            <h4 className="text-xs font-medium text-muted-foreground">
              Imports with prepared data
            </h4>
            {report.import_storage_available && (
              <Badge variant={cancelledCount > 0 ? 'warning' : 'secondary'}>
                {number(retainedCount)}
              </Badge>
            )}
            <InfoTip label="Imports with prepared data" size="sm">
              <p>
                Includes unpublished records and resume state. Resuming continues the same data;
                starting another (Re)build can create a separate preparation set.
              </p>
              <p>
                The 20 largest estimates are shown. All imports remain available in Sources →
                Indexers → Torrents → History.
              </p>
            </InfoTip>
          </div>
          {!report.import_storage_available ? (
            <p className="notice notice-warning" role="status">
              Import storage estimates are currently unavailable.
            </p>
          ) : (
            <>
              {cancelledCount > 0 && (
                <p className="notice notice-warning" role="status">
                  {number(cancelledCount)} cancelled import
                  {cancelledCount === 1 ? ' retains' : 's retain'} prepared data.
                </p>
              )}
              <div className="table-frame">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>Source / status</TableHead>
                      <TableHead className="hidden whitespace-normal sm:table-cell">
                        Estimated size
                      </TableHead>
                      <TableHead className="w-20">
                        <span className="sr-only">Actions</span>
                      </TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {retainedImports?.map((run) => (
                      <TableRow key={run.run_id}>
                        <TableCell className="whitespace-normal">
                          <Link
                            className="data-link break-words font-medium"
                            to={runDetailPath(run.run_id)}
                            state={listState}
                          >
                            {sourceName(run.provider_id, run.provider_name)}
                          </Link>
                          <p className="help mt-1">{date(run.created_at)}</p>
                          <div className="mt-2 flex flex-wrap items-center gap-2">
                            <RunStatusBadge
                              run={{
                                status: run.status,
                                cancel_requested: false,
                                pause_requested: false,
                              }}
                            />
                            <span className="mono text-muted-foreground sm:hidden">
                              {run.bytes === undefined ? 'Not yet estimated' : bytes(run.bytes)}
                            </span>
                          </div>
                        </TableCell>
                        <TableCell className="mono hidden sm:table-cell">
                          {run.bytes === undefined ? 'Not yet estimated' : bytes(run.bytes)}
                        </TableCell>
                        <TableCell>
                          <div className="flex items-center justify-end gap-1">
                            {['paused', 'failed', 'cancelled'].includes(run.status) && (
                              <ConfirmAction
                                title="Discard prepared data?"
                                description="Prepared catalog records and resume data for this import will be removed, and it will no longer appear as awaiting import completion. Published torrents are not affected."
                                label="Discard prepared data"
                                variant="destructive"
                                trigger={
                                  <Button
                                    type="button"
                                    variant="ghost"
                                    size="icon"
                                    aria-label={`Discard prepared data for ${sourceName(run.provider_id, run.provider_name)} on ${date(run.created_at)}`}
                                    title="Discard prepared data"
                                  >
                                    <TrashIcon aria-hidden="true" />
                                  </Button>
                                }
                                action={async () => {
                                  await api(
                                    `/runs/${encodeURIComponent(run.run_id)}/discard-preparation`,
                                    { method: 'POST' },
                                  )
                                  setDiscarded((current) => [...current, run.run_id])
                                  notify('Prepared data discarded.')
                                  await refreshData()
                                }}
                              />
                            )}
                            <Button asChild variant="ghost" size="icon">
                              <Link
                                to={runDetailPath(run.run_id)}
                                state={listState}
                                aria-label={`Open import from ${sourceName(run.provider_id, run.provider_name)} on ${date(run.created_at)}`}
                              >
                                <ArrowRightIcon aria-hidden="true" />
                              </Link>
                            </Button>
                          </div>
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>
            </>
          )}
        </div>
      )}
    </div>
  )
}

export function StorageBreakdown({
  report,
  loading,
}: {
  report?: SystemHealth
  loading?: boolean
}) {
  const routerLocation = useLocation()
  const [activeCategory, setActiveCategory] = useState<string | null>(null)

  useEffect(() => {
    if (routerLocation.hash !== '#source-storage') return
    document
      .getElementById('storage-sources')
      ?.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
  }, [routerLocation.hash])

  const items: StorageCategory[] = report
    ? [
        ...report.database.categories,
        {
          key: 'overhead',
          bytes: report.database.other_database_bytes,
          table_bytes: 0,
          index_bytes: 0,
        },
      ].sort((a, b) => b.bytes - a.bytes || a.key.localeCompare(b.key))
    : []

  function hasPurposeBar(category: StorageCategory) {
    if (category.key === 'overhead' || (category.details?.length ?? 0) <= 1) return false
    return (category.details ?? []).some((part) => part.bytes > 0)
  }

  function hasBreakdown(category: StorageCategory) {
    if (hasPurposeBar(category)) return true
    if (category.key === 'sources') return true
    if (category.key === 'metadata' && (report?.metadata_storage?.length ?? 0) > 0) return true
    return false
  }

  const detailedCategories = items.filter(hasBreakdown)
  const hasChart = Boolean(report?.database.measured_at && report.database.total_bytes > 0)

  return (
    <section className="section-card" id="source-storage" aria-labelledby="storage-usage-title">
      <div className="flex min-w-0 items-center gap-1.5">
        <h2 className="section-title" id="storage-usage-title">
          Where storage is used
        </h2>
        <InfoTip label="Where storage is used">
          <p>
            Measured PostgreSQL allocation includes tables, indexes and reusable space. It is
            separate from torrent file sizes and leaves out the write-ahead log (WAL), which can
            take about 1 GB more after a large import.
          </p>
          <p>
            Deleting records makes PostgreSQL space reusable without necessarily shrinking database
            files. Per-source and per-import sizes are estimates from PostgreSQL statistics.
          </p>
        </InfoTip>
      </div>
      {loading ? (
        <div className="flex h-8 items-center text-muted-foreground">
          <Spinner label="Loading storage breakdown" />
        </div>
      ) : !report ? (
        <p className="text-xl font-semibold">Not available</p>
      ) : report.database.measured_at ? (
        <>
          {hasChart && (
            <SegmentedBar
              size="lg"
              label="Database storage breakdown by category"
              total={report.database.total_bytes}
              formatValue={bytes}
              activeId={activeCategory}
              onActiveChange={setActiveCategory}
              segments={items.map((category) => {
                const detailed = hasBreakdown(category)
                return {
                  id: category.key,
                  label: labels[category.key] || category.key,
                  value: Math.max(0, category.bytes),
                  color: storageCategoryColor(category.key),
                  detail:
                    category.key === 'overhead'
                      ? 'System catalogs and other schemas'
                      : `Data ${bytes(category.table_bytes)} · Indexes ${bytes(category.index_bytes)}`,
                  onClick: detailed
                    ? () =>
                        document
                          .getElementById(`storage-${category.key}`)
                          ?.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
                    : undefined,
                }
              })}
            />
          )}
          {detailedCategories.length > 0 && (
            <div className="space-y-3 pt-1">
              {detailedCategories.map((category) => {
                const label = labels[category.key] || category.key
                const color = storageCategoryColor(category.key)
                const isHighlighted = activeCategory === category.key
                const hasSecondary =
                  category.key === 'sources' ||
                  (category.key === 'metadata' && (report.metadata_storage?.length ?? 0) > 0)
                const showPurposeHeading = hasSecondary
                const headerNotes = !showPurposeHeading ? purposeNotes(category) : []
                return (
                  <div
                    key={category.key}
                    id={`storage-${category.key}`}
                    className={cn(
                      'space-y-4 rounded-2xl bg-white/[0.025] p-4 ring-1 transition-[box-shadow,background-color] duration-200 sm:p-5',
                      isHighlighted ? 'bg-white/[0.04] ring-white/[0.18]' : 'ring-white/[0.05]',
                    )}
                    onPointerEnter={(event) => {
                      if (event.pointerType === 'mouse' && hasChart && category.bytes > 0)
                        setActiveCategory(category.key)
                    }}
                    onPointerLeave={(event) => {
                      if (event.pointerType === 'mouse' && hasChart) setActiveCategory(null)
                    }}
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex min-w-0 items-center gap-2">
                        <LegendDot color={color} />
                        <h3 className="text-sm font-medium">{label}</h3>
                        {headerNotes.length > 0 && (
                          <InfoTip label={label} size="sm">
                            {headerNotes.map((note) => (
                              <p key={note.key}>
                                <strong className="font-medium text-foreground">
                                  {note.label}:
                                </strong>{' '}
                                {note.text}
                              </p>
                            ))}
                          </InfoTip>
                        )}
                      </div>
                      {hasChart ? (
                        <ChartTooltip
                          onTouchOpenChange={(open) =>
                            setActiveCategory(open ? category.key : null)
                          }
                          content={
                            <TooltipMetric
                              color={color}
                              label={label}
                              value={bytes(category.bytes)}
                              share={percentage(category.bytes, report.database.total_bytes)}
                              detail={`Data ${bytes(category.table_bytes)} · Indexes ${bytes(category.index_bytes)}`}
                            />
                          }
                        >
                          <span className="mono cursor-default text-muted-foreground">
                            {bytes(category.bytes)}
                          </span>
                        </ChartTooltip>
                      ) : (
                        <span className="mono text-muted-foreground">{bytes(category.bytes)}</span>
                      )}
                    </div>
                    <AllocationDetails category={category} showHeading={showPurposeHeading} />
                    {category.key === 'sources' && <SourceStorageDetails report={report} />}
                    {category.key === 'metadata' && <MetadataStorageDetails report={report} />}
                  </div>
                )
              })}
            </div>
          )}
        </>
      ) : (
        <p className="help">
          Storage usage will appear after the first successful database measurement.
        </p>
      )}
    </section>
  )
}
