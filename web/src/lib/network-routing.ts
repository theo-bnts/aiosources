/**
 * Pure outgoing-routing inheritance and display helpers.
 * Mirrors internal/model/network.go RouteFor() and UsesProxy() so the UI
 * accurately previews every inherited and effective connection route.
 *
 * Defaults match the instance credential model:
 * - Admin is the instance baseline (stored in `overrides`).
 * - Trusted users default to server connections (matching `use_instance_debrid = true`).
 * - Public visitors default to `client_direct` on downloads (matching `use_instance_debrid = false`).
 */
import type { NetworkAudience, NetworkProxy, NetworkSettings } from './network-types.ts'

export const NETWORK_SYSTEM = 'system'
export const NETWORK_DIRECT = 'direct'
export const NETWORK_CLIENT_DIRECT = 'client_direct'

export type RoutingActor = {
  role?: NetworkAudience
  userID?: string
}

export type MatrixCellScope =
  | { kind: 'admin' }
  | { kind: 'trusted-default' }
  | { kind: 'trusted-user'; userID: string }
  | { kind: 'public' }

export function isDownloadTarget(target: string): boolean {
  return target === 'downloads' || target.startsWith('download:')
}

export function routeLabel(
  route: string,
  proxies: readonly NetworkProxy[],
  options?: { compact?: boolean; playback?: boolean },
): string {
  const compact = options?.compact ?? false
  switch (route) {
    case NETWORK_SYSTEM:
      return compact ? 'System' : 'System connection'
    case NETWORK_DIRECT:
      return compact ? 'Server direct' : 'Direct from server'
    case NETWORK_CLIENT_DIRECT:
      if (options?.playback) return compact ? 'Direct to player' : 'Direct to player (no relay)'
      return compact ? 'Direct to browser' : 'Direct to browser (no relay)'
    default: {
      const proxy = proxies.find((item) => item.id === route)
      if (!proxy) return route || (compact ? 'System' : 'System connection')
      return proxy.enabled ? proxy.name : `${proxy.name} · disabled`
    }
  }
}

export function adminOverrideFor(
  settings: Pick<NetworkSettings, 'overrides' | 'role_routing'>,
  target: string,
): string {
  return settings.role_routing?.admin?.[target] || settings.overrides?.[target] || ''
}

export function resolveRouteFor(
  settings: Pick<NetworkSettings, 'default' | 'overrides' | 'role_routing' | 'user_routing'>,
  actor: RoutingActor,
  target: string,
): string {
  const userRoutes =
    actor.role === 'trusted' && actor.userID ? settings.user_routing?.[actor.userID] : undefined
  const roleRoutes = actor.role ? settings.role_routing?.[actor.role] : undefined
  const adminRoutes = settings.role_routing?.admin
  const baseRoutes = settings.overrides

  if (target.startsWith('stremio:')) {
    if (actor.role === 'public') return roleRoutes?.[target] || NETWORK_CLIENT_DIRECT
    return (
      userRoutes?.[target] ||
      roleRoutes?.[target] ||
      adminRoutes?.[target] ||
      baseRoutes?.[target] ||
      NETWORK_CLIENT_DIRECT
    )
  }
  if (target.startsWith('download:')) {
    const service = target.slice('download:'.length)
    if (actor.role === 'public') {
      if (roleRoutes?.[target]) return roleRoutes[target]
      if (roleRoutes?.downloads) return roleRoutes.downloads
      return NETWORK_CLIENT_DIRECT
    }
    if (actor.role === 'trusted') {
      for (const layer of [userRoutes, roleRoutes, adminRoutes, baseRoutes]) {
        if (layer?.[target]) return layer[target]
        if (layer?.downloads) return layer.downloads
      }
      return resolveRouteFor(settings, actor, `debrid:${service}`)
    }
    for (const layer of [adminRoutes, baseRoutes]) {
      if (layer?.[target]) return layer[target]
      if (layer?.downloads) return layer.downloads
    }
    return resolveRouteFor(settings, actor, `debrid:${service}`)
  }
  if (target === 'downloads') {
    if (actor.role === 'public') {
      if (roleRoutes?.downloads) return roleRoutes.downloads
      return NETWORK_CLIENT_DIRECT
    }
    for (const layer of [userRoutes, roleRoutes, adminRoutes, baseRoutes]) {
      if (layer?.downloads) return layer.downloads
    }
    return settings.default || NETWORK_SYSTEM
  }
  if (target.startsWith('debrid:')) {
    for (const layer of [userRoutes, roleRoutes, adminRoutes, baseRoutes]) {
      if (layer?.[target]) return layer[target]
    }
    return settings.default || NETWORK_SYSTEM
  }
  return baseRoutes?.[target] || settings.default || NETWORK_SYSTEM
}

