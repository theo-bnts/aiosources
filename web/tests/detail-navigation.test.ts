import test from 'node:test'
import assert from 'node:assert/strict'
import { detailBackLink, listViewState } from '../src/app/navigation/detail-navigation.ts'

test('trusted Search return links preserve the user workspace and applied filters', () => {
  const list = listViewState({
    pathname: '/trusted/browse/search',
    search: '?q=Example&type=book&limit=25',
  })
  const detail = listViewState(
    { pathname: '/trusted/browse/search/101', search: '?cached_only=true' },
    list,
  )
  const back = detailBackLink(detail, { to: '/trusted/browse/search', label: 'Search' })!
  assert.equal(back.to, '/trusted/browse/search/101?cached_only=true')
  assert.equal(
    detailBackLink(back.state, { to: '/trusted/browse/search', label: 'Search' })?.to,
    '/trusted/browse/search?q=Example&type=book&limit=25',
  )
  assert.equal(listViewState({ pathname: '/trusted/administration', search: '' }), undefined)
})

test('detail return links retain the complete public list view and direct links keep their fallback', () => {
  const fallback = { to: '/sources/indexers/torrents/history', label: 'All runs' }
  assert.deepEqual(
    detailBackLink(
      listViewState({
        pathname: '/sources/indexers/torrents/history',
        search: '?provider=example&limit=25&offset=50',
      }),
      fallback,
    ),
    {
      to: '/sources/indexers/torrents/history?provider=example&limit=25&offset=50',
      label: 'Torrent history',
    },
  )
  assert.equal(detailBackLink(null, fallback), fallback)
  assert.equal(detailBackLink({ returnView: { pathname: '/', search: '' } }), undefined)
  assert.equal(listViewState({ pathname: '/secrets', search: '' }), undefined)
  assert.deepEqual(
    detailBackLink(
      listViewState({
        pathname: '/sources/indexers/torrents/history/run-one',
        search: '?tab=raw&raw_status=error&raw_offset=50',
      }),
      fallback,
    ),
    {
      to: '/sources/indexers/torrents/history/run-one?tab=raw&raw_status=error&raw_offset=50',
      label: 'Processed records',
    },
  )
  for (const [pathname, search, label] of [
    ['/sources/files/explorer', '?q=example&provider=source&sort=oldest', 'Files'],
    ['/browse/trending', '?period=month', 'Trending'],
    ['/public/browse/trending', '?period=quarter', 'Trending'],
    ['/trusted/browse/trending', '?period=year', 'Trending'],
    ['/browse/search', '?q=example&type=tv&offset=50', 'Search'],
    ['/public/browse/search', '?q=example&type=tv&year=2026&offset=50', 'Search'],
    ['/browse/search/torrents', '?q=example&provider=source&offset=50', 'Search torrents'],
    ['/public/browse/search/torrents', '?q=example&cached_only=true', 'Search torrents'],
    ['/sources/remote-catalogs/settings', '?q=example&state=disabled', 'Remote catalogs'],
    ['/sources/remote-catalogs/history', '?status=failed&offset=50', 'Remote catalog history'],
    ['/sources/remote-catalogs/history/run-one', '?tab=raw&raw_offset=50', 'Processed records'],
    ['/sources/indexers/torrents/history/run-one', '?tab=raw&raw_offset=50', 'Processed records'],
    ['/sources/indexers/torrents/history/raw/42', '', 'Processed record'],
    ['/sources/indexers/torrents/settings/source-one', '', 'Source settings'],
    ['/administration/logs', '?service=tmdb', 'Logs'],
    ['/administration/storage/statistics', '', 'Storage'],
  ]) {
    assert.deepEqual(detailBackLink(listViewState({ pathname, search }), fallback), {
      to: pathname + search,
      label,
    })
  }
})

