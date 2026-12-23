import { browserPreferences, useBrowserPreferences } from './browser-preferences.ts'
import { useMemo } from 'react'
import type { Run, RunMode, RunStatus } from './types'

const integers = new Intl.NumberFormat('en-GB')
const decimals = new Intl.NumberFormat('en-GB', { maximumFractionDigits: 2 })
const percentages = new Intl.NumberFormat('en-GB', { style: 'percent', maximumFractionDigits: 1 })

// Historical diagnostics can predate the current wording. Format only their
// first letter; preserve identifiers, acronyms, punctuation and raw data.
export function messageText(value: string) {
  return value.replace(
    /^(\s*)(\p{Ll})/u,
    (_, space: string, letter: string) => space + letter.toUpperCase(),
  )
}

export function percentage(value: number, total: number) {
  if (value > 0 && total > 0 && value / total < 0.001) return '<0.1%'
  return percentages.format(total > 0 ? value / total : 0)
}
export const modeLabels: Record<RunMode, string> = {
  preview: 'Preview',
  incremental: 'Update',
  full: '(Re)build',
  metadata: 'Fetch source details',
}
export const remoteModeLabels = { incremental: 'Sync changes', full: 'Full sync' } as const
export function runModeLabel(run: Pick<Run, 'mode' | 'remote_catalog'>) {
  if (run.remote_catalog && (run.mode === 'full' || run.mode === 'incremental'))
    return remoteModeLabels[run.mode]
  return modeLabels[run.mode]
}
export const statusLabels: Record<RunStatus, string> = {
  queued: 'Queued',
  running: 'Running',
  paused: 'Paused',
  succeeded: 'Completed',
  failed: 'Failed',
  cancelled: 'Cancelled',
}
export function activeAlerts(count: number) {
  return `${number(count)} active ${count === 1 ? 'alert' : 'alerts'}`
}
export function number(value: number) {
  return integers.format(value)
}
export function isWholeNumberString(
  value: string | undefined | null,
  min = 0,
  max = Number.MAX_SAFE_INTEGER,
) {
  if (!value || !/^\d+$/.test(value)) return false
  const parsed = Number(value)
  return Number.isSafeInteger(parsed) && parsed >= min && parsed <= max
}
const dateFormatterCache = new Map<
  string,
  (value?: string, format?: 'date' | 'date-time') => string
>()

function getDateFormatter(dateFormat: string, timeZone: string) {
  const key = `${dateFormat}:${timeZone}`
  const cached = dateFormatterCache.get(key)
  if (cached) return cached
  const locale = dateFormat === 'browser' ? undefined : 'en-GB'
  const dates = new Intl.DateTimeFormat(locale, {
    timeZone: timeZone === 'utc' ? 'UTC' : undefined,
    dateStyle: 'medium',
    timeStyle: 'short',
  })
  // Calendar and export dates keep their day in every display timezone.
  const calendarDates = new Intl.DateTimeFormat(locale, { timeZone: 'UTC', dateStyle: 'medium' })
  const formatter = (value?: string, format: 'date' | 'date-time' = 'date-time') => {
    if (!value) return 'Not provided'
    const parsed = new Date(value)
    if (Number.isNaN(parsed.getTime())) return value
    return (format === 'date' || /^\d{4}-\d{2}-\d{2}$/.test(value) ? calendarDates : dates).format(
      parsed,
    )
  }
  dateFormatterCache.set(key, formatter)
  return formatter
}

export function useDate() {
  const { dateFormat, timeZone } = useBrowserPreferences()
  return useMemo(() => getDateFormatter(dateFormat, timeZone), [dateFormat, timeZone])
}
export function bytes(value: unknown) {
  if (value === null || value === undefined || value === '') return 'Not provided'
  const n = typeof value === 'number' ? value : Number(value)
  if (!Number.isFinite(n) || n < 0) return String(value)
  if (n < 1024) return `${number(n)} B`
  const power = Math.min(Math.floor(Math.log(n) / Math.log(1024)), 4)
  return `${decimals.format(n / 1024 ** power)} ${['B', 'KiB', 'MiB', 'GiB', 'TiB'][power]}`
}

// Editable timestamps use the selected display timezone and retain their instant.
export function localDateTime(
  value?: string | null,
  precision: 'minutes' | 'seconds' | 'milliseconds' = 'minutes',
) {
  if (!value) return ''
  const parsed = new Date(value)
  if (Number.isNaN(parsed.getTime())) return ''
  const shifted = new Date(
    parsed.getTime() -
      (browserPreferences().timeZone === 'utc' ? 0 : parsed.getTimezoneOffset() * 60_000),
  )
  if (
    Number.isNaN(shifted.getTime()) ||
    shifted.getUTCFullYear() < 1 ||
    shifted.getUTCFullYear() > 9999
  )
    return ''
  return shifted
    .toISOString()
    .slice(0, precision === 'milliseconds' ? 23 : precision === 'seconds' ? 19 : 16)
}

export function dateTimeToISO(
  value: string,
  previous?: string | null,
  precision: 'minutes' | 'seconds' | 'milliseconds' = 'minutes',
) {
  if (!value) return null
  // Untouched fields retain fractional seconds and the offset of a repeated DST hour.
  if (previous && localDateTime(previous, precision) === value) return previous
  const parsed = new Date(browserPreferences().timeZone === 'utc' ? value + 'Z' : value)
  if (
    Number.isNaN(parsed.getTime()) ||
    parsed.getUTCFullYear() < 1 ||
    parsed.getUTCFullYear() > 9999
  )
    return null
  return parsed.toISOString()
}
