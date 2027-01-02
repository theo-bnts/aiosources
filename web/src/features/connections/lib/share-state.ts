import { QUERY_KEYS } from '@/lib/query-keys'
import { useListFilters } from '@/components/list-filters'
import { catalogShareState } from '@/features/connections/lib/catalog-display'
import { useQuery } from '@tanstack/react-query'
import { api, AUTO_REFRESH_INTERVAL } from '@/lib/api'
import {
  savedCatalogEntities,
  savedStremioPreferences,
  savedTorznabPreferences,
} from '@/features/connections/lib/saved-options'
import type {
  CatalogShare,
  CatalogShares,
  ConnectionFormat,
} from '@/features/connections/lib/catalog-types'

export function shareBody(share: CatalogShare) {
  return {
    format: share.format,
    catalog_entities: savedCatalogEntities(share.catalog_entities),
    media_types: share.media_types,
    stream_preferences: share.stream_preferences
      ? savedStremioPreferences(share.stream_preferences)
      : null,
    torznab_preferences: share.torznab_preferences
      ? savedTorznabPreferences(share.torznab_preferences)
      : null,
    name: share.name,
    enabled: share.enabled,
    scope: share.scope,
    source_ids: share.source_ids,
    fields: share.fields,
    revision: share.revision,
    expires_at: share.expires_at,
    requests_per_minute: share.requests_per_minute,
    max_concurrent_downloads: share.max_concurrent_downloads,
  }
}

export function shareExpired(share: CatalogShare) {
  return catalogShareState(share) === 'expired'
}

export const accessStates = [
  { value: 'enabled', label: 'Enabled' },
  { value: 'disabled', label: 'Disabled' },
  { value: 'expired', label: 'Expired' },
]

export function matchesShareFilters(
  share: CatalogShare,
  filters: ReturnType<typeof useListFilters>,
) {
  return (
    filters.matchesItem(share.id, share.name, share.id) &&
    filters.matchesState(catalogShareState(share))
  )
}

export function connectionEndpoint(format: ConnectionFormat) {
  return format === 'stremio'
    ? '/stremio/connections'
    : format === 'torznab'
      ? '/torznab/endpoints'
      : '/shares'
}

export function useShares(format: ConnectionFormat) {
  const endpoint = connectionEndpoint(format)
  return useQuery({
    queryKey: [...QUERY_KEYS.shares, format],
    queryFn: ({ signal }) => api<CatalogShares>(endpoint, { signal }),
    refetchInterval: AUTO_REFRESH_INTERVAL,
  })
}
