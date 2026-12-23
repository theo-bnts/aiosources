import test from 'node:test'
import assert from 'node:assert/strict'
import {
  catalogSearchCategories,
  DEFAULT_SEARCH_RAIL_LIMIT,
  MAX_SEARCH_RAIL_LIMIT,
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
