import { QUERY_KEYS } from '@/lib/query-keys'
import { useMutation, useQuery } from '@tanstack/react-query'
import { api, AUTO_REFRESH_INTERVAL, queryClient } from '@/lib/api'
import type { VirusTotalSettings, VirusTotalSettingsResponse } from '@/lib/virustotal-types'

export function useVirusTotalSettings(enabled = true) {
  return useQuery({
    queryKey: QUERY_KEYS.virustotalSettings,
    queryFn: ({ signal }) =>
      api<VirusTotalSettingsResponse>('/settings/security/virustotal', { signal }),
    refetchInterval: AUTO_REFRESH_INTERVAL,
    enabled,
  })
}

export function useSaveVirusTotal(onSaved?: (data: VirusTotalSettingsResponse) => void) {
  return useMutation({
    mutationFn: (settings: VirusTotalSettings) =>
      api<VirusTotalSettingsResponse>('/settings/security/virustotal', {
        method: 'PUT',
        body: JSON.stringify(settings),
      }),
    onMutate: () => queryClient.cancelQueries({ queryKey: QUERY_KEYS.virustotalSettings }),
    onSuccess: (result) => {
      queryClient.setQueryData(QUERY_KEYS.virustotalSettings, result)
      onSaved?.(result)
    },
    onError: () => void queryClient.invalidateQueries({ queryKey: QUERY_KEYS.virustotalSettings }),
  })
}

export function useClearVirusTotalCache() {
  return useMutation({
    mutationFn: () =>
      api<{ removed: number }>('/settings/security/virustotal/cache/clear', {
        method: 'POST',
      }),
    onSuccess: () =>
      void queryClient.invalidateQueries({ queryKey: QUERY_KEYS.virustotalSettings }),
  })
}
