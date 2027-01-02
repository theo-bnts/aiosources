import {
  normalizeLanguageMode,
  resolvedLanguage,
  type LanguagePreferences,
} from './language-preferences.ts'
import { runtimeFields } from './contracts.generated.ts'
import { isWholeNumberString, number } from './format.ts'
import {
  encodeBase64URL,
  resultPreferences,
  resultPreferencesError,
  type ResultPreferences,
} from './result-preferences.ts'

export type InstallationOptions = ResultPreferences & {
  sources?: string[]
  services?: string[]
  types?: string[]
  cached_only?: boolean
  skip_cache_check?: boolean
  hide_errors?: boolean
  max_cached?: number
  extra_checks?: number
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
    options.max_cached !== undefined &&
    (!Number.isInteger(options.max_cached) || options.max_cached < 0 || options.max_cached > 10000)
  )
    return 'Enter a cached results target between 1 and 10,000.'
  const maxExtra = runtimeFields.stremio.extra_checks[1]
  if (
    options.extra_checks !== undefined &&
    !isWholeNumberString(String(options.extra_checks), 0, maxExtra)
  )
    return `Enter a number of extra checks between 0 and ${number(maxExtra)}.`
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
      options.extra_checks !== undefined ||
      Object.keys(resultPreferences(options)).length)
  ) {
    const preferences = { language, mode, ...options }
    return base.replace(/\/manifest\.json$/, `~v1~${encodeBase64URL(preferences)}/manifest.json`)
  }
  return base.replace(/(?:~[^/~]+~[^/~]+)?\/manifest\.json$/, `~${language}~${mode}/manifest.json`)
}
