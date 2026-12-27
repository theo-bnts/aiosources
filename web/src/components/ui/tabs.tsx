import * as React from 'react'
import { cn } from '@/lib/utils'
import { glide } from '@/lib/glide'
import { ActiveIndicator } from '@/components/ui/active-indicator'
import {
  MOBILE_TAB_SWIPE_QUERY,
  canScrollElementInDirection,
  pickAdjacentTabIndex,
  resolveSwipeDirection,
} from '@/lib/tab-swipe'
import { useMediaQuery } from '@/lib/use-media-query'
import { Tabs as TabsPrimitive } from 'radix-ui'

type TabsContextValue = {
  rootRef: React.RefObject<HTMLDivElement | null>
  activateTab: (value: string) => void
}

const TabsContext = React.createContext<TabsContextValue>({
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
    () => ({ rootRef, activateTab: handleValueChange }),
    [handleValueChange],
  )
  return (
    <TabsContext.Provider value={contextValue}>
      <TabsPrimitive.Root
        ref={setRef}
        data-slot="tabs"
        value={isControlled ? value : uncontrolledValue}
        defaultValue={defaultValue}
        onValueChange={handleValueChange}
        className={cn('flex flex-col gap-2', className)}
        {...props}
      />
    </TabsContext.Provider>
  )
}

const tabsListClassName =
  'relative inline-flex h-(--control-height) min-w-full w-max items-center justify-start rounded-2xl bg-black/26 p-[3px]'

function TabsIndicator() {
  return (
    <ActiveIndicator
      active='[data-slot="tabs-trigger"][data-state="active"]'
      className="rounded-[13px] [:has(>[data-state=active]:disabled)>&]:opacity-50"
    />
  )
}

function TabsList({
  className,
  containerClassName,
  children,
  ref,
  ...props
}: React.ComponentProps<typeof TabsPrimitive.List> & { containerClassName?: string }) {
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
    const scroller = viewport.current
    if (!element || !scroller) return
    const revealActiveTab = () => {
      const active = element.querySelector<HTMLElement>('[role="tab"][data-state="active"]')
      if (!active) return
      const left = active.offsetLeft - scroller.scrollLeft
      const right = left + active.offsetWidth - scroller.clientWidth
      // Scroll only this bar: selecting a tab must not move the document.
      if (left < 0) scroller.scrollLeft += left
      // A tab wider than the bar keeps its start visible.
      else if (right > 0) scroller.scrollLeft += Math.min(left, right)
      markHiddenTabs()
    }
    // Fade the side where more tabs can be reached.
    const markHiddenTabs = () => {
      const { scrollLeft, clientWidth } = scroller
      scroller.toggleAttribute('data-more-left', scrollLeft > 1)
      scroller.toggleAttribute(
        'data-more-right',
        scrollLeft + clientWidth < element.offsetWidth - 1,
      )
    }
    const followSelection = () => {
      const seen = element.getBoundingClientRect().left
      revealActiveTab()
      const moved = seen - scroller.getBoundingClientRect().left + scroller.scrollLeft
      if (Math.abs(moved) >= 1) glide(element, { translate: `${moved}px` })
    }
    revealActiveTab()
    scroller.addEventListener('scroll', markHiddenTabs, { passive: true })
    const selection = new MutationObserver(followSelection)
    selection.observe(element, {
      childList: true,
      subtree: true,
      attributes: true,
      attributeFilter: ['data-state'],
    })
    const size = new ResizeObserver(revealActiveTab)
    size.observe(element)
    size.observe(scroller)
    for (const tab of element.querySelectorAll('[role="tab"]')) size.observe(tab)
    return () => {
      selection.disconnect()
      size.disconnect()
      scroller.removeEventListener('scroll', markHiddenTabs)
    }
  }, [])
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
      <TabsPrimitive.List
        ref={setRef}
        data-slot="tabs-list"
        className={cn(tabsListClassName, className)}
        {...props}
      >
        <TabsIndicator />
        {children}
      </TabsPrimitive.List>
    </div>
  )
}

const tabsTriggerClassName =
  "relative inline-flex h-full min-h-[calc(var(--control-height)-6px)] shrink-0 flex-1 items-center justify-center gap-1.5 rounded-[13px] border border-transparent px-3 py-1 text-sm whitespace-nowrap transition-[color,background-color,box-shadow,opacity] not-data-[state=active]:hover:bg-white/[0.06] focus-visible:ring-[2px] focus-visible:ring-ring/60 focus-visible:outline-none disabled:pointer-events-none disabled:opacity-50 data-[state=active]:text-primary sm:gap-3 [&_svg]:pointer-events-none [&_svg]:text-muted-foreground/85 [&_svg]:transition-colors hover:[&_svg]:text-foreground data-[state=active]:[&_svg]:text-primary [&_svg:not([class*='size-'])]:size-4 sm:[&_svg:not([class*='size-'])]:size-[19px]"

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

/** Buttons beside a tab bar, which makes room for them gradually. */
function TabsActions({ className, ...props }: React.ComponentProps<'div'>) {
  const room = React.useRef<HTMLDivElement>(null)
  React.useLayoutEffect(() => {
    const element = room.current
    if (!element?.firstElementChild) return
    const size = new ResizeObserver(([content]) => {
      const from = { width: `${element.getBoundingClientRect().width}px` }
      element.style.width = `${content.borderBoxSize[0].inlineSize}px`
      glide(element, from)
    })
    size.observe(element.firstElementChild, { box: 'border-box' })
    return () => size.disconnect()
  }, [])
  return (
    // The extra pixels on the right keep the focus ring of the last button visible.
    <div ref={room} className="-mr-1 shrink-0 overflow-x-clip">
      <div
        className={cn('toolbar w-max pr-1 not-empty:pl-3 *:animate-appear', className)}
        {...props}
      />
    </div>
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
  const { rootRef, activateTab } = React.useContext(TabsContext)
  const touchSwipeEnabled = useMediaQuery(MOBILE_TAB_SWIPE_QUERY, false)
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

export {
  Tabs,
  TabsList,
  TabsTrigger,
  TabsIndicator,
  TabsActions,
  TabsContent,
  tabsListClassName,
  tabsTriggerClassName,
}
