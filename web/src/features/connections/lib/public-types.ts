import type { CatalogEntities } from './catalog-types.ts'
import { visitorRoutes, type routes, type VisitorPrefix } from '../../../app/navigation/routes.ts'

export type PublicInfo = {
  trusted?: boolean
  credential_scope?: string
  connection_ready?: boolean
  use_instance_debrid?: boolean
  use_instance_announces?: boolean
  stremio_enabled?: boolean
  torznab_enabled?: boolean
  trending_enabled?: boolean
  search_enabled?: boolean
  seeders_enabled?: boolean
  auto_seeders?: boolean
  alerts_enabled?: boolean
  catalog_enabled?: boolean
  catalog_link_ready?: boolean
  catalog_revision?: number
  catalog_fields?: string[]
  catalog_entities?: CatalogEntities
  catalog_sources?: { id: string; name: string }[]
  sources?: { id: string; name: string }[]
  enabled: boolean
  providers: { id: string; name: string }[]
  private_sources?: { id: string; name: string }[]
}

export function hasVisitorPersonalDebrid(info: PublicInfo): boolean {
  return (
    !info.use_instance_debrid &&
    Boolean(info.stremio_enabled || info.search_enabled || info.trending_enabled)
  )
}

export function hasVisitorPersonalAnnounces(info: PublicInfo): boolean {
  return (
    !info.use_instance_announces &&
    Boolean(info.private_sources?.length) &&
    Boolean(
      info.stremio_enabled || info.search_enabled || info.trending_enabled || info.torznab_enabled,
    )
  )
}

export function hasVisitorDebridTab(info: PublicInfo): boolean {
  return hasVisitorPersonalDebrid(info) || hasVisitorPersonalAnnounces(info)
}

type VisitorSection = Exclude<keyof typeof routes.public, 'base' | 'searchTorrents'>

// Visitor sections with their former address and what makes them available, in the order
// tried when the requested page is not.
const visitorSections: readonly {
  id: VisitorSection
  formerPath: string
  enabled: (info: PublicInfo, prefix: VisitorPrefix) => boolean | undefined
}[] = [
  { id: 'stremio', formerPath: '', enabled: (info) => info.stremio_enabled },
  { id: 'trending', formerPath: '/trending', enabled: (info) => info.trending_enabled },
  { id: 'search', formerPath: '/search', enabled: (info) => info.search_enabled },
  { id: 'torznab', formerPath: '/torznab', enabled: (info) => info.torznab_enabled },
  { id: 'sharedCatalogs', formerPath: '/sharing', enabled: (info) => info.catalog_enabled },
  {
    id: 'alerts',
    formerPath: '/alerts',
    enabled: (info, prefix) => prefix === '/trusted' && info.alerts_enabled,
  },
  { id: 'debrid', formerPath: '/debrid/settings', enabled: hasVisitorDebridTab },
]

/** Addresses of the sections a visitor can open. */
export function visitorSectionPaths(info: PublicInfo, prefix: VisitorPrefix): string[] {
  const r = visitorRoutes(prefix)
  return visitorSections.filter(({ enabled }) => enabled(info, prefix)).map(({ id }) => r[id])
}

/** Section and exact address behind a visitor path. There is no address when it is unavailable. */
export function resolveVisitorSection(info: PublicInfo, pathname: string, prefix: VisitorPrefix) {
  const r = visitorRoutes(prefix)
  const title = new RegExp(`^${prefix}/(?:browse/)?search/([0-9]+)$`).exec(pathname)
  const torrents = pathname === r.searchTorrents || pathname === `${prefix}/search/torrents`
  const subpage: VisitorSection | undefined = title
    ? info.search_enabled
      ? 'search'
      : 'trending'
    : torrents
      ? 'search'
      : undefined
  const section = visitorSections.find(({ id, formerPath }) =>
    subpage ? id === subpage : pathname === r[id] || pathname === prefix + formerPath,
  )
  return {
    section: section?.id,
    canonicalPath: !section?.enabled(info, prefix)
      ? undefined
      : title
        ? `${r.search}/${title[1]}`
        : torrents
          ? r.searchTorrents
          : r[section.id],
    fallbackTarget: visitorSectionPaths(info, prefix)[0] ?? '',
  }
}

export function pruneVisitorOptions<
  T extends { sources?: string[]; sorting?: Array<{ field: string; direction: 'asc' | 'desc' }> },
>(
  options: T,
  sources: { id: string; name: string }[] | undefined,
  allowSourceSort = true,
): T | null {
  const allowed = new Set((sources ?? []).map((source) => source.id))
  const selected = options.sources ?? []
  const nextSources = selected.filter((id) => allowed.has(id))
  const nextSorting = options.sorting?.filter((rule) => allowSourceSort || rule.field !== 'source')
  if (selected.length === nextSources.length && nextSorting?.length === options.sorting?.length) {
    return null
  }
  return {
    ...options,
    sources: nextSources,
    ...(options.sorting ? { sorting: nextSorting } : {}),
  }
}
