import {
  navigationGroups,
  navigationItems,
  navigationSections,
  publicNavigationGroups,
} from '@/app/shell/navigation-config'
import { useEffect, useMemo, useState } from 'react'
import { useLocation } from 'react-router'
import { useDiscardChanges } from '@/lib/unsaved-changes'
import { schedulePrimaryRoutePrefetch } from '@/app/navigation/route-prefetch'
import { usePublicCredential } from '@/features/connections/lib/public-credentials'
import { routes, visitorRoutes } from '@/app/navigation/routes'
import { resolveVisitorSection, visitorSectionPaths } from '@/features/connections/lib/public-types'
import { useVisitorConfig } from '@/features/connections/lib/use-visitor-config'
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
  const activeSections = navigationSections(groups).filter((item) =>
    navigationItems(item.children ?? []).includes(activeItem!),
  )
  const activeSectionKey = activeSections.map((item) => item.to).join('|')
  const [openSections, setOpenSections] = useState<Record<string, boolean>>(() => {
    let persisted: Record<string, unknown> | null = null
    try {
      persisted = JSON.parse(localStorage.getItem(navigationStorageKey) ?? 'null')
    } catch {
      // Browser preferences must not prevent access to the console.
    }
    return Object.fromEntries(
      navigationSections(navigationGroups).map((item) => [
        item.to,
        activeSections.includes(item) || persisted?.[item.to] === true,
      ]),
    )
  })
  return {
    publicInfo,
    visitorCredential,
    groups,
    discard,
    location,
    activeItem,
    activeSectionKey,
    openSections,
    setOpenSections,
  }
}
