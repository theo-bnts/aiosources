import { type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { SegmentedBar, type ChartSegment } from '@/components/charts'
import { Badge } from '@/components/ui/badge'
import { StatisticGroup, StatisticItem } from '@/components/statistic'
import { number, useDate } from '@/lib/format'

export function nextUpdateText(
  date: ReturnType<typeof useDate>,
  {
    resetting,
    running,
    automatic,
    nextUpdate,
  }: { resetting: boolean; running: boolean; automatic: boolean; nextUpdate?: string | null },
) {
  if (resetting) return 'Waiting for reset'
  if (running) return 'Running'
  if (!automatic) return 'Disabled'
  return nextUpdate ? date(nextUpdate) : 'Waiting'
}

export function CatalogActivityBadge({
  historyTo,
  resetting,
  running,
  needsAttention,
}: {
  historyTo: string
  resetting: boolean
  running: boolean
  needsAttention: boolean
}) {
  return (
    <Link to={historyTo} aria-label="View update history">
      <Badge variant={running || resetting ? 'info' : needsAttention ? 'warning' : 'secondary'}>
        {resetting
          ? 'Reset in progress'
          : running
            ? 'Update running'
            : needsAttention
              ? 'Update needs attention'
              : 'Update idle'}
      </Badge>
    </Link>
  )
}

export function CatalogBreakdown({
  title = 'Catalog overview',
  totalLabel = 'Stored records',
  label,
  segments,
  loading,
  children,
}: {
  title?: string
  totalLabel?: string
  label: string
  segments?: ChartSegment[]
  loading?: boolean
  children?: ReactNode
}) {
  const total = segments?.reduce((sum, segment) => sum + segment.value, 0) ?? 0
  const detail = `of ${number(total)} ${totalLabel.toLowerCase()}`
  return (
    <StatisticGroup
      title={title}
      columns={children ? 2 : 1}
      footer={
        loading ? (
          <div className="h-8" aria-hidden="true" />
        ) : segments && total > 0 ? (
          <SegmentedBar
            size="lg"
            tooltipSide="bottom"
            label={label}
            total={total}
            segments={segments.map((segment) => ({ ...segment, detail }))}
          />
        ) : undefined
      }
    >
      <StatisticItem
        label={totalLabel}
        value={segments ? total : 'Not available'}
        loadingLabel={loading ? `Loading ${totalLabel.toLowerCase()}` : undefined}
      />
      {children}
    </StatisticGroup>
  )
}
