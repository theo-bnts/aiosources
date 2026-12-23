import test from 'node:test'
import assert from 'node:assert/strict'
import {
  resolveVisitorSection,
  visitorSectionPaths,
  type PublicInfo,
} from '../src/features/connections/lib/public-types.ts'

const closed: PublicInfo = { enabled: true, providers: [] }
const instanceDebrid = { use_instance_debrid: true, use_instance_announces: true }

test('each permission opens its own visitor section at its current and former addresses', () => {
  for (const [section, permission, path, formerPath] of [
    ['stremio', 'stremio_enabled', '/connections/stremio', ''],
    ['trending', 'trending_enabled', '/browse/trending', '/trending'],
    ['search', 'search_enabled', '/browse/search', '/search'],
    ['torznab', 'torznab_enabled', '/connections/torznab', '/torznab'],
    ['sharedCatalogs', 'catalog_enabled', '/connections/shared-catalogs', '/sharing'],
    ['alerts', 'alerts_enabled', '/connections/alerts', '/alerts'],
  ] as const) {
    const info = { ...closed, ...instanceDebrid, [permission]: true }
    const target = `/trusted${path}`
    assert.deepEqual(visitorSectionPaths(info, '/trusted'), [target], section)
    for (const pathname of [target, `/trusted${formerPath}`]) {
      assert.deepEqual(resolveVisitorSection(info, pathname, '/trusted'), {
        section,
        canonicalPath: target,
        fallbackTarget: target,
      })
      assert.equal(resolveVisitorSection(closed, pathname, '/trusted').canonicalPath, undefined)
    }
    assert.equal(
      resolveVisitorSection(info, '/trusted/unknown', '/trusted').canonicalPath,
      undefined,
    )
  }
})

test('alerts stay reserved to trusted users', () => {
  const info = { ...closed, alerts_enabled: true }
  assert.deepEqual(visitorSectionPaths(info, '/public'), [])
  assert.equal(
    resolveVisitorSection(info, '/public/connections/alerts', '/public').canonicalPath,
    undefined,
  )
})

test('Debrid opens while visitors use their own accounts or announce URLs', () => {
  const debrid = (info: Partial<PublicInfo>) =>
    resolveVisitorSection({ ...closed, ...info }, '/public/debrid/settings', '/public')
      .canonicalPath
  assert.equal(debrid({ search_enabled: true }), '/public/debrid')
  assert.equal(debrid({ search_enabled: true, ...instanceDebrid }), undefined)
  const announces = { ...instanceDebrid, use_instance_announces: false }
  assert.equal(debrid({ torznab_enabled: true, ...announces }), undefined)
  assert.equal(
    debrid({
      torznab_enabled: true,
      ...announces,
      private_sources: [{ id: 'example', name: 'Example' }],
    }),
    '/public/debrid',
  )
})

test('title pages open from Search or Trending and torrent search follows Search', () => {
  const resolve = (info: Partial<PublicInfo>, pathname: string) =>
    resolveVisitorSection({ ...closed, ...info }, pathname, '/public')
  assert.deepEqual(resolve({ search_enabled: true, trending_enabled: true }, '/public/search/42'), {
    section: 'search',
    canonicalPath: '/public/browse/search/42',
    fallbackTarget: '/public/browse/trending',
  })
  assert.deepEqual(resolve({ trending_enabled: true }, '/public/browse/search/42'), {
    section: 'trending',
    canonicalPath: '/public/browse/search/42',
    fallbackTarget: '/public/browse/trending',
  })
  assert.equal(resolve({}, '/public/browse/search/42').canonicalPath, undefined)
  assert.deepEqual(resolve({ search_enabled: true }, '/public/search/torrents'), {
    section: 'search',
    canonicalPath: '/public/browse/search/torrents',
    fallbackTarget: '/public/browse/search',
  })
  assert.equal(
    resolve({ trending_enabled: true }, '/public/browse/search/torrents').canonicalPath,
    undefined,
  )
})
