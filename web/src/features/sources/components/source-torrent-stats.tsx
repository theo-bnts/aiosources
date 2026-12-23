import { QUERY_KEYS } from '@/lib/query-keys'
import { useMemo, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link, useNavigate } from 'react-router-dom'
import { api, params, COLLECTION_REFRESH_INTERVAL } from '@/lib/api'
import { chartColors, groupTopSegments } from '@/lib/charts'
import { identificationColors } from '@/lib/chart-categories'
import { useListViewState } from '@/app/navigation/detail-navigation'
import { bytes, number, percentage, useDate } from '@/lib/format'
import {
  identificationResults,
  identificationStatuses,
} from '@/features/metadata/lib/identification'
import { identificationResultsPath } from '@/app/navigation/metadata-navigation'
import { routes, runDetailPath } from '@/app/navigation/routes'
import { torrentFilterParams } from '@/features/sources/lib/search-types'
import { filesExplorerPath } from '@/app/navigation/source-navigation'
import { cn } from '@/lib/utils'
import type { SourceTorrentOverview, SourceTorrentStats as TorrentStats } from '@/lib/types'
import { ChartTooltip, LegendDot, SegmentedBar, TooltipMetric } from '@/components/charts'
import { Spinner } from '@/components/ui/spinner'

export type FileStats = {
  imported: number
  items: { id: string; name: string; remote: boolean; imported: number }[]
}

export function useFileStatistics(enabled: boolean) {
  const query = useQuery({
    queryKey: [...QUERY_KEYS.sourceTorrentStats, 'files'],
    staleTime: 0,
    gcTime: 0,
    queryFn: ({ signal }) => api<FileStats>('/files/statistics', { signal }),
    enabled,
    refetchInterval: enabled ? COLLECTION_REFRESH_INTERVAL : false,
  })
  const bySource = useMemo(
    () => new Map(query.data?.items?.map((item) => [item.id, item.imported])),
    [query.data],
  )
  return { ...query, bySource, importedTotal: query.data?.imported }
}

export function useSourceTorrentStats(enabled: boolean) {
  const query = useQuery({
    queryKey: QUERY_KEYS.sourceTorrentStats,
    staleTime: 0,
    gcTime: 0,
    queryFn: ({ signal }) => api<SourceTorrentOverview>('/source-torrent-stats', { signal }),
    enabled,
    refetchInterval: enabled ? COLLECTION_REFRESH_INTERVAL : false,
  })
  const bySource = useMemo(
    () => new Map(query.data?.items?.map((item) => [item.provider_id, item])),
    [query.data],
  )
  return { ...query, bySource, totals: query.data?.totals }
}

// Keep the card, its bar and per-source tooltips on the same set of providers.
// The API totals also include providers from the other statistics page.
export function useSourceBreakdown(
  items: readonly { id: string; name: string }[],
  { bySource, totals: globalTotals }: ReturnType<typeof useSourceTorrentStats>,
  scope: 'local' | 'remote',
  fileCounts?: ReturnType<typeof useFileStatistics>,
) {
  const navigate = useNavigate()
  return useMemo(() => {
    const totals = { imported: 0, awaiting_import: 0 }
    const providers: string[] = []
    const entries = items.map(({ id, name }) => {
      const counts = bySource.get(id)
      const value = counts?.imported ?? fileCounts?.bySource.get(id) ?? 0
      if (value > 0) providers.push(id)
      totals.imported += value
      totals.awaiting_import += counts?.pending_import?.torrents ?? 0
      return { id, label: name || id, value }
    })
    const otherLabel = scope === 'local' ? 'Other sources' : 'Other catalogs'
    const categoryIds = bySource.size > 0 ? bySource.keys() : fileCounts?.bySource.keys()
    const { segments, colorById } = groupTopSegments(entries, {
      maxItems: 7,
      otherLabel,
      categoryIds,
    })
    const detail = `of ${number(totals.imported)} ${scope} torrents`
    const openSource = (provider: string) => () =>
      navigate(`${filesExplorerPath}?${params({ provider })}`)
    // Search accepts at most 100 provider filters. The individual segments
    // still link to their files when the whole selection is too large.
    let filesPath: string | undefined
    const globalImported = globalTotals?.imported ?? fileCounts?.importedTotal
    if (globalImported !== undefined && totals.imported === globalImported)
      filesPath = filesExplorerPath
    else if (providers.length > 0 && providers.length <= 100)
      filesPath = `${filesExplorerPath}?${torrentFilterParams({ providers })}`
    return {
      totals,
      filesPath,
      colorById,
      segments: segments.map((segment) => ({
        id: segment.id,
        label: segment.label,
        inlineLabel: segment.source ? segment.label : otherLabel,
        value: segment.value,
        color: segment.color,
        detail,
        onClick: segment.source ? openSource(segment.source.id) : undefined,
        overflowChildren: segment.groupedItems?.map((entry) => ({
          ...entry,
          detail,
          onClick: openSource(entry.id),
        })),
      })),
    }
  }, [
    items,
    bySource,
    fileCounts?.bySource,
    fileCounts?.importedTotal,
    scope,
    navigate,
    globalTotals,
  ])
}