test('return links reject external addresses, arbitrary routes and malformed browser state', () => {
  const fallback = { to: '/sources/indexers/torrents/history', label: 'All runs' }
  for (const state of [
    null,
    'invalid',
    { returnView: { pathname: '//outside.example', search: '' } },
    { returnView: { pathname: 'https://outside.example/browse/search', search: '' } },
    { returnView: { pathname: '/secrets', search: '' } },
    { returnView: { pathname: '/raw', search: '?run=one' } },
    { returnView: { pathname: '/sources/indexers/torrents/history/..', search: '' } },
    { returnView: { pathname: '/sources/indexers/torrents/settings/..', search: '' } },
    {
      returnView: { pathname: '/sources/indexers/torrents/settings/source/unrelated', search: '' },
    },
    { returnView: { pathname: 'constructor', search: '' } },
    {
      returnView: {
        pathname: '/sources/indexers/torrents/history',
        search: 'https://outside.example',
      },
    },
    {
      returnView: {
        pathname: '/sources/indexers/torrents/history',
        search: '?q=example#unrelated',
      },
    },
    { returnView: { pathname: '/sources/indexers/torrents/history', search: 25 } },
  ])
    assert.equal(detailBackLink(state, fallback), fallback)
})

test('nested details retain the original filtered view on each return', () => {
  const history = listViewState({
    pathname: '/sources/indexers/torrents/history',
    search: '?provider=example&status=failed',
  })
  const run = listViewState(
    { pathname: '/sources/indexers/torrents/history/run-one', search: '?tab=raw&raw_offset=50' },
    history,
  )
  const back = detailBackLink(run, { to: '/sources/indexers/torrents/history', label: 'History' })!
  assert.equal(back.to, '/sources/indexers/torrents/history/run-one?tab=raw&raw_offset=50')
  assert.deepEqual(back.state, history)
  assert.deepEqual(
    detailBackLink(back.state, { to: '/sources/indexers/torrents/history', label: 'History' }),
    {
      to: '/sources/indexers/torrents/history?provider=example&status=failed',
      label: 'Torrent history',
    },
  )
  assert.deepEqual(
    detailBackLink(
      run,
      { to: '/sources/indexers/torrents/history', label: 'History' },
      '/sources/indexers/torrents/history/run-one',
    ),
    {
      to: '/sources/indexers/torrents/history?provider=example&status=failed',
      label: 'Torrent history',
    },
  )
})

test('download operations can return to releases and then the original title search', () => {
  const titles = listViewState({
    pathname: '/browse/search',
    search: '?q=example&type=movie&year=2021',
  })
  const releases = listViewState(
    { pathname: '/browse/search/123', search: '?q=example&cached_only=true' },
    titles,
  )
  const back = detailBackLink(releases, { to: '/debrid/history', label: 'History' })!
  assert.equal(back.to, '/browse/search/123?q=example&cached_only=true')
  assert.equal(back.label, 'Source releases')
  assert.deepEqual(back.state, titles)
  const torrents = listViewState(
    { pathname: '/browse/search/torrents', search: '?q=example&provider=source&offset=50' },
    titles,
  )
  const directBack = detailBackLink(torrents, { to: '/debrid/history', label: 'History' })!
  assert.equal(directBack.to, '/browse/search/torrents?q=example&provider=source&offset=50')
  assert.equal(directBack.label, 'Search torrents')
  assert.deepEqual(directBack.state, titles)
})

test('return ancestry copies only valid local views and bounds cyclic browser state', () => {
  const view = {
    pathname: '/sources/indexers/torrents/history/run-one',
    search: '?tab=raw',
    returnView: {},
  }
  view.returnView = view
  let result = detailBackLink(
    { returnView: view },
    { to: '/sources/indexers/torrents/history', label: 'History' },
  )!
  let depth = 0
  while (result.state) {
    result = detailBackLink(result.state, {
      to: '/sources/indexers/torrents/history',
      label: 'History',
    })!
    assert.ok(++depth <= 6)
  }
  const state = listViewState(
    { pathname: '/sources/indexers/torrents/history/run-one', search: '' },
    { returnView: { pathname: '//outside.example', search: '' }, credential: 'do-not-copy' },
  )
  assert.deepEqual(state, {
    returnView: { pathname: '/sources/indexers/torrents/history/run-one', search: '' },
  })
})
