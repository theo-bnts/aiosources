import test from 'node:test'
import assert from 'node:assert/strict'
import {
  catalogSearchCategories,
  catalogSearchPlan,
  compareCatalogTitles,
  DEFAULT_SEARCH_RAIL_LIMIT,
  hasCatalogRanking,
  MAX_SEARCH_RAIL_LIMIT,
  mergeCatalogPages,
  nextSearchRailLimit,
} from '../src/features/catalog/lib/catalog-search-results.ts'
import {
  catalogCardSubtitle,
  catalogCardSummary,
  catalogMetricLabel,
  catalogMetricTitle,
  catalogMusicTypeLabel,
  catalogSubtypeLabel,
  defaultCatalogCardRatio,
  MAX_CATALOG_CARD_RATIO,
  MIN_CATALOG_CARD_RATIO,
  resolveCatalogCardRatio,
} from '../src/lib/catalog-cards.ts'
import type { CatalogTitle } from '../src/features/catalog/lib/catalog-search-types.ts'

function title(id: number, type: CatalogTitle['type'], year: number): CatalogTitle {
  return {
    id,
    type,
    title: `Example ${id}`,
    years: [2099],
    tmdb: '',
    imdb: '',
    releases: 1,
    providers: [],
    seasons: null,
    selection: {},
    ranking: { precision: 4, relevance: 1, year },
  }
}

test('category requests preserve selected formats and query books once without duplication', () => {
  const plan = catalogSearchPlan('', 50, 0)
  assert.equal(plan.parallel, true)
  assert.deepEqual(
    plan.requests.map(({ category, type, limit, offset }) => ({ category, type, limit, offset })),
    [
      { category: 'Videos', type: 'movie,tv', limit: 50, offset: 0 },
      { category: 'Games', type: 'game', limit: 50, offset: 0 },
      { category: 'Software', type: 'software', limit: 50, offset: 0 },
      { category: 'Music', type: 'music', limit: 50, offset: 0 },
      { category: 'Books', type: 'ebook,audiobook,book', limit: 50, offset: 0 },
    ],
  )
  assert.deepEqual(
    catalogSearchPlan('audiobook,movie,ebook,audiobook', 25, 25).requests.map((r) => r.type),
    ['movie', 'ebook,audiobook'],
  )
  assert.deepEqual(catalogSearchPlan('ebook,audiobook', 50, 100).requests, [
    { category: 'Books', type: 'ebook,audiobook', limit: 50, offset: 100, categories: 1 },
  ])
  for (const type of ['unknown', 'movie,unknown', 'movie,']) {
    const invalid = catalogSearchPlan(type, 50, 0)
    assert.equal(invalid.parallel, false)
    assert.equal(invalid.requests[0].type, type, 'invalid selections must still reach validation')
  }
})

test('late categories use SQL ranking, including stored years and stable identifiers', () => {
  const movie = title(1, 'movie', 2026)
  const game = title(2, 'game', 2010)
  const book = title(3, 'book', 2020)
  const page = (items: CatalogTitle[]) => ({ items, total: items.length, limit: 50, offset: 0 })
  assert.deepEqual(mergeCatalogPages([page([game]), page([movie])], 50, 0).items, [movie, game])
  assert.deepEqual(mergeCatalogPages([page([game]), page([movie]), page([book])], 50, 0).items, [
    movie,
    book,
    game,
  ])
  const precise = { ...title(4, 'tv', 2000), ranking: { precision: 5, relevance: 0, year: 2000 } }
  const partial = { ...title(5, 'book', 2100), ranking: { precision: 1, relevance: 1, year: 2100 } }
  const lowerSimilarity = {
    ...title(6, 'tv', 2100),
    ranking: { precision: 4, relevance: 0.8, year: 2100 },
  }
  const tied = title(7, 'book', 2010)
  assert.deepEqual([partial, game, tied, precise, lowerSimilarity].sort(compareCatalogTitles), [
    precise,
    game,
    tied,
    lowerSimilarity,
    partial,
  ])
  assert.equal(hasCatalogRanking(movie), true)
  assert.equal(hasCatalogRanking({ ...movie, ranking: undefined }), false)
  assert.equal(
    hasCatalogRanking({ ...movie, ranking: { precision: 4, relevance: NaN, year: 2020 } }),
    false,
  )
})

