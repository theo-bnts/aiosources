import {
  DatabaseIcon,
  ListIcon,
  ShieldCheckIcon,
  SignInIcon,
  SignOutIcon,
  XIcon,
} from '@phosphor-icons/react'
import { readNavigationPreferences } from '@/lib/navigation-preferences'
import {
  navigationGroups,
  navigationItems,
  navigationSections,
  publicNavigationGroups,
} from '@/components/navigation-config'
import { SettingsSearch, SettingsSearchTrigger } from '@/components/settings-search'
import { SettingsDestination } from '@/components/settings-destination'
import {
  InterfacePreferences,
  InterfacePreferencesTrigger,
} from '@/components/interface-preferences'
import { AboutDialog, AboutDialogTrigger } from '@/components/about-dialog'
import {
  Suspense,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
  type RefObject,
} from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { Link, Outlet, useLocation, Navigate } from 'react-router-dom'
import { UnsavedChangesScope, useDiscardChanges } from '@/lib/unsaved-changes'
import { isPageTabNavigation } from '@/lib/page-tabs'
import { schedulePrimaryRoutePrefetch } from '@/lib/route-prefetch'
import { usePublicCredential } from '@/lib/public-credentials'
import { routes, visitorRoutes, type VisitorPrefix } from '@/lib/routes'

import {
  api,
  ApiError,
  expireSession,
  queryClient,
  refreshLiveData,
  setCSRF,
  AUTO_REFRESH_INTERVAL,
  LIVE_REFRESH_INTERVAL,
} from '@/lib/api'
import { subscribeLiveEvents } from '@/lib/live-events'
import type { Session } from '@/lib/types'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import { ErrorNotice, Loading, PageHeadingLevel, PageHeaderVisibility } from '@/components/common'
import { Login } from '@/components/login'
import {
  hasVisitorDebridTab,
  hasVisitorPersonalAnnounces,
  hasVisitorPersonalDebrid,
  resolveVisitorSection,
} from '@/lib/public-types'
import { useSessionExpired } from '@/lib/session-events'
import { useVisitorConfig } from '@/components/public-connection-fields'
import { PublicEntry, TrustedEntry } from '@/lib/route-prefetch'

export async function fetchSession({ signal }: { signal?: AbortSignal } = {}) {
  const value = await api<Session>('/session', { signal })
  setCSRF(value.csrf_token)
  return value
}

export { RootBoundary } from '@/components/shell/root-boundary'
import { AppNavigation, navigationStorageKey } from '@/components/shell/app-navigation'

export function SessionGate({ children }: { children: ReactNode }) {
  const location = useLocation()
  const session = useQuery({
    queryKey: ['session'],
    queryFn: fetchSession,
    staleTime: 60_000,
    refetchInterval: AUTO_REFRESH_INTERVAL,
    retry: false,
  })
  useSessionExpired(() => {
    setCSRF()
    queryClient.setQueryData<Session>(['session'], { authenticated: false })
    queryClient.removeQueries({ predicate: (query) => query.queryKey[0] !== 'session' })
    queryClient.getMutationCache().clear()
    void queryClient.cancelQueries()
  })
  if (session.isPending)
    return (
      <div className="mx-auto max-w-lg px-6 py-24">
        <Loading label="Checking session" />
      </div>
    )
  if (!session.data)
    return (
      <div className="mx-auto max-w-lg space-y-6 px-6 py-24">
        <h1 className="page-title">Connect to the server</h1>
        <ErrorNotice error={session.error} retry={() => void session.refetch()} />
      </div>
    )
  const visitorFallback = (
    <div className="mx-auto max-w-lg px-6 py-24">
      <Loading label="Loading page" />
    </div>
  )
  const loginView = (
    <AppShell loginMode>
      <Login />
    </AppShell>
  )
  if (location.pathname === '/user-login') return <Navigate to={routes.login} replace />
  if (session.data.role === 'trusted' && location.pathname === routes.login) return loginView
  if (session.data.role === 'trusted' && location.pathname !== routes.login)
    return (
      <Suspense fallback={visitorFallback}>
        <TrustedEntry
          layout={(content) => (
            <AppShell publicMode trustedMode>
              {content}
            </AppShell>
          )}
        />
      </Suspense>
    )
  if (location.pathname === '/trusted' || location.pathname.startsWith('/trusted/')) {
    if (!session.data.authenticated) return loginView
    return <Navigate to={routes.administration.users} replace />
  }
  if (location.pathname === '/public' || location.pathname.startsWith('/public/'))
    return (
      <Suspense fallback={visitorFallback}>
        <PublicEntry
          layout={(content) => (
            <AppShell publicMode authenticated={session.data.authenticated}>
              {content}
            </AppShell>
          )}
          loginFallback={loginView}
        />
      </Suspense>
    )
  if (!session.data.authenticated)
    return location.pathname === routes.login ? (
      loginView
    ) : (
      <Suspense fallback={visitorFallback}>
        <PublicEntry
          layout={(content) => <AppShell publicMode>{content}</AppShell>}
          loginFallback={loginView}
        />
      </Suspense>
    )
  if (location.pathname === routes.login)
    return <Navigate to={routes.sources.indexers.torrents.statistics} replace />
  return (
    <>
      <ErrorNotice error={session.error} retry={() => void session.refetch()} />
      {children}
    </>
  )
}