/**
 * Returns the effective fallback route and label prefix ("Default" vs "Inherit")
 * when a specific matrix cell is left unset.
 */
export function inheritedCellFallback(
  settings: Pick<NetworkSettings, 'default' | 'overrides' | 'role_routing' | 'user_routing'>,
  scope: MatrixCellScope,
  target: string,
): { route: string; isDefault: boolean } {
  if (target.startsWith('stremio:') && (scope.kind === 'admin' || scope.kind === 'public')) {
    return { route: NETWORK_CLIENT_DIRECT, isDefault: true }
  }
  if (scope.kind === 'public' && target.startsWith('download:')) {
    const legacy = settings.role_routing?.public?.downloads
    if (legacy) return { route: legacy, isDefault: false }
    return { route: NETWORK_CLIENT_DIRECT, isDefault: true }
  }
  if (scope.kind === 'admin') {
    const overrides = { ...settings.overrides }
    delete overrides[target]
    const adminMap = { ...(settings.role_routing?.admin ?? {}) }
    delete adminMap[target]
    return {
      route: resolveRouteFor(
        {
          ...settings,
          overrides,
          role_routing: { ...(settings.role_routing ?? {}), admin: adminMap },
        },
        { role: 'admin' },
        target,
      ),
      isDefault: false,
    }
  }
  if (scope.kind === 'trusted-default') {
    const trustedMap = { ...(settings.role_routing?.trusted ?? {}) }
    delete trustedMap[target]
    return {
      route: resolveRouteFor(
        {
          ...settings,
          role_routing: { ...(settings.role_routing ?? {}), trusted: trustedMap },
        },
        { role: 'trusted' },
        target,
      ),
      isDefault: false,
    }
  }
  if (scope.kind === 'trusted-user') {
    const userMap = { ...(settings.user_routing?.[scope.userID] ?? {}) }
    delete userMap[target]
    return {
      route: resolveRouteFor(
        {
          ...settings,
          user_routing: { ...(settings.user_routing ?? {}), [scope.userID]: userMap },
        },
        { role: 'trusted', userID: scope.userID },
        target,
      ),
      isDefault: false,
    }
  }
  // public debrid API inherits admin/default server route
  const publicMap = { ...(settings.role_routing?.public ?? {}) }
  delete publicMap[target]
  return {
    route: resolveRouteFor(
      {
        ...settings,
        role_routing: { ...(settings.role_routing ?? {}), public: publicMap },
      },
      { role: 'public' },
      target,
    ),
    isDefault: false,
  }
}

export function summarizeServiceDownloads(
  settings: Pick<
    NetworkSettings,
    'default' | 'proxies' | 'overrides' | 'role_routing' | 'user_routing'
  >,
  actor: RoutingActor,
  serviceIDs: readonly string[],
): string {
  const routes = serviceIDs.map((id) => resolveRouteFor(settings, actor, `download:${id}`))
  const unique = [...new Set(routes)]
  if (unique.length === 1) {
    return routeLabel(unique[0], settings.proxies, { compact: true })
  }
  const directCount = routes.filter((r) => r === NETWORK_CLIENT_DIRECT).length
  const relayedCount = routes.length - directCount
  if (directCount > 0 && relayedCount > 0) {
    return `${directCount} direct · ${relayedCount} relayed`
  }
  return `Mixed (${unique.length} routes)`
}

export function isProxyInUse(settings: NetworkSettings, proxyID: string): boolean {
  if (settings.default === proxyID) return true
  if (Object.values(settings.overrides ?? {}).includes(proxyID)) return true
  for (const map of Object.values(settings.role_routing ?? {})) {
    if (map && Object.values(map).includes(proxyID)) return true
  }
  for (const map of Object.values(settings.user_routing ?? {})) {
    if (map && Object.values(map).includes(proxyID)) return true
  }
  return false
}

export function collectAllAssignedRoutes(settings: NetworkSettings): string[] {
  const values: string[] = [settings.default, ...Object.values(settings.overrides ?? {})]
  for (const map of Object.values(settings.role_routing ?? {})) {
    if (map) values.push(...Object.values(map))
  }
  for (const map of Object.values(settings.user_routing ?? {})) {
    if (map) values.push(...Object.values(map))
  }
  return values.filter(Boolean)
}

export function countScopedOverrides(
  map?: Record<string, string>,
  prefix?: 'debrid:' | 'download:' | 'stremio:',
): number {
  if (!map) return 0
  let count = 0
  for (const [key, value] of Object.entries(map)) {
    if (!value) continue
    if (prefix && !key.startsWith(prefix)) continue
    count++
  }
  return count
}
