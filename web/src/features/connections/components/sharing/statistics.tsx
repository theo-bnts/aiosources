import { InfoTip } from '@/components/ui/info-tip'
import { GearSixIcon, ShareNetworkIcon } from '@phosphor-icons/react'
import { ProgressMeter, SegmentedBar, TooltipMetric } from '@/components/charts'
import { StatisticGroup, StatisticItem } from '@/components/statistic'
import { chartColors } from '@/lib/charts'
import {
  Table,
  TableHeader,
  TableRow,
  TableHead,
  TableBody,
  TableCell,
} from '@/components/ui/table'
import { ResultCount, Empty, ErrorNotice } from '@/components/common'
import { ListFilters, useListFilters } from '@/components/list-filters'
import { useState } from 'react'
import { Link } from 'react-router-dom'
import { routes } from '@/app/navigation/routes'
import { number, percentage, useDate } from '@/lib/format'
import { Button } from '@/components/ui/button'
import { Badge } from '@/components/ui/badge'
import {
  shareExpired,
  accessStates,
  matchesShareFilters,
  useShares,
} from '@/features/connections/lib/share-state'

export function SharedCatalogStatisticsPage() {
  const filters = useListFilters()
  const [activeStatus, setActiveStatus] = useState<string | null>(null)
  const query = useShares('catalog')
  const date = useDate()
  const items = [...(query.data?.items ?? [])].sort(
    (a, b) =>
      (b.last_access_at ?? '').localeCompare(a.last_access_at ?? '') ||
      a.name.localeCompare(b.name),
  )
  const activeCount = items.filter((share) => share.enabled && !shareExpired(share)).length
  const expiredCount = items.filter(shareExpired).length
  const disabledCount = Math.max(0, items.length - activeCount - expiredCount)
  const downloadedCount = items.filter((share) => share.last_sync_at).length
  const visible = items.filter((share) => matchesShareFilters(share, filters))
  const filtered = Boolean(filters.query || filters.selection || filters.state)
  const ready = Boolean(query.data)
  const loadingLabel = query.isPending ? 'Loading share statistics' : undefined
  return (
    <div className="page">
      <ErrorNotice error={query.error} retry={() => void query.refetch()} />
      <div className="grid gap-4 lg:grid-cols-3">
        <StatisticGroup
          title="Share status"
          columns={ready && disabledCount > 0 ? 4 : 3}
          className="lg:col-span-2"
          footer={
            ready && items.length > 0 ? (
              <SegmentedBar
                tooltipSide="bottom"
                label="Catalog share status breakdown"
                total={items.length}
                activeId={activeStatus}
                onActiveChange={setActiveStatus}
                segments={[
                  {
                    id: 'active',
                    label: 'Enabled',
                    value: activeCount,
                    color: chartColors.positive,
                    detail: `of ${number(items.length)} shares`,
                  },
                  {
                    id: 'expired',
                    label: 'Expired',
                    value: expiredCount,
                    color: chartColors.warning,
                    detail: `of ${number(items.length)} shares`,
                  },
                  {
                    id: 'disabled',
                    label: 'Disabled',
                    value: disabledCount,
                    color: chartColors.neutral,
                    detail: `of ${number(items.length)} shares`,
                  },
                ]}
              />
            ) : undefined
          }
        >
          <StatisticItem
            label="Total shares"
            value={ready ? items.length : 'Not available'}
            loadingLabel={loadingLabel}
          />
          <StatisticItem
            label="Enabled"
            value={ready ? activeCount : 'Not available'}
            loadingLabel={loadingLabel}
            indicator={ready && items.length > 0 ? chartColors.positive : undefined}
            dimmed={activeStatus !== null && activeStatus !== 'active'}
            onHighlight={
              ready && activeCount > 0
                ? (active) => setActiveStatus(active ? 'active' : null)
                : undefined
            }
            tooltip={
              ready && items.length > 0 ? (
                <TooltipMetric
                  color={chartColors.positive}
                  label="Enabled"
                  value={number(activeCount)}
                  share={percentage(activeCount, items.length)}
                  detail={`of ${number(items.length)} shares`}
                />
              ) : undefined
            }
          />
          <StatisticItem
            label="Expired"
            value={ready ? expiredCount : 'Not available'}
            loadingLabel={loadingLabel}
            indicator={ready && items.length > 0 ? chartColors.warning : undefined}
            dimmed={activeStatus !== null && activeStatus !== 'expired'}
            onHighlight={
              ready && expiredCount > 0
                ? (active) => setActiveStatus(active ? 'expired' : null)
                : undefined
            }
            tooltip={
              ready && items.length > 0 ? (
                <TooltipMetric
                  color={chartColors.warning}
                  label="Expired"
                  value={number(expiredCount)}
                  share={percentage(expiredCount, items.length)}
                  detail={`of ${number(items.length)} shares`}
                />
              ) : undefined
            }
          />
          {ready && disabledCount > 0 && (
            <StatisticItem
              label="Disabled"
              value={disabledCount}
              indicator={chartColors.neutral}
              dimmed={activeStatus !== null && activeStatus !== 'disabled'}
              onHighlight={(active) => setActiveStatus(active ? 'disabled' : null)}
              tooltip={
                <TooltipMetric
                  color={chartColors.neutral}
                  label="Disabled"
                  value={number(disabledCount)}
                  share={percentage(disabledCount, items.length)}
                  detail={`of ${number(items.length)} shares`}
                />
              }
            />
          )}
        </StatisticGroup>
        <StatisticGroup
          title="Activity"
          columns={1}
          footer={
            ready && items.length > 0 ? (
              <ProgressMeter
                label="Shares downloaded"
                value={downloadedCount}
                total={items.length}
                color={chartColors.accent}
              />
            ) : undefined
          }
        >
          <StatisticItem
            label="Shares downloaded"
            value={ready ? downloadedCount : 'Not available'}
            loadingLabel={loadingLabel}
            size="hero"
            tooltip={
              ready && items.length > 0 ? (
                <TooltipMetric
                  color={chartColors.accent}
                  label="Shares downloaded"
                  value={`${number(downloadedCount)} / ${number(items.length)}`}
                  share={percentage(downloadedCount, items.length)}
                />
              ) : undefined
            }
          />
        </StatisticGroup>
      </div>
      {query.data && (
        <>
          {items.length || filtered ? (
            <ListFilters
              kind="share"
              filters={filters}
              entries={items}
              states={accessStates}
              count={visible.length}
              total={items.length}
            />
          ) : (
            <ResultCount total={0} label="shares" />
          )}
          {visible.length ? (
            <div className="table-frame">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Recipient</TableHead>
                    <TableHead>Status</TableHead>
                    <TableHead>Last access</TableHead>
                    <TableHead>
                      <span className="inline-flex items-center gap-1.5">
                        Last completed download
                        <InfoTip label="Completed downloads">
                          A completed download means the final page was delivered; the recipient
                          confirms its own import separately.
                        </InfoTip>
                      </span>
                    </TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {visible.map((share) => (
                    <TableRow key={share.id}>
                      <TableCell className="font-medium whitespace-normal">{share.name}</TableCell>
                      <TableCell>
                        <Badge
                          variant={
                            shareExpired(share)
                              ? 'warning'
                              : share.enabled
                                ? 'success'
                                : 'secondary'
                          }
                        >
                          {shareExpired(share) ? 'Expired' : share.enabled ? 'Enabled' : 'Disabled'}
                        </Badge>
                      </TableCell>
                      <TableCell>
                        {share.last_access_at ? date(share.last_access_at) : 'Never accessed'}
                      </TableCell>
                      <TableCell>
                        {share.last_sync_at ? date(share.last_sync_at) : 'Never completed'}
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          ) : (
            <Empty
              icon={ShareNetworkIcon}
              title={filtered ? 'No shares match these filters' : 'No shared catalogs'}
              description={
                filtered
                  ? 'Clear the filters to see your other shares.'
                  : 'Create a share in Settings to grant access to your published torrents.'
              }
              action={
                !filtered ? (
                  <Button asChild variant="outline">
                    <Link to={routes.connections.sharedCatalogs.settings}>
                      <GearSixIcon aria-hidden="true" />
                      Open Settings
                    </Link>
                  </Button>
                ) : undefined
              }
            />
          )}
        </>
      )}
    </div>
  )
}
