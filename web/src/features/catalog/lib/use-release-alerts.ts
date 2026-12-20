import { QUERY_KEYS } from '@/lib/query-keys'
import { useQuery } from '@tanstack/react-query'
import { api } from '@/lib/api'
import type { ReleaseAlert } from '@/lib/notification-types'
import type { Items } from '@/lib/types'

export function useReleaseAlerts({
  trusted,
  language,
  enabled = true,
  refetchInterval,
}: {
  trusted: boolean
  language: string
  enabled?: boolean
  refetchInterval?: number | false | (() => number | false)
}) {
  return useQuery({
    queryKey: [...(trusted ? QUERY_KEYS.trustedAlerts : QUERY_KEYS.alerts), language],
    enabled,
    queryFn: ({ signal }) =>
      api<Items<ReleaseAlert>>(
        `${trusted ? '/trusted/alerts' : '/alerts'}?language=${encodeURIComponent(language)}`,
        { signal },
      ),
    ...(refetchInterval !== undefined ? { refetchInterval } : {}),
  })
}
