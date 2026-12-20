import { useQuery } from '@tanstack/react-query'
import { api, COLLECTION_REFRESH_INTERVAL } from '@/lib/api'
import { QUERY_KEYS } from '@/lib/query-keys'
import type { CollectionOverview } from './collection-types'

export function useCollectionOverview({ enabled = true, refresh = false } = {}) {
  return useQuery({
    queryKey: QUERY_KEYS.collectionSettings,
    queryFn: ({ signal }) => api<CollectionOverview>('/settings/collections', { signal }),
    enabled,
    refetchInterval: refresh ? COLLECTION_REFRESH_INTERVAL : false,
  })
}
