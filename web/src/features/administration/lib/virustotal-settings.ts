import { useMutation, useQuery } from '@tanstack/react-query'
import { api, AUTO_REFRESH_INTERVAL, queryClient } from '@/lib/api'
import type {
  VirusTotalSettings,
  VirusTotalSettingsResponse,
  VirusTotalTestResult,
} from '@/features/administration/lib/virustotal-types'

export function useVirusTotalSettings(enabled = true) {
  return useQuery({
    queryKey: ['virustotal-settings'],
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
    onMutate: () => queryClient.cancelQueries({ queryKey: ['virustotal-settings'] }),
    onSuccess: (result) => {
      queryClient.setQueryData(['virustotal-settings'], result)
      onSaved?.(result)
    },
    onError: () => void queryClient.invalidateQueries({ queryKey: ['virustotal-settings'] }),
  })
}

export function useTestVirusTotal() {
  return useMutation({
    mutationFn: (apiKeySecret: string) =>
      api<VirusTotalTestResult>('/settings/security/virustotal/test', {
        method: 'POST',
        body: JSON.stringify({ api_key_secret: apiKeySecret }),
      }),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: ['virustotal-settings'] }),
  })
}

export function useClearVirusTotalCache() {
  return useMutation({
    mutationFn: () =>
      api<{ removed: number }>('/settings/security/virustotal/cache/clear', {
        method: 'POST',
      }),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ['virustotal-settings'] }),
  })
}
