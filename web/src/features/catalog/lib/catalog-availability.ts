import type {
  CatalogAvailability,
  CatalogAvailabilityItem,
  CatalogRelease,
  CatalogReleaseAvailability,
  CatalogReleaseSeeders,
  CatalogSeeders,
} from './catalog-search-types.ts'
import type { Page } from '../../../lib/types.ts'

export type AvailabilityOverrides = Map<string, Map<string, CatalogAvailability>>
export type SeederOverrides = Map<string, CatalogSeeders>

export function findCheckingAvailabilityItems(
  items: CatalogRelease[] | null | undefined,
): CatalogAvailabilityItem[] {
  if (!items?.length) return []
  const result: CatalogAvailabilityItem[] = []
  for (const release of items) {
    const hasCheckingService = release.services.some((service) => service.state === 'checking')
    const hasCheckingSeeders = release.seeders?.state === 'checking'
    if (!hasCheckingService && !hasCheckingSeeders) continue
    result.push({
      occurrence_id: release.occurrence_id,
      ...(release.download_token ? { download_token: release.download_token } : {}),
      ...(!hasCheckingService && hasCheckingSeeders ? { skip_availability: true } : {}),
    })
  }
  return result
}

export function mergeAvailabilityOverrides(
  current: AvailabilityOverrides,
  updates: CatalogReleaseAvailability[],
): AvailabilityOverrides {
  if (!updates.length) return current
  const next: AvailabilityOverrides = new Map(current)
  for (const update of updates) {
    const existing = next.get(update.occurrence_id)
    const services = existing ? new Map(existing) : new Map<string, CatalogAvailability>()
    services.set(update.service.service, update.service)
    next.set(update.occurrence_id, services)
  }
  return next
}

export function mergeSeederOverrides(
  current: SeederOverrides,
  updates: CatalogReleaseSeeders[],
): SeederOverrides {
  if (!updates.length) return current
  const next: SeederOverrides = new Map(current)
  for (const update of updates) {
    next.set(update.occurrence_id, update.seeders)
  }
  return next
}

export function finalizeCheckingOverrides(
  items: CatalogRelease[] | null | undefined,
  requested: ReadonlySet<string>,
  current: AvailabilityOverrides,
): AvailabilityOverrides {
  if (!items?.length || !requested.size) return current
  let next: AvailabilityOverrides | null = null
  for (const release of items) {
    if (!requested.has(release.occurrence_id)) continue
    for (const service of release.services) {
      if (service.state !== 'checking') continue
      if (current.get(release.occurrence_id)?.has(service.service)) continue
      if (!next) next = new Map(current)
      const existing = next.get(release.occurrence_id)
      const services = existing ? new Map(existing) : new Map<string, CatalogAvailability>()
      services.set(service.service, { ...service, state: 'unknown' })
      next.set(release.occurrence_id, services)
    }
  }
  return next ?? current
}

export function finalizeCheckingSeederOverrides(
  items: CatalogRelease[] | null | undefined,
  requested: ReadonlySet<string>,
  current: SeederOverrides,
): SeederOverrides {
  if (!items?.length || !requested.size) return current
  let next: SeederOverrides | null = null
  for (const release of items) {
    if (!requested.has(release.occurrence_id)) continue
    if (release.seeders?.state !== 'checking') continue
    if (current.has(release.occurrence_id)) continue
    if (!next) next = new Map(current)
    next.set(release.occurrence_id, { state: 'unknown' })
  }
  return next ?? current
}

export function applyAvailabilityOverrides(
  items: CatalogRelease[] | null | undefined,
  overrides: AvailabilityOverrides,
  seederOverrides?: SeederOverrides,
): CatalogRelease[] {
  if (!items?.length) return []
  if (!overrides.size && !seederOverrides?.size) return items
  let changed = false
  const mapped = items.map((release) => {
    let nextRelease = release
    const perService = overrides.get(release.occurrence_id)
    if (perService?.size) {
      let rowChanged = false
      const services = release.services.map((service) => {
        if (service.state !== 'checking') return service
        const replacement = perService.get(service.service)
        if (!replacement) return service
        rowChanged = true
        return replacement
      })
      if (rowChanged) {
        nextRelease = { ...nextRelease, services }
        changed = true
      }
    }
    if (release.seeders?.state === 'checking') {
      const replacement = seederOverrides?.get(release.occurrence_id)
      if (replacement) {
        nextRelease = { ...nextRelease, seeders: replacement }
        changed = true
      }
    }
    return nextRelease
  })
  return changed ? mapped : items
}

export function patchReleasePageAvailability(
  page: Page<CatalogRelease> | undefined,
  updates: CatalogReleaseAvailability[],
): Page<CatalogRelease> | undefined {
  if (!page?.items?.length || !updates.length) return page
  const byOccurrence = new Map<string, Map<string, CatalogAvailability>>()
  for (const update of updates) {
    let perService = byOccurrence.get(update.occurrence_id)
    if (!perService) {
      perService = new Map()
      byOccurrence.set(update.occurrence_id, perService)
    }
    perService.set(update.service.service, update.service)
  }
  let changed = false
  const items = page.items.map((release) => {
    const perService = byOccurrence.get(release.occurrence_id)
    if (!perService) return release
    let rowChanged = false
    const services = release.services.map((service) => {
      const replacement = perService.get(service.service)
      if (!replacement) return service
      rowChanged = true
      return replacement
    })
    if (!rowChanged) return release
    changed = true
    return { ...release, services }
  })
  return changed ? { ...page, items } : page
}

export function patchReleasePageSeeders(
  page: Page<CatalogRelease> | undefined,
  updates: CatalogReleaseSeeders[],
): Page<CatalogRelease> | undefined {
  if (!page?.items?.length || !updates.length) return page
  const byOccurrence = new Map<string, CatalogSeeders>()
  for (const update of updates) {
    byOccurrence.set(update.occurrence_id, update.seeders)
  }
  let changed = false
  const items = page.items.map((release) => {
    const replacement = byOccurrence.get(release.occurrence_id)
    if (!replacement) return release
    changed = true
    return { ...release, seeders: replacement }
  })
  return changed ? { ...page, items } : page
}

export function finalizeReleasePageChecking(
  page: Page<CatalogRelease> | undefined,
  requested: ReadonlySet<string>,
): Page<CatalogRelease> | undefined {
  if (!page?.items?.length || !requested.size) return page
  let changed = false
  const items = page.items.map((release) => {
    if (!requested.has(release.occurrence_id)) return release
    let rowChanged = false
    const services = release.services.map((service) => {
      if (service.state !== 'checking') return service
      rowChanged = true
      return { ...service, state: 'unknown' as const }
    })
    const seedersChecking = release.seeders?.state === 'checking'
    if (!rowChanged && !seedersChecking) return release
    changed = true
    return {
      ...release,
      ...(rowChanged ? { services } : {}),
      ...(seedersChecking ? { seeders: { state: 'unknown' as const } } : {}),
    }
  })
  return changed ? { ...page, items } : page
}

export function parseNDJSONChunk(
  buffer: string,
  chunk: string,
): { lines: string[]; remainder: string } {
  const combined = buffer + chunk
  const parts = combined.split(/\r?\n/)
  const remainder = parts.pop() ?? ''
  const lines = parts.map((line) => line.trim()).filter(Boolean)
  return { lines, remainder }
}
