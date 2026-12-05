import { Link } from 'react-router-dom'
import { number } from '@/lib/format'
import { cn } from '@/lib/utils'
import type { ReactNode } from 'react'
import { InfoTip } from '@/components/ui/info-tip'

type StatisticProps = {
  label: string
  value: number | string
  to?: string
  linkLabel?: string
  size?: 'default' | 'hero' | 'sm'
  detail?: string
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
  valueClassName,
  loadingLabel,
  help,
}: Omit<StatisticProps, 'className'>) {
  const text = typeof value === 'number' ? number(value) : value
  const numericDisplay = size !== 'sm' && typeof value === 'number'
  return (
    <>
      <dt className="flex min-w-0 items-center gap-1.5 text-sm text-muted-foreground">
        {help ? (
          <>
            <span className="min-w-0">{label}</span>
            <InfoTip label={label} size="sm">
              {help}
            </InfoTip>
          </>
        ) : (
          label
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
        {loadingLabel ? (
          <span role="status" className="text-sm font-normal text-muted-foreground">
            {loadingLabel}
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
          <span>{text}</span>
        )}
        {detail && (
          <>
            {' '}
            <span className="text-sm font-normal text-muted-foreground">{detail}</span>
          </>
        )}
      </dd>
    </>
  )
}

export function Statistic({ className, ...props }: StatisticProps) {
  return (
    <div className={cn('statistic-card', className)}>
      <StatisticBody {...props} />
    </div>
  )
}

export function StatisticItem({ className, ...props }: StatisticProps) {
  return (
    <div className={cn('min-w-0', className)}>
      <StatisticBody {...props} />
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
  children: ReactNode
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
      <dl className={groupGridClasses[columns]}>{children}</dl>
      {footer}
    </section>
  )
}
