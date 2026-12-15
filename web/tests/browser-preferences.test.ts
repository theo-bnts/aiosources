import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  accentPresets,
  defaultAccentColor,
  faviconHrefForAccent,
  pickRandomAccentPreset,
} from '../src/lib/accent-colors.ts'
import {
  activeAccentPreset,
  browserPreferences,
  defaultBrowserPreferences,
  normalizeBrowserPreferences,
  refreshInterval,
  rerollRandomAccentColor,
  saveBrowserPreferences,
} from '../src/lib/browser-preferences.ts'
import { dateTimeToISO, localDateTime } from '../src/lib/format.ts'

test('invalid browser preferences fall back independently without blocking the interface', () => {
  assert.deepEqual(normalizeBrowserPreferences(null), defaultBrowserPreferences)
  assert.deepEqual(
    normalizeBrowserPreferences({
      pageSize: 50000,
      timeZone: 'invalid',
      refresh: false,
      dateFormat: 'broken',
      accentColor: 'white',
    }),
    defaultBrowserPreferences,
  )
  assert.equal(normalizeBrowserPreferences({ pageSize: 25, timeZone: 'utc' }).pageSize, 25)
  assert.equal(normalizeBrowserPreferences({ accentColor: 'lavender' }).accentColor, 'lavender')
  assert.equal(normalizeBrowserPreferences({ accentColor: 'random' }).accentColor, 'random')
})

test('accent color defaults to mist and random picks strictly from curated presets', () => {
  assert.equal(defaultAccentColor, 'sky')
  assert.equal(defaultBrowserPreferences.accentColor, 'sky')
  const validIDs = new Set(accentPresets.map((preset) => preset.id))
  assert.ok(validIDs.has('sky'))
  assert.ok(!validIDs.has('sand' as never))
  assert.ok(!validIDs.has('pearl' as never))
  assert.ok(!validIDs.has('white' as never))
  assert.equal(normalizeBrowserPreferences({ accentColor: 'sand' }).accentColor, 'sky')
  for (const preset of accentPresets) {
    const picked = pickRandomAccentPreset(preset.id, () => 0.42)
    assert.ok(validIDs.has(picked.id))
    assert.notEqual(picked.id, preset.id)
  }
  try {
    saveBrowserPreferences({ ...defaultBrowserPreferences, accentColor: 'peach' })
    assert.equal(activeAccentPreset().id, 'peach')
    saveBrowserPreferences({ ...defaultBrowserPreferences, accentColor: 'random' })
    const first = activeAccentPreset().id
    assert.ok(validIDs.has(first))
    assert.notEqual(first, 'peach')
    rerollRandomAccentColor()
    assert.ok(validIDs.has(activeAccentPreset().id))
    assert.notEqual(activeAccentPreset().id, first)
  } finally {
    saveBrowserPreferences(defaultBrowserPreferences)
  }
})

test('reduced activity changes every refresh class without disabling refresh', () => {
  try {
    saveBrowserPreferences({ ...defaultBrowserPreferences, refresh: 'reduced' })
    assert.equal(refreshInterval('live'), 15000)
    assert.equal(refreshInterval('statistics'), 45000)
    assert.equal(refreshInterval('ordinary'), 90000)
    assert.equal(browserPreferences().refresh, 'reduced')
  } finally {
    saveBrowserPreferences(defaultBrowserPreferences)
  }
})

test('UTC date inputs retain the exact saved instant and unchanged fractional seconds', () => {
  try {
    saveBrowserPreferences({ ...defaultBrowserPreferences, timeZone: 'utc' })
    const saved = '2026-10-22T10:21:33.456Z'
    assert.equal(localDateTime(saved, 'seconds'), '2026-10-22T10:21:33')
    assert.equal(dateTimeToISO('2026-10-22T10:21:33', saved, 'seconds'), saved)
    assert.equal(dateTimeToISO('2026-10-22T12:30'), '2026-10-22T12:30:00.000Z')
  } finally {
    saveBrowserPreferences(defaultBrowserPreferences)
  }
})

test('retired numeric date display falls back to browser language without changing other preferences', () => {
  assert.deepEqual(
    normalizeBrowserPreferences({
      pageSize: 25,
      refresh: 'reduced',
      timeZone: 'utc',
      dateFormat: 'iso',
    }),
    {
      pageSize: 25,
      refresh: 'reduced',
      timeZone: 'utc',
      dateFormat: 'browser',
      accentColor: defaultAccentColor,
    },
  )
  assert.equal(normalizeBrowserPreferences({ dateFormat: 'english' }).dateFormat, 'english')
})

test('faviconHrefForAccent keeps static Mist svg for default and themed data URI for presets', () => {
  for (const preset of accentPresets) {
    const href = faviconHrefForAccent(preset)
    if (preset.id === defaultAccentColor) {
      assert.equal(href, '/favicon.svg')
    } else {
      assert.ok(href.startsWith('data:image/svg+xml,'))
      assert.ok(decodeURIComponent(href).includes(`fill="${preset.primary}"`))
    }
  }
})
