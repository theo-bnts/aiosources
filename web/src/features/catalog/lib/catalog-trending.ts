import {
  catalogCardSubtitle,
  catalogCardSummary,
  catalogCategories,
  catalogMetricLabel,
  catalogMetricTitle,
  catalogPrimaryYear,
  type CatalogCardKind,
  type CatalogCategoryID,
} from '../../../lib/catalog-cards.ts'

export type TrendingPeriod = 'day' | 'week' | 'month' | 'quarter' | 'year'

export type TrendingCategoryID = CatalogCategoryID

export const defaultTrendingPeriod: TrendingPeriod = 'week'

export const trendingPeriods: readonly { value: TrendingPeriod; label: string }[] = [
  { value: 'day', label: 'Past day' },
  { value: 'week', label: 'Past week' },
  { value: 'month', label: 'Past month' },
  { value: 'quarter', label: 'Past quarter' },
  { value: 'year', label: 'Past year' },
]

export const trendingCategories = catalogCategories

export type CatalogTrendingItem = {
  id: number
  type: CatalogCardKind
  title: string
  years: number[]
  cover?: string
  torrents: number
  episodes?: number
  seasons?: number
  torrents_per_episode?: number
  torrents_per_season?: number
  artists?: string[]
  authors?: string[]
  vendor?: string
  music_type?: string
}

export type CatalogTrendingCategory = {
  id: TrendingCategoryID
  items: CatalogTrendingItem[]
}

export type CatalogTrending = {
  period: TrendingPeriod
  categories: CatalogTrendingCategory[]
}

export function parseTrendingPeriod(value: string | null): TrendingPeriod {
  if (value && trendingPeriods.some((option) => option.value === value)) {
    return value as TrendingPeriod
  }
  return defaultTrendingPeriod
}

export function trendingPeriodLabel(period: TrendingPeriod): string {
  return trendingPeriods.find((option) => option.value === period)?.label ?? 'Past week'
}

export const trendingPrimaryYear = catalogPrimaryYear
export const trendingItemSubtitle = catalogCardSubtitle
export const trendingItemSummary = catalogCardSummary
export const trendingMetricLabel = catalogMetricLabel
export const trendingMetricTitle = catalogMetricTitle

export function formatTrendingMeta(item: CatalogTrendingItem): string {
  return [trendingItemSubtitle(item), trendingItemSummary(item), trendingMetricLabel(item)]
    .filter(Boolean)
    .join(' · ')
}
