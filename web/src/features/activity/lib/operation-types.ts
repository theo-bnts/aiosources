import type { DebridService } from '@/features/debrid/lib/providers'
import type { CatalogSelection } from '@/features/catalog/lib/catalog-search-types'
export type OperationStatus = 'running' | 'succeeded' | 'failed' | 'cancelled' | 'interrupted'
export type OperationKind = 'metadata' | 'matching' | 'cache' | 'cleanup' | 'download'
export type OperationRun = {
  download?: {
    work_id: number
    input: CatalogSelection & {
      all_files?: boolean
      occurrence_id: string
      fingerprint: string
      service: DebridService
    }
  }
  id: string
  kind: OperationKind
  service: 'tmdb' | 'igdb' | 'software' | 'openlibrary' | 'musicbrainz' | 'local' | DebridService
  trigger: 'manual' | 'automatic' | 'playback' | 'public'
  resource?: string
  status: OperationStatus
  phase: string
  processed: number
  errors: number
  results: Record<string, number>
  created_at: string
  updated_at: string
  finished_at: string | null
  error?: string
}
export type OperationEvent = {
  duration_ms?: number
  http_status?: number
  error_code?: string
  id: number
  run_id: string
  phase: string
  processed: number
  errors: number
  created_at: string
}
