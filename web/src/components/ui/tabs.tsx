import * as React from 'react'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '@/lib/utils'
import {
  TAB_BAR_DRAG_THRESHOLD,
  canScrollElementInDirection,
  pickAdjacentTabIndex,
  resolveSwipeDirection,
} from '@/lib/tab-swipe'
import { Tabs as TabsPrimitive } from 'radix-ui'

type TabsContextValue = {
  orientation: 'horizontal' | 'vertical'
  rootRef: React.RefObject<HTMLDivElement | null>
  activateTab: (value: string) => void
}

const TabsContext = React.createContext<TabsContextValue>({
  orientation: 'horizontal',
  rootRef: { current: null },
  activateTab: () => {},
})

const handledSwipeEvents = new WeakSet<Event>()

const swipeIgnoredSelector =
  'input, textarea, select, [contenteditable="true"], [contenteditable=""], .cm-editor, [role="slider"], [data-slot="tabs-scroll"], [data-no-tab-swipe]'

function hasScrollableAncestorInDirection(
  start: EventTarget | null,
  boundary: HTMLElement,
  swipeDeltaX: number,
): boolean {
  let node = start instanceof HTMLElement ? start : null
  while (node && node !== boundary) {
    const overflowX = getComputedStyle(node).overflowX
    if (canScrollElementInDirection(node, overflowX, swipeDeltaX)) return true
    node = node.parentElement
  }
  return false
}

function Tabs({
  className,
  orientation = 'horizontal',
  value,
  defaultValue,
  onValueChange,
  ref,
  ...props
}: React.ComponentProps<typeof TabsPrimitive.Root>) {
  const rootRef = React.useRef<HTMLDivElement | null>(null)
  const isControlled = value !== undefined
  const [uncontrolledValue, setUncontrolledValue] = React.useState(defaultValue)
  const handleValueChange = React.useCallback(
    (next: string) => {
      if (!isControlled) setUncontrolledValue(next)
      onValueChange?.(next)
    },
    [isControlled, onValueChange],
  )
  const setRef = React.useCallback(
    (element: HTMLDivElement | null) => {
      rootRef.current = element
      if (typeof ref === 'function') return ref(element)
      if (ref) ref.current = element
    },
    [ref],
  )
  const contextValue = React.useMemo<TabsContextValue>(
    () => ({ orientation, rootRef, activateTab: handleValueChange }),
    [orientation, handleValueChange],
  )
  return (
    <TabsContext.Provider value={contextValue}>
      <TabsPrimitive.Root
        ref={setRef}
        data-slot="tabs"
        data-orientation={orientation}
        orientation={orientation}
        value={isControlled ? value : uncontrolledValue}
        defaultValue={defaultValue}
        onValueChange={handleValueChange}
        className={cn('group/tabs flex gap-2 data-[orientation=horizontal]:flex-col', className)}
        {...props}
      />
    </TabsContext.Provider>
  )
}

const tabsListVariants = cva(
  'group/tabs-list inline-flex h-(--control-height) min-w-full w-max items-center justify-start rounded-lg p-[3px] text-muted-foreground data-[orientation=vertical]:h-fit data-[orientation=vertical]:min-w-0 data-[orientation=vertical]:flex-col data-[variant=line]:rounded-none',
  {
    variants: {
      variant: {
        default:
          'bg-white/[0.045] ring-1 ring-inset ring-white/[0.09] shadow-[inset_0_1px_0_rgb(255_255_255/0.06)]',
        line: 'gap-1 bg-transparent',
      },
    },
    defaultVariants: {
      variant: 'default',
    },
  },
)