test('bounded category prefixes produce the same global page and total at every supported size', () => {
  const kinds = ['movie', 'game', 'software', 'music', 'book'] as const
  const all = Array.from({ length: 240 }, (_, i) => title(i + 1, kinds[i % 5], 2100 - i))
  for (const limit of [25, 50, 100]) {
    for (const offset of [0, 25, 100, 175]) {
      const plan = catalogSearchPlan('', limit, offset)
      if (!plan.parallel) {
        assert.ok(offset + limit > 200)
        assert.equal(plan.requests.length, 1)
        assert.equal(plan.requests[0].offset, offset)
        assert.equal(plan.requests[0].categories, 5)
        continue
      }
      const pages = kinds.map((kind) => {
        const items = all.filter((item) => item.type === kind)
        return {
          items: items.slice(0, offset + limit),
          total: items.length,
          offset: 0,
          limit: offset + limit,
        }
      })
      const combined = mergeCatalogPages(pages.reverse(), limit, offset)
      assert.deepEqual(combined.items, all.slice(offset, offset + limit))
      assert.equal(combined.total, all.length)
    }
  }
  assert.deepEqual(
    mergeCatalogPages([{ items: null, total: 0, limit: 50, offset: 0 }], 50, 0).items,
    [],
  )
})

test('catalogSearchCategories matches Trending category order and frames while preserving filters', () => {
  assert.deepEqual(catalogSearchCategories(''), [
    { id: 'videos', label: 'Videos', frame: 'portrait', type: 'movie,tv' },
    { id: 'games', label: 'Games', frame: 'portrait', type: 'game' },
    { id: 'software', label: 'Software', frame: 'icon', type: 'software' },
    { id: 'music', label: 'Music', frame: 'square', type: 'music' },
    { id: 'books', label: 'Books', frame: 'portrait', type: 'ebook,audiobook,book' },
  ])
  assert.deepEqual(catalogSearchCategories('tv,ebook'), [
    { id: 'videos', label: 'Videos', frame: 'portrait', type: 'tv' },
    { id: 'books', label: 'Books', frame: 'portrait', type: 'ebook' },
  ])
  assert.deepEqual(catalogSearchCategories('unknown'), [
    { id: 'catalog', label: 'Catalog', frame: 'portrait', type: 'unknown' },
  ])
  assert.equal(DEFAULT_SEARCH_RAIL_LIMIT, 50)
  assert.equal(nextSearchRailLimit(25, 25), 50)
  assert.equal(nextSearchRailLimit(50, 50), 100)
  assert.equal(nextSearchRailLimit(50), 100)
  assert.equal(nextSearchRailLimit(100, 100), MAX_SEARCH_RAIL_LIMIT)
  assert.equal(nextSearchRailLimit(175, 50), MAX_SEARCH_RAIL_LIMIT)
  assert.equal(catalogMetricLabel({ type: 'movie', torrents: 5 }), '5 torrents')
  assert.equal(catalogMetricLabel({ type: 'movie', torrents: 1234 }), '1,234 torrents')
  assert.equal(
    catalogMetricLabel({ type: 'tv', torrents: 12, episodes: 4, torrents_per_episode: 3 }),
    '3 torrents/episode',
  )
  assert.equal(
    catalogMetricTitle({ type: 'tv', torrents: 12, episodes: 4, torrents_per_episode: 3 }),
    '12 torrents · 4 episodes (3 torrents/episode)',
  )
  assert.equal(
    catalogMetricLabel({ type: 'tv', torrents: 6, seasons: 3, torrents_per_season: 2 }),
    '2 torrents/season',
  )
  assert.equal(
    catalogMetricTitle({ type: 'tv', torrents: 6, seasons: 3, torrents_per_season: 2 }),
    '6 torrents · 3 seasons (2 torrents/season)',
  )
  assert.equal(catalogSubtypeLabel({ type: 'movie' }), 'Movie')
  assert.equal(catalogSubtypeLabel({ type: 'tv' }), 'Series')
  assert.equal(catalogSubtypeLabel({ type: 'music', music_type: 'album' }), 'Album')
  assert.equal(catalogSubtypeLabel({ type: 'music', music_type: 'ep' }), 'EP')
  assert.equal(catalogSubtypeLabel({ type: 'music', music_type: 'EP' }), 'EP')
  assert.equal(catalogSubtypeLabel({ type: 'music', music_type: 'single' }), 'Single')
  assert.equal(catalogSubtypeLabel({ type: 'music', music_type: 'broadcast' }), 'Broadcast')
  assert.equal(catalogSubtypeLabel({ type: 'music', music_type: 'other' }), 'Other')
  assert.equal(catalogMusicTypeLabel('soundtrack'), 'Soundtrack')
  assert.equal(catalogMusicTypeLabel(''), 'Music')
  assert.equal(
    catalogCardSubtitle({ type: 'music', artists: ['Synthetic Duo', 'Robin Ashe'] }),
    'Synthetic Duo, Robin Ashe',
  )
  assert.equal(catalogCardSubtitle({ type: 'book', authors: ['Morgan Vale'] }), 'Morgan Vale')
  assert.equal(catalogCardSubtitle({ type: 'movie', artists: ['Ignored'] }), undefined)
  assert.equal(catalogCardSummary({ type: 'tv', years: [2024, 2026] }), 'Series · 2024')
  assert.equal(catalogCardSummary({ type: 'movie', years: [2026] }), 'Movie · 2026')
})