function useLiveUpdates(enabled = true) {
  useEffect(() => {
    if (!enabled) return
    let timer: number | undefined
    let nextRefresh = 0
    let pendingWhileHidden = false
    let pendingFullRefresh = false
    const pendingKinds = new Set<string>()
    const recordKind = (kind?: string) => {
      if (!kind) {
        pendingFullRefresh = true
        pendingKinds.clear()
      } else if (!pendingFullRefresh) {
        pendingKinds.add(kind)
      }
    }
    const runRefresh = () => {
      timer = undefined
      if (typeof document !== 'undefined' && document.visibilityState === 'hidden') {
        pendingWhileHidden = true
        return
      }
      pendingWhileHidden = false
      const kinds = pendingFullRefresh ? undefined : [...pendingKinds]
      pendingFullRefresh = false
      pendingKinds.clear()
      nextRefresh = performance.now() + LIVE_REFRESH_INTERVAL()
      void refreshLiveData(kinds)
    }
    const queueRefresh = (kind?: string) => {
      recordKind(kind)
      if (typeof document !== 'undefined' && document.visibilityState === 'hidden') {
        pendingWhileHidden = true
        return
      }
      if (timer === undefined)
        timer = window.setTimeout(runRefresh, Math.max(500, nextRefresh - performance.now()))
    }
    const onVisibilityChange = () => {
      if (document.visibilityState === 'visible' && pendingWhileHidden) {
        if (timer === undefined)
          timer = window.setTimeout(runRefresh, Math.max(500, nextRefresh - performance.now()))
      }
    }
    document.addEventListener('visibilitychange', onVisibilityChange)
    const unsubscribe = subscribeLiveEvents({
      onUpdate: queueRefresh,
      onError: () => {
        if (typeof document !== 'undefined' && document.visibilityState === 'hidden') {
          pendingWhileHidden = true
          pendingFullRefresh = true
          return
        }
        void queryClient.invalidateQueries({ queryKey: ['session'] }, { cancelRefetch: false })
      },
    })
    return () => {
      document.removeEventListener('visibilitychange', onVisibilityChange)
      unsubscribe()
      clearTimeout(timer)
    }
  }, [enabled])
}

