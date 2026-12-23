import { QUERY_KEYS } from '@/lib/query-keys'
import { useMemo } from 'react'
import { useQuery } from '@tanstack/react-query'

import { api, AUTO_REFRESH_INTERVAL } from '@/lib/api'
import type { RemoteCatalog } from '@/features/connections/lib/catalog-types'
import type { Items } from '@/lib/types'
import { matchingSourceStates } from '@/features/sources/lib/provider-state'
import { useListFilters } from '@/components/list-filters'
import { compareListNames } from '@/lib/list-view'

export function useRemoteList() {
  const remotes = useQuery({
    queryKey: QUERY_KEYS.remotes,
    queryFn: ({ signal }) => api<Items<RemoteCatalog>>('/remotes', { signal }),
    refetchInterval: AUTO_REFRESH_INTERVAL,
  })
  const filters = useListFilters()
  const items = useMemo(
    () => [...(remotes.data?.items ?? [])].sort(compareListNames),
    [remotes.data],
  )
  const visible = items.filter(
    (remote) =>
      filters.matchesItem(remote.id, remote.name, remote.id) &&
      filters.matchesState(...matchingSourceStates(remote)),
  )
  const filtered = Boolean(filters.query || filters.selection || filters.state)
  return { remotes, filters, items, visible, filtered }
}
