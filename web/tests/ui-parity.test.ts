import test from 'node:test'
import assert from 'node:assert/strict'
import { compareListLabels, compareListNames, matchesListQuery } from '../src/lib/list-view.ts'
import {
  savedCatalogEntities,
  savedStremioPreferences,
  savedTorznabPreferences,
} from '../src/features/connections/lib/saved-options.ts'
import {
  catalogEntitiesKey,
  catalogEntitiesSummary,
  catalogFieldsSummary,
  catalogShareState,
  connectionSummary,
  mergeCatalogEntities,
  newCatalogEntities,
  normalizeCatalogEntities,
} from '../src/features/connections/lib/catalog-display.ts'
import type { CatalogShare } from '../src/features/connections/lib/catalog-types.ts'

test('directory matching and natural name order are shared without modifying their records', () => {
  const records = [
    { id: 'b', name: 'Beta' },
    { id: 'a10', name: 'Alpha 10' },
    { id: 'a2', name: 'Alpha 2' },
  ]
  assert.deepEqual(
    [...records].sort(compareListNames).map((item) => item.id),
    ['a2', 'a10', 'b'],
  )
  assert.deepEqual(
    records.map((item) => item.id),
    ['b', 'a10', 'a2'],
  )
  assert.deepEqual(
    records
      .map((item) => ({ label: item.name, value: item.id }))
      .sort(compareListLabels)
      .map((item) => item.value),
    ['a2', 'a10', 'b'],
  )
  assert.equal(matchesListQuery('  ALPHA   2 ', 'Alpha 2', 'a2'), true)
  assert.equal(matchesListQuery('Alpha Beta', 'Alpha 2', 'a2'), false)
  assert.equal(matchesListQuery('warp', undefined, 'socks5://warp:40000'), true)
})

function access(format: 'stremio' | 'torznab', cachedOnly = false): CatalogShare {
  const preferences = {
    max_results: 80,
    response_seconds: 12,
    cached_only: cachedOnly,
    sorting: [{ field: 'size' as const, direction: 'desc' as const }],
  }
  return {
    id: 'example',
    name: 'Example',
    enabled: false,
    scope: 'all',
    source_ids: [],
    fields: ['title'],
    revision: 1,
    created_at: '',
    updated_at: '',
    expires_at: null,
    requests_per_minute: 0,
    max_concurrent_downloads: 0,
    url: '',
    format,
    ...(format === 'stremio'
      ? { stream_preferences: { language: 'fr', mode: 'all', max_cached: 20, ...preferences } }
      : { torznab_preferences: preferences }),
  }
}

test('connection summaries show applied limits with the actual protocol semantics', () => {
  for (const cachedOnly of [false, true])
    for (const [format, limits] of [
      ['stremio', 'Up to 80 results · Cached results target: 20'],
      ['torznab', 'Up to 80 results'],
    ] as const) {
      const summary = connectionSummary(access(format, cachedOnly))
      assert.equal(summary?.limits, limits)
      assert.equal(summary?.sorting, 'Size (descending)')
      assert.equal(summary?.response, '12 seconds')
    }
})

test('connection summaries use the same media, service and language labels as their controls', () => {
  const record = access('stremio')
  record.stream_preferences = {
    language: 'fr',
    mode: 'multi',
    types: ['movie'],
    services: ['torbox'],
    cached_only: true,
  }
  assert.equal(connectionSummary(record)?.filters, 'Movies · TorBox · French + MULTI · Cached only')
  record.format = 'torznab'
  record.media_types = ['tv', 'other']
  record.torznab_preferences = { services: ['direct'] }
  assert.equal(
    connectionSummary(record)?.filters,
    'Series · Other / not identified · Direct torrents',
  )
})

test('saved-only Stremio summaries hide inactive check budgets but retain their saved values', () => {
  const record = access('stremio')
  record.stream_preferences!.skip_cache_check = true
  record.stream_preferences!.hide_errors = true
  assert.match(connectionSummary(record)?.filters ?? '', /Saved cache checks only/)
  assert.match(connectionSummary(record)?.filters ?? '', /Error notices hidden/)
  record.stream_preferences!.extra_checks = 0
  assert.equal(connectionSummary(record)?.limits, 'Up to 80 results')
  assert.equal(connectionSummary(record)?.response, undefined)
  assert.equal(record.stream_preferences!.response_seconds, 12)
  record.stream_preferences!.skip_cache_check = false
  assert.equal(
    connectionSummary(record)?.limits,
    'Up to 80 results · Cached results target: 20 · Extra checks: 0',
  )
})

