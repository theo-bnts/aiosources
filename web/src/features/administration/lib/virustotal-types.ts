/**
 * Pure VirusTotal scanning types and presentation helpers shared by the
 * download dialog, global background tracker, and admin settings page.
 */
import { chartColors } from '../../../lib/charts.ts'

export type VirusTotalUserOverride = 'allow' | 'deny'

export type VirusTotalSettings = {
  revision: number
  enabled: boolean
  api_key_secret: string
  max_file_mib: number
  requests_per_minute: number
  daily_limit: number
  monthly_limit: number
  cache_hours: number
  allow_admin: boolean
  allow_trusted: boolean
  allow_public: boolean
  user_overrides: Record<string, VirusTotalUserOverride>
  categories: string[]
}

export type VirusTotalQuotaStatus = {
  minute_used: number
  minute_limit: number
  minute_reset_seconds: number
  daily_used: number
  daily_limit: number
  daily_reset_at: string
  monthly_used: number
  monthly_limit: number
  monthly_reset_at: string
  cooldown_until?: string
  cooldown_reason?: string
  auth_error?: boolean
  active_scans: number
  max_concurrent_scans: number
  cached_verdicts: number
}

export type VirusTotalSettingsResponse = {
  settings: VirusTotalSettings
  quota: VirusTotalQuotaStatus
}

export type VirusTotalTestResult = {
  valid: boolean
  message: string
  duration_ms: number
  remote_daily_used?: number
  remote_daily_limit?: number
  remote_monthly_used?: number
  remote_monthly_limit?: number
  quota_api: boolean
}

export type VirusTotalStats = {
  malicious: number
  suspicious: number
  undetected: number
  harmless: number
  timeout: number
  confirmed_timeout: number
  failure: number
  type_unsupported: number
}

export type VirusTotalVerdict = 'clean' | 'suspicious' | 'malicious' | 'inconclusive'

export type VirusTotalReport = {
  sha256: string
  filename?: string
  file_size?: number
  verdict: VirusTotalVerdict
  stats: VirusTotalStats
  report_url?: string
  scanned_at: string
  cached?: boolean
}

export type VirusTotalEligibility = {
  enabled: boolean
  allowed: boolean
  available: boolean
  code?: string
  reason?: string
  max_bytes?: number
  retry_after_seconds?: number
  cached_report?: VirusTotalReport
}

export type VirusTotalScanStatus =
  | 'pending'
  | 'uploading'
  | 'queued'
  | 'analyzing'
  | 'completed'
  | 'unavailable'
  | 'failed'
  | 'canceled'

export type VirusTotalScan = {
  id: string
  status: VirusTotalScanStatus
  filename?: string
  file_size?: number
  bytes_uploaded?: number
  sha256?: string
  code?: string
  message?: string
  report?: VirusTotalReport
  started_at: string
  updated_at: string
  completed_at?: string
}

export type StartVirusTotalScanResponse = {
  scan: VirusTotalScan
  download_url: string
  url_valid_seconds: number
  status_url: string
}

export const VIRUSTOTAL_MAX_MIB = 650
export const VIRUSTOTAL_PARTIAL_COVERAGE_BYTES = 200 * 1024 * 1024
export const SCAN_FAST_POLL_MS = 1100
export const SCAN_SLOW_POLL_MS = 3500

export const virusTotalCategoryOptions = [
  { value: 'software', label: 'Software' },
  { value: 'game', label: 'Games' },
  { value: 'book', label: 'Books' },
  { value: 'music', label: 'Music' },
  { value: 'movie', label: 'Movies' },
  { value: 'tv', label: 'Series' },
  { value: 'other', label: 'Other / unclassified' },
]

export function isScanActive(status: VirusTotalScanStatus): boolean {
  return (
    status === 'pending' || status === 'uploading' || status === 'queued' || status === 'analyzing'
  )
}

export function nextScanPollDelay(statuses: readonly VirusTotalScanStatus[]): number | null {
  let hasActive = false
  for (const status of statuses) {
    if (status === 'pending' || status === 'uploading') return SCAN_FAST_POLL_MS
    if (status === 'queued' || status === 'analyzing') hasActive = true
  }
  return hasActive ? SCAN_SLOW_POLL_MS : null
}

export function shouldShowScanPill(
  scan: Pick<VirusTotalScan, 'id' | 'status'>,
  options: { dismissed?: boolean; modalScanID?: string } = {},
): boolean {
  if (options.dismissed) return false
  if (options.modalScanID === scan.id) return false
  return scan.status !== 'canceled'
}

export type ScanPollLoop = {
  schedule: (delayMs?: number) => void
  triggerNow: () => void
  stop: () => void
}