function TabsList({
  className,
  variant = 'default',
  containerClassName,
  ref,
  ...props
}: React.ComponentProps<typeof TabsPrimitive.List> &
  VariantProps<typeof tabsListVariants> & { containerClassName?: string }) {
  const { orientation } = React.useContext(TabsContext)
  const viewport = React.useRef<HTMLDivElement | null>(null)
  const list = React.useRef<HTMLDivElement | null>(null)
  const drag = React.useRef<{
    pointerId: number
    startX: number
    startScrollLeft: number
    dragged: boolean
  } | null>(null)
  const suppressClick = React.useRef(false)
  const cleanupDragListeners = React.useRef<(() => void) | null>(null)
  const [dragging, setDragging] = React.useState(false)
  const clearDrag = React.useCallback((pointerId?: number) => {
    const state = drag.current
    if (!state) return
    if (pointerId !== undefined && state.pointerId !== pointerId) return
    cleanupDragListeners.current?.()
    cleanupDragListeners.current = null
    if (state.dragged) {
      suppressClick.current = true
      setDragging(false)
      if (viewport.current?.hasPointerCapture(state.pointerId)) {
        viewport.current.releasePointerCapture(state.pointerId)
      }
      requestAnimationFrame(() => {
        suppressClick.current = false
      })
    }
    drag.current = null
  }, [])
  React.useEffect(() => () => clearDrag(), [clearDrag])
  const setRef = React.useCallback(
    (element: HTMLDivElement | null) => {
      list.current = element
      if (typeof ref === 'function') return ref(element)
      if (ref) ref.current = element
    },
    [ref],
  )
  React.useEffect(() => {
    const element = list.current
    if (!element) return
    const revealActiveTab = () => {
      if (element.dataset.orientation !== 'horizontal') return
      const active = element.querySelector<HTMLElement>('[role="tab"][data-state="active"]')
      if (!active) return
      const scroller = viewport.current ?? element
      const boundary = scroller.getBoundingClientRect()
      const tab = active.getBoundingClientRect()
      const left = tab.left - boundary.left - scroller.clientLeft
      const right = tab.right - boundary.left - scroller.clientLeft - scroller.clientWidth
      // Scroll only this bar: selecting a tab must not move the document.
      if (left < 0) scroller.scrollLeft += left
      else if (right > 0) scroller.scrollLeft += right
    }
    revealActiveTab()
    const selection = new MutationObserver(revealActiveTab)
    selection.observe(element, {
      childList: true,
      subtree: true,
      attributes: true,
      attributeFilter: ['data-state'],
    })
    const size = new ResizeObserver(revealActiveTab)
    size.observe(element)
    if (viewport.current) size.observe(viewport.current)
    for (const tab of element.querySelectorAll('[role="tab"]')) size.observe(tab)
    return () => {
      selection.disconnect()
      size.disconnect()
    }
  }, [orientation])
  const handlePointerDown = (event: React.PointerEvent<HTMLDivElement>) => {
    if (event.pointerType !== 'mouse' || event.button !== 0) return
    const scroller = viewport.current
    if (!scroller || scroller.scrollWidth <= scroller.clientWidth + 1) return
    clearDrag()
    const pointerId = event.pointerId
    drag.current = {
      pointerId,
      startX: event.clientX,
      startScrollLeft: scroller.scrollLeft,
      dragged: false,
    }
    const onWindowRelease = (windowEvent: PointerEvent) => clearDrag(windowEvent.pointerId)
    const onWindowBlur = () => clearDrag()
    window.addEventListener('pointerup', onWindowRelease)
    window.addEventListener('pointercancel', onWindowRelease)
    window.addEventListener('blur', onWindowBlur)
    cleanupDragListeners.current = () => {
      window.removeEventListener('pointerup', onWindowRelease)
      window.removeEventListener('pointercancel', onWindowRelease)
      window.removeEventListener('blur', onWindowBlur)
    }
  }
  const handlePointerMove = (event: React.PointerEvent<HTMLDivElement>) => {
    const state = drag.current
    const scroller = viewport.current
    if (!state || !scroller || state.pointerId !== event.pointerId) return
    if ((event.buttons & 1) === 0) {
      clearDrag(event.pointerId)
      return
    }
    const delta = event.clientX - state.startX
    if (!state.dragged && Math.abs(delta) >= TAB_BAR_DRAG_THRESHOLD) {
      state.dragged = true
      setDragging(true)
      try {
        scroller.setPointerCapture(event.pointerId)
      } catch {
        // Synthetic or already-released pointers cannot be captured.
      }
    }
    if (state.dragged) {
      scroller.scrollLeft = state.startScrollLeft - delta
    }
  }
  const finishDrag = (event: React.PointerEvent<HTMLDivElement>) => {
    clearDrag(event.pointerId)
  }
  const handleClickCapture = (event: React.MouseEvent<HTMLDivElement>) => {
    if (!suppressClick.current) return
    event.preventDefault()
    event.stopPropagation()
    suppressClick.current = false
  }
  const content = (
    <TabsPrimitive.List
      ref={setRef}
      data-slot="tabs-list"
      data-variant={variant}
      className={cn(tabsListVariants({ variant }), className)}
      {...props}
    />
  )
  if (orientation === 'vertical') return content
  return (
    <div
      ref={viewport}
      data-slot="tabs-scroll"
      data-dragging={dragging ? 'true' : undefined}
      onPointerDown={handlePointerDown}
      onPointerMove={handlePointerMove}
      onPointerUp={finishDrag}
      onPointerCancel={finishDrag}
      onClickCapture={handleClickCapture}
      className={cn(
        'min-w-0 max-w-full touch-pan-x overflow-x-auto overflow-y-hidden select-none data-[dragging=true]:cursor-grabbing',
        containerClassName,
      )}
    >
      {content}
    </div>
  )
}