export function IdentificationLegend({
  activeStatus,
  onActiveChange,
  className,
}: {
  activeStatus?: string | null
  onActiveChange?: (status: string | null) => void
  className?: string
}) {
  return (
    <div
      className={cn(
        'flex flex-wrap items-center gap-x-4 gap-y-1.5 text-xs text-muted-foreground',
        className,
      )}
      aria-label="Identification status legend"
      onPointerLeave={(event) => {
        if (event.pointerType === 'mouse') onActiveChange?.(null)
      }}
    >
      {identificationStatuses.map((status) => {
        const isDimmed =
          activeStatus !== null && activeStatus !== undefined && activeStatus !== status
        return (
          <span
            key={status}
            className={cn(
              'inline-flex cursor-default items-center gap-1.5 transition-opacity duration-200',
              isDimmed && 'opacity-35',
            )}
            onPointerEnter={(event) => {
              if (event.pointerType === 'mouse') onActiveChange?.(status)
            }}
          >
            <LegendDot color={identificationColors[status]} size="xs" />
            {identificationResults[status].label}
          </span>
        )
      })}
    </div>
  )
}

export function SourceTorrentStats({
  providerID,
  source,
  sourceColor,
  counts,
  imported,
  unavailable,
  totals,
  remote = false,
  activeStatus: sharedActiveStatus,
  onActiveStatusChange,
}: {
  providerID: string
  source: string
  sourceColor: string | undefined
  counts?: TorrentStats
  imported?: number
  unavailable: boolean
  totals?: SourceTorrentOverview['totals']
  remote?: boolean
  activeStatus?: string | null
  onActiveStatusChange?: (status: string | null) => void
}) {
  const date = useDate()
  const navigate = useNavigate()
  const listState = useListViewState()
  const [localActiveStatus, setLocalActiveStatus] = useState<string | null>(null)
  const [activePending, setActivePending] = useState<string | null>(null)

  const displayImported = counts?.imported ?? imported
  if (displayImported === undefined)
    return unavailable ? (
      <p className="notice notice-error notice-compact" role="alert">
        Counts unavailable
      </p>
    ) : (
      <Spinner label={`Loading counts for ${source}`} className="text-muted-foreground" />
    )

  const activeStatus = sharedActiveStatus ?? localActiveStatus
  const handleStatusChange = (next: string | null) => {
    setLocalActiveStatus(next)
    if (sharedActiveStatus !== undefined) onActiveStatusChange?.(next)
  }

  const hasCatalogShare = Boolean(totals && totals.imported > 0)
  const catalogShareTooltip = hasCatalogShare ? (
    <TooltipMetric
      color={sourceColor}
      label={source}
      value={number(displayImported)}
      share={percentage(displayImported, totals!.imported)}
      detail={`of ${number(totals!.imported)} imported torrents`}
    />
  ) : undefined

  const pending = counts?.pending_import
  const hasAwaitingShare = Boolean(pending && totals && totals.awaiting_import > 0)

  const importedLink = (
    <Link
      className="data-link stat-value"
      to={`${filesExplorerPath}?${params({ provider: counts?.provider_id ?? providerID })}`}
      aria-label={`View ${number(displayImported)} imported torrents from ${source}`}
    >
      {number(displayImported)}
    </Link>
  )

  return (
    <div className="min-w-52 space-y-3.5">
      <div className="flex flex-wrap items-baseline gap-x-2 gap-y-1">
        {catalogShareTooltip ? (
          <ChartTooltip content={catalogShareTooltip} interactive>
            {importedLink}
          </ChartTooltip>
        ) : (
          importedLink
        )}
        {counts?.storage && (
          <ChartTooltip
            interactive
            content={
              <TooltipMetric
                label="Estimated storage"
                value={bytes(counts.storage.bytes)}
                detail={`Source data and indexes, with the import history kept. Measured ${date(counts.storage.measured_at)}.`}
              />
            }
          >
            <Link
              to={`${routes.administration.storage.statistics}#source-storage`}
              className="data-link text-xs text-muted-foreground"
            >
              · {bytes(counts.storage.bytes)} estimated
            </Link>
          </ChartTooltip>
        )}
      </div>
      {!counts ? (
        unavailable ? (
          <p className="notice notice-error notice-compact" role="alert">
            Identification counts unavailable
          </p>
        ) : (
          displayImported > 0 && (
            <Spinner
              label={`Loading identification breakdown for ${source}`}
              className="text-muted-foreground"
            />
          )
        )
      ) : (
        <>
          {counts.imported > 0 && (
            <SegmentedBar
              tooltipSide="bottom"
              label={`Identification breakdown for ${source}`}
              total={counts.imported}
              activeId={activeStatus}
              onActiveChange={handleStatusChange}
              segments={identificationStatuses.map((status) => ({
                id: status,
                label: identificationResults[status].label,
                value: counts[status],
                color: identificationColors[status],
                detail: `of ${number(counts.imported)} imported`,
                onClick: () =>
                  navigate(
                    `${identificationResultsPath}?${params({ match_status: status, match_provider: counts.provider_id })}`,
                  ),
              }))}
            />
          )}
          {unavailable && (
            <p role="status" className="notice notice-warning notice-compact">
              Last available counts.
            </p>
          )}
        </>
      )}
      {pending && (
        <div className="space-y-2 border-t pt-3 text-xs text-muted-foreground">
          <p>
            <ChartTooltip
              disabled={!hasAwaitingShare}
              interactive
              content={
                hasAwaitingShare ? (
                  <TooltipMetric
                    color={chartColors.warning}
                    label="Awaiting import completion"
                    value={number(pending.torrents)}
                    share={percentage(pending.torrents, totals!.awaiting_import)}
                    detail={`of ${number(totals!.awaiting_import)} awaiting across ${remote ? 'remote catalogs' : 'local sources'}`}
                  />
                ) : null
              }
            >
              <Link
                className="data-link tabular-nums"
                to={runDetailPath(pending.run_id, remote)}
                state={listState}
              >
                {number(pending.torrents)} awaiting import completion
              </Link>
            </ChartTooltip>
          </p>
          {pending.torrents > 0 && (
            <SegmentedBar
              tooltipSide="bottom"
              label={`Pending import breakdown for ${source}`}
              total={pending.torrents}
              activeId={activePending}
              onActiveChange={setActivePending}
              segments={[
                {
                  id: 'new',
                  label: 'New records',
                  value: pending.new,
                  color: chartColors.positive,
                  detail: `of ${number(pending.torrents)} awaiting`,
                },
                {
                  id: 'updates',
                  label: 'Updates',
                  value: pending.updates,
                  color: chartColors.info,
                  detail: `of ${number(pending.torrents)} awaiting`,
                },
              ]}
            />
          )}
          <div
            className="flex flex-wrap items-center gap-x-4 gap-y-1"
            onPointerLeave={(event) => {
              if (event.pointerType === 'mouse') setActivePending(null)
            }}
          >
            {(
              [
                {
                  id: 'new',
                  label: 'New records',
                  value: pending.new,
                  color: chartColors.positive,
                },
                {
                  id: 'updates',
                  label: 'Updates',
                  value: pending.updates,
                  color: chartColors.info,
                },
              ] as const
            ).map((entry) => (
              <ChartTooltip
                key={entry.id}
                side="bottom"
                disabled={pending.torrents <= 0}
                onTouchOpenChange={(open) => setActivePending(open ? entry.id : null)}
                content={
                  <TooltipMetric
                    color={entry.color}
                    label={entry.label}
                    value={number(entry.value)}
                    share={percentage(entry.value, pending.torrents)}
                    detail={`of ${number(pending.torrents)} awaiting`}
                  />
                }
              >
                <span
                  tabIndex={pending.torrents > 0 ? 0 : undefined}
                  role="img"
                  aria-label={
                    pending.torrents > 0
                      ? `${entry.label}: ${number(entry.value)} (${percentage(entry.value, pending.torrents)})`
                      : entry.label
                  }
                  className={cn(
                    'inline-flex cursor-default items-center gap-1.5 rounded-sm outline-none transition-opacity duration-200 focus-visible:ring-2 focus-visible:ring-ring',
                    activePending !== null && activePending !== entry.id && 'opacity-40',
                  )}
                  onPointerEnter={(event) => {
                    if (event.pointerType === 'mouse' && entry.value > 0) setActivePending(entry.id)
                  }}
                >
                  <LegendDot color={entry.color} size="xs" />
                  <span>{entry.label}</span>
                </span>
              </ChartTooltip>
            ))}
          </div>
        </div>
      )}
    </div>
  )
}
