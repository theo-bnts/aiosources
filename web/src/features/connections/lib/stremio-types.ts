import type { DebridService } from '@/lib/debrid-providers'
export type StremioResult = {
  name: string
  provider: string
  provider_name?: string
  source_id: string
  title: string
  service: 'direct' | DebridService
  cache: 'direct' | 'cached' | 'download' | 'unknown'
  filename: string
  size: number
}
export type StremioRequest = {
  origin: 'private' | 'trusted' | 'public'
  kind: 'stream' | 'manifest' | 'playback'
  service: '' | DebridService
  calls?: {
    phase: string
    duration_ms: number
    http_status: number
    error_code: string
  }[]
  id: number
  created_at: string
  media_type: string
  resource: string
  duration_ms: number
  outcome: 'results' | 'empty' | 'invalid' | 'failed' | 'cancelled' | 'busy' | 'pending'
  matched: number
  eligible: number
  invalid_hash: number
  language_excluded?: number
  wrong_episode: number
  private_unavailable: number
  file_unavailable: number
  returned: number
  truncated: boolean
  results?: StremioResult[]
}
export type StremioStatistics = {
  requests: number
  public_requests: number
  trusted_requests: number
  stream_requests: number
  manifest_requests: number
  completed: number
  empty: number
  failed: number
  results: number
  average_ms: number
  since: string | null
}
