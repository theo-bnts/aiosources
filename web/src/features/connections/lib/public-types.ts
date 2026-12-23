import type { CatalogEntities } from './catalog-types.ts'
import { visitorRoutes, type VisitorPrefix } from '../../../app/navigation/routes.ts'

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

export type VisitorSection =
  'debrid' | 'stremio' | 'trending' | 'search' | 'torznab' | 'catalog' | 'alerts'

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

export function resolveVisitorSection(
  info: PublicInfo,
  pathname: string,
  prefix: VisitorPrefix,
): {
  section: VisitorSection
  available: boolean
  validPath: boolean
  fallbackTarget: string
  canonicalPath?: string
} {
  const r = visitorRoutes(prefix)
  const titleMatch = new RegExp(`^${prefix}/(?:browse/)?search/([0-9]+)$`).exec(pathname)
  const isTitleDetail = Boolean(titleMatch)
  const isDebrid = pathname === r.debrid || pathname === `${prefix}/debrid/settings`
  const isTrending = pathname === r.trending || pathname === `${prefix}/trending`
  const isSearchTorrents = pathname === r.searchTorrents || pathname === `${prefix}/search/torrents`
  const isSearch = pathname === r.search || pathname === `${prefix}/search` || isSearchTorrents
  const isTorznab = pathname === r.torznab || pathname === `${prefix}/torznab`
  const isCatalog = pathname === r.sharedCatalogs || pathname === `${prefix}/sharing`
  const isAlerts =
    prefix === '/trusted' && (pathname === r.alerts || pathname === `${prefix}/alerts`)
  const isStremio = pathname === r.stremio || pathname === prefix
  const validPath =
    isDebrid ||
    isStremio ||
    isTorznab ||
    isCatalog ||
    isTrending ||
    isTitleDetail ||
    isSearch ||
    isAlerts
  const section: VisitorSection = isDebrid
    ? 'debrid'
    : isTrending
      ? 'trending'
      : isTitleDetail
        ? info.search_enabled
          ? 'search'
          : 'trending'
        : isSearch
          ? 'search'
          : isTorznab
            ? 'torznab'
            : isCatalog
              ? 'catalog'
              : isAlerts
                ? 'alerts'
                : 'stremio'
  const available = Boolean(
    isTitleDetail
      ? info.search_enabled || info.trending_enabled
      : section === 'debrid'
        ? hasVisitorDebridTab(info)
        : section === 'trending'
          ? info.trending_enabled
          : section === 'search'
            ? info.search_enabled
            : section === 'stremio'
              ? info.stremio_enabled
              : section === 'torznab'
                ? info.torznab_enabled
                : section === 'alerts'
                  ? prefix === '/trusted' && info.alerts_enabled
                  : info.catalog_enabled,
  )
  const fallbackTarget = info.stremio_enabled
    ? r.stremio
    : info.trending_enabled
      ? r.trending
      : info.search_enabled
        ? r.search
        : info.torznab_enabled
          ? r.torznab
          : info.catalog_enabled
            ? r.sharedCatalogs
            : prefix === '/trusted' && info.alerts_enabled
              ? r.alerts
              : ''
  const canonicalPath = isDebrid
    ? r.debrid
    : isTrending
      ? r.trending
      : titleMatch
        ? `${r.search}/${titleMatch[1]}`
        : isSearchTorrents
          ? r.searchTorrents
          : isSearch
            ? r.search
            : isTorznab
              ? r.torznab
              : isCatalog
                ? r.sharedCatalogs
                : isAlerts
                  ? r.alerts
                  : isStremio
                    ? r.stremio
                    : undefined
  return { section, available, validPath, fallbackTarget, canonicalPath }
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
