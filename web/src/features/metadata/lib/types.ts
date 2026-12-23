import type {
  CorrespondenceRule,
  CorrespondenceConfidence,
} from '../../../lib/contracts.generated.ts'
import type { CatalogCardKind, CatalogCategoryID } from '@/lib/catalog-cards'

export type { CorrespondenceRule, CorrespondenceConfidence }

export type Tracker = { private: boolean; announce_secret: string }
export type Config = {
  revision: number
  igdb_client_id_secret: string
  igdb_secret: string
  igdb_enabled: boolean
  igdb_minutes: number
  igdb_requests_per_second: number
  igdb_reconcile_days: number
  software_enabled: boolean
  software_minutes: number
  software_nvd_secret: string
  software_include_nvd: boolean
  software_exclude_plugins: boolean
  software_include_os: boolean
  software_include_icons: boolean
  software_platforms: string[]
  tmdb_secret: string
  alldebrid_secret: string
  torbox_secret: string
  debridlink_secret: string
  deepbrid_secret: string
  premiumize_secret: string
  realdebrid_secret: string
  auto_sync: boolean
  auto_match: boolean
  auto_cache: boolean
  auto_seeders: boolean
  openlibrary_enabled: boolean
  openlibrary_minutes: number
  openlibrary_relevant_only: boolean
  openlibrary_languages: string[]
  musicbrainz_enabled: boolean
  musicbrainz_minutes: number
  musicbrainz_secret: string
  musicbrainz_official_only: boolean
  musicbrainz_exclude_spoken: boolean
  musicbrainz_include_covers: boolean
  musicbrainz_types: string[]
  musicbrainz_languages: string[]
  sync_minutes: number
  match_seconds: number
  tmdb_requests_per_second: number
  cache_minutes: number
  response_seconds: number
  trackers: Record<string, Tracker>
}
export type BookStatus = {
  snapshot_at: string | null
  last_import: string | null
  changes_through: string | null
  pending: number
  catching_up: boolean
  needs_export: boolean
  skipped: number
  filtered: number
  complete: boolean
  position: number
  imported: number
  works: number
  editions: number
  authors: number
  last_sync: string | null
  error?: string
  running: boolean
  next_update?: string | null
}
export type GameStatus = {
  main_games: number
  dlc: number
  expansions: number
  pending: boolean
  running: boolean
  complete: boolean
  works: number
  processed: number
  total: number
  phase: string
  last_sync: string | null
  changes_through: string | null
  last_reconciliation: string | null
  next_update: string | null
  retry_at: string | null
  error?: string
}
export type SoftwareStatus = {
  running: boolean
  complete: boolean
  phase: string
  works: number
  nvd_entries: number
  winget_entries: number
  homebrew_entries: number
  icons: number
  icons_indexed: number
  winget_icons_indexed: number
  caskflow_icons_indexed: number
  imported: number
  position: number
  filtered: number
  skipped: number
  nvd_snapshot?: string
  nvd_snapshot_at: string | null
  nvd_changes_through: string | null
  winget_synced_at: string | null
  homebrew_synced_at: string | null
  icons_synced_at: string | null
  winget_icons_synced_at: string | null
  caskflow_icons_synced_at: string | null
  last_import: string | null
  last_sync: string | null
  next_update: string | null
  retry_at: string | null
  nvd_key_configured: boolean
  needs_full_import: boolean
  recovery_reason?: string
  error?: string
}
export type MusicStatus = {
  running: boolean
  complete: boolean
  phase: string
  selection: string
  snapshot: string
  snapshot_at: string | null
  works: number
  releases: number
  artists: number
  labels: number
  covers: number
  imported: number
  position: number
  filtered: number
  skipped: number
  last_import: string | null
  last_sync: string | null
  changes_through: string | null
  last_packet_at: string | null
  next_update: string | null
  retry_at: string | null
  replication_sequence: number
  schema_sequence: number
  live_enabled: boolean
  needs_export: boolean
  recovery_reason?: string
  schema_unsupported: boolean
  error?: string
}
export type Status = {
  games?: GameStatus
  software?: SoftwareStatus
  books?: BookStatus
  music?: MusicStatus
  maintenance?: {
    scope:
      'books' | 'videos' | 'games' | 'software' | 'music' | 'metadata' | 'mapping' | 'cache' | ''
    status: 'running' | 'succeeded' | 'failed' | ''
    phase?: 'stopping' | 'resetting'
    error?: string
    finished_at?: string
  }
  config: Config
  status: {
    works: number
    video_works: number
    matched: number
    matched_by_type: Record<CatalogCategoryID, number>
    ambiguous: number
    unmatched: number
    matching_pending: number
    correspondences_pending: number
    correspondence_groups: number
    correspondence_members: number
    correspondence_enriched: number
    pending: number
    cleanup_pending: number
    cleanup_failed: number
    last_sync: string | null
    last_match: string | null
    sync_error: string
    inventory_date: string
    applied_through: string | null
    recovery_started_at: string | null
  }
  syncing: boolean
  matching: boolean
  automation: {
    updates: 'disabled' | 'missing_token' | 'running' | 'scheduled' | 'retry' | 'due'
    next_update: string | null
    identification:
      'disabled' | 'waiting_information' | 'pending' | 'up_to_date' | 'running' | 'scheduled'
    next_identification: string | null
  }
  error: string
  matching_error?: string
  recovery_required: boolean
}

export type Controls = Omit<Status, 'status'> & {
  status: Pick<
    Status['status'],
    'cleanup_pending' | 'cleanup_failed' | 'last_sync' | 'last_match' | 'sync_error'
  > & {
    has_information: boolean
    release_alerts: Record<string, number>
  }
}

