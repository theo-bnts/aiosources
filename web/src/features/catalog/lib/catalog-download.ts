import type {
  CatalogAvailability,
  CatalogDownload,
  CatalogRelease,
  CatalogSelection,
} from './catalog-search-types.ts'
import { bytes, number } from '../../../lib/format.ts'

export type CatalogDownloadActionKind = 'archive' | 'file' | 'choose' | 'add' | 'check'

export type CatalogDownloadIntent = {
  allowUncached: boolean
  allFiles?: boolean
  resetSelection?: boolean
  file?: string
  action: CatalogDownloadActionKind
}

export type CatalogArchiveFeedback = {
  available?: boolean
  reason?: string
}

export function totalCatalogFileSize(files: ReadonlyArray<{ size: number }>): number {
  let total = 0
  for (const file of files) {
    if (Number.isFinite(file.size) && file.size > 0) total += file.size
  }
  return total
}

export function resolveCatalogArchiveState(
  service: Pick<CatalogAvailability, 'file_count' | 'archive_available' | 'archive_reason'>,
  files: ReadonlyArray<{ path?: string; size: number }>,
  feedback: CatalogArchiveFeedback,
  ready?: Pick<CatalogDownload, 'file_count' | 'archive' | 'size'> | null,
): {
  fileCount: number
  totalSize: number
  archiveAvailable: boolean
  archiveReason: string | undefined
} {
  const fileCount =
    files.length > 1
      ? files.length
      : ready?.file_count && ready.file_count > 1
        ? ready.file_count
        : (service.file_count ?? 0)
  const totalSize = files.length > 1 ? totalCatalogFileSize(files) : 0
  const archiveAvailable =
    feedback.available !== undefined ? feedback.available : Boolean(service.archive_available)
  const archiveReason = feedback.reason ?? service.archive_reason
  return { fileCount, totalSize, archiveAvailable, archiveReason }
}

export function archiveDownloadTitle(fileCount: number, totalSize?: number): string {
  const countText =
    fileCount > 1
      ? `Download all ${number(fileCount)} files as a .zip archive`
      : 'Download all files as a .zip archive'
  return totalSize && totalSize > 0 ? `${countText} (${bytes(totalSize)})` : countText
}

export function buildCatalogDownloadRequest(params: {
  visitor: boolean
  workID: string
  release: Pick<CatalogRelease, 'download_token' | 'occurrence_id' | 'fingerprint'>
  service: CatalogAvailability['service']
  selection: CatalogSelection & { all_files?: boolean }
  operationID?: string
  preparationID?: string
  preparationOperationID?: string
  intent: CatalogDownloadIntent
}): { path: string; body: Record<string, unknown> } {
  const {
    visitor,
    workID,
    release,
    service,
    selection,
    operationID,
    preparationID,
    preparationOperationID,
    intent,
  } = params
  const baseSelection: Record<string, unknown> = {}
  if (selection.season !== undefined) baseSelection.season = selection.season
  if (selection.episode !== undefined) baseSelection.episode = selection.episode

  const filePayload: Record<string, unknown> = {}
  if (intent.file) {
    filePayload.file = intent.file
  } else if (intent.allFiles) {
    filePayload.all_files = true
  } else if (intent.resetSelection) {
    filePayload.all_files = false
  }

  if (visitor) {
    if (preparationID && !intent.allowUncached) {
      return {
        path: `/catalog/${workID}/download`,
        body: { preparation_id: preparationID, ...filePayload },
      }
    }
    return {
      path: `/catalog/${workID}/download`,
      body: {
        ...baseSelection,
        ...(intent.file ? { file: intent.file } : {}),
        ...(intent.allFiles ? { all_files: true } : {}),
        download_token: release.download_token,
        service,
        allow_uncached: intent.allowUncached,
      },
    }
  }

  const continuation = operationID || (!intent.allowUncached ? preparationOperationID : '')
  if (continuation) {
    return {
      path: `/operations/${encodeURIComponent(continuation)}/download`,
      body: filePayload,
    }
  }
  return {
    path: `/catalog/${workID}/download`,
    body: {
      ...baseSelection,
      ...(intent.file ? { file: intent.file } : {}),
      ...(intent.allFiles ? { all_files: true } : {}),
      occurrence_id: release.occurrence_id,
      fingerprint: release.fingerprint,
      service,
      allow_uncached: intent.allowUncached,
    },
  }
}
