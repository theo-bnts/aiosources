import type { CatalogEntities } from '../../../../lib/types.ts'

export type SettingsEntity =
  'source' | 'remote' | 'stremio' | 'torznab' | 'share' | 'proxy' | 'tracker' | 'source-route'
export type Setting = {
  id: string
  title: string
  group: string
  route: string
  // Targets describe controls, never their values. Labels also cover generated React IDs.
  control?: string
  label?: string
  fallback?: string
  reveal?: string[]
  keywords?: string
  entity?: SettingsEntity
  stage?: string
  adapters?: string[]
  public?: 'debrid' | 'trending' | 'search' | 'stremio' | 'torznab' | 'catalog' | 'interface'
  catalogEntity?: keyof CatalogEntities
  debridService?: string
  requiresSources?: boolean
  requiresAnnounces?: boolean
}

export function addSettings(
  target: Setting[],
  base: Omit<Setting, 'id' | 'title'>,
  fields: readonly (readonly [string, string, string?])[],
) {
  for (const [id, title, keywords] of fields)
    target.push({
      ...base,
      id,
      title,
      keywords: [base.keywords, keywords].filter(Boolean).join(' '),
      label: title,
    })
}

export function providerSettingSuffix(id: string) {
  return id === 'alldebrid' ? 'ad' : id === 'torbox' ? 'tb' : id
}
