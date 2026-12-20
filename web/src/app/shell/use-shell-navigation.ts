import { readNavigationPreferences } from '@/app/navigation/navigation-preferences'
import {
  navigationGroups,
  navigationItems,
  navigationSections,
  publicNavigationGroups,
} from '@/app/shell/navigation-config'
import { useEffect, useMemo, useState } from 'react'
import { useLocation } from 'react-router-dom'
import { useDiscardChanges } from '@/lib/unsaved-changes'
import { schedulePrimaryRoutePrefetch } from '@/app/navigation/route-prefetch'
import { usePublicCredential } from '@/features/connections/lib/public-credentials'
import { routes, visitorRoutes, type VisitorPrefix } from '@/app/navigation/routes'
import {
  hasVisitorDebridTab,
  hasVisitorPersonalDebrid,
  resolveVisitorSection,
} from '@/features/connections/lib/public-types'
import { useVisitorConfig } from '@/features/connections/components/public-connection-fields'
import { navigationStorageKey } from '@/app/shell/app-navigation'
import { useLiveUpdates } from '../use-live-updates'

export function useShellNavigation({
  publicMode,
  trustedMode,
  loginMode,
}: {
  publicMode: boolean
  trustedMode: boolean
  loginMode: boolean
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
  return {
    publicInfo,
    visitorCredential,
    groups,
    storageKey,
    discard,
    location,
    activeItem,
    activeSectionKey,
    activeGroupId,
    openGroups,
    setOpenGroups,
  }
}
