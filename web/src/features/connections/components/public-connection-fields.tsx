import { QUERY_KEYS } from '@/lib/query-keys'
import { useQuery } from '@tanstack/react-query'
import { api, LIVE_REFRESH_INTERVAL } from '@/lib/api'
import type { PublicInfo } from '@/features/connections/lib/public-types'

export { useSessionExpired } from '@/lib/session-events'
export { useRequestController } from '@/lib/use-request-controller'
export {
  hasVisitorDebridTab,
  hasVisitorPersonalAnnounces,
  hasVisitorPersonalDebrid,
  pruneVisitorOptions,
  resolveVisitorSection,
  type PublicInfo,
  type VisitorSection,
} from '@/features/connections/lib/public-types'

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

// Clear personal inputs without resetting the controlled, non-secret filters.
export function clearPublicCredentials(form: HTMLFormElement) {
  for (const input of form.querySelectorAll<HTMLInputElement>('input[data-sensitive][name]')) {
    input.value = ''
    input.dispatchEvent(new Event('reset-sensitive'))
  }
}