test('resolveCatalogCardRatio adapts frame width to loaded artwork without cropping and keeps sensible defaults', () => {
  assert.equal(defaultCatalogCardRatio('portrait'), 2 / 3)
  assert.equal(defaultCatalogCardRatio('square'), 1)
  assert.equal(defaultCatalogCardRatio('icon'), 1)

  // Missing or invalid image dimensions keep the category default ratio.
  assert.equal(resolveCatalogCardRatio('portrait'), 2 / 3)
  assert.equal(resolveCatalogCardRatio('square', 0, 500), 1)
  assert.equal(resolveCatalogCardRatio('portrait', 300, -1), 2 / 3)
  assert.equal(resolveCatalogCardRatio('portrait', Number.NaN, 300), 2 / 3)
  assert.equal(resolveCatalogCardRatio('square', Number.POSITIVE_INFINITY, 300), 1)

  // Loaded portrait and square covers follow the natural ratio (narrower and wider).
  assert.equal(resolveCatalogCardRatio('portrait', 72, 144), 0.5)
  assert.equal(resolveCatalogCardRatio('portrait', 96, 144), 2 / 3)
  assert.equal(resolveCatalogCardRatio('portrait', 264, 352), 0.75)
  assert.equal(resolveCatalogCardRatio('portrait', 96, 96), 1)
  assert.equal(resolveCatalogCardRatio('portrait', 144, 96), 1.5)
  assert.equal(resolveCatalogCardRatio('square', 320, 500), 0.64)
  assert.equal(resolveCatalogCardRatio('square', 500, 500), 1)
  assert.equal(resolveCatalogCardRatio('square', 600, 300), 2)

  // Extreme outlier ratios are bounded while object-contain keeps images uncropped.
  assert.equal(resolveCatalogCardRatio('portrait', 40, 500), MIN_CATALOG_CARD_RATIO)
  assert.equal(resolveCatalogCardRatio('square', 1200, 200), MAX_CATALOG_CARD_RATIO)

  // Software icons stay square padded tiles.
  assert.equal(resolveCatalogCardRatio('icon', 512, 256), 1)
  assert.equal(resolveCatalogCardRatio('icon', 256, 512), 1)
})
