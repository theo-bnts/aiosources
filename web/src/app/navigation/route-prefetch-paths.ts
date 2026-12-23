import { paramRedirects, staticRedirects } from './redirect-paths.ts'
import { routes } from './routes.ts'

export type RouteChunkKey =
  | 'statistics'
  | 'providers'
  | 'runs'
  | 'files-statistics'
  | 'explorer'
  | 'raw-record'
  | 'matching-diagnostics'
  | 'release-correspondences'
  | 'identification-statistics'
  | 'stremio-history'
  | 'logs'
  | 'network'
  | 'incoming-network'
  | 'sharing'
  | 'remotes'
  | 'trusted-users'
  | 'torznab'
  | 'health'
  | 'security'
  | 'aiosources'
  | 'catalog-search'
  | 'catalog-trending'
  | 'catalog-torrents'
  | 'operation-history'
  | 'alerts'

export const PRIMARY_ADMIN_ROUTE_CHUNKS: readonly RouteChunkKey[] = [
  'statistics',
  'files-statistics',
  'catalog-trending',
  'catalog-search',
  'identification-statistics',
  'matching-diagnostics',
  'release-correspondences',
  'stremio-history',
  'health',
  'logs',
  'operation-history',
  'aiosources',
]

function normalizePathname(rawPath: string): string {
  const withoutHash = rawPath.split('#', 1)[0] ?? ''
  const withoutQuery = withoutHash.split('?', 1)[0] ?? ''
  if (!withoutQuery || withoutQuery === '/') return '/'
  return withoutQuery.length > 1 && withoutQuery.endsWith('/')
    ? withoutQuery.slice(0, -1)
    : withoutQuery
}

// Visitor browsing and alert pages load the same files as the administrator pages.
const visitorPrefix =
  /^\/(?:public|trusted)(?=\/(?:browse|trending|search|(?:connections\/)?alerts)(?:\/|$))/

function followRedirect(path: string): string {
  const target = staticRedirects.find(([from]) => path === `/${from}`)
  if (target) return target[1]
  for (const [from, build] of paramRedirects) {
    const prefix = `/${from.replace(':id', '')}`
    const id = path.startsWith(prefix) ? path.slice(prefix.length) : ''
    if (id && !id.includes('/')) return build(id)
  }
  return path
}

export function resolveRouteChunkKey(rawPath: string): RouteChunkKey | null {
  const path = followRedirect(normalizePathname(rawPath).replace(visitorPrefix, ''))

  // Sources
  if (path === '/' || path === routes.sources.indexers.torrents.statistics) return 'statistics'
  if (
    path === routes.sources.indexers.torrents.settings ||
    path.startsWith(`${routes.sources.indexers.torrents.settings}/`) ||
    path === '/import-settings'
  ) {
    return 'providers'
  }
  if (path.startsWith(`${routes.sources.indexers.torrents.raw}/`)) return 'raw-record'
  if (
    path === routes.sources.indexers.torrents.history ||
    path.startsWith(`${routes.sources.indexers.torrents.history}/`) ||
    path === routes.sources.remoteCatalogs.history ||
    path.startsWith(`${routes.sources.remoteCatalogs.history}/`) ||
    path === '/raw'
  ) {
    return 'runs'
  }
  if (
    path === routes.sources.remoteCatalogs.statistics ||
    path === routes.sources.remoteCatalogs.settings
  ) {
    return 'remotes'
  }
  if (path === routes.sources.files.statistics) return 'files-statistics'
  if (path === routes.sources.files.explorer) return 'explorer'

  // Browse
  if (path === routes.browse.trending) return 'catalog-trending'
  if (path === routes.browse.searchTorrents) return 'catalog-torrents'
  if (path === routes.browse.searchSettings) return 'aiosources'
  if (path === routes.browse.search || path.startsWith(`${routes.browse.search}/`)) {
    return 'catalog-search'
  }

  // Metadata, Debrid and Stremio settings
  if (
    path === routes.metadata.identification.settings ||
    path === routes.debrid.settings ||
    path === routes.connections.stremio.settings ||
    /^\/metadata\/catalogs\/[a-z]+\/settings$/.test(path) ||
    path === '/metadata/settings'
  ) {
    return 'aiosources'
  }

  // Metadata and Debrid history
  if (
    /^\/(?:debrid|metadata(?:\/catalogs\/[a-z]+|\/identification)?)\/history(?:\/|$)/.test(path)
  ) {
    return 'operation-history'
  }

  // Metadata
  if (
    path === routes.metadata.identification.base ||
    path === routes.metadata.identification.statistics
  ) {
    return 'identification-statistics'
  }
  if (path === routes.metadata.identification.results) return 'matching-diagnostics'
  if (path === routes.metadata.identification.correspondences) return 'release-correspondences'
  if (
    path === routes.debrid.statistics ||
    path === routes.metadata.base ||
    /^\/metadata\/catalogs\/[a-z]+\/statistics$/.test(path)
  ) {
    return 'statistics'
  }

  // Connections
  if (
    path === routes.connections.stremio.statistics ||
    path === routes.connections.stremio.history ||
    path.startsWith(`${routes.connections.stremio.history}/`)
  ) {
    return 'stremio-history'
  }
  if (
    path === routes.connections.sharedCatalogs.statistics ||
    path === routes.connections.sharedCatalogs.settings
  ) {
    return 'sharing'
  }
  if (path === routes.connections.alerts.active || path === routes.connections.alerts.settings) {
    return 'alerts'
  }
  if (path === routes.connections.torznab) return 'torznab'

  // Administration
  if (
    path === routes.administration.storage.statistics ||
    path === routes.administration.storage.settings
  ) {
    return 'health'
  }
  if (path === routes.administration.logs || path === '/notifications' || path === '/webhooks') {
    return 'logs'
  }
  if (
    path === routes.administration.network.outgoing.proxies ||
    path === routes.administration.network.outgoing.routing
  ) {
    return 'network'
  }
  if (path === routes.administration.network.incoming) return 'incoming-network'
  if (path === routes.administration.users) return 'trusted-users'
  if (
    path === routes.administration.security.base ||
    path.startsWith(`${routes.administration.security.base}/`) ||
    path === '/security' ||
    path.startsWith('/security/') ||
    path === '/secrets' ||
    path === '/public-access/limits' ||
    path === '/network/limits'
  ) {
    return 'security'
  }

  return null
}
