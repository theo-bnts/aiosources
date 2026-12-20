import { useQuery } from '@tanstack/react-query'
import { api, AUTO_REFRESH_INTERVAL } from '@/lib/api'
import { QUERY_KEYS } from '@/lib/query-keys'
import type { NotificationChannel, NotificationChannelSummary } from '@/lib/notification-types'
import type { Items, ProviderSummary, SecretInfo, TrustedUser } from '@/lib/types'

export function fetchProviders(signal: AbortSignal) {
  return api<Items<ProviderSummary>>('/providers', { signal })
}

export function fetchSecrets(signal?: AbortSignal) {
  return api<Items<SecretInfo>>('/secrets', { signal })
}

export function useProviders(enabled = true) {
  return useQuery({
    queryKey: QUERY_KEYS.providers,
    enabled,
    queryFn: ({ signal }) => fetchProviders(signal),
  })
}

export function useSecrets(enabled = true) {
  return useQuery({
    queryKey: QUERY_KEYS.secrets,
    enabled,
    queryFn: ({ signal }) => fetchSecrets(signal),
  })
}

export function useNotificationChannels<Trusted extends boolean = false>({
  trusted,
  enabled = true,
  refresh = false,
}: { trusted?: Trusted; enabled?: boolean; refresh?: boolean } = {}) {
  return useQuery({
    queryKey: trusted ? QUERY_KEYS.trustedNotificationChannels : QUERY_KEYS.notificationChannels,
    enabled,
    queryFn: ({ signal }) =>
      api<Items<Trusted extends true ? NotificationChannelSummary : NotificationChannel>>(
        trusted ? '/trusted/notifications/channels' : '/notifications/channels',
        { signal },
      ),
    ...(refresh ? { refetchInterval: AUTO_REFRESH_INTERVAL } : {}),
  })
}

export function useTrustedUsers() {
  return useQuery({
    queryKey: QUERY_KEYS.trustedUsers,
    queryFn: ({ signal }) => api<{ items: TrustedUser[] }>('/trusted-users', { signal }),
  })
}
