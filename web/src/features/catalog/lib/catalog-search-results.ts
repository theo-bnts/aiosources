import {
  catalogCategoryByGroup,
  type CatalogCardFrame,
  type CatalogCategoryID,
} from '../../../lib/catalog-cards.ts'
import { catalogMediaTypes } from '../../connections/lib/connection-options.ts'

export const DEFAULT_SEARCH_RAIL_LIMIT = 50
export const MAX_SEARCH_RAIL_LIMIT = 200

export type CatalogSearchCategoryRequest = {
  id: CatalogCategoryID | 'catalog'
  label: string
  frame: CatalogCardFrame
  type: string
}

export function nextSearchRailLimit(current: number, step = DEFAULT_SEARCH_RAIL_LIMIT): number {
  const safeCurrent = Number.isFinite(current) && current > 0 ? current : 0
  const safeStep = Number.isFinite(step) && step > 0 ? step : DEFAULT_SEARCH_RAIL_LIMIT
  return Math.min(MAX_SEARCH_RAIL_LIMIT, safeCurrent + safeStep)
}

export function catalogSearchCategories(type: string): CatalogSearchCategoryRequest[] {
  const selected = type ? [...new Set(type.split(',').map((value) => value.trim()))] : []
  const valid = selected.every((value) =>
    catalogMediaTypes.some((option) => option.value === value),
  )
  if (!valid) {
    return [{ id: 'catalog', label: 'Catalog', frame: 'portrait', type }]
  }
  const groups = [...new Set(catalogMediaTypes.map((option) => option.group || 'Catalog'))]
  return groups.flatMap((group) => {
    const values = catalogMediaTypes
      .filter(
        (option) =>
          (option.group || 'Catalog') === group &&
          (!selected.length || selected.includes(option.value)),
      )
      .map((option) => option.value)
    if (!values.length) return []
    const spec = catalogCategoryByGroup(group)
    return [{ id: spec.id, label: spec.label, frame: spec.frame, type: values.join(',') }]
  })
}
