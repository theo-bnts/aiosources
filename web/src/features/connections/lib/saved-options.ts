import { everyOption } from '../../../lib/every-option.ts'
import type { ResultPreferences } from '../../../lib/result-preferences.ts'
import { normalizeCatalogEntities } from './catalog-display.ts'
import type { CatalogEntities, StremioPreferences, TorznabPreferences } from './catalog-types.ts'

const resultOptions: Record<keyof ResultPreferences, true> = {
  sorting: true,
  max_results: true,
  response_seconds: true,
}

export function savedCatalogEntities(value?: CatalogEntities) {
  return everyOption(normalizeCatalogEntities(value), {
    torrents: true,
    metadata: true,
    availability: true,
    availability_services: true,
    identifiers: true,
    languages: true,
    technical: true,
    files: true,
  })
}

export function savedTorznabPreferences(value: TorznabPreferences) {
  return everyOption(value, { ...resultOptions, services: true, cached_only: true })
}

export function savedStremioPreferences(value: StremioPreferences) {
  return everyOption(value, {
    ...resultOptions,
    language: true,
    mode: true,
    sources: true,
    services: true,
    types: true,
    cached_only: true,
    skip_cache_check: true,
    hide_errors: true,
    max_cached: true,
    extra_checks: true,
  })
}
