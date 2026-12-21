import type { CatalogEntities } from '../../../../lib/types.ts'
import { routes } from '../../../../app/navigation/routes.ts'
import { sourceSettingsPath } from '../../../../app/navigation/source-navigation.ts'
import { buildAppSettings } from './app-settings.ts'
import { buildSourceAndVisitorSettings } from './source-settings.ts'
import type { Setting } from './types.ts'

export const settingsCatalog: readonly Setting[] = [
  ...buildAppSettings(),
  ...buildSourceAndVisitorSettings(),
]
const byID = new Map(settingsCatalog.map((setting) => [setting.id, setting]))
export function settingByID(id: string) {
  return byID.get(id)
}
export function settingsHash(id: string) {
  return `#setting=${encodeURIComponent(id)}`
}
export function settingFromHash(hash: string) {
  if (!hash.startsWith('#setting=')) return undefined
  try {
    return settingByID(decodeURIComponent(hash.slice(9)))
  } catch {
    return undefined
  }
}
export function settingURL(setting: Setting, entity?: string, create = false) {
  if (setting.entity === 'source' && create) return routes.sources.indexers.torrents.newSource
  let route = setting.route
  if (setting.entity === 'source' && entity) route = sourceSettingsPath(entity)
  const url = new URL(route || '/', 'https://settings.invalid')
  if (setting.entity && entity) url.searchParams.set('configure', entity)
  return url.pathname + url.search + settingsHash(setting.id)
}

export type SettingsVisibility = {
  admin: boolean
  debrid?: boolean
  trending?: boolean
  search?: boolean
  stremio?: boolean
  torznab?: boolean
  catalog?: boolean
  catalogEntities?: CatalogEntities
  sources?: boolean
  announces?: boolean
  services?: readonly string[]
}
export function visibleSettings(visibility: SettingsVisibility) {
  const hasDebrid =
    visibility.debrid ??
    Boolean(
      (visibility.services?.length &&
        (visibility.stremio || visibility.search || visibility.trending)) ||
      (visibility.announces &&
        (visibility.stremio || visibility.search || visibility.trending || visibility.torznab)),
    )
  return settingsCatalog.filter((setting) => {
    if (setting.public === 'interface') return true
    if (visibility.admin) return !setting.public
    if (!setting.public) return false
    if (setting.public === 'debrid' ? !hasDebrid : !visibility[setting.public]) return false
    if (setting.catalogEntity) {
      const enabled =
        setting.catalogEntity === 'torrents'
          ? visibility.catalogEntities?.torrents !== false
          : Boolean(visibility.catalogEntities?.[setting.catalogEntity])
      if (!enabled) return false
    }
    if (setting.requiresSources && !visibility.sources) return false
    if (setting.requiresAnnounces && !visibility.announces) return false
    if (setting.debridService && !visibility.services?.includes(setting.debridService)) return false
    return true
  })
}

export function normalizeSettingQuery(value: string) {
  return value
    .normalize('NFKD')
    .replace(/\p{M}/gu, '')
    .toLowerCase()
    .replace(/[^\p{L}\p{N}]+/gu, ' ')
    .trim()
}
type SearchEntry = {
  setting: Setting
  title: string
  group: string
  terms: string
  words: string[]
}
export function createSettingsIndex(entries: readonly Setting[]) {
  return entries.map((setting): SearchEntry => {
    const title = normalizeSettingQuery(setting.title)
    const group = normalizeSettingQuery(setting.group)
    const terms = normalizeSettingQuery(`${setting.id} ${setting.keywords ?? ''}`)
    return {
      setting,
      title,
      group,
      terms,
      words: [...new Set(`${title} ${group} ${terms}`.split(' '))],
    }
  })
}
function oneEdit(a: string, b: string) {
  if (Math.abs(a.length - b.length) > 1) return false
  let left = 0,
    right = 0,
    edits = 0
  while (left < a.length && right < b.length) {
    if (a[left] === b[right]) {
      left++
      right++
      continue
    }
    if (++edits > 1) return false
    if (a.length >= b.length) left++
    if (b.length >= a.length) right++
  }
  return edits + (left < a.length || right < b.length ? 1 : 0) <= 1
}
export function searchSettings(index: ReturnType<typeof createSettingsIndex>, query: string) {
  const normalized = normalizeSettingQuery(query).slice(0, 160)
  const tokens = [...new Set(normalized.split(' ').filter(Boolean))].slice(0, 12)
  if (!tokens.length) return []
  return index
    .flatMap((entry) => {
      let score = entry.title === normalized ? 1000 : entry.title.includes(normalized) ? 300 : 0
      for (const token of tokens) {
        if (entry.title.split(' ').includes(token)) score += 50
        else if (entry.title.includes(token)) score += 30
        else if (entry.group.includes(token)) score += 15
        else if (entry.terms.includes(token)) score += 5
        else if (
          token.length >= 5 &&
          entry.words.some((word) => word.length >= 5 && oneEdit(token, word))
        )
          score += 1
        else return []
      }
      return [{ setting: entry.setting, score }]
    })
    .sort(
      (a, b) =>
        b.score - a.score ||
        a.setting.group.localeCompare(b.setting.group) ||
        a.setting.title.localeCompare(b.setting.title),
    )
    .map(({ setting }) => setting)
}
