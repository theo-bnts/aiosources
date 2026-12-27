import { useLayoutEffect, useRef } from 'react'
import { glide } from '@/lib/glide'
import { cn } from '@/lib/utils'

/**
 * Highlights the active item of the navigation it sits in, and glides to the next one selected.
 * Comes first in a positioned parent, whose items are positioned too so they stay above it.
 */
export function ActiveIndicator({ active, className }: { active: string; className?: string }) {
  const indicator = useRef<HTMLSpanElement>(null)
  useLayoutEffect(() => {
    const element = indicator.current
    const list = element?.parentElement
    if (!element || !list) return
    let item: HTMLElement | null = null
    const read = (box: HTMLElement | null) => ({
      left: `${box?.offsetLeft ?? 0}px`,
      top: `${box?.offsetTop ?? 0}px`,
      width: `${box?.offsetWidth ?? 0}px`,
      height: `${box?.offsetHeight ?? 0}px`,
    })
    const place = () => Object.assign(element.style, read(item))
    const followSelection = () => {
      const next = list.querySelector<HTMLElement>(active)
      if (next === item) return
      const from = read(element)
      item = next
      place()
      // Nothing to glide from or to at first, without selection or in a closed section.
      if (from.width !== '0px' && next?.offsetWidth) glide(element, from)
    }
    followSelection()
    const size = new ResizeObserver(place)
    size.observe(list)
    for (const child of list.children) if (child !== element) size.observe(child)
    const selection = new MutationObserver(followSelection)
    selection.observe(list, {
      childList: true,
      subtree: true,
      attributes: true,
      attributeFilter: ['data-state', 'aria-current'],
    })
    return () => {
      selection.disconnect()
      size.disconnect()
    }
  }, [active])
  return (
    <span
      ref={indicator}
      aria-hidden="true"
      data-slot="active-indicator"
      className={cn('pointer-events-none absolute bg-primary/13', className)}
    />
  )
}
