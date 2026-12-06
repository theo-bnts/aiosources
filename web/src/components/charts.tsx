import { useId, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { Tooltip } from 'radix-ui'
import { chartColors, computeDonutArcs, computeSegmentLayout } from '@/lib/charts'
import { number, percentage } from '@/lib/format'
import { cn } from '@/lib/utils'

export type ChartSegment = {
  id: string
  label: string
  inlineLabel?: string
  shortLabel?: string
  value: number
  color: string
  formattedValue?: string
  detail?: string
  ink?: 'dark' | 'light'
  onClick?: () => void
}

export function LegendDot({
  color,
  size = 'default',
  className,
}: {
  color: string
  size?: 'xs' | 'default'
  className?: string
}) {
  return (
    <span
      aria-hidden="true"
      className={cn(
        'inline-block shrink-0 rounded-full ring-1 ring-inset ring-black/15',
        size === 'xs' ? 'size-1.5' : 'size-2',
        className,
      )}
      style={{ backgroundColor: color }}
    />
  )
}

export function TooltipMetric({
  color,
  label,
  value,
  share,
  detail,
}: {
  color?: string
  label: string
  value?: string
  share?: string
  detail?: string
}) {
  return (
    <div className="space-y-0.5">
      <div className="flex items-center gap-1.5 text-muted-foreground">
        {color && <LegendDot color={color} size="xs" />}
        <span className="font-medium text-foreground">{label}</span>
      </div>
      {(value !== undefined || share !== undefined) && (
        <div className="flex items-baseline gap-1.5 tabular-nums">
          {value !== undefined && (
            <span className="font-mono text-[11px] font-semibold text-foreground">{value}</span>
          )}
          {share !== undefined && (
            <span className="text-[11px] text-muted-foreground">
              {value !== undefined ? `· ${share}` : share}
            </span>
          )}
        </div>
      )}
      {detail && <p className="text-[11px] text-muted-foreground">{detail}</p>}
    </div>
  )
}

export function ChartTooltip({
  content,
  children,
  side = 'top',
  sideOffset = 8,
  disabled = false,
}: {
  content: ReactNode
  children: ReactNode
  side?: 'top' | 'bottom' | 'left' | 'right'
  sideOffset?: number
  disabled?: boolean
}) {
  if (disabled || !content) return <>{children}</>
  return (
    <Tooltip.Root>
      <Tooltip.Trigger asChild>{children}</Tooltip.Trigger>
      <Tooltip.Portal>
        <Tooltip.Content
          side={side}
          sideOffset={sideOffset}
          collisionPadding={10}
          className="pointer-events-none z-(--layer-dialog-menu) max-w-[16rem] select-none rounded-xl bg-chrome/96 px-3 py-2 text-xs leading-4 text-popover-foreground shadow-chrome ring-1 ring-white/[0.1] backdrop-blur-xl animate-in fade-in-0 zoom-in-95 duration-100 data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=closed]:zoom-out-95"
        >
          {content}
        </Tooltip.Content>
      </Tooltip.Portal>
    </Tooltip.Root>
  )
}

const barHeights = {
  xs: 'h-1.5',
  sm: 'h-2',
  md: 'h-3',
  lg: 'h-8',
} as const

export function SegmentedBar({
  segments,
  total,
  label,
  size = 'md',
  showInlineLabels = size === 'lg',
  tooltipSide = 'top',
  formatValue = number,
  activeId: controlledActiveId,
  onActiveChange,
  className,
}: {
  segments: readonly ChartSegment[]
  total?: number
  label: string
  size?: keyof typeof barHeights
  showInlineLabels?: boolean
  tooltipSide?: 'top' | 'bottom'
  formatValue?: (value: number) => string
  activeId?: string | null
  onActiveChange?: (id: string | null) => void
  className?: string
}) {
  const barRef = useRef<HTMLDivElement>(null)
  const [uncontrolledActiveId, setUncontrolledActiveId] = useState<string | null>(null)
  const activeId = controlledActiveId !== undefined ? controlledActiveId : uncontrolledActiveId
  const setActive = (next: string | null) => {
    if (controlledActiveId === undefined) setUncontrolledActiveId(next)
    onActiveChange?.(next)
  }

  const minPercent = size === 'lg' ? 1.1 : 1.4
  const layout = computeSegmentLayout(segments, { total, minPercent })
  const isLarge = size === 'lg'
  const renderLabels = showInlineLabels && isLarge
  const outerRadius = isLarge ? 'rounded-xl' : 'rounded-full'
  const fullSpan = layout.total > 0 && layout.sum >= layout.total - 1e-9
  const layoutSignature = layout.items
    .map(
      ({ item, widthPercent }) =>
        `${item.id}:${item.inlineLabel ?? item.label}:${widthPercent.toFixed(2)}`,
    )
    .join('|')

  // Measure each label's natural width against its segment width so labels appear
  // only when the complete text fits cleanly without truncation or ellipsis.
  useLayoutEffect(() => {
    const bar = barRef.current
    if (!bar || !renderLabels) return
    const measure = () => {
      for (const segment of bar.querySelectorAll<HTMLElement>('[data-slot="chart-segment"]')) {
        const text = segment.querySelector<HTMLElement>('[data-slot="segment-label"]')
        if (!text) continue
        const available = segment.clientWidth
        const needed = text.getBoundingClientRect().width
        const fits = available > 0 && needed > 0 && needed <= available - 0.5
        text.style.visibility = fits ? 'visible' : 'hidden'
        text.dataset.fits = fits ? 'true' : 'false'
      }
    }
    measure()
    const observer = typeof ResizeObserver !== 'undefined' ? new ResizeObserver(measure) : null
    observer?.observe(bar)
    let cancelled = false
    if (typeof document !== 'undefined' && document.fonts?.ready) {
      void document.fonts.ready.then(() => {
        if (!cancelled) measure()
      })
    }
    return () => {
      cancelled = true
      observer?.disconnect()
    }
  }, [renderLabels, layoutSignature])

  if (!layout.items.length) return null

  return (
    <div
      ref={barRef}
      role="group"
      aria-label={label}
      data-slot="segmented-bar"
      className={cn(
        'relative flex w-full items-stretch gap-[2px]',
        barHeights[size],
        outerRadius,
        className,
      )}
      style={{ backgroundColor: chartColors.track }}
      onMouseLeave={() => setActive(null)}
    >
      {layout.items.map(({ item, widthPercent }, index) => {
        const isFirst = index === 0
        const isLast = index === layout.items.length - 1
        const isActive = activeId === item.id
        const isDimmed = activeId !== null && !isActive
        const pct = percentage(item.value, layout.total)
        const formatted = item.formattedValue ?? formatValue(item.value)
        const inlineText = item.inlineLabel ?? item.label
        const clickable = Boolean(item.onClick)
        const segmentRadius = cn(
          isLarge ? 'rounded-[3px]' : 'rounded-[1px]',
          isFirst && (isLarge ? 'rounded-l-xl' : 'rounded-l-full'),
          isLast && fullSpan && (isLarge ? 'rounded-r-xl' : 'rounded-r-full'),
          isLast && !fullSpan && (isLarge ? 'rounded-r-lg' : 'rounded-r-full'),
        )
        const tooltip = (
          <TooltipMetric
            color={item.color}
            label={item.label}
            value={formatted}
            share={pct}
            detail={item.detail}
          />
        )
        const ariaLabel = `${item.label}: ${formatted} (${pct})`
        const sharedClass = cn(
          'relative flex h-full min-w-[3px] items-center justify-center border-0 p-0 outline-none transition-[opacity,filter] duration-200 focus-visible:z-10 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-1 focus-visible:ring-offset-background',
          isLarge
            ? 'overflow-hidden'
            : 'before:absolute before:-inset-y-2 before:inset-x-0 before:content-[""]',
          clickable ? 'cursor-pointer' : 'cursor-default',
          isDimmed && 'opacity-30',
          isActive && 'brightness-110',
          segmentRadius,
        )
        const inner = renderLabels ? (
          <span
            data-slot="segment-label"
            aria-hidden="true"
            style={{ visibility: 'hidden' }}
            className={cn(
              'pointer-events-none shrink-0 whitespace-nowrap px-2.5 text-xs font-medium leading-none tracking-tight select-none',
              item.ink === 'light' ? 'text-white/95' : 'text-[#0d0f12]/88',
            )}
          >
            {inlineText}
          </span>
        ) : null

        return (
          <ChartTooltip key={item.id} content={tooltip} side={tooltipSide}>
            {clickable ? (
              <button
                type="button"
                data-slot="chart-segment"
                data-segment-id={item.id}
                aria-label={ariaLabel}
                className={sharedClass}
                style={{ width: `${widthPercent}%`, backgroundColor: item.color }}
                onClick={item.onClick}
                onMouseEnter={() => setActive(item.id)}
                onFocus={() => setActive(item.id)}
                onBlur={() => setActive(null)}
              >
                {inner}
              </button>
            ) : (
              <div
                role="img"
                tabIndex={0}
                data-slot="chart-segment"
                data-segment-id={item.id}
                aria-label={ariaLabel}
                className={sharedClass}
                style={{ width: `${widthPercent}%`, backgroundColor: item.color }}
                onMouseEnter={() => setActive(item.id)}
                onFocus={() => setActive(item.id)}
                onBlur={() => setActive(null)}
              >
                {inner}
              </div>
            )}
          </ChartTooltip>
        )
      })}
    </div>
  )
}

export function DonutChart({
  segments,
  total,
  label,
  size = 88,
  strokeWidth = 9,
  centerValue,
  centerLabel,
  formatValue = number,
  activeId: controlledActiveId,
  onActiveChange,
  className,
}: {
  segments: readonly ChartSegment[]
  total?: number
  label: string
  size?: number
  strokeWidth?: number
  centerValue?: string
  centerLabel?: string
  formatValue?: (value: number) => string
  activeId?: string | null
  onActiveChange?: (id: string | null) => void
  className?: string
}) {
  const [uncontrolledActiveId, setUncontrolledActiveId] = useState<string | null>(null)
  const activeId = controlledActiveId !== undefined ? controlledActiveId : uncontrolledActiveId
  const setActive = (next: string | null) => {
    if (controlledActiveId === undefined) setUncontrolledActiveId(next)
    onActiveChange?.(next)
  }

  const hoverExpand = 2.5
  const pad = Math.ceil((strokeWidth + hoverExpand) / 2) + 1
  const radius = Math.max(8, size / 2 - pad)
  const center = size / 2
  const { arcs, total: resolvedTotal } = computeDonutArcs(segments, {
    total,
    radius,
    gapPx: 2.5,
    minAngleDeg: 5,
  })

  if (resolvedTotal <= 0 || !arcs.length) return null

  const activeSegment = activeId ? segments.find((segment) => segment.id === activeId) : undefined
  const activeValueText =
    activeSegment && activeSegment.value > 0
      ? percentage(activeSegment.value, resolvedTotal)
      : centerValue
  const activeLabelText =
    activeSegment && activeSegment.value > 0
      ? (activeSegment.shortLabel ?? activeSegment.label)
      : centerLabel

  return (
    <div
      role="group"
      aria-label={label}
      data-slot="donut-chart"
      className={cn('relative inline-flex shrink-0 items-center justify-center', className)}
      style={{ width: size, height: size }}
      onMouseLeave={() => setActive(null)}
    >
      <svg
        width={size}
        height={size}
        viewBox={`0 0 ${size} ${size}`}
        className="overflow-visible"
        aria-hidden="false"
      >
        <circle
          cx={center}
          cy={center}
          r={radius}
          fill="none"
          stroke={chartColors.track}
          strokeWidth={strokeWidth}
        />
        <g transform={`rotate(-90 ${center} ${center})`}>
          {arcs.map(({ item, dashLength, dashGap, dashOffset }) => {
            const isActive = activeId === item.id
            const isDimmed = activeId !== null && !isActive
            const pct = percentage(item.value, resolvedTotal)
            const formatted = item.formattedValue ?? formatValue(item.value)
            const clickable = Boolean(item.onClick)
            return (
              <ChartTooltip
                key={item.id}
                content={
                  <TooltipMetric
                    color={item.color}
                    label={item.label}
                    value={formatted}
                    share={pct}
                    detail={item.detail}
                  />
                }
              >
                <circle
                  cx={center}
                  cy={center}
                  r={radius}
                  fill="none"
                  stroke={item.color}
                  strokeWidth={isActive ? strokeWidth + hoverExpand : strokeWidth}
                  strokeDasharray={`${dashLength} ${dashGap}`}
                  strokeDashoffset={dashOffset}
                  strokeLinecap="butt"
                  tabIndex={0}
                  role={clickable ? 'button' : 'img'}
                  data-slot="chart-segment"
                  data-segment-id={item.id}
                  aria-label={`${item.label}: ${formatted} (${pct})`}
                  className={cn(
                    'outline-none transition-[opacity,stroke-width,filter] duration-200 focus-visible:brightness-125',
                    clickable ? 'cursor-pointer' : 'cursor-default',
                    isDimmed && 'opacity-28',
                    isActive && 'brightness-110',
                  )}
                  onClick={item.onClick}
                  onKeyDown={
                    clickable
                      ? (event) => {
                          if (event.key === 'Enter' || event.key === ' ') {
                            event.preventDefault()
                            item.onClick?.()
                          }
                        }
                      : undefined
                  }
                  onMouseEnter={() => setActive(item.id)}
                  onFocus={() => setActive(item.id)}
                  onBlur={() => setActive(null)}
                />
              </ChartTooltip>
            )
          })}
        </g>
      </svg>
      {(activeValueText || activeLabelText) && (
        <div
          aria-hidden="true"
          className="pointer-events-none absolute inset-0 flex flex-col items-center justify-center px-2.5 text-center"
        >
          {activeValueText && (
            <span className="text-[13px] font-semibold leading-none tabular-nums tracking-tight text-foreground">
              {activeValueText}
            </span>
          )}
          {activeLabelText && (
            <span className="mt-1 max-w-full truncate text-[9.5px] leading-none text-muted-foreground">
              {activeLabelText}
            </span>
          )}
        </div>
      )}
    </div>
  )
}

export function MiniRing({
  value,
  total,
  color = chartColors.accent,
  size = 16,
  strokeWidth = 2.5,
  tooltip,
  ariaLabel,
  className,
}: {
  value: number
  total: number
  color?: string
  size?: number
  strokeWidth?: number
  tooltip?: ReactNode
  ariaLabel?: string
  className?: string
}) {
  if (total <= 0 || value <= 0) return null
  const ratio = Math.min(1, Math.max(0, value / total))
  const radius = (size - strokeWidth) / 2
  const circumference = 2 * Math.PI * radius
  const dashLength = Math.max(1.8, ratio * circumference)
  const center = size / 2
  const ring = (
    <span
      role={ariaLabel ? 'img' : undefined}
      aria-label={ariaLabel}
      aria-hidden={ariaLabel ? undefined : true}
      tabIndex={tooltip ? 0 : undefined}
      data-slot="mini-ring"
      className={cn(
        'inline-flex shrink-0 items-center justify-center align-middle rounded-full outline-none focus-visible:ring-2 focus-visible:ring-ring',
        className,
      )}
    >
      <svg width={size} height={size} viewBox={`0 0 ${size} ${size}`} aria-hidden="true">
        <circle
          cx={center}
          cy={center}
          r={radius}
          fill="none"
          stroke={chartColors.neutralSoft}
          strokeWidth={strokeWidth}
        />
        <circle
          cx={center}
          cy={center}
          r={radius}
          fill="none"
          stroke={color}
          strokeWidth={strokeWidth}
          strokeDasharray={`${dashLength} ${Math.max(0, circumference - dashLength)}`}
          strokeLinecap="round"
          transform={`rotate(-90 ${center} ${center})`}
        />
      </svg>
    </span>
  )
  return tooltip ? <ChartTooltip content={tooltip}>{ring}</ChartTooltip> : ring
}

export function InlineBar({
  value,
  max,
  color = chartColors.accent,
  dimmed = false,
  tooltip,
  className,
}: {
  value: number
  max: number
  color?: string
  dimmed?: boolean
  tooltip?: ReactNode
  className?: string
}) {
  const ratio = max > 0 && value > 0 ? Math.min(1, value / max) : 0
  const widthPercent = ratio > 0 ? Math.max(2, ratio * 100) : 0
  const bar = (
    <span
      aria-hidden="true"
      className={cn(
        'block h-1.5 w-full overflow-hidden rounded-full transition-opacity duration-200',
        dimmed && 'opacity-30',
        className,
      )}
      style={{ backgroundColor: chartColors.track }}
    >
      {widthPercent > 0 && (
        <span
          className="block h-full min-w-[3px] rounded-full transition-[width] duration-300"
          style={{ width: `${widthPercent}%`, backgroundColor: color }}
        />
      )}
    </span>
  )
  return tooltip ? <ChartTooltip content={tooltip}>{bar}</ChartTooltip> : bar
}

export function ProgressMeter({
  value,
  total,
  label,
  color = chartColors.accent,
  size = 'sm',
  formatValue = number,
  detail,
  className,
}: {
  value: number
  total: number
  label: string
  color?: string
  size?: 'xs' | 'sm'
  formatValue?: (value: number) => string
  detail?: string
  className?: string
}) {
  const id = useId()
  if (total <= 0) return null
  const clamped = Math.min(Math.max(0, value), total)
  const ratio = clamped / total
  const widthPercent = clamped > 0 ? Math.max(1.8, ratio * 100) : 0
  const pct = percentage(clamped, total)
  return (
    <ChartTooltip
      content={
        <TooltipMetric
          color={color}
          label={label}
          value={`${formatValue(clamped)} / ${formatValue(total)}`}
          share={pct}
          detail={detail}
        />
      }
    >
      <div
        id={id}
        role="progressbar"
        tabIndex={0}
        aria-label={label}
        aria-valuemin={0}
        aria-valuemax={total}
        aria-valuenow={clamped}
        aria-valuetext={`${formatValue(clamped)} of ${formatValue(total)} (${pct})`}
        data-slot="progress-meter"
        className={cn(
          'relative w-full rounded-full outline-none focus-visible:ring-2 focus-visible:ring-ring before:absolute before:-inset-y-2 before:inset-x-0 before:content-[""]',
          size === 'xs' ? 'h-1.5' : 'h-2',
          className,
        )}
        style={{ backgroundColor: chartColors.track }}
      >
        {widthPercent > 0 && (
          <div
            className="h-full rounded-full transition-[width] duration-300"
            style={{ width: `${widthPercent}%`, backgroundColor: color }}
          />
        )}
      </div>
    </ChartTooltip>
  )
}

export type StatusPillItem = {
  id: string
  label: string
  status: string
  active: boolean
  color?: string
  onClick?: () => void
}

export function StatusPills({
  items,
  label,
  className,
}: {
  items: readonly StatusPillItem[]
  label: string
  className?: string
}) {
  const [hoveredId, setHoveredId] = useState<string | null>(null)
  if (!items.length) return null
  return (
    <div
      role="group"
      aria-label={label}
      data-slot="status-pills"
      className={cn('flex w-full items-center gap-1.5', className)}
      onMouseLeave={() => setHoveredId(null)}
    >
      {items.map((item) => {
        const color = item.active ? (item.color ?? chartColors.positive) : chartColors.track
        const isDimmed = hoveredId !== null && hoveredId !== item.id
        const clickable = Boolean(item.onClick)
        const tooltip = (
          <TooltipMetric
            color={item.active ? (item.color ?? chartColors.positive) : chartColors.neutral}
            label={item.label}
            detail={item.status}
          />
        )
        const sharedClass = cn(
          'relative h-2 flex-1 rounded-full border-0 p-0 outline-none transition-[opacity,filter,transform] duration-200 before:absolute before:-inset-y-2 before:inset-x-0 before:content-[""] focus-visible:ring-2 focus-visible:ring-ring',
          clickable ? 'cursor-pointer' : 'cursor-default',
          isDimmed && 'opacity-35',
          hoveredId === item.id && 'brightness-115',
          !item.active && 'ring-1 ring-inset ring-white/[0.06]',
        )
        return (
          <ChartTooltip key={item.id} content={tooltip} side="bottom">
            {clickable ? (
              <button
                type="button"
                data-slot="status-pill"
                aria-label={`${item.label}: ${item.status}`}
                className={sharedClass}
                style={{ backgroundColor: color }}
                onClick={item.onClick}
                onMouseEnter={() => setHoveredId(item.id)}
                onFocus={() => setHoveredId(item.id)}
                onBlur={() => setHoveredId(null)}
              />
            ) : (
              <div
                role="img"
                tabIndex={0}
                data-slot="status-pill"
                aria-label={`${item.label}: ${item.status}`}
                className={sharedClass}
                style={{ backgroundColor: color }}
                onMouseEnter={() => setHoveredId(item.id)}
                onFocus={() => setHoveredId(item.id)}
                onBlur={() => setHoveredId(null)}
              />
            )}
          </ChartTooltip>
        )
      })}
    </div>
  )
}