const tabsTriggerClassName = cn(
  "relative inline-flex h-full min-h-[calc(var(--control-height)-6px)] shrink-0 flex-1 items-center justify-center gap-1.5 rounded-md border border-transparent px-2 py-1 text-sm font-medium whitespace-nowrap text-foreground/60 transition-[color,background-color,border-color,box-shadow,opacity] group-data-[orientation=vertical]/tabs:w-full group-data-[orientation=vertical]/tabs:justify-start hover:text-foreground focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-1 focus-visible:outline-ring disabled:pointer-events-none disabled:opacity-50 group-data-[variant=default]/tabs-list:data-[state=active]:shadow-sm group-data-[variant=line]/tabs-list:data-[state=active]:shadow-none dark:text-muted-foreground dark:hover:text-foreground [&_svg]:pointer-events-none [&_svg:not([class*='size-'])]:size-4",
  'group-data-[variant=line]/tabs-list:bg-transparent group-data-[variant=line]/tabs-list:data-[state=active]:bg-transparent dark:group-data-[variant=line]/tabs-list:data-[state=active]:border-transparent dark:group-data-[variant=line]/tabs-list:data-[state=active]:bg-transparent',
  'data-[state=active]:bg-background data-[state=active]:text-foreground dark:data-[state=active]:border-white/14 dark:data-[state=active]:bg-white/9 dark:data-[state=active]:text-foreground dark:data-[state=active]:shadow-[inset_0_1px_0_rgb(255_255_255/0.1)]',
  'after:absolute after:hidden after:bg-foreground after:opacity-0 after:transition-opacity group-data-[variant=line]/tabs-list:after:block group-data-[orientation=horizontal]/tabs:after:inset-x-0 group-data-[orientation=horizontal]/tabs:after:bottom-0 group-data-[orientation=horizontal]/tabs:after:h-0.5 group-data-[orientation=vertical]/tabs:after:inset-y-0 group-data-[orientation=vertical]/tabs:after:right-0 group-data-[orientation=vertical]/tabs:after:w-0.5 group-data-[variant=line]/tabs-list:data-[state=active]:after:opacity-100',
)

function TabsTrigger({ className, ...props }: React.ComponentProps<typeof TabsPrimitive.Trigger>) {
  return (
    <TabsPrimitive.Trigger
      data-slot="tabs-trigger"
      data-tab-value={props.value}
      className={cn(tabsTriggerClassName, className)}
      {...props}
    />
  )
}

function TabsContent({
  className,
  onTouchStart,
  onTouchMove,
  onTouchEnd,
  onTouchCancel,
  ...props
}: React.ComponentProps<typeof TabsPrimitive.Content>) {
  const { orientation, rootRef, activateTab } = React.useContext(TabsContext)
  const touch = React.useRef<{
    x: number
    y: number
    time: number
    target: EventTarget | null
    cancelled: boolean
  } | null>(null)

  const handleTouchStart = (event: React.TouchEvent<HTMLDivElement>) => {
    onTouchStart?.(event)
    if (orientation !== 'horizontal' || event.touches.length !== 1) {
      touch.current = null
      return
    }
    const target = event.target instanceof HTMLElement ? event.target : null
    if (target?.closest(swipeIgnoredSelector)) {
      touch.current = null
      return
    }
    const point = event.touches[0]
    touch.current = {
      x: point.clientX,
      y: point.clientY,
      time: Date.now(),
      target: event.target,
      cancelled: false,
    }
  }

  const handleTouchMove = (event: React.TouchEvent<HTMLDivElement>) => {
    onTouchMove?.(event)
    if (touch.current && event.touches.length > 1) {
      touch.current.cancelled = true
    }
  }

  const handleTouchCancel = (event: React.TouchEvent<HTMLDivElement>) => {
    onTouchCancel?.(event)
    touch.current = null
  }

  const handleTouchEnd = (event: React.TouchEvent<HTMLDivElement>) => {
    onTouchEnd?.(event)
    const start = touch.current
    touch.current = null
    if (
      orientation !== 'horizontal' ||
      !start ||
      start.cancelled ||
      event.changedTouches.length !== 1 ||
      handledSwipeEvents.has(event.nativeEvent)
    ) {
      return
    }
    const end = event.changedTouches[0]
    const dx = end.clientX - start.x
    const dy = end.clientY - start.y
    const direction = resolveSwipeDirection(dx, dy, Date.now() - start.time)
    if (direction === 0) return
    if (hasScrollableAncestorInDirection(start.target, event.currentTarget, dx)) return
    const root = rootRef.current
    if (!root) return
    const triggers = Array.from(root.querySelectorAll<HTMLButtonElement>('[role="tab"]')).filter(
      (trigger) => trigger.closest('[data-slot="tabs"]') === root,
    )
    if (triggers.length < 2) return
    const currentIndex = triggers.findIndex(
      (trigger) =>
        trigger.dataset.state === 'active' || trigger.getAttribute('aria-selected') === 'true',
    )
    const nextIndex = pickAdjacentTabIndex(
      currentIndex,
      direction,
      triggers.map(
        (trigger) => trigger.disabled || trigger.getAttribute('aria-disabled') === 'true',
      ),
    )
    if (nextIndex < 0) return
    const nextValue = triggers[nextIndex].dataset.tabValue
    if (!nextValue) return
    handledSwipeEvents.add(event.nativeEvent)
    activateTab(nextValue)
  }

  return (
    <TabsPrimitive.Content
      data-slot="tabs-content"
      onTouchStart={handleTouchStart}
      onTouchMove={handleTouchMove}
      onTouchEnd={handleTouchEnd}
      onTouchCancel={handleTouchCancel}
      className={cn('flex-1 outline-none', className)}
      {...props}
    />
  )
}

export { Tabs, TabsList, TabsTrigger, TabsContent, tabsListVariants, tabsTriggerClassName }
