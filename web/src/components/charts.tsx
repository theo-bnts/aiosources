import {
  cloneElement,
  isValidElement,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type MouseEvent as ReactMouseEvent,
  type PointerEvent as ReactPointerEvent,
  type ReactElement,
  type ReactNode,
} from 'react'
import { Link } from 'react-router-dom'
import { Tooltip } from 'radix-ui'
import {
  categoricalColor,
  chartColors,
  computeSegmentLayout,
  decideTouchTooltipAction,
} from '@/lib/charts'
import { number, percentage } from '@/lib/format'
import { cn } from '@/lib/utils'

// Global store for the single currently-open touch tooltip across the page.
// Tapping outside or pressing Escape dismisses it cleanly.
let activeTouchTooltipId: string | null = null
const touchTooltipListeners = new Set<() => void>()
let touchDismissAttached = false

function notifyTouchTooltipListeners() {
  for (const listener of touchTooltipListeners) listener()
}

function handleGlobalPointerDown(event: PointerEvent) {
  if (!activeTouchTooltipId) return
  const target = event.target
  if (target instanceof Element) {
    const owner = target.closest('[data-touch-tooltip-id]')
    if (owner?.getAttribute('data-touch-tooltip-id') === activeTouchTooltipId) return
  }
  setActiveTouchTooltipId(null)
}

function handleGlobalKeyDown(event: KeyboardEvent) {
  if (event.key === 'Escape' && activeTouchTooltipId) setActiveTouchTooltipId(null)
}

function syncGlobalTouchListeners() {
  if (typeof document === 'undefined') return
  const shouldAttach = activeTouchTooltipId !== null
  if (shouldAttach && !touchDismissAttached) {
    document.addEventListener('pointerdown', handleGlobalPointerDown, true)
    document.addEventListener('keydown', handleGlobalKeyDown, true)
    touchDismissAttached = true
  } else if (!shouldAttach && touchDismissAttached) {
    document.removeEventListener('pointerdown', handleGlobalPointerDown, true)
    document.removeEventListener('keydown', handleGlobalKeyDown, true)
    touchDismissAttached = false
  }
}

function setActiveTouchTooltipId(next: string | null) {
  if (activeTouchTooltipId === next) return
  activeTouchTooltipId = next
  syncGlobalTouchListeners()
  notifyTouchTooltipListeners()
}

function subscribeTouchTooltip(listener: () => void) {
  touchTooltipListeners.add(listener)
  return () => {
    touchTooltipListeners.delete(listener)
  }
}

function getActiveTouchTooltipId() {
  return activeTouchTooltipId
}

function isCoarseTouchEnvironment() {
  return (
    typeof window !== 'undefined' &&
    typeof window.matchMedia === 'function' &&
    window.matchMedia('(hover: none) and (pointer: coarse)').matches
  )
}

