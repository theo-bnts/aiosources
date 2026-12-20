import { useQuery } from '@tanstack/react-query'
import { api, AUTO_REFRESH_INTERVAL, LIVE_REFRESH_INTERVAL } from '@/lib/api'
import { QUERY_KEYS } from '@/lib/query-keys'
import type { Controls } from '@/features/metadata/lib/types'
import type { NotificationChannel } from '@/lib/notification-types'
import type { Items, ProviderSummary, SecretInfo } from '@/lib/types'

export function useProviders(enabled = true) {
  return useQuery({
    queryKey: QUERY_KEYS.providers,
    enabled,
    queryFn: ({ signal }) => api<Items<ProviderSummary>>('/providers', { signal }),
  })
}

export function useSecrets(enabled = true) {
  return useQuery({
    queryKey: QUERY_KEYS.secrets,
    enabled,
    queryFn: ({ signal }) => api<Items<SecretInfo>>('/secrets', { signal }),
  })
}

export function useAiosourceControls(enabled = true) {
  return useQuery({
    queryKey: QUERY_KEYS.aiosourceControls,
    enabled,
    queryFn: ({ signal }) => api<Controls>('/aiosource/controls', { signal }),
    refetchInterval: (current) =>
      current.state.data?.syncing ||
      current.state.data?.matching ||
      current.state.data?.maintenance?.status === 'running'
        ? LIVE_REFRESH_INTERVAL()
        : AUTO_REFRESH_INTERVAL(),
  })
}

export function useNotificationChannels(enabled = true) {
  return useQuery({
    queryKey: QUERY_KEYS.notificationChannels,
    enabled,
    queryFn: ({ signal }) => api<Items<NotificationChannel>>('/notifications/channels', { signal }),
  })
}
