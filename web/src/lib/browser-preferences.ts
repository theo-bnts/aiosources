import { useSyncExternalStore } from 'react'
import {
  accentPresetByID,
  applyAccentPresetToDocument,
  defaultAccentColor,
  isAccentColorPreference,
  pickRandomAccentPreset,
  type AccentColorPreference,
  type AccentPreset,
} from './accent-colors.ts'

export type BrowserPreferences = {
  pageSize: 25 | 50 | 100
  dateFormat: 'browser' | 'english'
  timeZone: 'browser' | 'utc'
  refresh: 'normal' | 'reduced'
  automaticSeeders: boolean
  accentColor: AccentColorPreference
}

export const defaultBrowserPreferences: BrowserPreferences = {
  pageSize: 50,
  dateFormat: 'browser',
  timeZone: 'browser',
  refresh: 'normal',
  automaticSeeders: true,
  accentColor: defaultAccentColor,
}
const storageKey = 'aiosources.interface.preferences'
const listeners = new Set<() => void>()

export function normalizeBrowserPreferences(value: unknown): BrowserPreferences {
  const input = value && typeof value === 'object' ? (value as Partial<BrowserPreferences>) : {}
  return {
    pageSize: input.pageSize === 25 || input.pageSize === 100 ? input.pageSize : 50,
    dateFormat: input.dateFormat === 'english' ? 'english' : 'browser',
    timeZone: input.timeZone === 'utc' ? 'utc' : 'browser',
    refresh: input.refresh === 'reduced' ? 'reduced' : 'normal',
    automaticSeeders: input.automaticSeeders !== false,
    accentColor: isAccentColorPreference(input.accentColor)
      ? input.accentColor
      : defaultAccentColor,
  }
}
function read(): BrowserPreferences {
  if (typeof window === 'undefined') return { ...defaultBrowserPreferences }
  try {
    return normalizeBrowserPreferences(JSON.parse(localStorage.getItem(storageKey) ?? 'null'))
  } catch {
    return { ...defaultBrowserPreferences }
  }
}

let current = read()
let activeAccent: AccentPreset =
  current.accentColor === 'random'
    ? pickRandomAccentPreset()
    : accentPresetByID(current.accentColor)

applyAccentPresetToDocument(activeAccent)

function syncAccent(next: AccentColorPreference, reroll = false) {
  activeAccent =
    next === 'random'
      ? reroll || current.accentColor !== 'random'
        ? pickRandomAccentPreset(activeAccent.id)
        : activeAccent
      : accentPresetByID(next)
  applyAccentPresetToDocument(activeAccent)
}

export function browserPreferences() {
  return current
}
export function activeAccentPreset() {
  return activeAccent
}
export function saveBrowserPreferences(value: BrowserPreferences) {
  const next = normalizeBrowserPreferences(value)
  const previousAccent = current.accentColor
  current = next
  if (next.accentColor !== previousAccent || next.accentColor === 'random') {
    syncAccent(next.accentColor, next.accentColor === 'random' && previousAccent !== 'random')
  }
  try {
    if (typeof window !== 'undefined') localStorage.setItem(storageKey, JSON.stringify(current))
  } catch {
    /* Keep usable for this visit if storage is blocked. */
  }
  listeners.forEach((listener) => listener())
}
export function rerollRandomAccentColor() {
  if (current.accentColor !== 'random') {
    saveBrowserPreferences({ ...current, accentColor: 'random' })
    return
  }
  syncAccent('random', true)
  listeners.forEach((listener) => listener())
}
if (typeof window !== 'undefined')
  window.addEventListener('storage', (event) => {
    if (event.key === storageKey || event.key === null) {
      const next = read()
      const changedAccent = next.accentColor !== current.accentColor
      current = next
      if (changedAccent) syncAccent(next.accentColor, next.accentColor === 'random')
      listeners.forEach((listener) => listener())
    }
  })
function subscribe(listener: () => void) {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}
export function useBrowserPreferences() {
  return useSyncExternalStore(subscribe, browserPreferences, () => defaultBrowserPreferences)
}
export function useActiveAccentPreset() {
  return useSyncExternalStore(subscribe, activeAccentPreset, () => accentPresetByID('sky'))
}
export function refreshInterval(kind: 'ordinary' | 'live' | 'statistics') {
  const base = { ordinary: 30_000, live: 5_000, statistics: 15_000 }[kind]
  return current.refresh === 'reduced' ? base * 3 : base
}