export type ChartSegment = {
  id: string
  label: string
  inlineLabel?: string
  value: number
  // Only statuses, residuals and categories shared across charts need a fixed color.
  color?: string
  formattedValue?: string
  detail?: string
  ink?: 'dark' | 'light'
  to?: string
  onClick?: () => void
  // Individual items collapsed inside an "Other" bucket so the overflow legend
  // keeps every item individually visible, hoverable and actionable.
  overflowChildren?: readonly Omit<ChartSegment, 'overflowChildren'>[]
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

type TriggerChildProps = {
  onClick?: (event: ReactMouseEvent<HTMLElement>) => void
  onPointerDown?: (event: ReactPointerEvent<HTMLElement>) => void
  onPointerEnter?: (event: ReactPointerEvent<HTMLElement>) => void
  'data-touch-tooltip-id'?: string
}

export function ChartTooltip({
  content,
  children,
  side = 'top',
  sideOffset = 8,
  disabled = false,
  interactive = false,
  onTouchOpenChange,
}: {
  content: ReactNode
  children: ReactNode
  side?: 'top' | 'bottom' | 'left' | 'right'
  sideOffset?: number
  disabled?: boolean
  interactive?: boolean
  onTouchOpenChange?: (open: boolean) => void
}) {
  const id = useId()
  const [hoverOpen, setHoverOpen] = useState(false)
  const lastPointerTypeRef = useRef<string>('mouse')
  const lastPointerDownTouchRef = useRef(false)
  const currentTouchId = useSyncExternalStore(
    subscribeTouchTooltip,
    getActiveTouchTooltipId,
    () => null,
  )
  const touchOpen = currentTouchId === id
  const prevTouchOpenRef = useRef(false)
  const onTouchOpenChangeRef = useRef(onTouchOpenChange)
  onTouchOpenChangeRef.current = onTouchOpenChange

  useEffect(() => {
    if (prevTouchOpenRef.current !== touchOpen) {
      prevTouchOpenRef.current = touchOpen
      onTouchOpenChangeRef.current?.(touchOpen)
    }
  }, [touchOpen])

  useEffect(() => {
    return () => {
      if (activeTouchTooltipId === id) setActiveTouchTooltipId(null)
    }
  }, [id])

  if (disabled || !content || !isValidElement<TriggerChildProps>(children)) {
    return <>{children}</>
  }

  const child = children as ReactElement<TriggerChildProps>
  const childProps = child.props
  const open = touchOpen || hoverOpen

  const enhancedChild = cloneElement(child, {
    'data-touch-tooltip-id': id,
    onPointerEnter: (event: ReactPointerEvent<HTMLElement>) => {
      lastPointerTypeRef.current = event.pointerType
      if (event.pointerType === 'touch' || isCoarseTouchEnvironment()) return
      childProps.onPointerEnter?.(event)
    },
    onPointerDown: (event: ReactPointerEvent<HTMLElement>) => {
      lastPointerTypeRef.current = event.pointerType
      lastPointerDownTouchRef.current = event.pointerType === 'touch' || event.pointerType === 'pen'
      childProps.onPointerDown?.(event)
    },
    onClick: (event: ReactMouseEvent<HTMLElement>) => {
      const wasTouch =
        lastPointerDownTouchRef.current ||
        (event.detail > 0 && lastPointerTypeRef.current !== 'mouse' && isCoarseTouchEnvironment())
      lastPointerDownTouchRef.current = false
      if (wasTouch) {
        const action = decideTouchTooltipAction(activeTouchTooltipId === id, interactive)
        if (action === 'open') {
          event.preventDefault()
          event.stopPropagation()
          setHoverOpen(false)
          setActiveTouchTooltipId(id)
          return
        }
        setActiveTouchTooltipId(null)
        if (action === 'close') {
          event.preventDefault()
          event.stopPropagation()
          return
        }
      }
      childProps.onClick?.(event)
    },
  })

  return (
    <Tooltip.Root
      open={open}
      onOpenChange={(next) => {
        if (touchOpen) {
          if (!next) setHoverOpen(false)
          return
        }
        if (next && (lastPointerTypeRef.current === 'touch' || isCoarseTouchEnvironment())) {
          return
        }
        setHoverOpen(next)
      }}
    >
      <Tooltip.Trigger asChild>{enhancedChild}</Tooltip.Trigger>
      <Tooltip.Portal>
        <Tooltip.Content
          side={side}
          sideOffset={sideOffset}
          collisionPadding={10}
          className="pointer-events-none z-(--layer-dialog-menu) max-w-[16rem] select-none rounded-xl bg-chrome/96 px-3 py-2 text-xs leading-4 text-popover-foreground shadow-chrome ring-1 ring-white/[0.1] backdrop-blur-xl animate-in fade-in-0 zoom-in-95 duration-100 data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=closed]:zoom-out-95"
        >
          {content}
          {touchOpen && interactive && (
            <p className="mt-1 text-[10px] text-primary/90">Tap again to open</p>
          )}
        </Tooltip.Content>
      </Tooltip.Portal>
    </Tooltip.Root>
  )
}

// Standard thickness shared by every non-labeled bar visualization (matching the
// per-source torrent identification breakdown bar); only inline-labeled bars are taller.
export const BAR_HEIGHT_CLASS = 'h-3'

const barHeights = {
  default: BAR_HEIGHT_CLASS,
  lg: 'h-8',
} as const

type OverflowLegendEntry = {
  key: string
  segmentId: string
  item: Omit<ChartSegment, 'overflowChildren'> & { color: string }
}

export function SegmentedBar({
  segments,
  total,
  label,
  size = 'default',
  showInlineLabels = size === 'lg',
  showOverflowLegend = size === 'lg',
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
  showOverflowLegend?: boolean
  tooltipSide?: 'top' | 'bottom'
  formatValue?: (value: number) => string
  activeId?: string | null
  onActiveChange?: (id: string | null) => void
  className?: string
}) {
  const barRef = useRef<HTMLDivElement>(null)
  const prevHiddenKeyRef = useRef<string>('')
  const [hiddenIds, setHiddenIds] = useState<ReadonlySet<string>>(() => new Set())
  const [uncontrolledActiveId, setUncontrolledActiveId] = useState<string | null>(null)
  const activeId = controlledActiveId !== undefined ? controlledActiveId : uncontrolledActiveId
  const setActive = (next: string | null) => {
    if (controlledActiveId === undefined) setUncontrolledActiveId(next)
    onActiveChange?.(next)
  }

  const minPercent = size === 'lg' ? 1.1 : 1.4
  const layout = computeSegmentLayout(segments, { total, minPercent })
  // Assign the palette after empty segments are removed. Labels, tooltips and
  // the overflow legend all use the same resolved colors as the bar.
  const items = layout.items.map(({ item, widthPercent }, index) => ({
    ...item,
    widthPercent,
    color: item.color ?? categoricalColor(index),
  }))
  const isLarge = size === 'lg'
  const renderLabels = showInlineLabels && isLarge
  const outerRadius = isLarge ? 'rounded-xl' : 'rounded-full'
  const fullSpan = layout.total > 0 && layout.sum >= layout.total - 1e-9
  const layoutSignature = items
    .map((item) => `${item.id}:${item.inlineLabel ?? item.label}:${item.widthPercent.toFixed(2)}`)
    .join('|')

  // Measure each label's natural width against its segment width so labels appear
  // only when the complete text fits cleanly without truncation or ellipsis. Any
  // segment whose label does not fit is listed in the overflow legend below.
  useLayoutEffect(() => {
    const bar = barRef.current
    if (!bar || !renderLabels) {
      if (prevHiddenKeyRef.current !== '') {
        prevHiddenKeyRef.current = ''
        setHiddenIds(new Set())
      }
      return
    }
    const measure = () => {
      const nextHidden: string[] = []
      for (const segment of bar.querySelectorAll<HTMLElement>('[data-slot="chart-segment"]')) {
        const segId = segment.dataset.segmentId
        const text = segment.querySelector<HTMLElement>('[data-slot="segment-label"]')
        if (!text || !segId) continue
        const available = segment.clientWidth
        const needed = text.getBoundingClientRect().width
        const fits = available > 0 && needed > 0 && needed <= available - 0.5
        text.style.visibility = fits ? 'visible' : 'hidden'
        text.dataset.fits = fits ? 'true' : 'false'
        if (!fits) nextHidden.push(segId)
      }
      const key = nextHidden.join('\0')
      if (key !== prevHiddenKeyRef.current) {
        prevHiddenKeyRef.current = key
        setHiddenIds(new Set(nextHidden))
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

  if (!items.length) return null

  const overflowEntries: OverflowLegendEntry[] = []
  if (renderLabels && showOverflowLegend) {
    for (const item of items) {
      if (item.overflowChildren?.length) {
        for (const child of item.overflowChildren) {
          overflowEntries.push({
            key: `${item.id}:${child.id}`,
            segmentId: item.id,
            item: { ...child, color: child.color ?? item.color },
          })
        }
      } else if (hiddenIds.has(item.id)) {
        overflowEntries.push({ key: item.id, segmentId: item.id, item })
      }
    }
  }

  const barElement = (
    <div
      ref={barRef}
      role="group"
      aria-label={label}
      data-slot="segmented-bar"
      className={cn(
        'relative flex w-full items-stretch gap-[2px]',
        barHeights[size],
        outerRadius,
        !overflowEntries.length && className,
      )}
      style={{ backgroundColor: chartColors.track }}
      onPointerLeave={(event) => {
        if (event.pointerType === 'mouse') setActive(null)
      }}
    >
      {items.map((item, index) => {
        const isFirst = index === 0
        const isLast = index === items.length - 1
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
          <ChartTooltip
            key={item.id}
            content={tooltip}
            side={tooltipSide}
            interactive={clickable}
            onTouchOpenChange={(isOpen) => setActive(isOpen ? item.id : null)}
          >
            {clickable ? (
              <button
                type="button"
                data-slot="chart-segment"
                data-segment-id={item.id}
                aria-label={ariaLabel}
                className={sharedClass}
                style={{ width: `${item.widthPercent}%`, backgroundColor: item.color }}
                onClick={item.onClick}
                onPointerEnter={(event) => {
                  if (event.pointerType === 'mouse') setActive(item.id)
                }}
                onFocus={() => {
                  if (!isCoarseTouchEnvironment()) setActive(item.id)
                }}
                onBlur={() => {
                  if (!isCoarseTouchEnvironment()) setActive(null)
                }}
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
                style={{ width: `${item.widthPercent}%`, backgroundColor: item.color }}
                onPointerEnter={(event) => {
                  if (event.pointerType === 'mouse') setActive(item.id)
                }}
                onFocus={() => {
                  if (!isCoarseTouchEnvironment()) setActive(item.id)
                }}
                onBlur={() => {
                  if (!isCoarseTouchEnvironment()) setActive(null)
                }}
              >
                {inner}
              </div>
            )}
          </ChartTooltip>
        )
      })}
    </div>
  )

  if (!overflowEntries.length) return barElement

  return (
    <div className={cn('space-y-2.5', className)}>
      {barElement}
      <ul
        data-slot="chart-overflow-legend"
        aria-label={`${label} legend`}
        className="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-xs text-muted-foreground"
        onPointerLeave={(event) => {
          if (event.pointerType === 'mouse') setActive(null)
        }}
      >
        {overflowEntries.map(({ key, segmentId, item }) => {
          const isDimmed = activeId !== null && activeId !== segmentId
          const pct = percentage(item.value, layout.total)
          const formatted = item.formattedValue ?? formatValue(item.value)
          const tooltip = (
            <TooltipMetric
              color={item.color}
              label={item.label}
              value={formatted}
              share={pct}
              detail={item.detail}
            />
          )
          const isInteractive = Boolean(item.to || item.onClick)
          const triggerLabel = `${item.label}: ${formatted} (${pct})`
          const contentNode = (
            <>
              <LegendDot color={item.color} size="xs" />
              <span className="truncate">{item.label}</span>
            </>
          )
          return (
            <li
              key={key}
              className={cn('min-w-0 transition-opacity duration-200', isDimmed && 'opacity-35')}
              onPointerEnter={(event) => {
                if (event.pointerType === 'mouse') setActive(segmentId)
              }}
            >
              <ChartTooltip
                side="bottom"
                content={tooltip}
                interactive={isInteractive}
                onTouchOpenChange={(isOpen) => setActive(isOpen ? segmentId : null)}
              >
                {item.to ? (
                  <Link
                    data-slot="chart-legend-item"
                    className="inline-flex max-w-full min-w-0 items-center gap-1.5 text-muted-foreground underline-offset-4 transition-colors hover:text-primary hover:underline"
                    to={item.to}
                  >
                    {contentNode}
                  </Link>
                ) : item.onClick ? (
                  <button
                    type="button"
                    data-slot="chart-legend-item"
                    aria-label={triggerLabel}
                    className="inline-flex max-w-full min-w-0 cursor-pointer items-center gap-1.5 border-0 bg-transparent p-0 text-left text-muted-foreground transition-colors hover:text-foreground"
                    onClick={item.onClick}
                  >
                    {contentNode}
                  </button>
                ) : (
                  <span
                    tabIndex={0}
                    role="img"
                    data-slot="chart-legend-item"
                    aria-label={triggerLabel}
                    className="inline-flex max-w-full min-w-0 cursor-default items-center gap-1.5 rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  >
                    {contentNode}
                  </span>
                )}
              </ChartTooltip>
            </li>
          )
        })}
      </ul>
    </div>
  )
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
        'block w-full overflow-hidden rounded-full transition-opacity duration-200',
        BAR_HEIGHT_CLASS,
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
  tooltipSide = 'bottom',
  formatValue = number,
  detail,
  className,
}: {
  value: number
  total: number
  label: string
  color?: string
  tooltipSide?: 'top' | 'bottom'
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
      side={tooltipSide}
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
          BAR_HEIGHT_CLASS,
          className,
        )}
        style={{ backgroundColor: chartColors.track }}
      >
        {widthPercent > 0 && (
          <div
            className="h-full min-w-[3px] rounded-full transition-[width] duration-300"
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
      onPointerLeave={(event) => {
        if (event.pointerType === 'mouse') setHoveredId(null)
      }}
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
          'relative flex-1 rounded-full border-0 p-0 outline-none transition-[opacity,filter,transform] duration-200 before:absolute before:-inset-y-2 before:inset-x-0 before:content-[""] focus-visible:ring-2 focus-visible:ring-ring',
          BAR_HEIGHT_CLASS,
          clickable ? 'cursor-pointer' : 'cursor-default',
          isDimmed && 'opacity-35',
          hoveredId === item.id && 'brightness-115',
          !item.active && 'ring-1 ring-inset ring-white/[0.06]',
        )
        return (
          <ChartTooltip
            key={item.id}
            content={tooltip}
            side="bottom"
            interactive={clickable}
            onTouchOpenChange={(isOpen) => setHoveredId(isOpen ? item.id : null)}
          >
            {clickable ? (
              <button
                type="button"
                data-slot="status-pill"
                aria-label={`${item.label}: ${item.status}`}
                className={sharedClass}
                style={{ backgroundColor: color }}
                onClick={item.onClick}
                onPointerEnter={(event) => {
                  if (event.pointerType === 'mouse') setHoveredId(item.id)
                }}
                onFocus={() => {
                  if (!isCoarseTouchEnvironment()) setHoveredId(item.id)
                }}
                onBlur={() => {
                  if (!isCoarseTouchEnvironment()) setHoveredId(null)
                }}
              />
            ) : (
              <div
                role="img"
                tabIndex={0}
                data-slot="status-pill"
                aria-label={`${item.label}: ${item.status}`}
                className={sharedClass}
                style={{ backgroundColor: color }}
                onPointerEnter={(event) => {
                  if (event.pointerType === 'mouse') setHoveredId(item.id)
                }}
                onFocus={() => {
                  if (!isCoarseTouchEnvironment()) setHoveredId(item.id)
                }}
                onBlur={() => {
                  if (!isCoarseTouchEnvironment()) setHoveredId(null)
                }}
              />
            )}
          </ChartTooltip>
        )
      })}
    </div>
  )
}
