import { QUERY_KEYS } from '@/lib/query-keys'
import { useQuery } from '@tanstack/react-query'
import { api, LIVE_REFRESH_INTERVAL } from '@/lib/api'
import type { PublicInfo } from '@/features/connections/lib/public-types'

export function useVisitorConfig(trusted = false, enabled = true) {
  return useQuery({
    queryKey: trusted ? QUERY_KEYS.trustedConfig : QUERY_KEYS.publicConfig,
    queryFn: ({ signal }) =>
      api<PublicInfo>(trusted ? '/trusted/config' : '/public/config', {
        signal,
        cache: 'no-store',
      }),
    enabled,
    refetchInterval: LIVE_REFRESH_INTERVAL,
    retry: false,
  })
}
