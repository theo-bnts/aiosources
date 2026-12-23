import type { Provider } from '@/lib/types'
import { isJSONAdapter } from './source-adapters.ts'

// The source may be a definition being edited, so any part can be missing.
export function supportsMetadata(source: Partial<Provider> | undefined): boolean {
  return Boolean(
    isJSONAdapter(source?.adapter) &&
    !source?.http?.catalog &&
    source?.traversal?.id_recovery &&
    source.traversal.enrich_fields?.length,
  )
}

export interface CollectionSettings {
  auto_resume_interrupted?: boolean
  workers: number
  max_quota_retries: number
  max_quota_wait_seconds: number
  no_progress_requests: number
  no_progress_action: 'warn' | 'pause'
  revision: number
}

export interface CollectionOverview {
  source_running: number
  source_queued: number
  settings: CollectionSettings
  running: number
  queued: number
  capacity: number
}
