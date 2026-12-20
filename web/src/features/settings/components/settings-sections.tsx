import { useEffect, useRef, type ReactNode } from 'react'
import { useLocation } from 'react-router-dom'
import { revealSettingParents } from '@/app/navigation/settings-navigation'

// Independent forms and actions belong in sibling disclosures. This container
// only groups them; it never owns a Save button or unmounts a folded draft.
export function SettingsSections({ children }: { children: ReactNode }) {
  const { hash, key } = useLocation()
  const container = useRef<HTMLDivElement>(null)
  useEffect(() => {
    // Preserve direct section links such as #maintenance.
    // Settings-search links have their own field-level navigation.
    const anchor = /^#([a-z][a-z0-9-]*)$/.exec(hash)?.[1]
    const target = anchor ? document.getElementById(anchor) : null
    if (!target || !container.current?.contains(target)) return
    revealSettingParents(target)
    if (target instanceof HTMLDetailsElement && !target.open)
      target.querySelector<HTMLElement>(':scope > summary')?.click()
    const frame = requestAnimationFrame(() => {
      target.scrollIntoView({ block: 'start' })
      target.querySelector<HTMLElement>(':scope > summary')?.focus({ preventScroll: true })
    })
    return () => cancelAnimationFrame(frame)
  }, [hash, key])
  return (
    <div ref={container} className="space-y-6">
      {children}
    </div>
  )
}