test('catalog field labels stay readable while unrecognized future fields remain distinguishable', () => {
  assert.equal(
    catalogFieldsSummary(['title', 'info_hash', 'published_at']),
    'Title, Info hash, Publication date',
  )
  assert.equal(catalogFieldsSummary(['future_field']), 'future_field')
  assert.equal(catalogFieldsSummary(['constructor', 'toString']), 'constructor, toString')
  assert.equal(catalogFieldsSummary([]), 'No fields selected')
})

test('catalog entity summaries reflect modular torrent, metadata and debrid service selections', () => {
  assert.equal(
    catalogEntitiesSummary(newCatalogEntities),
    'Torrents + details · Metadata · Debrid cache',
  )
  assert.equal(catalogEntitiesSummary(undefined), 'Torrents')
  assert.equal(catalogEntitiesSummary({ languages: true }), 'Torrents + details')
  assert.equal(catalogEntitiesSummary({ torrents: false, availability: true }), 'Debrid cache')
  assert.equal(
    catalogEntitiesSummary({
      torrents: false,
      availability: true,
      availability_services: ['torbox', 'alldebrid'],
    }),
    'Debrid cache (AllDebrid, TorBox)',
  )
  assert.equal(
    catalogEntitiesSummary({ torrents: false, metadata: true, availability: true }),
    'Metadata · Debrid cache',
  )
  assert.equal(catalogEntitiesSummary({ torrents: false }), 'No data selected')
})

test('inactive catalog options stay out of summaries, change tracking and saved permissions', () => {
  const draft = {
    ...newCatalogEntities,
    torrents: false,
    availability: false,
    availability_services: ['torbox'],
  }
  const metadataOnly = { torrents: false, metadata: true }
  assert.deepEqual(normalizeCatalogEntities(draft), metadataOnly)
  assert.equal(catalogEntitiesKey(draft), catalogEntitiesKey(metadataOnly))
  assert.equal(catalogEntitiesSummary(draft), 'Metadata')
  assert.equal(draft.files, true)
  assert.deepEqual(draft.availability_services, ['torbox'])
})

test('a data type or debrid service unknown to this page is kept when a source is edited', () => {
  const later = { metadata: true, ratings: true, availability: true }
  const saved = { ...later, availability_services: ['later-service', 'torbox', 'alldebrid'] }
  assert.deepEqual(normalizeCatalogEntities(saved), {
    ...later,
    availability_services: ['alldebrid', 'torbox', 'later-service'],
  })
})

test('a saved access lists every option, and only those this page knows', () => {
  const unset = {
    sorting: null,
    max_results: null,
    response_seconds: null,
    services: null,
    cached_only: null,
  }
  assert.deepEqual(savedTorznabPreferences({}), unset)
  const later = { services: ['torbox'], later_option: true }
  assert.deepEqual(savedTorznabPreferences(later), { ...unset, services: ['torbox'] })
  assert.deepEqual(
    savedStremioPreferences({ language: 'fr', mode: 'preferred', extra_checks: 0 }),
    {
      ...unset,
      language: 'fr',
      mode: 'preferred',
      sources: null,
      types: null,
      skip_cache_check: null,
      hide_errors: null,
      max_cached: null,
      extra_checks: 0,
    },
  )
  assert.deepEqual(savedCatalogEntities({ torrents: false, metadata: true, files: true }), {
    torrents: false,
    metadata: true,
    availability: null,
    availability_services: null,
    identifiers: null,
    languages: null,
    technical: null,
    files: null,
  })
})

test('reviewing a catalog conflict preserves local edits and independent restrictions', () => {
  const current = { ...newCatalogEntities, languages: false, availability_services: ['torbox'] }
  const latest = { ...newCatalogEntities, files: false, metadata: false }
  assert.deepEqual(mergeCatalogEntities(current, newCatalogEntities, latest), {
    identifiers: true,
    technical: true,
    availability: true,
    availability_services: ['torbox'],
  })
  assert.deepEqual(
    mergeCatalogEntities(current, newCatalogEntities, { torrents: false, metadata: true }),
    { torrents: false, metadata: true },
  )
})

test('expired access has the same effective state in statistics and settings', () => {
  for (const enabled of [false, true])
    assert.equal(
      catalogShareState({ enabled, expires_at: new Date(Date.now() - 60_000).toISOString() }),
      'expired',
    )
  assert.equal(catalogShareState({ enabled: true, expires_at: null }), 'enabled')
  assert.equal(catalogShareState({ enabled: false, expires_at: null }), 'disabled')
})
