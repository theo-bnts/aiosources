import { useMemo, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link, useNavigate } from 'react-router-dom'
import { api, params, COLLECTION_REFRESH_INTERVAL } from '@/lib/api'
import { chartColors, identificationColors } from '@/lib/charts'
import { useListViewState } from '@/lib/detail-navigation'
import { bytes, number, percentage, useDate } from '@/lib/format'
import { identificationResults, identificationStatuses } from '@/lib/identification'
import { identificationResultsPath } from '@/lib/metadata-navigation'
import { routes, runDetailPath } from '@/lib/routes'
import { filesExplorerPath } from '@/lib/source-navigation'
import { cn } from '@/lib/utils'
import type { SourceTorrentOverview, SourceTorrentStats as TorrentStats } from '@/lib/types'
import { ChartTooltip, LegendDot, SegmentedBar, TooltipMetric } from '@/components/charts'

export function useSourceTorrentStats(enabled: boolean) {
  const query = useQuery({
    queryKey: ['source-torrent-stats'],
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
  source,
  counts,
  unavailable,
  totals,
  remote = false,
  activeStatus: sharedActiveStatus,
  onActiveStatusChange,
}: {
  source: string
  counts?: TorrentStats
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
  if (!counts)
    return unavailable ? (
      <p className="notice notice-error notice-compact" role="alert">
        Counts unavailable
      </p>
    ) : (
      <p className="text-sm text-muted-foreground">Loading counts…</p>
    )

  const activeStatus = sharedActiveStatus ?? localActiveStatus
  const handleStatusChange = (next: string | null) => {
    setLocalActiveStatus(next)
    if (sharedActiveStatus !== undefined) onActiveStatusChange?.(next)
  }

  const hasCatalogShare = Boolean(totals && totals.imported > 0)
  const catalogShareTooltip = hasCatalogShare ? (
    <TooltipMetric
      color={chartColors.accent}
      label={source}
      value={number(counts.imported)}
      share={percentage(counts.imported, totals!.imported)}
      detail={`of ${number(totals!.imported)} imported torrents`}
    />
  ) : undefined

  const pending = counts.pending_import
  const hasAwaitingShare = Boolean(pending && totals && totals.awaiting_import > 0)

  const importedLink = (
    <Link
      className="data-link stat-value"
      to={`${filesExplorerPath}?${params({ provider: counts.provider_id })}`}
      aria-label={`View ${number(counts.imported)} imported torrents from ${source}`}
    >
      {number(counts.imported)}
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
        {counts.storage && (
          <Link
            to={`${routes.administration.storage.statistics}#source-storage`}
            className="data-link text-xs text-muted-foreground"
            title={`Estimated PostgreSQL source data and indexes, including retained import history. Measured ${date(counts.storage.measured_at)}. View storage details.`}
          >
            · {bytes(counts.storage.bytes)} estimated
          </Link>
        )}
      </div>
      {counts.imported > 0 && (
        <SegmentedBar
          size="md"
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
      {pending && (
        <div className="space-y-2 border-t pt-2.5 text-xs text-muted-foreground">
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
                  detail={`of ${number(totals!.awaiting_import)} awaiting across all sources`}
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
          {pending.torrents > 0 && (
            <SegmentedBar
              size="xs"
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
          <dl className="flex flex-wrap gap-x-4 gap-y-1">
            <div
              className={cn(
                'inline-flex items-center gap-1.5 transition-opacity duration-200',
                activePending !== null && activePending !== 'new' && 'opacity-40',
              )}
              onPointerEnter={(event) => {
                if (event.pointerType === 'mouse' && pending.new > 0) setActivePending('new')
              }}
              onPointerLeave={(event) => {
                if (event.pointerType === 'mouse') setActivePending(null)
              }}
            >
              <LegendDot color={chartColors.positive} size="xs" />
              <dt className="inline">New records: </dt>
              <dd className="inline tabular-nums text-foreground">
                <ChartTooltip
                  disabled={pending.torrents <= 0}
                  onTouchOpenChange={(open) => setActivePending(open ? 'new' : null)}
                  content={
                    <TooltipMetric
                      color={chartColors.positive}
                      label="New records"
                      value={number(pending.new)}
                      share={percentage(pending.new, pending.torrents)}
                      detail={`of ${number(pending.torrents)} awaiting`}
                    />
                  }
                >
                  <span className="cursor-default">{number(pending.new)}</span>
                </ChartTooltip>
              </dd>
            </div>
            <div
              className={cn(
                'inline-flex items-center gap-1.5 transition-opacity duration-200',
                activePending !== null && activePending !== 'updates' && 'opacity-40',
              )}
              onPointerEnter={(event) => {
                if (event.pointerType === 'mouse' && pending.updates > 0)
                  setActivePending('updates')
              }}
              onPointerLeave={(event) => {
                if (event.pointerType === 'mouse') setActivePending(null)
              }}
            >
              <LegendDot color={chartColors.info} size="xs" />
              <dt className="inline">Updates: </dt>
              <dd className="inline tabular-nums text-foreground">
                <ChartTooltip
                  disabled={pending.torrents <= 0}
                  onTouchOpenChange={(open) => setActivePending(open ? 'updates' : null)}
                  content={
                    <TooltipMetric
                      color={chartColors.info}
                      label="Updates"
                      value={number(pending.updates)}
                      share={percentage(pending.updates, pending.torrents)}
                      detail={`of ${number(pending.torrents)} awaiting`}
                    />
                  }
                >
                  <span className="cursor-default">{number(pending.updates)}</span>
                </ChartTooltip>
              </dd>
            </div>
          </dl>
        </div>
      )}
    </div>
  )
}
