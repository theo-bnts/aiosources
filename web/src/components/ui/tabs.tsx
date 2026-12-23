import * as React from 'react'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '@/lib/utils'
import {
  MOBILE_TAB_SWIPE_QUERY,
  canScrollElementInDirection,
  pickAdjacentTabIndex,
  resolveSwipeDirection,
} from '@/lib/tab-swipe'
import { useMediaQuery } from '@/lib/use-media-query'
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
  'group/tabs-list inline-flex h-(--control-height) min-w-full w-max items-center justify-start rounded-2xl p-[3px] text-muted-foreground data-[orientation=vertical]:h-fit data-[orientation=vertical]:min-w-0 data-[orientation=vertical]:flex-col data-[variant=line]:rounded-none',
  {
    variants: {
      variant: {
        default: 'bg-black/26',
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
      markHiddenTabs()
    }
    // Fade the side where more tabs can be reached.
    const markHiddenTabs = () => {
      const scroller = viewport.current
      if (!scroller) return
      const { scrollLeft, clientWidth, scrollWidth } = scroller
      scroller.toggleAttribute('data-more-left', scrollLeft > 1)
      scroller.toggleAttribute('data-more-right', scrollLeft + clientWidth < scrollWidth - 1)
    }
    revealActiveTab()
    const scroller = viewport.current
    scroller?.addEventListener('scroll', markHiddenTabs, { passive: true })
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
      scroller?.removeEventListener('scroll', markHiddenTabs)
    }
  }, [orientation])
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
      className={cn(
        'data-more-left:mask-l-from-[calc(100%-2rem)] data-more-right:mask-r-from-[calc(100%-2rem)]',
        'min-w-0 max-w-full overflow-x-auto overflow-y-hidden select-none [@media(hover:none)_and_(pointer:coarse)]:touch-pan-x',
        containerClassName,
      )}
    >
      {content}
    </div>
  )
}

const tabsTriggerClassName = cn(
  "relative inline-flex h-full min-h-[calc(var(--control-height)-6px)] shrink-0 flex-1 items-center justify-center gap-1.5 rounded-[13px] border border-transparent px-3 py-1 text-sm font-medium whitespace-nowrap text-muted-foreground transition-[color,background-color,box-shadow,opacity] group-data-[orientation=vertical]/tabs:w-full group-data-[orientation=vertical]/tabs:justify-start hover:text-foreground focus-visible:ring-[2px] focus-visible:ring-ring/60 focus-visible:outline-none disabled:pointer-events-none disabled:opacity-50 group-data-[variant=line]/tabs-list:data-[state=active]:shadow-none [&_svg]:pointer-events-none [&_svg:not([class*='size-'])]:size-4",
  'group-data-[variant=line]/tabs-list:bg-transparent group-data-[variant=line]/tabs-list:data-[state=active]:bg-transparent',
  'data-[state=active]:bg-white/11 data-[state=active]:text-foreground',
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
  const isMobileTouch = useMediaQuery(MOBILE_TAB_SWIPE_QUERY, false)
  const touchSwipeEnabled = orientation === 'horizontal' && isMobileTouch
  const touch = React.useRef<{
    x: number
    y: number
    time: number
    target: EventTarget | null
    cancelled: boolean
  } | null>(null)

  React.useEffect(() => {
    if (!touchSwipeEnabled) touch.current = null
  }, [touchSwipeEnabled])

  const handleTouchStart = (event: React.TouchEvent<HTMLDivElement>) => {
    onTouchStart?.(event)
    if (!touchSwipeEnabled || event.touches.length !== 1) {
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
      !touchSwipeEnabled ||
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
      onTouchStart={touchSwipeEnabled ? handleTouchStart : onTouchStart}
      onTouchMove={touchSwipeEnabled ? handleTouchMove : onTouchMove}
      onTouchEnd={touchSwipeEnabled ? handleTouchEnd : onTouchEnd}
      onTouchCancel={touchSwipeEnabled ? handleTouchCancel : onTouchCancel}
      className={cn('flex-1', className)}
      {...props}
    />
  )
}

export { Tabs, TabsList, TabsTrigger, TabsContent, tabsListVariants, tabsTriggerClassName }
