import { useState } from 'react'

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
