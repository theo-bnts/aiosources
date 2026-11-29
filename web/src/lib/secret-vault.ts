import { api, ApiError, queryClient } from '@/lib/api'
import type { Items, SecretInfo } from '@/lib/types'

export async function fetchLatestSecret(reference: string, missingMessage: string) {
  const latest = await api<Items<SecretInfo>>('/secrets')
  const selected = latest.items?.find((secret) => secret.name === reference)
  if (!selected) throw new ApiError(404, missingMessage)
  await queryClient.cancelQueries({ queryKey: ['secrets'] })
  queryClient.setQueryData(['secrets'], latest)
  return selected
}
