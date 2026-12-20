import { QUERY_KEYS } from '@/lib/query-keys'
import { ApiError, queryClient } from '@/lib/api'
import { fetchSecrets } from '@/lib/use-shared-queries'

export async function fetchLatestSecret(reference: string, missingMessage: string) {
  const latest = await fetchSecrets()
  const selected = latest.items?.find((secret) => secret.name === reference)
  if (!selected) throw new ApiError(404, missingMessage)
  await queryClient.cancelQueries({ queryKey: QUERY_KEYS.secrets })
  queryClient.setQueryData(QUERY_KEYS.secrets, latest)
  return selected
}
