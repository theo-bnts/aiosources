import type { ProviderJSON, ProviderPath } from '@/features/sources/lib/provider-json'

export function isConfiguredPath(document: ProviderJSON, path: ProviderPath): boolean {
  const kind = document.kindIn(path)
  return kind !== undefined && kind !== 'null'
}
