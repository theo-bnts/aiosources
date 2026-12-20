import { useState } from 'react'
import {
  encodeBase64URL,
  resultPreferences,
  resultPreferencesError,
  type ResultPreferences,
} from './result-preferences.ts'

export type LanguagePreferences = {
  language: string
  mode: 'all' | 'preferred' | 'multi' | 'unknown'
}
const key = 'aiosources.language-preferences'
export function defaultLanguagePreferences(): LanguagePreferences {
  return { language: '', mode: 'all' }
}
export function browserLanguage() {
  return (navigator.languages?.[0] || navigator.language || 'en').split(/[-_]/)[0].toLowerCase()
}
const languageNames = new Intl.DisplayNames(['en'], { type: 'language' })

export function languageDisplayName(code: string) {
  if (!code) return ''
  try {
    return languageNames.of(code) || code
  } catch {
    return code
  }
}

export function languageChoices(selected: string[] = []) {
  return [
    ...new Set(
      [
        'ar',
        'bg',
        'cs',
        'da',
        'de',
        'el',
        'en',
        'es',
        'fi',
        'fr',
        'he',
        'hi',
        'hr',
        'hu',
        'id',
        'it',
        'ja',
        'ko',
        'nl',
        'no',
        'pl',
        'pt',
        'ro',
        'ru',
        'sk',
        'sl',
        'sr',
        'sv',
        'th',
        'tr',
        'uk',
        'vi',
        'zh',
        browserLanguage(),
        ...selected,
      ].filter(Boolean),
    ),
  ]
    .map((value) => ({ value, label: languageDisplayName(value) }))
    .sort((a, b) => a.label.localeCompare(b.label))
}
export function normalizeLanguageMode(value: string): LanguagePreferences['mode'] {
  switch (value) {
    case 'preferred':
    case 'multi':
    case 'unknown':
      return value
    default:
      return 'all'
  }
}

export function normalizeLanguageCode(value: string): string {
  const normalized = value.trim().toLowerCase()
  return /^[a-z]{2,3}$/.test(normalized) ? normalized : ''
}

export function resolvedLanguage(value: LanguagePreferences) {
  return normalizeLanguageCode(value.language) || normalizeLanguageCode(browserLanguage()) || 'en'
}
export function useLanguagePreferences() {
  const [value, setValue] = useState<LanguagePreferences>(() => {
    try {
      const saved = JSON.parse(localStorage.getItem(key) || 'null')
      if (saved && typeof saved.mode === 'string' && typeof saved.language === 'string') {
        const mode = normalizeLanguageMode(saved.mode)
        const language = saved.language === '' ? '' : normalizeLanguageCode(saved.language)
        if (mode === saved.mode && (saved.language === '' || language !== '')) {
          return { language, mode }
        }
      }
    } catch {
      /* Preferences are optional; blocked storage does not prevent use. */
    }
    return defaultLanguagePreferences()
  })
  function update(next: LanguagePreferences) {
    setValue(next)
    try {
      localStorage.setItem(key, JSON.stringify(next))
    } catch {
      /* Optional browser preference. */
    }
  }
  return [value, update] as const
}
export type InstallationOptions = ResultPreferences & {
  sources?: string[]
  services?: string[]
  types?: string[]
  cached_only?: boolean
  skip_cache_check?: boolean
  hide_errors?: boolean
  max_cached?: number
}

// Keep generated links within the same bounded contract as the server.
export function preferenceManifestError(
  manifest: string,
  options: InstallationOptions,
  language?: LanguagePreferences,
) {
  if ((options.sources?.length ?? 0) > 100) return 'Select up to 100 sources, or use All sources.'
  const prefErr = resultPreferencesError(options, 60)
  if (prefErr) return prefErr
  if (
    language &&
    new TextEncoder().encode(
      JSON.stringify({ language: resolvedLanguage(language), mode: language.mode, ...options }),
    ).length > 4096
  )
    return 'This configuration makes the link too long. Select fewer sources or use All sources.'
  const token = manifest.split('/').at(-2) || ''
  const encoded = token.split('~v1~')[1]
  if (token.length > 8192 || (encoded && Math.floor((encoded.length * 3) / 4) > 4096))
    return 'This configuration makes the link too long. Select fewer sources or use All sources.'
  return null
}

export function preferenceManifest(
  path: string,
  value: LanguagePreferences,
  options?: InstallationOptions,
) {
  const language = resolvedLanguage(value)
  const mode = normalizeLanguageMode(value.mode)
  const base = path.replace(/~[^/]+(?=\/manifest\.json$)/, '')
  if (
    options &&
    (options.sources?.length ||
      options.services?.length ||
      options.types?.length ||
      options.cached_only ||
      options.skip_cache_check ||
      options.hide_errors ||
      options.max_cached ||
      Object.keys(resultPreferences(options)).length)
  ) {
    const preferences = { language, mode, ...options }
    return base.replace(/\/manifest\.json$/, `~v1~${encodeBase64URL(preferences)}/manifest.json`)
  }
  return base.replace(/(?:~[^/~]+~[^/~]+)?\/manifest\.json$/, `~${language}~${mode}/manifest.json`)
}