export function createScanPollLoop<TTimer = ReturnType<typeof setTimeout>>(options: {
  getStatuses: () => readonly VirusTotalScanStatus[]
  pollOnce: () => Promise<readonly VirusTotalScanStatus[]>
  setTimer?: (fn: () => void, ms: number) => TTimer
  clearTimer?: (handle: TTimer) => void
}): ScanPollLoop {
  const setTimer =
    options.setTimer ?? ((fn: () => void, ms: number) => globalThis.setTimeout(fn, ms) as TTimer)
  const clearTimer =
    options.clearTimer ??
    ((handle: TTimer) => globalThis.clearTimeout(handle as ReturnType<typeof setTimeout>))
  let stopped = false
  let inFlight = false
  let timer: TTimer | undefined

  const clear = () => {
    if (timer !== undefined) {
      clearTimer(timer)
      timer = undefined
    }
  }

  const scheduleFor = (statuses: readonly VirusTotalScanStatus[], explicitDelay?: number) => {
    if (stopped) return
    const delay = explicitDelay ?? nextScanPollDelay(statuses)
    if (delay === null) {
      clear()
      return
    }
    clear()
    timer = setTimer(() => {
      timer = undefined
      void run()
    }, delay)
  }

  const run = async () => {
    if (stopped || inFlight) return
    if (nextScanPollDelay(options.getStatuses()) === null) {
      clear()
      return
    }
    clear()
    inFlight = true
    let nextStatuses: readonly VirusTotalScanStatus[] | undefined
    try {
      nextStatuses = await options.pollOnce()
    } catch {
      /* Transient polling failures keep retrying on the next interval. */
    } finally {
      inFlight = false
      if (!stopped) scheduleFor(nextStatuses ?? options.getStatuses())
    }
  }

  return {
    schedule: (delayMs?: number) => scheduleFor(options.getStatuses(), delayMs),
    triggerNow: () => {
      if (!stopped) void run()
    },
    stop: () => {
      stopped = true
      clear()
    },
  }
}

export function scanStatsSummary(stats: VirusTotalStats) {
  const malicious = Math.max(0, stats.malicious || 0)
  const suspicious = Math.max(0, stats.suspicious || 0)
  const clean = Math.max(0, stats.undetected || 0) + Math.max(0, stats.harmless || 0)
  const unscanned =
    Math.max(0, stats.timeout || 0) +
    Math.max(0, stats.confirmed_timeout || 0) +
    Math.max(0, stats.failure || 0) +
    Math.max(0, stats.type_unsupported || 0)
  const flagged = malicious + suspicious
  const scanned = flagged + clean
  const total = scanned + unscanned
  return { malicious, suspicious, clean, unscanned, flagged, scanned, total }
}

export function buildVerdictSegments(stats: VirusTotalStats) {
  const { malicious, suspicious, clean, unscanned } = scanStatsSummary(stats)
  const segments = []
  if (malicious > 0) {
    segments.push({
      id: 'malicious',
      label: 'Malicious',
      value: malicious,
      color: chartColors.danger,
      formattedValue: `${malicious} engine${malicious === 1 ? '' : 's'}`,
    })
  }
  if (suspicious > 0) {
    segments.push({
      id: 'suspicious',
      label: 'Suspicious',
      value: suspicious,
      color: chartColors.warning,
      formattedValue: `${suspicious} engine${suspicious === 1 ? '' : 's'}`,
    })
  }
  if (clean > 0) {
    segments.push({
      id: 'clean',
      label: 'Clean',
      value: clean,
      color: chartColors.positive,
      formattedValue: `${clean} engine${clean === 1 ? '' : 's'}`,
    })
  }
  if (unscanned > 0) {
    segments.push({
      id: 'unscanned',
      label: 'Not scanned',
      value: unscanned,
      color: chartColors.neutralSoft,
      formattedValue: `${unscanned} engine${unscanned === 1 ? '' : 's'}`,
      detail: 'Timed out or unsupported file type',
    })
  }
  return segments
}

export function verdictPresentation(verdict: VirusTotalVerdict): {
  label: string
  headline: string
  badgeVariant: 'success' | 'warning' | 'destructive' | 'secondary'
} {
  switch (verdict) {
    case 'clean':
      return { label: 'Safe', headline: 'No threats detected', badgeVariant: 'success' }
    case 'suspicious':
      return {
        label: 'Suspicious',
        headline: 'Suspicious detections',
        badgeVariant: 'warning',
      }
    case 'malicious':
      return {
        label: 'Unsafe',
        headline: 'Threats detected',
        badgeVariant: 'destructive',
      }
    default:
      return {
        label: 'Inconclusive',
        headline: 'Not enough engine results',
        badgeVariant: 'secondary',
      }
  }
}

export function isArchiveFilename(filename?: string): boolean {
  if (!filename) return false
  return /\.(zip|rar|7z|tar\.gz|tgz|tar\.xz|cab|iso)$/i.test(filename.trim())
}

export function reportCautionNote(report: VirusTotalReport): string | null {
  if ((report.file_size ?? 0) > VIRUSTOTAL_PARTIAL_COVERAGE_BYTES) {
    return 'Large file (> 200 MB): some antivirus engines skip deep inspection.'
  }
  if (isArchiveFilename(report.filename) && report.verdict === 'clean') {
    return 'Password-protected archives cannot be inspected inside by antivirus engines.'
  }
  return null
}

export function uploadProgressPercent(scan: VirusTotalScan): number {
  if (!scan.file_size || scan.file_size <= 0) return 0
  return Math.max(0, Math.min(100, Math.round(((scan.bytes_uploaded ?? 0) / scan.file_size) * 100)))
}

export function isSafeVirusTotalURL(raw?: string): boolean {
  if (!raw) return false
  return /^https:\/\/www\.virustotal\.com\/gui\/file\/[0-9a-f]{64}$/.test(raw)
}
