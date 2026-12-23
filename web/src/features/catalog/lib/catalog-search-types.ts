import type { DebridService } from '@/lib/debrid-providers'
import type { VirusTotalEligibility } from '@/lib/virustotal-types'
export type CatalogTitle = {
  ranking?: { precision: number; relevance: number; year: number }
  id: number
  type: 'movie' | 'tv' | 'book' | 'game' | 'software' | 'music'
  igdb?: string
  platforms?: { id: number; name: string; slug: string }[]
  software_key?: string
  vendor?: string
  software_platforms?: string[]
  description?: string
  license?: string
  latest_version?: string
  nvd_cpe?: string
  winget_id?: string
  homebrew_cask?: string
  cover?: string
  openlibrary?: string
  authors?: string[]
  musicbrainz?: string
  artists?: string[]
  music_type?: string
  labels?: string[]
  discogs_ids?: string[]
  wikidata_id?: string
  title: string
  years: number[]
  tmdb: string
  imdb: string
  releases: number
  episodes?: number
  season_count?: number
  torrents_per_episode?: number
  torrents_per_season?: number
  providers: string[]
  seasons: number[] | null
  selection: CatalogSelection
}
export type CatalogSelection = {
  season?: number
  episode?: number
  file?: string
}
export type CatalogAvailability = {
  service: DebridService
  state: 'cached' | 'uncached' | 'checking' | 'unknown' | 'unavailable' | 'invalid'
  can_add: boolean
  file_count?: number
  archive_available?: boolean
  archive_reason?: string
  filename?: string
  size?: number
}
export type CatalogSeeders = {
  state: 'known' | 'checking' | 'unknown'
  seeders?: number
  leechers?: number
}
export type CatalogAvailabilityItem = {
  occurrence_id: string
  download_token?: string
  skip_availability?: boolean
}
export type CatalogReleaseAvailability = {
  occurrence_id: string
  service: CatalogAvailability
}
export type CatalogReleaseSeeders = {
  occurrence_id: string
  seeders: CatalogSeeders
}
export type CatalogAvailabilityUpdate = {
  updates?: CatalogReleaseAvailability[]
  seeder_updates?: CatalogReleaseSeeders[]
  service_errors?: Record<string, string>
  done?: boolean
}
export type CatalogRelease = {
  download_token?: string
  provider_name?: string
  fingerprint: string
  occurrence_id: string
  provider: string
  title: string
  size: number
  published_at?: string
  languages: string[]
  presentation?: { highlights?: string[]; language?: string; details: string[] }
  services: CatalogAvailability[]
  seeders?: CatalogSeeders
}
export type CatalogDownload = {
  files?: { path: string; size: number }[]
  archive?: boolean
  archive_available?: boolean
  archive_reason?: string
  file_count?: number
  url_valid_seconds?: number
  status: 'ready' | 'pending'
  url?: string
  delivery?: 'relay' | 'direct'
  filename?: string
  size?: number
  media_type?: string
  scan?: VirusTotalEligibility
  operation_id: string
  preparation_id?: string
}
