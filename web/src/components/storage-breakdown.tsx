import { InfoTip } from '@/components/ui/info-tip'
import { useBrowserPreferences } from '@/lib/browser-preferences'
import { ConfirmAction } from '@/components/common'
import { Fragment, useEffect, useMemo, useState } from 'react'
import { Link, useLocation, useNavigate } from 'react-router-dom'
import { ArrowRightIcon, CaretRightIcon, TrashIcon } from '@phosphor-icons/react'
import { api, refreshData } from '@/lib/api'
import {
  categoricalColor,
  chartColors,
  groupTopSegments,
  metadataCatalogColor,
  storageCategoryColor,
} from '@/lib/charts'
import { bytes, number, percentage, useDate } from '@/lib/format'
import { useListViewState } from '@/lib/detail-navigation'
import { routes, runDetailPath } from '@/lib/routes'
import { useSourceNames } from '@/lib/source-names'
import type { SystemHealth, StorageCategory } from '@/lib/health-types'
import { ChartTooltip, LegendDot, SegmentedBar, TooltipMetric } from '@/components/charts'
import { Button } from '@/components/ui/button'
import { Badge } from '@/components/ui/badge'
import { Pager, RunStatusBadge } from '@/components/common'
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
  return (
    <div className="space-y-3">
      {showHeading && <h3 className="text-sm font-medium">By purpose</h3>}
      {detailsTotal > 0 && (
        <SegmentedBar
          size="lg"
          label={`${labels[category.key] || category.key} allocation by purpose`}
          total={detailsTotal}
          formatValue={bytes}
          activeId={active}
          onActiveChange={setActive}
          segments={details.map((part, index) => ({
            id: part.key,
            label: labels[part.key] || part.key,
            value: Math.max(0, part.bytes),
            color: categoricalColor(index),
            detail: `Data ${bytes(part.table_bytes)} · Indexes ${bytes(part.index_bytes)}`,
          }))}
        />
      )}
      <div className="table-frame">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Purpose</TableHead>
              <TableHead>Total</TableHead>
              <TableHead>Data</TableHead>
              <TableHead>Indexes</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {details.map((part, index) => {
              const color = categoricalColor(index)
              const label = labels[part.key] || part.key
              return (
                <TableRow
                  key={part.key}
                  className={cn(
                    'transition-opacity duration-200',
                    active !== null && active !== part.key && 'opacity-40',
                  )}
                  onPointerEnter={(event) => {
                    if (event.pointerType === 'mouse' && part.bytes > 0) setActive(part.key)
                  }}
                  onPointerLeave={(event) => {
                    if (event.pointerType === 'mouse') setActive(null)
                  }}
                >
                  <TableCell className="min-w-36 whitespace-normal sm:min-w-52">
                    <div className="flex min-w-0 items-center gap-2">
                      {detailsTotal > 0 && <LegendDot color={color} size="xs" />}
                      <span>{label}</span>
                      {explanations[part.key] && (
                        <InfoTip label={label}>{explanations[part.key]}</InfoTip>
                      )}
                    </div>
                  </TableCell>
                  <TableCell className="mono">
                    {detailsTotal > 0 ? (
                      <ChartTooltip
                        onTouchOpenChange={(open) => setActive(open ? part.key : null)}
                        content={
                          <TooltipMetric
                            color={color}
                            label={label}
                            value={bytes(part.bytes)}
                            share={percentage(part.bytes, detailsTotal)}
                            detail={`of ${bytes(detailsTotal)}`}
                          />
                        }
                      >
                        <span className="cursor-default">{bytes(part.bytes)}</span>
                      </ChartTooltip>
                    ) : (
                      bytes(part.bytes)
                    )}
                  </TableCell>
                  <TableCell className="mono">{bytes(part.table_bytes)}</TableCell>
                  <TableCell className="mono">{bytes(part.index_bytes)}</TableCell>
                </TableRow>
              )
            })}
          </TableBody>
        </Table>
      </div>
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
    <div className="space-y-3">
      <div className="flex min-w-0 items-center gap-1.5">
        <h3 className="text-sm font-medium">By metadata type</h3>
        <InfoTip label="By metadata type">
          Dedicated catalog tables are measured directly. Shared work and title tables are
          apportioned from PostgreSQL statistics once analyzed. Identification decisions and global
          state remain counted separately above.
        </InfoTip>
      </div>
      {totalBytes > 0 && items.length > 1 && (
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
              onClick: path ? () => navigate(path) : undefined,
            }
          })}
        />
      )}
      <div className="table-frame">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Catalog</TableHead>
              <TableHead>Total</TableHead>
              <TableHead>Data</TableHead>
              <TableHead>Indexes</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {items.map((item) => {
              const label = metadataCatalogLabels[item.type] || item.type
              const path = metadataCatalogPaths[item.type]
              const color = metadataCatalogColor(item.type)
              return (
                <TableRow
                  key={item.type}
                  className={cn(
                    'transition-opacity duration-200',
                    active !== null && active !== item.type && 'opacity-40',
                  )}
                  onPointerEnter={(event) => {
                    if (event.pointerType === 'mouse' && item.bytes > 0) setActive(item.type)
                  }}
                  onPointerLeave={(event) => {
                    if (event.pointerType === 'mouse') setActive(null)
                  }}
                >
                  <TableCell className="min-w-28 whitespace-normal sm:min-w-40">
                    <div className="flex items-center gap-2">
                      {totalBytes > 0 && items.length > 1 && <LegendDot color={color} size="xs" />}
                      {path ? (
                        <Link className="data-link" to={path}>
                          {label}
                        </Link>
                      ) : (
                        label
                      )}
                    </div>
                  </TableCell>
                  <TableCell className="mono">
                    {totalBytes > 0 ? (
                      <ChartTooltip
                        onTouchOpenChange={(open) => setActive(open ? item.type : null)}
                        content={
                          <TooltipMetric
                            color={color}
                            label={label}
                            value={bytes(item.bytes)}
                            share={percentage(item.bytes, totalBytes)}
                            detail={`of ${bytes(totalBytes)}`}
                          />
                        }
                      >
                        <span className="cursor-default">{bytes(item.bytes)}</span>
                      </ChartTooltip>
                    ) : (
                      bytes(item.bytes)
                    )}
                  </TableCell>
                  <TableCell className="mono">{bytes(item.table_bytes)}</TableCell>
                  <TableCell className="mono">{bytes(item.index_bytes)}</TableCell>
                </TableRow>
              )
            })}
          </TableBody>
        </Table>
      </div>
    </div>
  )
}