export type GameInformation = {
  games: GameStatus
  igdb_enabled: boolean
  maintenance?: Status['maintenance']
}

export type SoftwareInformationStatus = {
  software: SoftwareStatus
  software_enabled: boolean
  maintenance?: Status['maintenance']
}

export type MusicInformationStatus = {
  music: MusicStatus
  musicbrainz_enabled: boolean
  maintenance?: Status['maintenance']
}

export type BookInformation = {
  books: BookStatus
  openlibrary_enabled: boolean
  maintenance?: Status['maintenance']
}

export type DebridControls = {
  config: Config
  cleanup: { pending: number; failed: number }
  syncing: boolean
  matching: boolean
  maintenance?: Status['maintenance']
}

export type VideoSchedule = Pick<Status, 'maintenance' | 'syncing' | 'recovery_required'> & {
  auto_sync: boolean
  next_update: string | null
  status: Pick<
    Status['status'],
    | 'pending'
    | 'last_sync'
    | 'sync_error'
    | 'inventory_date'
    | 'applied_through'
    | 'recovery_started_at'
  >
}

export type MatchDiagnostic = {
  occurrence_id: string
  provider_id: string
  source_id: string
  title: string
  status: 'matched' | 'ambiguous' | 'unmatched' | 'pending'
  reason: string
  imdb: string
  work_type?: CatalogCardKind
  work_title?: string
  work_years?: number[]
  updated_at: string | null
}

export type ReleaseCorrespondenceGroup = {
  id: number
  scope: 'work' | 'hash'
  scope_key: string
  work_id?: number | null
  work_type?: string
  work_title?: string
  imdb?: string
  tmdb?: string
  match_rule: CorrespondenceRule
  match_key: string
  confidence: CorrespondenceConfidence
  canonical_size: number
  canonical_title: string
  member_count: number
  provider_count: number
  enriched_count: number
  providers: string[]
  propagated_audio: string[]
  propagated_subtitles: string[]
  updated_at: string
}

export type ReleaseCorrespondenceMember = {
  group_id: number
  occurrence_id: string
  provider_id: string
  source_id: string
  fingerprint: string
  title: string
  hash?: string
  size: number
  match_rule: CorrespondenceRule
  own_audio: string[]
  own_subtitles: string[]
  contributed_audio: string[]
  contributed_subtitles: string[]
}

export type ReleaseCorrespondenceExclusion = {
  occurrence_id: string
  provider_id: string
  source_id: string
  title: string
  created_at: string
}

export type ReleaseCorrespondenceDetail = {
  group: ReleaseCorrespondenceGroup
  members: ReleaseCorrespondenceMember[]
  exclusions: ReleaseCorrespondenceExclusion[]
}

export type SoftwareInformation = {
  vendor?: string
  description?: string
  license?: string
  latest_version?: string
  part?: string
  platforms?: string[]
  tags?: string[]
  languages?: string[]
  nvd_cpe?: string
  winget_id?: string
  homebrew_cask?: string
  icon_ref?: string
  has_icon?: boolean
}
export type MusicInformation = {
  primary_type?: string
  secondary_types?: string[]
  artists?: string[]
  artist_aliases?: string[]
  labels?: string[]
  catalog_numbers?: string[]
  barcodes?: string[]
  formats?: string[]
  discogs_ids?: string[]
  wikidata_id?: string
  has_cover?: boolean
}
export type ReviewWork = {
  display_title?: string
  id: number
  type: 'movie' | 'tv' | 'book' | 'game' | 'software' | 'music'
  igdb?: string
  game?: { platforms?: { id: number; name: string; slug: string }[] }
  software_key?: string
  software?: SoftwareInformation
  openlibrary?: string
  book?: { authors?: string[]; cover?: number }
  musicbrainz?: string
  music?: MusicInformation
  tmdb: string
  imdb: string
  tvdb: string
  titles: string[]
  years: number[]
  revision: number
}
export type MatchReview = {
  source_changed: boolean
  active: boolean
  revision: number
  fingerprint: string
  type: 'movie' | 'tv' | 'book' | 'game' | 'software' | 'music'
  igdb?: string
  game?: { platforms?: { id: number; name: string; slug: string }[] }
  software_key?: string
  software?: SoftwareInformation
  openlibrary?: string
  book?: { authors?: string[]; cover?: number }
  musicbrainz?: string
  music?: MusicInformation
  tmdb: string
  override_episode: boolean
  season: number | null
  episode: number | null
}
export type ReviewDetail = {
  book_evidence?: { isbn?: string; isbns?: string[]; openlibrary?: string; author?: string }
  software_evidence?: {
    software_key?: string
    winget_id?: string
    homebrew_cask?: string
    nvd_cpe?: string
    vendor?: string
    version?: string
    platforms?: string[]
    architecture?: string
  }
  music_evidence?: {
    mbid?: string
    release_mbid?: string
    discogs_id?: string
    wikidata_id?: string
    barcode?: string
    catalog_number?: string
    artist?: string
    album?: string
    label?: string
  }
  suggested_query: string
  suggested_year: number | null
  record: {
    title: string
    igdb?: string
    software_key?: string
    musicbrainz?: string
    provider: string
    source_id: string
    fingerprint: string
    imdb: string
    tmdb: string
    tvdb: string
    season: number | null
    episode: number | null
  }
  work: ReviewWork | null
  previous_work?: ReviewWork
  review: MatchReview | null
}
