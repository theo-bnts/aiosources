import { CaretDownIcon } from '@phosphor-icons/react'
import { useEffect, useId, useRef, type MouseEvent, type ReactNode } from 'react'
import { Link } from 'react-router'
import { prefetchRoute } from '@/app/navigation/route-prefetch'
import { ActiveIndicator } from '@/components/ui/active-indicator'
import {
  navigationGroups,
  type NavigationGroup,
  type NavigationItem,
} from '@/app/shell/navigation-config'

export const navigationStorageKey = 'aiosources.navigation.groups'
const navigationLinkClassName =
  'group relative flex min-h-(--control-height) items-center gap-3 rounded-2xl px-3 py-2 text-sm transition-colors not-aria-[current=page]:hover:bg-white/[0.06] aria-[current=page]:font-medium aria-[current=page]:text-primary'
const navigationIconClassName =
  'shrink-0 text-muted-foreground/85 group-hover:text-foreground group-aria-[current=page]:text-primary'

export function AppNavigation({
  groups = navigationGroups,
  activeItem,
  activeSectionKey,
  openSections,
  onToggle,
  onNavigate,
}: {
  groups?: NavigationGroup[]
  activeItem: NavigationItem | undefined
  activeSectionKey: string
  openSections: Record<string, boolean>
  onToggle: (section: string) => void
  onNavigate?: () => void
}) {
  const id = useId()
  const navRef = useRef<HTMLElement>(null)
  const activeSectionOpen = activeSectionKey.split('|').every((key) => openSections[key])
  const activeItemPath = activeItem?.to
  useEffect(() => {
    navRef.current?.querySelector('[aria-current="page"]')?.scrollIntoView({ block: 'nearest' })
  }, [activeItemPath, activeSectionOpen])
  const handleNavigate = (event: MouseEvent<HTMLAnchorElement>) => {
    if (
      !event.defaultPrevented &&
      event.button === 0 &&
      !event.metaKey &&
      !event.ctrlKey &&
      !event.shiftKey &&
      !event.altKey
    ) {
      onNavigate?.()
    }
  }
  function navigationLink(item: NavigationItem) {
    return (
      <Link
        key={item.to}
        to={item.to}
        aria-current={activeItem === item ? 'page' : undefined}
        className={navigationLinkClassName}
        onClick={handleNavigate}
        onMouseEnter={() => prefetchRoute(item.to)}
        onFocus={() => prefetchRoute(item.to)}
        onPointerDown={() => prefetchRoute(item.to)}
      >
        <item.icon
          size={19}
          aria-hidden="true"
          className={`${navigationIconClassName} transition-colors`}
        />
        {item.label}
      </Link>
    )
  }
  function navigationItem(item: NavigationItem): ReactNode {
    if (!item.children?.length) return <li key={item.to}>{navigationLink(item)}</li>
    const expanded = openSections[item.to] ?? false
    return (
      <li key={item.to} className="space-y-0.5">
        <button
          type="button"
          aria-expanded={expanded}
          aria-controls={`${id}-${item.to}`}
          onClick={() => onToggle(item.to)}
          className={`${navigationLinkClassName} w-full text-left`}
        >
          <item.icon
            size={19}
            aria-hidden="true"
            className={`${navigationIconClassName} transition-colors`}
          />
          <span className="min-w-0 flex-1">{item.label}</span>
          <CaretDownIcon
            aria-hidden="true"
            className={`${navigationIconClassName} size-3.5 transition-[color,rotate] motion-reduce:transition-none ${expanded ? '' : '-rotate-90'}`}
          />
        </button>
        <ul
          id={`${id}-${item.to}`}
          hidden={!expanded}
          className="ml-5 space-y-0.5 border-l border-white/20 pl-2"
        >
          {item.children.map(navigationItem)}
        </ul>
      </li>
    )
  }
  return (
    <nav
      ref={navRef}
      aria-label="Main navigation"
      className="relative min-h-0 flex-1 space-y-5 overflow-y-auto overscroll-contain px-3 py-3.5 [scrollbar-width:thin]"
    >
      <ActiveIndicator active='[aria-current="page"]' className="rounded-2xl" />
      {groups
        .filter((group) => group.items.length > 0)
        .map((group) => (
          <section key={group.id} className="space-y-1">
            <h2 className="group-title px-3">{group.label}</h2>
            <ul className="space-y-0.5">{group.items.map(navigationItem)}</ul>
          </section>
        ))}
    </nav>
  )
}
