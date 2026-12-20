import { useQuery } from '@tanstack/react-query'
import { api, AUTO_REFRESH_INTERVAL, LIVE_REFRESH_INTERVAL } from '@/lib/api'
import { QUERY_KEYS } from '@/lib/query-keys'
import type { Controls } from './types'

export function useAiosourceControls({ enabled = true, live = false } = {}) {
  return useQuery({
    queryKey: QUERY_KEYS.aiosourceControls,
    enabled,
    queryFn: ({ signal }) => api<Controls>('/aiosource/controls', { signal }),
    refetchInterval: (current) =>
      live ||
      current.state.data?.syncing ||
      current.state.data?.matching ||
      current.state.data?.maintenance?.status === 'running'
        ? LIVE_REFRESH_INTERVAL()
        : AUTO_REFRESH_INTERVAL(),
  })
}
