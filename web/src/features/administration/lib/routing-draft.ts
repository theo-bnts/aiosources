import { debridProviders } from '@/features/debrid/lib/providers'
import type { NetworkAudience, NetworkSettings } from '@/features/administration/lib/network-types'
import { adminOverrideFor } from '@/features/administration/lib/network-routing'

export const metadataRoutingTargets = [
  ['metadata:tmdb', 'TMDB'],
  ['metadata:igdb', 'IGDB'],
  ['metadata:software', 'Software'],
  ['metadata:musicbrainz', 'MusicBrainz'],
  ['metadata:openlibrary', 'Open Library'],
] as const

export const matrixPrefixes = {
  api: 'debrid:',
  downloads: 'download:',
  stremio: 'stremio:',
} as const
export type MatrixKind = keyof typeof matrixPrefixes
export type SimpleScope = 'sources' | 'metadata' | 'antivirus' | 'notifications'
export type RoutingScope = 'default' | 'debrid' | SimpleScope

export const routingScopes: RoutingScope[] = [
  'default',
  'sources',
  'metadata',
  'debrid',
  'notifications',
  'antivirus',
]

export function matrixTargets(kind: MatrixKind): string[] {
  const prefix = matrixPrefixes[kind]
  return debridProviders.map((provider) => `${prefix}${provider.id}`)
}

export type RoutingDraft = {
  base: NetworkSettings
  defaultRoute?: string
  // Flat overrides edited in this scope (Admin baseline for debrid matrix targets).
  overrides: Record<string, string>
  // Role overrides for debrid targets ("trusted", "public").
  roleEdits?: Partial<Record<'trusted' | 'public', Record<string, string>>>
  // Per-trusted-user overrides for debrid targets.
  userEdits?: Record<string, Record<string, string>>
}

function cleanMap(map?: Record<string, string>): Record<string, string> {
  const out: Record<string, string> = {}
  for (const [k, v] of Object.entries(map ?? {})) {
    if (v) out[k] = v
  }
  return out
}

export function isRoutingScopeDirty(scope: RoutingScope, draft: RoutingDraft | undefined): boolean {
  if (!draft) return false
  if (scope === 'default') {
    return draft.defaultRoute !== undefined && draft.defaultRoute !== draft.base.default
  }
  if (scope === 'debrid') {
    for (const [target, val] of Object.entries(draft.overrides)) {
      if (adminOverrideFor(draft.base, target) !== val) return true
    }
    for (const role of ['trusted', 'public'] as const) {
      const edits = draft.roleEdits?.[role]
      if (!edits) continue
      for (const [target, val] of Object.entries(edits)) {
        if ((draft.base.role_routing?.[role]?.[target] ?? '') !== val) return true
      }
    }
    for (const [userID, edits] of Object.entries(draft.userEdits ?? {})) {
      for (const [target, val] of Object.entries(edits)) {
        if ((draft.base.user_routing?.[userID]?.[target] ?? '') !== val) return true
      }
    }
    return false
  }
  return Object.entries(draft.overrides).some(
    ([key, value]) => (draft.base.overrides[key] ?? '') !== value,
  )
}

export function applyRoutingScope(scope: RoutingScope, draft: RoutingDraft): NetworkSettings {
  if (scope === 'default') {
    return { ...draft.base, default: draft.defaultRoute ?? draft.base.default }
  }
  const overrides = { ...draft.base.overrides }
  if (scope === 'debrid') {
    const roleRouting: Partial<Record<NetworkAudience, Record<string, string>>> = {}
    for (const role of ['admin', 'trusted', 'public'] as const) {
      const existing = cleanMap(draft.base.role_routing?.[role])
      if (Object.keys(existing).length > 0) roleRouting[role] = existing
    }
    let editedAdminDownloads = false
    for (const [target, val] of Object.entries(draft.overrides)) {
      if (target.startsWith('download:')) editedAdminDownloads = true
      if (val) overrides[target] = val
      else delete overrides[target]
      // Admin edits live directly in overrides; remove any legacy role_routing.admin duplicate.
      if (roleRouting.admin) {
        delete roleRouting.admin[target]
        if (Object.keys(roleRouting.admin).length === 0) delete roleRouting.admin
      }
    }
    if (editedAdminDownloads) {
      delete overrides.downloads
      if (roleRouting.admin) {
        delete roleRouting.admin.downloads
        if (Object.keys(roleRouting.admin).length === 0) delete roleRouting.admin
      }
    }
    for (const role of ['trusted', 'public'] as const) {
      const edits = draft.roleEdits?.[role]
      if (!edits) continue
      const nextMap = { ...(roleRouting[role] ?? {}) }
      let editedDownloads = false
      for (const [target, val] of Object.entries(edits)) {
        if (target.startsWith('download:')) editedDownloads = true
        if (val) nextMap[target] = val
        else delete nextMap[target]
      }
      if (editedDownloads) delete nextMap.downloads
      const cleaned = cleanMap(nextMap)
      if (Object.keys(cleaned).length > 0) roleRouting[role] = cleaned
      else delete roleRouting[role]
    }
    const userRouting: Record<string, Record<string, string>> = {}
    for (const [userID, existing] of Object.entries(draft.base.user_routing ?? {})) {
      const cleaned = cleanMap(existing)
      if (Object.keys(cleaned).length > 0) userRouting[userID] = cleaned
    }
    for (const [userID, edits] of Object.entries(draft.userEdits ?? {})) {
      const nextMap = { ...(userRouting[userID] ?? {}) }
      let editedDownloads = false
      for (const [target, val] of Object.entries(edits)) {
        if (target.startsWith('download:')) editedDownloads = true
        if (val) nextMap[target] = val
        else delete nextMap[target]
      }
      if (editedDownloads) delete nextMap.downloads
      const cleaned = cleanMap(nextMap)
      if (Object.keys(cleaned).length > 0) userRouting[userID] = cleaned
      else delete userRouting[userID]
    }
    return { ...draft.base, overrides, role_routing: roleRouting, user_routing: userRouting }
  }
  for (const [key, value] of Object.entries(draft.overrides)) {
    if (value) overrides[key] = value
    else delete overrides[key]
  }
  return { ...draft.base, overrides }
}
