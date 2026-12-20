import type { ProviderJSON, ProviderPath } from '@/features/sources/lib/provider-json'
import { isJSONAdapter } from '@/features/sources/lib/source-adapters'

export function isConfiguredPath(document: ProviderJSON, path: ProviderPath): boolean {
  const kind = document.kindIn(path)
  return kind !== undefined && kind !== 'null'
}

export function supportsMetadataEnrichment(document: ProviderJSON): boolean {
  return (
    isJSONAdapter(document.get('adapter')) &&
    document.getIn(['http', 'catalog']) !== true &&
    document.kindIn(['traversal', 'id_recovery']) === 'object' &&
    document.lengthIn(['traversal', 'enrich_fields']) > 0
  )
}
