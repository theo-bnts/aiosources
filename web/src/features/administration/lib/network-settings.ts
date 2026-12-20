import { QUERY_KEYS } from '@/lib/query-keys'
import { useMutation, useQuery } from '@tanstack/react-query'
import {
  api,
  AUTO_REFRESH_INTERVAL,
  commitRevisionQueryData,
  queryClient,
  refreshData,
} from '@/lib/api'
import type { NetworkSettings } from '@/features/administration/lib/network-types'

export function useNetworkSettings() {
  return useQuery({
    queryKey: QUERY_KEYS.networkSettings,
    queryFn: ({ signal }) => api<NetworkSettings>('/settings/network', { signal }),
    refetchInterval: AUTO_REFRESH_INTERVAL,
  })
}

export function useSaveNetwork(onSaved?: () => void) {
  return useNetworkMutation<NetworkSettings>({ settings: (value) => value, onSaved })
}

export function useNetworkMutation<T>({
  settings,
  onSaved,
  onError,
}: {
  settings: (submitted: T) => NetworkSettings
  onSaved?: (latest: NetworkSettings, submitted: T) => void
  onError?: (error: Error, submitted: T) => void
}) {
  return useMutation({
    mutationFn: (submitted: T) =>
      api<NetworkSettings>('/settings/network', {
        method: 'PUT',
        body: JSON.stringify(settings(submitted)),
      }),
    onMutate: () => queryClient.cancelQueries({ queryKey: QUERY_KEYS.networkSettings }),
    onSuccess: async (result, submitted) => {
      const latest = await commitRevisionQueryData(QUERY_KEYS.networkSettings, result)
      onSaved?.(latest, submitted)
      void queryClient.invalidateQueries({ queryKey: QUERY_KEYS.networkIncomingStatus })
      void refreshData()
    },
    onError: (error, submitted) => {
      onError?.(error, submitted)
      void queryClient.invalidateQueries({ queryKey: QUERY_KEYS.networkSettings })
    },
  })
}
