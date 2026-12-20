import { CaretDownIcon } from '@phosphor-icons/react'
import { useEffect, useId, useRef, type MouseEvent, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { prefetchRoute } from '@/app/navigation/route-prefetch'
import {
  navigationGroups,
  type NavigationGroup,
  type NavigationItem,
} from '@/app/shell/navigation-config'

export const navigationStorageKey = 'aiosources.navigation.groups'
const navigationLinkClassName =
  'flex min-h-(--control-height) items-center gap-3 rounded-2xl px-3 py-2 text-sm text-muted-foreground transition-colors hover:bg-white/[0.06] hover:text-foreground aria-[current=page]:bg-primary/13 aria-[current=page]:font-medium aria-[current=page]:text-primary'

export function AppNavigation({
  groups = navigationGroups,
  activeItem,
  activeGroupId,
  openGroups,
  onToggle,
  onNavigate,
}: {
  groups?: NavigationGroup[]
  activeItem: NavigationItem | undefined
  activeGroupId: string | undefined
  openGroups: Record<string, boolean>
  onToggle: (groupId: string) => void
  onNavigate?: () => void
}) {
  const id = useId()
  const navRef = useRef<HTMLElement>(null)
  const activeGroupOpen = activeGroupId ? openGroups[activeGroupId] : true
  const activeItemPath = activeItem?.to
  useEffect(() => {
    navRef.current?.querySelector('[aria-current="page"]')?.scrollIntoView({ block: 'nearest' })
  }, [activeItemPath, activeGroupOpen])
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
        <item.icon size={19} aria-hidden="true" className="shrink-0" />
        {item.label}
      </Link>
    )
  }
  function navigationItem(item: NavigationItem): ReactNode {
    if (!item.children?.length) return <li key={item.to}>{navigationLink(item)}</li>
    const expanded = openGroups[item.to] ?? false
    return (
      <li key={item.to} className="space-y-1">
        <button
          type="button"
          aria-expanded={expanded}
          aria-controls={`${id}-${item.to}`}
          onClick={() => onToggle(item.to)}
          className={`${navigationLinkClassName} w-full text-left`}
        >
          <item.icon size={19} aria-hidden="true" className="shrink-0" />
          <span className="min-w-0 flex-1">{item.label}</span>
          <CaretDownIcon
            aria-hidden="true"
            className={`size-3.5 shrink-0 transition-transform motion-reduce:transition-none ${expanded ? '' : '-rotate-90'}`}
          />
        </button>
        <ul
          id={`${id}-${item.to}`}
          hidden={!expanded}
          className="ml-5 space-y-0.5 border-l border-white/[0.055] pl-2"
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
      className="min-h-0 flex-1 space-y-1 overflow-y-auto overscroll-contain px-3 py-3.5 [scrollbar-width:thin]"
    >
      {groups
        .filter((group) => group.items.length > 0)
        .map((group) =>
          group.standalone ? (
            navigationLink(group.items[0])
          ) : (
            <section
              key={group.id}
              className={`space-y-1 ${(openGroups[group.id] ?? group.defaultOpen) ? 'pb-2' : ''}`}
            >
              <h2>
                <button
                  type="button"
                  aria-expanded={openGroups[group.id] ?? group.defaultOpen}
                  aria-controls={`${id}-${group.id}`}
                  onClick={() => onToggle(group.id)}
                  className="flex min-h-(--control-height) w-full items-center gap-3 rounded-2xl px-3 py-2 text-left text-sm font-medium text-muted-foreground transition-colors hover:bg-white/[0.06] hover:text-foreground aria-expanded:text-foreground"
                >
                  <group.icon size={19} aria-hidden="true" className="shrink-0" />
                  <span className="min-w-0 flex-1">{group.label}</span>
                  <CaretDownIcon
                    aria-hidden="true"
                    className={`size-3.5 shrink-0 transition-transform motion-reduce:transition-none ${(openGroups[group.id] ?? group.defaultOpen) ? '' : '-rotate-90'}`}
                  />
                </button>
              </h2>
              <ul
                id={`${id}-${group.id}`}
                hidden={!(openGroups[group.id] ?? group.defaultOpen)}
                className="ml-5 space-y-0.5 border-l border-white/20 pl-2"
              >
                {group.items.map(navigationItem)}
              </ul>
            </section>
          ),
        )}
    </nav>
  )
}
