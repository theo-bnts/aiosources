import test from 'node:test'
import assert from 'node:assert/strict'
import {
  applyAvailabilityOverrides,
  finalizeCheckingOverrides,
  finalizeReleasePageChecking,
  findCheckingAvailabilityItems,
  mergeAvailabilityOverrides,
  parseNDJSONChunk,
  patchReleasePageAvailability,
} from '../src/lib/catalog-availability.ts'
import type { CatalogRelease } from '../src/lib/catalog-search-types.ts'

const sampleReleases: CatalogRelease[] = [
  {
    occurrence_id: 'occ-ready',
    fingerprint: 'fp-1',
    provider: 'alpha',
    title: 'Example.2026.1080p',
    size: 100,
    languages: ['EN'],
    services: [{ service: 'torbox', state: 'cached', can_add: true }],
  },
  {
    occurrence_id: 'occ-mixed',
    fingerprint: 'fp-2',
    download_token: 'sealed-token-2',
    provider: 'zulu',
    title: 'Example.2026.2160p',
    size: 200,
    languages: ['FR'],
    services: [
      { service: 'torbox', state: 'cached', can_add: true },
      { service: 'alldebrid', state: 'checking', can_add: true },
    ],
  },
  {
    occurrence_id: 'occ-pending',
    fingerprint: 'fp-3',
    provider: 'zulu',
    title: 'Example.2026.720p',
    size: 50,
    languages: [],
    services: [
      { service: 'torbox', state: 'checking', can_add: true },
      { service: 'alldebrid', state: 'checking', can_add: false },
    ],
  },
]

test('findCheckingAvailabilityItems selects only releases with checking services and preserves download tokens', () => {
  assert.deepEqual(findCheckingAvailabilityItems(sampleReleases), [
    { occurrence_id: 'occ-mixed', download_token: 'sealed-token-2' },
    { occurrence_id: 'occ-pending' },
  ])
  assert.deepEqual(findCheckingAvailabilityItems([]), [])
  assert.deepEqual(findCheckingAvailabilityItems(null), [])
})

test('parseNDJSONChunk handles split lines, CRLF and empty lines incrementally', () => {
  const first = parseNDJSONChunk('', '{"updates":[1]}\r\n\n{"up')
  assert.deepEqual(first, { lines: ['{"updates":[1]}'], remainder: '{"up' })

  const second = parseNDJSONChunk(first.remainder, 'dates":[2]}\n{"done":true}')
  assert.deepEqual(second, { lines: ['{"updates":[2]}'], remainder: '{"done":true}' })
})

test('applyAvailabilityOverrides updates checking services progressively without overriding definitive server states', () => {
  let overrides = mergeAvailabilityOverrides(new Map(), [
    {
      occurrence_id: 'occ-pending',
      service: { service: 'torbox', state: 'cached', can_add: true, filename: 'Example.mkv' },
    },
    {
      occurrence_id: 'occ-ready',
      service: { service: 'torbox', state: 'uncached', can_add: true },
    },
  ])
  const afterFirst = applyAvailabilityOverrides(sampleReleases, overrides)
  assert.equal(afterFirst[0].services[0].state, 'cached')
  assert.equal(afterFirst[1].services[1].state, 'checking')
  assert.equal(afterFirst[2].services[0].state, 'cached')
  assert.equal(afterFirst[2].services[0].filename, 'Example.mkv')
  assert.equal(afterFirst[2].services[1].state, 'checking')

  overrides = finalizeCheckingOverrides(
    sampleReleases,
    new Set(['occ-mixed', 'occ-pending']),
    overrides,
  )
  const finalized = applyAvailabilityOverrides(sampleReleases, overrides)
  assert.equal(finalized[1].services[1].state, 'unknown')
  assert.equal(finalized[2].services[0].state, 'cached')
  assert.equal(finalized[2].services[1].state, 'unknown')
})

test('patchReleasePageAvailability and finalizeReleasePageChecking update cached pages cleanly', () => {
  const page = { items: sampleReleases, total: 3, limit: 50, offset: 0 }
  const patched = patchReleasePageAvailability(page, [
    {
      occurrence_id: 'occ-mixed',
      service: { service: 'alldebrid', state: 'uncached', can_add: true },
    },
  ])
  assert.ok(patched?.items)
  assert.equal(patched.items[0], sampleReleases[0])
  assert.equal(patched.items[1].services[1].state, 'uncached')
  assert.equal(patched.items[2].services[0].state, 'checking')

  const finalized = finalizeReleasePageChecking(patched, new Set(['occ-mixed', 'occ-pending']))
  assert.ok(finalized?.items)
  assert.equal(finalized.items[1].services[1].state, 'uncached')
  assert.equal(finalized.items[2].services[0].state, 'unknown')
  assert.equal(finalized.items[2].services[1].state, 'unknown')
})
