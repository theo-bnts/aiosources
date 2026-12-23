import { Link } from 'react-router-dom'
import { number } from '@/lib/format'
import { cn } from '@/lib/utils'
import type { PointerEvent as ReactPointerEvent, ReactNode } from 'react'
import { ChartTooltip, LegendDot } from '@/components/charts'
import { InfoTip } from '@/components/ui/info-tip'
import { Spinner } from '@/components/ui/spinner'

type StatisticProps = {
  label: string
  value: number | string
  to?: string
  linkLabel?: string
  size?: 'default' | 'hero' | 'sm'
  detail?: string
  indicator?: string
  tooltip?: ReactNode
  footer?: ReactNode
  dimmed?: boolean
  onHighlight?: (active: boolean) => void
  className?: string
  valueClassName?: string
  loadingLabel?: string
  help?: ReactNode
}

function StatisticBody({
  label,
  value,
  to,
  linkLabel,
  size = 'default',
  detail,
  indicator,
  tooltip,
  footer,
  valueClassName,
  loadingLabel,
  help,
  onHighlight,
}: Omit<StatisticProps, 'className' | 'dimmed'>) {
  const text = typeof value === 'number' ? number(value) : value
  const numericDisplay = size !== 'sm' && (typeof value === 'number' || loadingLabel)
  const valueNode = loadingLabel ? (
    <span className="inline-flex h-[1lh] items-center text-muted-foreground">
      <Spinner label={loadingLabel} />
    </span>
  ) : to ? (
    <Link
      className={cn('data-link', valueClassName)}
      to={to}
      aria-label={linkLabel ?? `View ${label.toLowerCase()}`}
    >
      {text}
    </Link>
  ) : (
    <span
      tabIndex={tooltip ? 0 : undefined}
      className={
        tooltip
          ? 'cursor-default rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-ring'
          : undefined
      }
    >
      {text}
    </span>
  )
  return (
    <>
      <dt className="flex min-w-0 items-start gap-1.5 text-sm leading-5 text-muted-foreground">
        {indicator && <LegendDot color={indicator} className="mt-[6px]" />}
        {help ? (
          <>
            <span className="min-w-0">{label}</span>
            <span className="mt-[2px] inline-flex shrink-0">
              <InfoTip label={label} size="sm">
                {help}
              </InfoTip>
            </span>
          </>
        ) : (
          <span className="min-w-0">{label}</span>
        )}
      </dt>
      <dd
        aria-busy={Boolean(loadingLabel)}
        className={cn(
          'mt-2 flex flex-wrap items-baseline gap-x-2 gap-y-0.5 [overflow-wrap:anywhere]',
          size === 'hero'
            ? 'stat-value-hero'
            : size === 'sm'
              ? 'text-base font-medium leading-snug'
              : numericDisplay
                ? 'stat-value'
                : 'text-xl font-semibold tabular-nums',
          valueClassName,
        )}
      >
        {tooltip && !loadingLabel ? (
          <ChartTooltip content={tooltip} interactive={Boolean(to)} onTouchOpenChange={onHighlight}>
            {valueNode}
          </ChartTooltip>
        ) : (
          valueNode
        )}
        {detail && !loadingLabel && (
          <span className="text-sm font-normal text-muted-foreground">{detail}</span>
        )}
      </dd>
      {footer && <dd className="mt-2.5">{footer}</dd>}
    </>
  )
}

function highlightHandlers(onHighlight?: (active: boolean) => void) {
  if (!onHighlight) return {}
  return {
    onPointerEnter: (event: ReactPointerEvent<HTMLDivElement>) => {
      if (event.pointerType === 'mouse') onHighlight(true)
    },
    onPointerLeave: (event: ReactPointerEvent<HTMLDivElement>) => {
      if (event.pointerType === 'mouse') onHighlight(false)
    },
  }
}

export function Statistic({ className, dimmed, onHighlight, ...props }: StatisticProps) {
  return (
    <div
      className={cn(
        'statistic-card transition-opacity duration-200',
        dimmed && 'opacity-40',
        className,
      )}
      {...highlightHandlers(onHighlight)}
    >
      <StatisticBody {...props} onHighlight={onHighlight} />
    </div>
  )
}

export function StatisticItem({ className, dimmed, onHighlight, ...props }: StatisticProps) {
  return (
    <div
      className={cn('min-w-0 transition-opacity duration-200', dimmed && 'opacity-40', className)}
      {...highlightHandlers(onHighlight)}
    >
      <StatisticBody {...props} onHighlight={onHighlight} />
    </div>
  )
}

const groupGridClasses = {
  1: 'grid grid-cols-1 gap-5',
  2: 'grid grid-cols-2 gap-x-6 gap-y-5',
  3: 'grid grid-cols-2 gap-x-6 gap-y-5 sm:grid-cols-3',
  4: 'grid grid-cols-2 gap-x-6 gap-y-5 sm:grid-cols-4',
  5: 'grid grid-cols-2 gap-x-6 gap-y-5 sm:grid-cols-3 lg:grid-cols-5',
  meta: 'grid grid-cols-1 gap-x-6 gap-y-5 sm:grid-cols-2 lg:grid-cols-3',
} as const

export function StatisticGroup({
  title,
  help,
  action,
  columns = 2,
  className,
  footer,
  children,
}: {
  title: string
  help?: ReactNode
  action?: ReactNode
  columns?: keyof typeof groupGridClasses
  className?: string
  footer?: ReactNode
  children?: ReactNode
}) {
  return (
    <section className={cn('statistic-card flex flex-col gap-5', className)} aria-label={title}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-1.5">
          <h2 className="stat-group-title">{title}</h2>
          {help && (
            <InfoTip label={title} size="sm">
              {help}
            </InfoTip>
          )}
        </div>
        {action}
      </div>
      {children && <dl className={groupGridClasses[columns]}>{children}</dl>}
      {footer && <div className="mt-auto">{footer}</div>}
    </section>
  )
}