export function AppShell({
  publicMode = false,
  trustedMode = false,
  loginMode = false,
  authenticated = false,
  children,
}: {
  publicMode?: boolean
  trustedMode?: boolean
  loginMode?: boolean
  authenticated?: boolean
  children?: ReactNode
}) {
  const publicInfo = useVisitorConfig(trustedMode, publicMode && !loginMode)
  const visitorCredential = usePublicCredential(
    publicMode && !loginMode ? publicInfo.data?.credential_scope : undefined,
  )
  const groups = useMemo(() => {
    if (loginMode) return []
    const info = publicInfo.data
    const showDebrid = Boolean(info && hasVisitorDebridTab(info))
    const showPersonalDebrid = Boolean(info && hasVisitorPersonalDebrid(info))
    const baseGroups = publicMode
      ? publicNavigationGroups
          .map((group) => ({
            ...group,
            items: group.items
              .filter((item) =>
                item.to === routes.public.debrid
                  ? showDebrid
                  : item.to === routes.public.trending
                    ? info?.trending_enabled
                    : item.to === routes.public.search
                      ? info?.search_enabled
                      : item.to === routes.public.stremio
                        ? info?.stremio_enabled
                        : item.to === routes.public.torznab
                          ? info?.torznab_enabled
                          : item.to === routes.public.alerts
                            ? trustedMode && info?.alerts_enabled
                            : info?.catalog_enabled,
              )
              .map((item) => {
                let description =
                  item.to === routes.public.debrid && !showPersonalDebrid
                    ? 'Manage personal private source announce URLs.'
                    : item.description
                if (info?.use_instance_debrid) {
                  description = description.replace(
                    'your own debrid accounts',
                    'the instance’s debrid accounts',
                  )
                }
                if (info?.use_instance_announces) {
                  description = description.replace(
                    'your own optional announce URLs',
                    'the instance’s announce URLs',
                  )
                }
                return description === item.description ? item : { ...item, description }
              }),
          }))
          .filter((group) => group.items.length > 0)
      : navigationGroups
    return trustedMode
      ? baseGroups.map((group) => ({
          ...group,
          items: group.items.map((item) => ({
            ...item,
            to: item.to.replace(/^\/public(?=\/|$)/, '/trusted'),
            ...(item.match ? { match: item.match.replace(/^\/public(?=\/|$)/, '/trusted') } : {}),
          })),
        }))
      : baseGroups
  }, [loginMode, publicMode, trustedMode, publicInfo.data])
  const items = useMemo(() => groups.flatMap((group) => navigationItems(group.items)), [groups])
  const storageKey = publicMode ? 'aiosources.public.navigation.groups' : navigationStorageKey
  const discard = useDiscardChanges('all')
  useLiveUpdates(!publicMode && !loginMode)
  useEffect(() => {
    if (publicMode || trustedMode || loginMode) return
    return schedulePrimaryRoutePrefetch()
  }, [publicMode, trustedMode, loginMode])
  const location = useLocation()
  const visitorBrowseSection = (prefix: VisitorPrefix) => {
    const r = visitorRoutes(prefix)
    const info = publicInfo.data ?? {
      enabled: true,
      trending_enabled: false,
      search_enabled: false,
      alerts_enabled: false,
      stremio_enabled: false,
      torznab_enabled: false,
      catalog_enabled: false,
      providers: [],
    }
    const { section } = resolveVisitorSection(info, location.pathname, prefix)
    return section === 'debrid'
      ? r.debrid
      : section === 'trending'
        ? r.trending
        : section === 'search'
          ? r.search
          : section === 'torznab'
            ? r.torznab
            : section === 'catalog'
              ? r.sharedCatalogs
              : section === 'alerts'
                ? r.alerts
                : r.stremio
  }
  let navigationPath = publicMode
    ? visitorBrowseSection('/public')
    : location.pathname.startsWith('/metadata/history')
      ? routes.metadata.catalogs.videos.statistics
      : location.pathname
  if (trustedMode) navigationPath = visitorBrowseSection('/trusted')
  const activeItem = loginMode
    ? undefined
    : [...items]
        .sort((a, b) => (b.match ?? b.to).length - (a.match ?? a.to).length)
        .find((item) => {
          if (item.children?.length) return false
          const prefix = item.match ?? item.to
          return (
            navigationPath === prefix || (prefix !== '/' && navigationPath.startsWith(`${prefix}/`))
          )
        })
  const activeGroup = groups.find((group) => navigationItems(group.items).includes(activeItem!))
  const activeSections = navigationSections(groups).filter((item) =>
    navigationItems(item.children ?? []).includes(activeItem!),
  )
  const activeSectionKey = activeSections.map((item) => item.to).join('|')
  const activeGroupId = activeGroup?.id
  const [openGroups, setOpenGroups] = useState<Record<string, boolean>>(() => {
    let stored: unknown
    try {
      stored = readNavigationPreferences(localStorage, storageKey)
    } catch {
      // Browser preferences must not prevent access to the console.
    }
    // Seed from the static group catalog so cold public/trusted loads never overwrite
    // persisted group preferences with `{}` before visitor config finishes fetching.
    const defaultGroups = publicMode ? publicNavigationGroups : navigationGroups
    const persisted =
      stored !== null && typeof stored === 'object' ? (stored as Record<string, unknown>) : {}
    return Object.fromEntries([
      ...Object.entries(persisted).filter(
        (entry): entry is [string, boolean] => typeof entry[1] === 'boolean',
      ),
      ...defaultGroups.map((group) => {
        const preference = persisted[group.id]
        return [
          group.id,
          group.id === activeGroup?.id ||
            (typeof preference === 'boolean' ? preference : group.defaultOpen),
        ]
      }),
      ...navigationSections(defaultGroups).map((item) => {
        const preference = persisted[item.to]
        return [item.to, activeSections.includes(item) || preference === true]
      }),
    ])
  })
  const [mobileOpen, setMobileOpen] = useState(false)
  const [mobileRendered, setMobileRendered] = useState(false)
  const [searchOpen, setSearchOpen] = useState(false)
  const [prefsOpen, setPrefsOpen] = useState(false)
  const [aboutOpen, setAboutOpen] = useState(false)
  const searchTriggerRef = useRef<HTMLButtonElement>(null)
  const aboutTriggerRef = useRef<HTMLButtonElement>(null)
  const prefsTriggerRef = useRef<HTMLButtonElement>(null)
  const mobileNavTriggerRef = useRef<HTMLButtonElement>(null)
  const dialogReturnFocusRef = useRef<HTMLButtonElement | null>(null)
  const skipCloseFocusRef = useRef(false)
  const focusTriggerOnCloseRef = useRef(false)
  const wasMobileOpenRef = useRef(false)
  const mainRef = useRef<HTMLElement>(null)
  const shellRef = useRef<HTMLDivElement>(null)
  const headerRef = useRef<HTMLElement>(null)
  const openMobileNav = () => {
    focusMainOnClose.current = false
    skipCloseFocusRef.current = false
    focusTriggerOnCloseRef.current = false
    setMobileRendered(true)
    setMobileOpen(true)
  }
  useEffect(() => {
    const header = headerRef.current
    const trigger = mobileNavTriggerRef.current
    const shell = shellRef.current
    if (!header || !trigger || !shell) return
    const measure = () => {
      const visible = trigger.offsetHeight > 0
      const stickySlot = header.parentElement
      const top = visible && stickySlot ? parseFloat(getComputedStyle(stickySlot).top) || 0 : 0
      const value = visible ? `${trigger.offsetHeight + top}px` : '0px'
      shell.style.setProperty('--app-header-height', value)
      document.documentElement.style.setProperty('--app-header-height', value)
    }
    measure()
    const observer = new ResizeObserver(measure)
    observer.observe(trigger)
    return () => {
      observer.disconnect()
      document.documentElement.style.removeProperty('--app-header-height')
    }
  }, [])
  useEffect(() => {
    if (mobileOpen) {
      setMobileRendered(true)
      wasMobileOpenRef.current = true
      const previousOverflow = document.body.style.overflow
      document.body.style.overflow = 'hidden'
      const onKeyDown = (event: KeyboardEvent) => {
        if (event.key !== 'Escape') return
        if (searchOpen || prefsOpen || aboutOpen) return
        if (document.querySelector('[role="alertdialog"]')) return
        event.preventDefault()
        focusTriggerOnCloseRef.current = true
        setMobileOpen(false)
      }
      document.addEventListener('keydown', onKeyDown)
      return () => {
        document.body.style.overflow = previousOverflow
        document.removeEventListener('keydown', onKeyDown)
      }
    }
    if (wasMobileOpenRef.current) {
      wasMobileOpenRef.current = false
      if (skipCloseFocusRef.current) {
        skipCloseFocusRef.current = false
      } else if (focusMainOnClose.current) {
        focusMainOnClose.current = false
        mainRef.current?.focus({ preventScroll: true })
      } else if (focusTriggerOnCloseRef.current) {
        focusTriggerOnCloseRef.current = false
        mobileNavTriggerRef.current?.focus({ preventScroll: true })
      }
    }
    if (!mobileRendered) return
    const timer = window.setTimeout(() => setMobileRendered(false), 300)
    return () => clearTimeout(timer)
  }, [mobileOpen, mobileRendered, searchOpen, prefsOpen, aboutOpen])
  useEffect(() => {
    const root = document.documentElement
    let lastY = Math.max(0, window.scrollY)
    let deltaAccum = 0
    let collapsed = false

    const setCollapsed = (next: boolean) => {
      if (collapsed === next) return
      collapsed = next
      if (next) root.dataset.headerCollapsed = 'true'
      else delete root.dataset.headerCollapsed
    }

    const headerLockedOpen = () => {
      if (mobileOpen) return true
      if (document.querySelector('[role="dialog"], [role="alertdialog"]')) return true
      const active = document.activeElement
      return Boolean(
        active instanceof Element &&
        active.matches(':focus-visible') &&
        active.closest('[data-app-header], [data-header-actions]'),
      )
    }

    const onScroll = () => {
      const y = Math.max(0, window.scrollY)
      const delta = y - lastY
      lastY = y

      if (y <= 16 || headerLockedOpen()) {
        deltaAccum = 0
        setCollapsed(false)
        return
      }

      const maxScroll = document.documentElement.scrollHeight - window.innerHeight
      if (delta > 0 && y < maxScroll - 2) {
        deltaAccum = deltaAccum < 0 ? delta : deltaAccum + delta
        const headerHeight = mobileNavTriggerRef.current?.offsetHeight ?? 64
        if (y > Math.max(56, headerHeight) && deltaAccum > 24) {
          setCollapsed(true)
        }
      } else if (delta < 0) {
        deltaAccum = deltaAccum > 0 ? delta : deltaAccum + delta
        if (deltaAccum < -10) {
          setCollapsed(false)
        }
      }
    }

    const onFocusIn = (event: FocusEvent) => {
      if (
        event.target instanceof Element &&
        event.target.matches(':focus-visible') &&
        event.target.closest('[data-app-header], [data-header-actions]')
      ) {
        deltaAccum = 0
        setCollapsed(false)
      }
    }

    if (mobileOpen) setCollapsed(false)
    window.addEventListener('scroll', onScroll, { passive: true })
    document.addEventListener('focusin', onFocusIn)
    return () => {
      window.removeEventListener('scroll', onScroll)
      document.removeEventListener('focusin', onFocusIn)
      delete root.dataset.headerCollapsed
    }
  }, [mobileOpen, location.pathname])
  const previousPath = useRef(location.pathname)
  const focusMainOnClose = useRef(false)
  useLayoutEffect(() => {
    if (previousPath.current !== location.pathname) {
      if (!isPageTabNavigation(location.state)) {
        focusMainOnClose.current = true
        mainRef.current?.focus({ preventScroll: true })
        window.scrollTo({ top: 0 })
      }
      previousPath.current = location.pathname
    }
  }, [location.pathname, location.state])
  useEffect(() => {
    setMobileOpen(false)
    const activeKeys = [activeGroupId, ...activeSectionKey.split('|')].filter(Boolean) as string[]
    setOpenGroups((current) =>
      activeKeys.every((key) => current[key])
        ? current
        : {
            ...current,
            ...Object.fromEntries(activeKeys.map((key) => [key, true])),
          },
    )
  }, [location.pathname, activeGroupId, activeSectionKey])
  useEffect(() => {
    if (loginMode) return
    try {
      localStorage.setItem(storageKey, JSON.stringify(openGroups))
    } catch {
      // Keep the current session usable when browser storage is unavailable.
    }
  }, [loginMode, openGroups, storageKey])
  useEffect(() => {
    const desktop = window.matchMedia('(min-width: 64rem)')
    const closeOnDesktop = (event: MediaQueryListEvent) => {
      if (event.matches) {
        focusMainOnClose.current = true
        setMobileOpen(false)
      }
    }
    desktop.addEventListener('change', closeOnDesktop)
    return () => desktop.removeEventListener('change', closeOnDesktop)
  }, [])
  const logout = useMutation({
    mutationFn: () => api<void>(trustedMode ? '/trusted/logout' : '/logout', { method: 'POST' }),
    onSuccess: expireSession,
    onError: (error) => {
      if (error instanceof ApiError && error.status === 401) {
        expireSession()
      }
    },
  })
  const navigationProps = {
    groups,
    activeItem,
    activeGroupId,
    openGroups,
    onToggle: (groupId: string) =>
      setOpenGroups((current) => ({
        ...current,
        [groupId]: !(
          current[groupId] ??
          groups.find((group) => group.id === groupId)?.defaultOpen ??
          false
        ),
      })),
  }
  const branding = (
    <>
      <DatabaseIcon
        size={24}
        aria-hidden="true"
        className="shrink-0 text-primary drop-shadow-[0_0_12px_rgb(var(--accent-glow)/0.3)]"
      />
      <span className="text-2xl leading-none font-semibold tracking-tight">AIOSources</span>
    </>
  )
  const openFromNavigation = (
    openDialog: () => void,
    desktopTrigger: RefObject<HTMLButtonElement | null>,
    fromDrawer: boolean,
  ) => {
    dialogReturnFocusRef.current = fromDrawer ? mobileNavTriggerRef.current : desktopTrigger.current
    if (fromDrawer) {
      focusMainOnClose.current = false
      skipCloseFocusRef.current = true
      setMobileOpen(false)
    }
    openDialog()
  }
  const renderFooter = (fromDrawer: boolean) => (
    <div className="shrink-0 space-y-2 p-3">
      {!loginMode && !(publicMode && !trustedMode) && (
        <ErrorNotice error={logout.error} scope="action" />
      )}
      {!loginMode && (
        <SettingsSearchTrigger
          ref={fromDrawer ? undefined : searchTriggerRef}
          onClick={() =>
            openFromNavigation(() => setSearchOpen(true), searchTriggerRef, fromDrawer)
          }
        />
      )}
      <div className="grid grid-cols-3 gap-2">
        <AboutDialogTrigger
          ref={fromDrawer ? undefined : aboutTriggerRef}
          active={aboutOpen}
          className="w-full"
          onClick={() => openFromNavigation(() => setAboutOpen(true), aboutTriggerRef, fromDrawer)}
        />
        <InterfacePreferencesTrigger
          ref={fromDrawer ? undefined : prefsTriggerRef}
          active={prefsOpen}
          className="w-full"
          onClick={() => openFromNavigation(() => setPrefsOpen(true), prefsTriggerRef, fromDrawer)}
        />
        {loginMode ? (
          <Button
            type="button"
            variant="outline"
            size="icon"
            aria-current="page"
            data-active="true"
            className="w-full rounded-2xl bg-primary/13 text-primary hover:bg-primary/20 hover:text-primary"
            aria-label="Login"
            title="Login"
            onClick={() => {
              if (fromDrawer) setMobileOpen(false)
            }}
          >
            <SignInIcon aria-hidden="true" />
          </Button>
        ) : publicMode && !trustedMode ? (
          <Button
            variant="outline"
            size="icon"
            className="w-full rounded-2xl bg-black/25 hover:bg-white/10"
            aria-label={authenticated ? 'Administration' : 'Login'}
            title={authenticated ? 'Administration' : 'Login'}
            asChild
          >
            <Link to={authenticated ? routes.sources.indexers.torrents.statistics : routes.login}>
              {authenticated ? (
                <ShieldCheckIcon aria-hidden="true" />
              ) : (
                <SignInIcon aria-hidden="true" />
              )}
            </Link>
          </Button>
        ) : (
          <Button
            variant="warning"
            size="icon"
            className="w-full"
            disabled={logout.isPending}
            aria-label={logout.isPending ? 'Signing out…' : 'Sign out'}
            title={logout.isPending ? 'Signing out…' : 'Sign out'}
            onClick={() => discard(() => logout.mutate())}
          >
            <SignOutIcon aria-hidden="true" />
          </Button>
        )}
      </div>
    </div>
  )
  const isPageRoot = location.pathname !== activeItem?.to
  const pageTitle = activeItem?.label
    ? `${activeItem.label} · AIOSources`
    : loginMode
      ? 'Sign in · AIOSources'
      : 'AIOSources'
  useEffect(() => {
    document.title = pageTitle
  }, [pageTitle])
  const headerVisibility = useMemo(
    () => ({ title: isPageRoot, description: isPageRoot }),
    [isPageRoot],
  )
  return (
    <div ref={shellRef} data-app-shell className="min-h-dvh">
      <a
        href="#main-content"
        inert={mobileOpen}
        className="fixed left-[calc(1rem+var(--safe-left))] top-[calc(0.75rem+var(--safe-top))] z-100 -translate-y-40 rounded-2xl bg-primary px-4 py-2 text-primary-foreground focus:translate-y-0"
      >
        Skip to content
      </a>
      <aside className="glass-chrome fixed top-[calc(0.75rem+var(--safe-top))] bottom-[calc(0.75rem+var(--safe-bottom))] left-[calc(0.75rem+var(--safe-left))] z-30 hidden w-60 flex-col overflow-clip rounded-2xl backdrop-blur-md lg:flex">
        <div className="flex h-16 shrink-0 items-center gap-3 px-5">{branding}</div>
        <AppNavigation {...navigationProps} />
        {renderFooter(false)}
      </aside>
      <div
        aria-hidden="true"
        data-mobile-nav-backdrop
        data-state={mobileOpen ? 'open' : 'closed'}
        onClick={() => setMobileOpen(false)}
        className={cn(
          'fixed inset-0 z-(--layer-overlay) bg-black/55 backdrop-blur-[2px] transition-opacity duration-200 lg:hidden',
          mobileOpen ? 'pointer-events-auto opacity-100' : 'pointer-events-none opacity-0',
        )}
      />
      <div className="pt-[calc(0.75rem+var(--safe-top))] pb-(--safe-bottom) pl-(--safe-left) pr-(--safe-right) lg:pt-(--safe-top) lg:pl-[calc(15rem+var(--shell-gap)+var(--safe-left))]">
        <div
          className={cn(
            'pointer-events-none sticky top-[calc(0.75rem+var(--safe-top))] ml-4 h-16 w-72 max-w-[calc(100%-2rem)] sm:ml-6 md:ml-8 lg:hidden',
            mobileRendered ? 'z-(--layer-dialog)' : 'z-(--layer-header)',
          )}
        >
          <header
            ref={headerRef}
            data-app-header
            data-open={mobileOpen ? 'true' : undefined}
            id={mobileOpen ? 'mobile-navigation' : undefined}
            role={mobileOpen ? 'dialog' : undefined}
            aria-modal={mobileOpen ? true : undefined}
            aria-label={mobileOpen ? 'Main navigation' : undefined}
            onTransitionEnd={(event) => {
              if (
                event.target === headerRef.current &&
                event.propertyName === 'height' &&
                !mobileOpen
              )
                setMobileRendered(false)
            }}
            className={cn(
              'glass-chrome pointer-events-auto absolute top-0 left-0 flex w-full flex-col overflow-clip rounded-2xl backdrop-blur-xl',
              mobileOpen ? 'h-[calc(100dvh-1.5rem-var(--safe-top)-var(--safe-bottom))]' : 'h-16',
            )}
          >
            <button
              ref={mobileNavTriggerRef}
              type="button"
              aria-label={mobileOpen ? 'Close navigation' : 'Open navigation'}
              aria-expanded={mobileOpen}
              aria-controls="mobile-navigation-panel"
              onClick={() => {
                if (mobileOpen) setMobileOpen(false)
                else openMobileNav()
              }}
              className={cn(
                'flex h-16 w-full shrink-0 items-center justify-between gap-3 pr-5 pl-3 text-left transition-colors hover:bg-white/[0.04] focus-visible:outline-none focus-visible:ring-[2px] focus-visible:ring-inset focus-visible:ring-ring/60',
                mobileOpen ? 'rounded-t-2xl' : 'rounded-2xl',
              )}
            >
              <span
                aria-hidden="true"
                className="relative flex size-11 shrink-0 items-center justify-center rounded-2xl text-foreground"
              >
                <ListIcon
                  size={20}
                  className={cn(
                    'absolute transition-[transform,opacity] duration-200 ease-out',
                    mobileOpen ? 'scale-75 rotate-90 opacity-0' : 'scale-100 rotate-0 opacity-100',
                  )}
                />
                <XIcon
                  size={20}
                  className={cn(
                    'absolute transition-[transform,opacity] duration-200 ease-out',
                    mobileOpen ? 'scale-100 rotate-0 opacity-100' : 'scale-75 -rotate-90 opacity-0',
                  )}
                />
              </span>
              <span className="flex min-w-0 items-center gap-3">{branding}</span>
            </button>
            <div
              id="mobile-navigation-panel"
              aria-hidden={!mobileOpen}
              inert={!mobileOpen}
              className={cn(
                'flex h-[calc(100dvh-5.5rem-var(--safe-top)-var(--safe-bottom))] shrink-0 flex-col transition-opacity duration-200',
                mobileOpen ? 'opacity-100' : 'opacity-0',
              )}
            >
              {mobileRendered && (
                <>
                  <div className="mx-3 h-px shrink-0 bg-white/[0.06]" aria-hidden="true" />
                  <AppNavigation
                    {...navigationProps}
                    onNavigate={() => {
                      focusMainOnClose.current = true
                      setMobileOpen(false)
                    }}
                  />
                  {renderFooter(true)}
                </>
              )}
            </div>
          </header>
        </div>
        <main
          id="main-content"
          ref={mainRef}
          tabIndex={-1}
          inert={mobileOpen}
          className="outline-none"
        >
          <h1 className="sr-only">{activeItem?.label ?? (loginMode ? 'Login' : 'AIOSources')}</h1>
          <PageHeadingLevel.Provider value={2}>
            <PageHeaderVisibility.Provider value={headerVisibility}>
              <Suspense
                fallback={
                  <div className="page">
                    <Loading label="Loading page" />
                  </div>
                }
              >
                <UnsavedChangesScope.Provider value={null}>
                  {children ?? <Outlet />}
                </UnsavedChangesScope.Provider>
              </Suspense>
            </PageHeaderVisibility.Provider>
          </PageHeadingLevel.Provider>
        </main>
        {!loginMode && (
          <>
            <SettingsDestination />
            <SettingsSearch
              open={searchOpen}
              onOpenChange={(open) => {
                if (open) {
                  dialogReturnFocusRef.current =
                    searchTriggerRef.current && searchTriggerRef.current.offsetParent !== null
                      ? searchTriggerRef.current
                      : mobileNavTriggerRef.current
                }
                setSearchOpen(open)
              }}
              hideTrigger
              returnFocusRef={dialogReturnFocusRef}
              trusted={trustedMode}
              visibility={{
                admin: !publicMode,
                debrid: Boolean(publicInfo.data && hasVisitorDebridTab(publicInfo.data)),
                trending: publicInfo.data?.trending_enabled,
                search: publicInfo.data?.search_enabled,
                stremio: Boolean(
                  publicInfo.data?.stremio_enabled &&
                  (publicInfo.data.use_instance_debrid || visitorCredential?.services.length),
                ),
                torznab: publicInfo.data?.torznab_enabled,
                catalog: publicInfo.data?.catalog_enabled,
                catalogEntities: publicInfo.data?.catalog_entities,
                sources: Boolean(publicInfo.data?.sources),
                announces: Boolean(publicInfo.data && hasVisitorPersonalAnnounces(publicInfo.data)),
                services:
                  publicInfo.data && hasVisitorPersonalDebrid(publicInfo.data)
                    ? publicInfo.data.providers.map((service) => service.id)
                    : [],
              }}
            />
          </>
        )}
        <InterfacePreferences
          open={prefsOpen}
          onOpenChange={setPrefsOpen}
          hideTrigger
          returnFocusRef={dialogReturnFocusRef}
        />
        <AboutDialog
          open={aboutOpen}
          onOpenChange={setAboutOpen}
          hideTrigger
          returnFocusRef={dialogReturnFocusRef}
        />
      </div>
    </div>
  )
}
