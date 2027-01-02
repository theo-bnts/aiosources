import type { CatalogShare, ConnectionFormat } from '@/features/connections/lib/catalog-types'
import type { CatalogEntities } from '../../../lib/types.ts'
import { catalogCacheServices } from '../../../lib/contracts.generated.ts'
import { stremioMediaTypes, torznabMediaTypes } from './connection-options.ts'
import { serviceNames } from '../../../lib/debrid-providers.ts'
import { number } from '../../../lib/format.ts'
import { languageDisplayName, resolvedLanguage } from '../../../lib/language-preferences.ts'
import { sortFields } from '../../../lib/result-preferences.ts'

const catalogTorrentDetailKeys = [
  'identifiers',
  'languages',
  'technical',
  'files',
] as const satisfies readonly (keyof CatalogEntities)[]

const catalogEntityKeys = [...catalogTorrentDetailKeys, 'metadata', 'availability'] as const

// Only new forms start with every option enabled. Missing saved options mean basic torrents.
export const newCatalogEntities: CatalogEntities = Object.fromEntries(
  catalogEntityKeys.map((key) => [key, true]),
)

export const shareableDebridServices = catalogCacheServices.map((id) => ({
  id,
  name: serviceNames[id] ?? id,
}))

export function catalogIncludesTorrents(value?: CatalogEntities): boolean {
  return value?.torrents !== false
}

export function hasAnyCatalogEntity(value?: CatalogEntities): boolean {
  return catalogIncludesTorrents(value) || Boolean(value?.metadata) || Boolean(value?.availability)
}

// An option or a debrid service that this page does not know yet is kept: editing
// a source from a page opened before an update must not remove it.
export function normalizeCatalogEntities(value?: CatalogEntities): CatalogEntities {
  const { torrents, availability_services: selected = [], ...options } = value ?? {}
  const out: CatalogEntities = options
  for (const key of catalogEntityKeys) if (!out[key]) delete out[key]
  if (torrents === false) {
    out.torrents = false
    for (const key of catalogTorrentDetailKeys) delete out[key]
  }
  if (out.availability && selected.length) {
    const known: readonly string[] = catalogCacheServices
    out.availability_services = [
      ...known.filter((service) => selected.includes(service)),
      ...selected.filter((service) => !known.includes(service)),
    ]
  }
  return out
}

export function catalogEntitiesKey(value?: CatalogEntities): string {
  const normalized = normalizeCatalogEntities(value)
  return [
    catalogIncludesTorrents(normalized),
    Boolean(normalized.metadata),
    Boolean(normalized.availability),
    ...(normalized.availability_services ?? []),
    '|',
    ...catalogTorrentDetailKeys.map((key) => Boolean(normalized[key])),
  ].join(',')
}

// On revision conflicts keep edits to individual options and take all other changes from the server.
export function mergeCatalogEntities(
  current: CatalogEntities,
  previous: CatalogEntities = {},
  latest: CatalogEntities = {},
): CatalogEntities {
  const merged = { ...latest }
  if (catalogIncludesTorrents(current) !== catalogIncludesTorrents(previous))
    merged.torrents = current.torrents
  for (const key of catalogEntityKeys) {
    if (Boolean(current[key]) !== Boolean(previous[key])) merged[key] = current[key]
  }
  const services = (value: CatalogEntities) =>
    [...(value.availability_services ?? [])].sort().join(',')
  if (services(current) !== services(previous))
    merged.availability_services = current.availability_services
  return normalizeCatalogEntities(merged)
}

export function catalogEntitiesSummary(value?: CatalogEntities): string {
  const normalized = normalizeCatalogEntities(value)
  const torrents = catalogIncludesTorrents(normalized)
  const details = torrents && catalogTorrentDetailKeys.some((key) => normalized[key])
  const availabilityLabel = normalized.availability
    ? normalized.availability_services?.length
      ? `Debrid cache (${normalized.availability_services.map((id) => (Object.hasOwn(serviceNames, id) ? serviceNames[id] : id)).join(', ')})`
      : 'Debrid cache'
    : false
  return (
    [
      torrents ? (details ? 'Torrents + details' : 'Torrents') : false,
      normalized.metadata && 'Metadata',
      availabilityLabel,
    ]
      .filter(Boolean)
      .join(' · ') || 'No data selected'
  )
}

const publishedFields: Record<string, string> = {
  title: 'Title',
  size: 'Size',
  info_hash: 'Info hash',
  published_at: 'Publication date',
  category: 'Category',
  categories: 'Categories',
}

export function catalogFieldLabel(field: string) {
  return Object.hasOwn(publishedFields, field) ? publishedFields[field] : field
}

export function catalogFieldsSummary(fields: readonly string[]) {
  return fields.map(catalogFieldLabel).join(', ') || 'No fields selected'
}

export function catalogShareState(share: Pick<CatalogShare, 'enabled' | 'expires_at'>) {
  if (share.expires_at && Date.parse(share.expires_at) <= Date.now()) return 'expired'
  return share.enabled ? 'enabled' : 'disabled'
}

export type ConnectionSummaryInput = Pick<
  CatalogShare,
  'format' | 'media_types' | 'stream_preferences' | 'torznab_preferences'
>

// Describe only applied settings: disabled limits are retained in the editor,
// but must not be presented as restrictions on the live connection.
export function connectionSummary(
  share: ConnectionSummaryInput,
  format: ConnectionFormat | undefined = share.format,
) {
  if (format !== 'stremio' && format !== 'torznab') return undefined
  const stremio = format === 'stremio'
  const value = stremio ? share.stream_preferences : share.torznab_preferences
  const media = stremio ? share.stream_preferences?.types : share.media_types
  const choices = stremio ? stremioMediaTypes : torznabMediaTypes
  const filters = [
    ...(media ?? []).map((type) => choices.find((choice) => choice.value === type)?.label ?? type),
    ...(value?.services ?? []).map((id) =>
      Object.hasOwn(serviceNames, id) ? serviceNames[id] : id,
    ),
  ]
  const language = share.stream_preferences
  if (stremio && language?.mode && language.mode !== 'all') {
    const preferred = resolvedLanguage(language)
    const label = languageDisplayName(preferred)
    filters.push(
      label +
        (language.mode === 'preferred'
          ? ''
          : language.mode === 'multi'
            ? ' + MULTI'
            : ' + MULTI + unknown'),
    )
  }
  if (value?.cached_only) filters.push('Cached only')
  if (stremio && language?.skip_cache_check) filters.push('Saved cache checks only')
  if (stremio && language?.hide_errors) filters.push('Error notices hidden')

  const limits: string[] = []
  if (value?.max_results) limits.push(`Up to ${number(value.max_results)} results`)
  if (stremio && !language?.skip_cache_check) {
    if (language?.max_cached) limits.push(`Cached results target: ${number(language.max_cached)}`)
    if (language?.extra_checks !== undefined)
      limits.push(`Extra checks: ${number(language.extra_checks)}`)
  }
  return {
    filters: filters.join(' · ') || 'All results',
    sorting: value?.sorting
      ?.map(
        (rule) =>
          `${sortFields.find((field) => field.value === rule.field)?.label ?? rule.field} (${rule.direction === 'asc' ? 'ascending' : 'descending'})`,
      )
      .join(' → '),
    limits: limits.join(' · '),
    response:
      !(stremio && language?.skip_cache_check) && value?.response_seconds
        ? `${number(value.response_seconds)} ${value.response_seconds === 1 ? 'second' : 'seconds'}`
        : undefined,
  }
}
