import { type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { SegmentedBar, type ChartSegment } from '@/components/charts'
import { Badge } from '@/components/ui/badge'
import { StatisticGroup, StatisticItem } from '@/components/statistic'
import { number, useDate } from '@/lib/format'

// The part every catalog shares: whether it is up to date, and what comes next.
export function CatalogSchedule({
  name,
  paths,
  loading,
  resetting,
  status,
  changesLabel = 'Changes applied through',
  details,
}: {
  name: string
  paths: { settings: string; history: string }
  loading: boolean
  resetting: boolean
  status?: {
    label: string
    running: boolean
    automatic: boolean
    needsAttention: boolean
    lastSync?: string | null
    changesThrough?: string | null
    nextUpdate?: string | null
  }
  changesLabel?: string
  // What only this catalog has, listed before the next update.
  details: { label: string; value?: string; to?: string }[]
}) {
  const date = useDate()
  const { settings, history } = paths
  const lines: { label: string; value?: string; to?: string }[] = [
    {
      label: 'Synchronization',
      value: resetting ? 'Resetting information' : status?.label,
      to: settings,
    },
    {
      label: 'Last successful update',
      value: status?.lastSync ? date(status.lastSync) : 'No completed update',
      to: history,
    },
    {
      label: changesLabel,
      value: status?.changesThrough ? date(status.changesThrough) : 'Not established',
      to: history,
    },
    ...details,
    {
      label: 'Next automatic update',
      value: resetting
        ? 'Waiting for reset'
        : status?.running
          ? 'Running'
          : !status?.automatic
            ? 'Disabled'
            : status.nextUpdate
              ? date(status.nextUpdate)
              : 'Waiting',
      to: settings,
    },
  ]
  const active = resetting || status?.running
  return (
    <StatisticGroup
      title="Synchronization & schedule"
      columns="meta"
      action={
        status && (
          <Link to={history} aria-label="View update history">
            <Badge variant={active ? 'info' : status.needsAttention ? 'warning' : 'secondary'}>
              {resetting
                ? 'Reset in progress'
                : status.running
                  ? 'Update running'
                  : status.needsAttention
                    ? 'Update needs attention'
                    : 'Update idle'}
            </Badge>
          </Link>
        )
      }
    >
      {lines.map((line) => (
        <StatisticItem
          key={line.label}
          label={line.label}
          value={status ? (line.value ?? 'Not established') : 'Not available'}
          loadingLabel={loading ? `Loading ${name} schedule` : undefined}
          size="sm"
          to={status ? line.to : undefined}
        />
      ))}
    </StatisticGroup>
  )
}

export function CatalogImportCounts({
  read,
  filtered,
  unreadable,
}: {
  read: number
  filtered: number
  unreadable: number
}) {
  return (
    <dl className="grid gap-4 sm:grid-cols-3">
      {[
        ['Records read', read],
        ['Excluded by catalog filters', filtered],
        ['Unreadable records', unreadable],
      ].map(([label, value]) => (
        <div key={label}>
          <dt className="text-sm text-muted-foreground">{label}</dt>
          <dd className="mt-1 font-medium tabular-nums">{number(value as number)}</dd>
        </div>
      ))}
    </dl>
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
