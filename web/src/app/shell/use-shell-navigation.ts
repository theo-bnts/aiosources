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
import { routes, visitorRoutes } from '@/app/navigation/routes'
import { resolveVisitorSection, visitorSectionPaths } from '@/features/connections/lib/public-types'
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
  const visitorPrefix = trustedMode ? '/trusted' : '/public'
  const groups = useMemo(() => {
    if (loginMode) return []
    if (!publicMode) return navigationGroups
    const paths = publicInfo.data ? visitorSectionPaths(publicInfo.data, visitorPrefix) : []
    return publicNavigationGroups
      .map((group) => ({
        ...group,
        items: group.items
          .map((item) => ({ ...item, to: item.to.replace(/^\/public/, visitorPrefix) }))
          .filter((item) => paths.includes(item.to)),
      }))
      .filter((group) => group.items.length > 0)
  }, [loginMode, publicMode, visitorPrefix, publicInfo.data])
  const items = useMemo(() => groups.flatMap((group) => navigationItems(group.items)), [groups])
  const storageKey = publicMode ? 'aiosources.public.navigation.groups' : navigationStorageKey
  const discard = useDiscardChanges('all')
  useLiveUpdates(!publicMode && !loginMode)
  useEffect(() => {
    if (publicMode || loginMode) return
    return schedulePrimaryRoutePrefetch()
  }, [publicMode, loginMode])
  const location = useLocation()
  const visitorSection =
    publicMode && publicInfo.data
      ? resolveVisitorSection(publicInfo.data, location.pathname, visitorPrefix).section
      : undefined
  const navigationPath = visitorSection
    ? visitorRoutes(visitorPrefix)[visitorSection]
    : location.pathname.startsWith('/metadata/history')
      ? routes.metadata.catalogs.videos.statistics
      : location.pathname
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
      stored = JSON.parse(localStorage.getItem(storageKey) ?? 'null')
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
