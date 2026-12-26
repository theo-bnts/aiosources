import type { BookStatus, GameStatus, MusicStatus, SoftwareStatus, Status } from './types'

export function metadataSyncLabel(
  status: Pick<
    Status['status'],
    'pending' | 'last_sync' | 'sync_error' | 'applied_through' | 'recovery_started_at'
  >,
  running: boolean,
  automatic = true,
  recovery = false,
): string {
  if (recovery || status.recovery_started_at)
    return running ? 'Recovering catalog' : 'Recovery pending'
  if (status.sync_error && !running) return 'Retry pending'
  if (status.pending > 0) return running ? 'Applying changes' : 'Changes pending'
  if (!automatic && !running) return 'Automatic updates disabled'
  if (!status.last_sync && !status.applied_through)
    return running ? 'Importing catalog' : 'Not started'
  if (running) return 'Checking changes'
  return status.applied_through ? 'Following changes' : 'Preparing change tracking'
}

// New filters leave the previous catalog in place until an update is started by hand.
function waitsForManualUpdate(
  status: BookStatus | GameStatus | SoftwareStatus | MusicStatus,
  automatic: boolean,
) {
  return !automatic && !status.running && !status.complete && status.works > 0
}

export function bookSyncLabel(status: BookStatus, automatic = true): string {
  if (waitsForManualUpdate(status, automatic)) return 'Update needed'
  if (!status.complete)
    return status.running
      ? 'Importing catalog'
      : status.position > 0
        ? 'Import interrupted'
        : 'Not started'
  if (status.needs_export) return 'Waiting for a newer export'
  if (status.error && !status.running) return 'Retry pending'
  if (status.catching_up) return status.running ? 'Catching up' : 'Catch-up pending'
  if (status.pending > 0) return status.running ? 'Applying changes' : 'Changes pending'
  if (!automatic && !status.running) return 'Automatic updates disabled'
  if (status.running) return 'Checking changes'
  return status.changes_through ? 'Following changes' : 'Preparing change tracking'
}

export function softwareSyncLabel(status: SoftwareStatus, automatic = true): string {
  if (status.running) {
    if (status.phase === 'recovery') return 'Recovering catalog'
    if (status.phase === 'nvd_meta') return 'Checking NVD feed'
    if (status.phase === 'nvd_dump') return 'Importing NVD CPE snapshot'
    if (status.phase === 'nvd_incremental') return 'Applying NVD CPE updates'
    if (status.phase === 'winget') return 'Importing WinGet packages'
    if (status.phase === 'homebrew') return 'Importing Homebrew Casks'
    if (status.phase === 'caskflow_icons') return 'Importing CaskFlow icons'
    if (status.phase === 'winget_icons') return 'Importing WinGet icons'
    if (status.phase === 'wikidata_icons') return 'Importing Wikidata icons'
    if (status.phase === 'merging' || status.phase === 'projecting' || status.phase === 'cleanup')
      return 'Building software catalog'
    return 'Importing catalog'
  }
  if (waitsForManualUpdate(status, automatic)) return 'Update needed'
  if (!status.complete) return status.position > 0 ? 'Import interrupted' : 'Not started'
  if (status.needs_full_import) return 'Update incomplete'
  if (status.error) return 'Retry pending'
  if (!automatic) return 'Automatic updates disabled'
  return status.last_sync ? 'Following updates' : 'Not started'
}

export function musicSyncLabel(status: MusicStatus, automatic = true): string {
  if (status.schema_unsupported) return 'Update required (new schema)'
  if (status.running) {
    if (status.phase === 'recovery') return 'Recovering catalog'
    if (status.phase === 'covers') return 'Importing cover index'
    if (status.phase === 'projecting') return 'Building music catalog'
    if (status.phase === 'cleanup') return 'Pruning obsolete music entries'
    if (status.phase === 'replication') return 'Applying Live Data Feed'
    return 'Importing catalog'
  }
  if (status.needs_export && !status.recovery_reason) return 'Import interrupted'
  if (status.needs_export) return 'Full export recovery pending'
  if (waitsForManualUpdate(status, automatic)) return 'Update needed'
  if (!status.complete) return status.position > 0 ? 'Import interrupted' : 'Not started'
  if (status.error) return 'Retry pending'
  if (!automatic) return 'Automatic updates disabled'
  if (status.live_enabled && status.replication_sequence > 0) return 'Following Live Data Feed'
  return status.snapshot ? 'Following full exports' : 'Not started'
}

export function musicRecoveryMessage(status?: MusicStatus): string | undefined {
  if (!status?.needs_export || status.running || status.schema_unsupported || status.error) return
  if (status.recovery_reason)
    return 'A complete MusicBrainz export is needed to continue updates. Existing music information remains available.'
  return 'The next update will retry the unfinished MusicBrainz export.'
}

export function gameSyncLabel(status: GameStatus, automatic = true): string {
  if (waitsForManualUpdate(status, automatic)) return 'Update needed'
  if (!status.complete)
    return status.running
      ? 'Importing catalog'
      : status.pending
        ? 'Import interrupted'
        : 'Not started'
  if (status.running) return 'Checking changes'
  if (status.error) return 'Retry pending'
  if (status.pending) return 'Changes pending'
  if (!automatic) return 'Automatic updates disabled'
  return status.changes_through ? 'Following changes' : 'Preparing change tracking'
}

export function softwareRecoveryMessage(status?: SoftwareStatus): string | undefined {
  if (!status?.needs_full_import || status.running) return
  return 'The next software update will finish reading the missing sources. Existing entries remain searchable.'
}
