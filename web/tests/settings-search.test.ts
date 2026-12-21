import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  createSettingsIndex,
  searchSettings,
  settingByID,
  settingFromHash,
  settingURL,
  settingsCatalog,
  settingsHash,
  visibleSettings,
} from '../src/features/settings/lib/settings-catalog.ts'
import { runtimeSections } from '../src/features/settings/lib/runtime-settings-definitions.ts'

test('each setting has a unique, resolvable destination and every operational field is covered', () => {
  assert.equal(new Set(settingsCatalog.map((setting) => setting.id)).size, settingsCatalog.length)
  for (const setting of settingsCatalog) {
    assert.equal(settingFromHash(settingsHash(setting.id)), setting)
    assert.ok(setting.title && setting.group)
    assert.ok(setting.route === '' || setting.route.startsWith('/'))
  }
  for (const [section, definition] of Object.entries(runtimeSections))
    for (const [field, label] of definition.fields)
      assert.equal(settingByID(`runtime.${section}.${field}`)?.title, label)
  assert.equal(settingFromHash('#setting=%E0%A4%A'), undefined)
  assert.equal(settingFromHash('#setting=unknown'), undefined)
  assert.equal(settingFromHash('#maintenance'), undefined)
})

test('settings matching ignores punctuation and accents, ranks names first and tolerates a small typo', () => {
  const index = createSettingsIndex(visibleSettings({ admin: true }))
  assert.equal(searchSettings(index, 'CACHE.validity')[0].id, 'debrid.cache')
  assert.equal(searchSettings(index, 'cache validty')[0].id, 'debrid.cache')
  assert.ok(
    searchSettings(index, 'réinitialiser').some((setting) => setting.id === 'storage.reset'),
  )
  assert.ok(
    searchSettings(index, 'queued torrents').some(
      (setting) => setting.id === 'runtime.identification.queue_batch',
    ),
  )
  assert.deepEqual(searchSettings(index, ' \t '), [])
  assert.deepEqual(searchSettings(index, '<unknown setting>'), [])
  assert.ok(searchSettings(index, 'cache').length > 1)
})

test('public search only includes enabled public controls and browser preferences', () => {
  assert.ok(visibleSettings({ admin: false }).every((setting) => setting.public === 'interface'))
  const publicSettings = visibleSettings({
    admin: false,
    stremio: true,
    sources: false,
    services: ['alldebrid'],
  })
  assert.ok(publicSettings.some((setting) => setting.id === 'visitor.debrid.ad'))
  assert.ok(
    publicSettings.every(
      (setting) =>
        setting.public === 'interface' ||
        setting.public === 'stremio' ||
        setting.public === 'debrid',
    ),
  )
  assert.ok(
    publicSettings.every(
      (setting) =>
        !setting.entity && setting.title !== 'Sources' && setting.title !== 'TorBox API key',
    ),
  )
  assert.ok(
    visibleSettings({ admin: false, torznab: true, sources: true }).some(
      (setting) => setting.id === 'visitor.torznab.sources',
    ),
  )
  const adminSettings = visibleSettings({ admin: true })
  assert.ok(adminSettings.every((setting) => !setting.public || setting.public === 'interface'))
})

test('entity destinations encode identifiers and keep configuration selection separate from field targets', () => {
  const source = settingByID('source.timeout')!
  const url = new URL(settingURL(source, 'archive / one'), 'https://example.invalid')
  assert.equal(url.pathname, '/sources/indexers/torrents/settings/archive%20%2F%20one')
  assert.equal(url.searchParams.get('configure'), 'archive / one')
  assert.equal(settingFromHash(url.hash), source)
  assert.equal(settingURL(source, 'new', true), '/sources/indexers/torrents/settings/new')
  assert.equal(
    settingURL(source, 'new'),
    '/sources/indexers/torrents/settings/id/new?configure=new#setting=source.timeout',
  )
  assert.equal(
    settingURL(settingByID('imports.workers')!),
    '/sources/indexers/torrents/settings#setting=imports.workers',
  )
  assert.equal(
    settingURL(settingByID('torznab.rate')!, 'new'),
    '/connections/torznab?configure=new#setting=torznab.rate',
  )
})

test('public shared catalog settings expose only enabled data choices', () => {
  const visible = visibleSettings({
    admin: false,
    catalog: true,
    catalogEntities: { languages: true },
  })
  assert.deepEqual(
    visible
      .filter((setting) => setting.public === 'catalog')
      .map((setting) => setting.id)
      .sort(),
    [
      'visitor.catalog.fields',
      'visitor.catalog.languages',
      'visitor.catalog.sources',
      'visitor.catalog.torrents',
    ],
  )
  assert.equal(
    settingURL(settingByID('visitor.catalog.languages')!),
    '/public/connections/shared-catalogs#setting=visitor.catalog.languages',
  )
  assert.deepEqual(settingByID('visitor.catalog.languages')?.reveal, ['Shared data'])
  assert.deepEqual(settingByID('public.catalog-languages')?.reveal, ['Public shared catalog data'])
  assert.deepEqual(settingByID('trusted.catalog-languages')?.reveal, [
    'Trusted shared catalog data',
  ])
  assert.ok(!visible.some((setting) => setting.entity || setting.id === 'public.catalog'))

  const cacheOnly = visibleSettings({
    admin: false,
    catalog: true,
    catalogEntities: { torrents: false, availability: true },
  })
  assert.deepEqual(
    cacheOnly
      .filter((setting) => setting.public === 'catalog')
      .map((setting) => setting.id)
      .sort(),
    [
      'visitor.catalog.availability',
      'visitor.catalog.availability-services',
      'visitor.catalog.sources',
    ],
  )
})

test('catalog sharing and reception expose the same data menu and exact searchable leaf controls', () => {
  for (const entity of ['share', 'remote']) {
    assert.deepEqual(settingByID(`${entity}.torrents`)?.reveal, ['Shared data'])
    for (const key of ['identifiers', 'languages', 'technical', 'files'])
      assert.deepEqual(settingByID(`${entity}.${key}`)?.reveal, ['Shared data'])
    assert.deepEqual(settingByID(`${entity}.metadata`)?.reveal, ['Shared data'])
    assert.deepEqual(settingByID(`${entity}.availability`)?.reveal, ['Shared data'])
    assert.deepEqual(settingByID(`${entity}.availability-services`)?.reveal, ['Shared data'])
  }
  assert.deepEqual(settingByID('share.fields')?.reveal, ['Shared data'])
})

test('instance credential settings do not offer personal keys while optional own announces remain searchable', () => {
  const entries = visibleSettings({
    admin: false,
    trending: true,
    search: true,
    stremio: true,
    torznab: true,
    sources: true,
    services: [],
    announces: true,
  })
  assert.ok(entries.every((setting) => !setting.title.endsWith('API key')))
  assert.ok(entries.some((setting) => setting.id === 'visitor.debrid.announces'))
  assert.equal(settingByID('public.trending')?.title, 'Allow Trending')
  assert.equal(settingByID('visitor.debrid.announces')?.group, 'Debrid / Private source playback')
  const trendingOnly = visibleSettings({
    admin: false,
    trending: true,
    search: false,
    services: ['torbox'],
  })
  assert.ok(trendingOnly.some((setting) => setting.id === 'visitor.debrid.tb'))
  assert.ok(!trendingOnly.some((setting) => setting.public === 'search'))
})