function SourceStorageDetails({ report }: { report: SystemHealth }) {
  const sourceName = useSourceNames()
  const date = useDate()
  const listState = useListViewState()
  const [sourceOffset, setSourceOffset] = useState(0)
  const [activeSource, setActiveSource] = useState<string | null>(null)
  const sources = useMemo(
    () =>
      [...(report.source_storage ?? [])].sort(
        (a, b) => b.bytes - a.bytes || a.provider_id.localeCompare(b.provider_id),
      ),
    [report.source_storage],
  )
  const { pageSize } = useBrowserPreferences()
  const offset = Math.min(
    Math.floor(sourceOffset / pageSize) * pageSize,
    Math.max(0, Math.ceil(sources.length / pageSize) - 1) * pageSize,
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
        { maxItems: 10, otherLabel: 'Other sources', otherId: OTHER_SOURCE_STORAGE_ID },
      ),
    [sources, sourceName],
  )
  const showSourceBar = sources.length > 1 && totalSourceBytes > 0
  const retainedCount = report.retained_import_count ?? 0
  const showPreparedImports = !report.import_storage_available || retainedCount > 0
  return (
    <div className="space-y-5">
      <div className="space-y-3">
        <div className="flex min-w-0 items-center gap-1.5">
          <h3 className="text-sm font-medium">By source (estimated)</h3>
          <InfoTip label="By source (estimated)">
            Includes source records, preparation data, retained history and indexes. Estimates use
            PostgreSQL statistics and can lag recent imports. Shared metadata and caches are
            separate.
          </InfoTip>
        </div>
        {showSourceBar && (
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
                color: chartColors.neutral,
                detail: `of ${bytes(totalSourceBytes)} estimated source storage`,
              })),
            }))}
          />
        )}
        {sources.length ? (
          <div className="table-frame">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Source</TableHead>
                  <TableHead className="whitespace-normal">Estimated allocation</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {sources.slice(offset, offset + pageSize).map((source) => {
                  const segmentKey = grouped.otherIds.has(source.provider_id)
                    ? OTHER_SOURCE_STORAGE_ID
                    : source.provider_id
                  const color = grouped.colorById.get(source.provider_id) ?? chartColors.accent
                  const label = sourceName(source.provider_id)
                  return (
                    <TableRow
                      key={source.provider_id}
                      className={cn(
                        'transition-opacity duration-200',
                        showSourceBar &&
                          activeSource !== null &&
                          activeSource !== segmentKey &&
                          'opacity-40',
                      )}
                      onPointerEnter={(event) => {
                        if (event.pointerType === 'mouse' && showSourceBar && source.bytes > 0)
                          setActiveSource(segmentKey)
                      }}
                      onPointerLeave={(event) => {
                        if (event.pointerType === 'mouse' && showSourceBar) setActiveSource(null)
                      }}
                    >
                      <TableCell className="break-words whitespace-normal">
                        {showSourceBar ? (
                          <span className="inline-flex items-center gap-2">
                            <LegendDot color={color} size="xs" />
                            {label}
                          </span>
                        ) : (
                          label
                        )}
                      </TableCell>
                      <TableCell className="mono">
                        {totalSourceBytes > 0 ? (
                          <ChartTooltip
                            onTouchOpenChange={(open) => {
                              if (showSourceBar) setActiveSource(open ? segmentKey : null)
                            }}
                            content={
                              <TooltipMetric
                                color={showSourceBar ? color : chartColors.accent}
                                label={label}
                                value={bytes(source.bytes)}
                                share={percentage(source.bytes, totalSourceBytes)}
                                detail="of estimated source storage"
                              />
                            }
                          >
                            <span className="cursor-default">{bytes(source.bytes)}</span>
                          </ChartTooltip>
                        ) : (
                          bytes(source.bytes)
                        )}
                      </TableCell>
                    </TableRow>
                  )
                })}
              </TableBody>
            </Table>
          </div>
        ) : (
          <p className="help">
            Source estimates appear when PostgreSQL has analyzed the stored data.
          </p>
        )}
        {sources.length > pageSize && (
          <Pager
            total={sources.length}
            limit={pageSize}
            offset={offset}
            onChange={setSourceOffset}
          />
        )}
      </div>
      {showPreparedImports && (
        <div className="space-y-3">
          <div className="flex flex-wrap items-center gap-2">
            <h3 className="text-sm font-medium">Imports with prepared data</h3>
            {report.import_storage_available && (
              <Badge variant={report.cancelled_import_count ? 'warning' : 'secondary'}>
                {number(retainedCount)}
              </Badge>
            )}
            <InfoTip label="Imports with prepared data">
              <p>
                Includes unpublished records and resume state. Resuming continues the same data;
                starting another Full import can create a separate preparation set.
              </p>
              <p>
                The 20 largest estimates are shown. All imports remain available in Sources →
                Indexers → Torrents → History.
              </p>
            </InfoTip>
          </div>
          {!report.import_storage_available ? (
            <p className="help">Import storage estimates are currently unavailable.</p>
          ) : (
            <>
              {(report.cancelled_import_count ?? 0) > 0 && (
                <p className="help text-warning-foreground">
                  {number(report.cancelled_import_count ?? 0)} cancelled import
                  {report.cancelled_import_count === 1 ? ' retains' : 's retain'} prepared data.
                </p>
              )}
              <div className="table-frame">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>Source / status</TableHead>
                      <TableHead className="whitespace-normal">Estimated size</TableHead>
                      <TableHead className="w-24">
                        <span className="sr-only">Actions</span>
                      </TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {report.retained_imports?.map((run) => (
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
                          <div className="mt-2">
                            <RunStatusBadge
                              run={{
                                status: run.status,
                                cancel_requested: false,
                                pause_requested: false,
                              }}
                            />
                          </div>
                        </TableCell>
                        <TableCell className="mono">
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
                                    size="icon-sm"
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
                                  await refreshData()
                                }}
                              />
                            )}
                            <Button asChild variant="ghost" size="icon-sm">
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

export function StorageBreakdown({ report }: { report: SystemHealth }) {
  const routerLocation = useLocation()
  const [activeCategory, setActiveCategory] = useState<string | null>(null)
  const [expanded, setExpanded] = useState<string | null>(() =>
    routerLocation.hash === '#source-storage' ? 'sources' : null,
  )
  useEffect(() => {
    if (routerLocation.hash === '#source-storage') setExpanded('sources')
  }, [routerLocation.hash])
  const items: StorageCategory[] = [
    ...report.database.categories,
    {
      key: 'overhead',
      bytes: report.database.other_database_bytes,
      table_bytes: 0,
      index_bytes: 0,
    },
  ].sort((a, b) => b.bytes - a.bytes || a.key.localeCompare(b.key))
  function canExpand(category: StorageCategory) {
    if (category.key === 'overhead') return false
    if ((category.details?.length ?? 0) > 1) return true
    if (category.key === 'sources') return true
    if (category.key === 'metadata' && (report.metadata_storage?.length ?? 0) > 0) return true
    return false
  }
  const hasChart = Boolean(report.database.measured_at && report.database.total_bytes > 0)
  return (
    <section className="section-card" id="source-storage" aria-labelledby="storage-usage-title">
      <div className="flex min-w-0 items-center gap-1.5">
        <h2 className="section-title" id="storage-usage-title">
          Where storage is used
        </h2>
        <InfoTip label="Where storage is used">
          <p>
            Measured PostgreSQL allocation includes tables, indexes and reusable space. It is
            separate from torrent file sizes.
          </p>
          <p>
            Deleting records makes PostgreSQL space reusable without necessarily shrinking database
            files. Per-source and per-import sizes are estimates from PostgreSQL statistics.
          </p>
        </InfoTip>
      </div>
      {hasChart && (
        <SegmentedBar
          size="lg"
          label="Database storage breakdown by category"
          total={report.database.total_bytes}
          formatValue={bytes}
          activeId={activeCategory}
          onActiveChange={setActiveCategory}
          segments={items.map((category) => {
            const expandable = canExpand(category)
            return {
              id: category.key,
              label: labels[category.key] || category.key,
              value: Math.max(0, category.bytes),
              color: storageCategoryColor(category.key),
              detail:
                category.key === 'overhead'
                  ? 'System catalogs, WAL and reusable overhead'
                  : `Data ${bytes(category.table_bytes)} · Indexes ${bytes(category.index_bytes)}`,
              onClick: expandable
                ? () => setExpanded(expanded === category.key ? null : category.key)
                : undefined,
            }
          })}
        />
      )}
      {report.database.measured_at ? (
        <div className="table-frame">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="whitespace-normal">Stored data</TableHead>
                <TableHead className="whitespace-normal">Total</TableHead>
                <TableHead className="hidden sm:table-cell">Data</TableHead>
                <TableHead className="hidden sm:table-cell">Indexes</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((category) => {
                const expandable = canExpand(category)
                const color = storageCategoryColor(category.key)
                const isDimmed =
                  hasChart && activeCategory !== null && activeCategory !== category.key
                const label = labels[category.key] || category.key
                const hasSecondaryTable =
                  category.key === 'sources' ||
                  (category.key === 'metadata' && (report.metadata_storage?.length ?? 0) > 0)
                return (
                  <Fragment key={category.key}>
                    <TableRow
                      className={cn('transition-opacity duration-200', isDimmed && 'opacity-40')}
                      onPointerEnter={(event) => {
                        if (event.pointerType === 'mouse' && hasChart && category.bytes > 0)
                          setActiveCategory(category.key)
                      }}
                      onPointerLeave={(event) => {
                        if (event.pointerType === 'mouse' && hasChart) setActiveCategory(null)
                      }}
                    >
                      <TableCell className="whitespace-normal">
                        {expandable ? (
                          <Button
                            type="button"
                            variant="ghost"
                            size="sm"
                            className="h-auto max-w-full justify-start whitespace-normal text-left"
                            aria-expanded={expanded === category.key}
                            aria-controls={`storage-${category.key}`}
                            onClick={() =>
                              setExpanded(expanded === category.key ? null : category.key)
                            }
                          >
                            <CaretRightIcon
                              aria-hidden="true"
                              className={expanded === category.key ? 'rotate-90' : ''}
                            />
                            {hasChart && <LegendDot color={color} />}
                            <span className="min-w-0 break-words">{label}</span>
                          </Button>
                        ) : (
                          <span className="inline-flex min-h-8 items-center gap-2 pl-3">
                            {hasChart && <LegendDot color={color} />}
                            {label}
                          </span>
                        )}
                      </TableCell>
                      <TableCell className="mono">
                        {hasChart && category.bytes >= 0 ? (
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
                                detail={`of ${bytes(report.database.total_bytes)}`}
                              />
                            }
                          >
                            <span className="cursor-default">{bytes(category.bytes)}</span>
                          </ChartTooltip>
                        ) : (
                          bytes(category.bytes)
                        )}
                      </TableCell>
                      <TableCell className="mono hidden sm:table-cell">
                        {category.key === 'overhead' ? '—' : bytes(category.table_bytes)}
                      </TableCell>
                      <TableCell className="mono hidden sm:table-cell">
                        {category.key === 'overhead' ? '—' : bytes(category.index_bytes)}
                      </TableCell>
                    </TableRow>
                    {expanded === category.key && expandable && (
                      <TableRow id={`storage-${category.key}`}>
                        <TableCell
                          colSpan={4}
                          className="min-w-0 max-w-0 whitespace-normal p-4 sm:p-5"
                        >
                          <div className="min-w-0 space-y-5 overflow-hidden">
                            <AllocationDetails
                              category={category}
                              showHeading={hasSecondaryTable}
                            />
                            {category.key === 'sources' && <SourceStorageDetails report={report} />}
                            {category.key === 'metadata' && (
                              <MetadataStorageDetails report={report} />
                            )}
                          </div>
                        </TableCell>
                      </TableRow>
                    )}
                  </Fragment>
                )
              })}
            </TableBody>
          </Table>
        </div>
      ) : (
        <p className="help">
          Storage usage will appear after the first successful database measurement.
        </p>
      )}
    </section>
  )
}
