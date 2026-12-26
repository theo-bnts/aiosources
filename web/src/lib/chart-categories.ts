import { catalogCategories } from './catalog-cards.ts'

import { chartColors, categoricalPalette, categoricalColor } from './charts.ts'

export const identificationColors = {
  matched: chartColors.positive,
  ambiguous: chartColors.warning,
  unmatched: chartColors.danger,
  pending: chartColors.info,
} as const

// The same providers appear in the entry and icon breakdowns. CaskFlow
// supplies the icons for Homebrew casks.
export const softwareSourceColors = {
  nvd: categoricalPalette[0],
  winget: categoricalPalette[1],
  homebrew: categoricalPalette[2],
  caskflow: categoricalPalette[2],
  wikidata: categoricalPalette[3],
} as const

// The order here is independent of the current ranking by size or count.
const storageCategories = ['sources', 'metadata', 'debrid', 'stremio', 'sharing', 'logs', 'access']

function stableIndex(key: string, length: number) {
  let hash = 0
  for (let i = 0; i < key.length; i++) hash = (hash * 31 + key.charCodeAt(i)) >>> 0
  return hash % length
}

export function storageCategoryColor(key: string): string {
  if (key === 'other' || key === 'overhead') return chartColors.neutral
  const index = storageCategories.indexOf(key)
  return categoricalColor(index < 0 ? stableIndex(key, categoricalPalette.length) : index)
}

export function metadataCatalogColor(type: string): string {
  const index = catalogCategories.findIndex(({ id }) => id === type)
  return categoricalColor(index < 0 ? stableIndex(type, categoricalPalette.length) : index)
}
