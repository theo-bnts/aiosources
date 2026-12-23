import { number } from './format.ts'

export type CatalogCategoryID = 'videos' | 'games' | 'software' | 'music' | 'books'

export type CatalogCardKind = 'movie' | 'tv' | 'game' | 'software' | 'music' | 'book'

export type CatalogCardFrame = 'portrait' | 'square' | 'icon'

export const MIN_CATALOG_CARD_RATIO = 0.45
export const MAX_CATALOG_CARD_RATIO = 2.5

export function defaultCatalogCardRatio(frame: CatalogCardFrame): number {
  return frame === 'portrait' ? 2 / 3 : 1
}

export function resolveCatalogCardRatio(
  frame: CatalogCardFrame,
  naturalWidth?: number,
  naturalHeight?: number,
): number {
  if (
    frame === 'icon' ||
    !naturalWidth ||
    !naturalHeight ||
    !Number.isFinite(naturalWidth) ||
    !Number.isFinite(naturalHeight) ||
    naturalWidth <= 0 ||
    naturalHeight <= 0
  ) {
    return defaultCatalogCardRatio(frame)
  }
  const ratio = naturalWidth / naturalHeight
  return Math.min(MAX_CATALOG_CARD_RATIO, Math.max(MIN_CATALOG_CARD_RATIO, ratio))
}

export type CatalogCategorySpec = {
  id: CatalogCategoryID
  label: string
  frame: CatalogCardFrame
}

export const catalogCategories: readonly CatalogCategorySpec[] = [
  { id: 'videos', label: 'Videos', frame: 'portrait' },
  { id: 'games', label: 'Games', frame: 'portrait' },
  { id: 'software', label: 'Software', frame: 'icon' },
  { id: 'music', label: 'Music', frame: 'square' },
  { id: 'books', label: 'Books', frame: 'portrait' },
]

export function catalogCategoryByGroup(
  group: string,
): CatalogCategorySpec | { id: 'catalog'; label: string; frame: CatalogCardFrame } {
  const matched = catalogCategories.find((category) => category.label === group)
  return matched ?? { id: 'catalog', label: group || 'Catalog', frame: 'portrait' }
}

const musicTypeLabels: Record<string, string> = {
  album: 'Album',
  ep: 'EP',
  single: 'Single',
  broadcast: 'Broadcast',
  other: 'Other',
}

export function catalogMusicTypeLabel(raw?: string): string {
  const trimmed = raw?.trim()
  if (!trimmed) return 'Music'
  return (
    musicTypeLabels[trimmed.toLowerCase()] ?? trimmed.charAt(0).toUpperCase() + trimmed.slice(1)
  )
}

export function catalogSubtypeLabel(item: { type: CatalogCardKind; music_type?: string }): string {
  switch (item.type) {
    case 'movie':
      return 'Movie'
    case 'tv':
      return 'Series'
    case 'game':
      return 'Game'
    case 'software':
      return 'Software'
    case 'music':
      return catalogMusicTypeLabel(item.music_type)
    case 'book':
      return 'Book'
  }
}

export function catalogPrimaryYear(years?: number[]): number | undefined {
  if (!years?.length) return undefined
  const valid = years.filter((year) => Number.isInteger(year) && year > 0)
  return valid.length ? Math.min(...valid) : undefined
}

export function catalogCardSubtitle(item: {
  type: CatalogCardKind
  artists?: string[]
  authors?: string[]
}): string | undefined {
  const names =
    item.type === 'music' ? item.artists : item.type === 'book' ? item.authors : undefined
  const formatted = names
    ?.map((name) => name.trim())
    .filter(Boolean)
    .join(', ')
  return formatted || undefined
}

export function catalogCardContext(item: {
  type?: CatalogCardKind
  years?: number[]
  vendor?: string
  artists?: string[]
  authors?: string[]
}): string | undefined {
  const year = catalogPrimaryYear(item.years)
  if (year) return String(year)
  if (item.vendor) return item.vendor
  if (item.type !== 'music' && item.artists?.length) return item.artists[0]
  if (item.type !== 'book' && item.authors?.length) return item.authors[0]
  return undefined
}

export function catalogCardSummary(item: {
  type: CatalogCardKind
  music_type?: string
  years?: number[]
  vendor?: string
  artists?: string[]
  authors?: string[]
}): string {
  const subtype = catalogSubtypeLabel(item)
  const context = catalogCardContext(item)
  return context ? `${subtype} · ${context}` : subtype
}

export function catalogTorrentCount(torrents: number): string {
  return `${number(torrents)} ${torrents === 1 ? 'torrent' : 'torrents'}`
}

export type CatalogMetricInput = {
  type: CatalogCardKind
  torrents: number
  episodes?: number
  seasons?: number
  torrents_per_episode?: number
  torrents_per_season?: number
}

function formatCatalogRate(value: number, unit: 'episode' | 'season'): string {
  const rounded = Math.max(1, Math.round(value))
  return `${catalogTorrentCount(rounded)}/${unit}`
}

export function catalogMetricLabel(item: CatalogMetricInput): string {
  if (item.type === 'tv' && item.torrents_per_episode && item.torrents_per_episode > 0) {
    return formatCatalogRate(item.torrents_per_episode, 'episode')
  }
  if (item.type === 'tv' && item.torrents_per_season && item.torrents_per_season > 0) {
    return formatCatalogRate(item.torrents_per_season, 'season')
  }
  return catalogTorrentCount(item.torrents)
}

export function catalogMetricTitle(item: CatalogMetricInput): string | undefined {
  if (
    item.type === 'tv' &&
    item.torrents_per_episode &&
    item.torrents_per_episode > 0 &&
    item.episodes &&
    item.episodes > 0
  ) {
    const episodes = `${number(item.episodes)} ${item.episodes === 1 ? 'episode' : 'episodes'}`
    return `${catalogTorrentCount(item.torrents)} · ${episodes} (${formatCatalogRate(item.torrents_per_episode, 'episode')})`
  }
  if (
    item.type === 'tv' &&
    item.torrents_per_season &&
    item.torrents_per_season > 0 &&
    item.seasons &&
    item.seasons > 0
  ) {
    const seasons = `${number(item.seasons)} ${item.seasons === 1 ? 'season' : 'seasons'}`
    return `${catalogTorrentCount(item.torrents)} · ${seasons} (${formatCatalogRate(item.torrents_per_season, 'season')})`
  }
  return undefined
}
