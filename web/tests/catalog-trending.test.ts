import test from 'node:test'
import assert from 'node:assert/strict'
import {
  defaultTrendingPeriod,
  parseTrendingPeriod,
  trendingCategories,
  trendingPeriodLabel,
  trendingPeriods,
  type CatalogTrendingItem,
} from '../src/features/catalog/lib/catalog-trending.ts'
import {
  catalogCardSubtitle,
  catalogCardSummary,
  catalogMetricLabel,
  catalogMetricTitle,
  catalogPrimaryYear,
} from '../src/lib/catalog-cards.ts'

test('trending period parsing validates supported periods and falls back to week', () => {
  assert.equal(defaultTrendingPeriod, 'week')
  assert.deepEqual(
    trendingPeriods.map((option) => option.value),
    ['day', 'week', 'month', 'quarter', 'year'],
  )
  for (const period of ['day', 'week', 'month', 'quarter', 'year'] as const) {
    assert.equal(parseTrendingPeriod(period), period)
    assert.ok(trendingPeriodLabel(period).length > 0)
  }
  assert.equal(parseTrendingPeriod(null), 'week')
  assert.equal(parseTrendingPeriod(''), 'week')
  assert.equal(parseTrendingPeriod('decade'), 'week')
})

test('trending categories keep Videos first followed by the remaining catalog categories', () => {
  assert.deepEqual(
    trendingCategories.map((category) => category.id),
    ['videos', 'games', 'software', 'music', 'books'],
  )
  assert.deepEqual(
    trendingCategories.map((category) => category.label),
    ['Videos', 'Games', 'Software', 'Music', 'Books'],
  )
})

test('trending card captions surface subtype before primary year or fallback context', () => {
  assert.equal(catalogPrimaryYear([2026, 2024, 0, -5]), 2024)
  assert.equal(catalogPrimaryYear([]), undefined)
  const captions: [
    Omit<CatalogTrendingItem, 'id' | 'title'>,
    string | undefined,
    string,
    string,
  ][] = [
    [{ type: 'movie', years: [2026], torrents: 1 }, undefined, 'Movie · 2026', '1 torrent'],
    [{ type: 'tv', years: [2025, 2024], torrents: 12 }, undefined, 'Series · 2024', '12 torrents'],
    [
      { type: 'software', years: [], vendor: 'Example Vendor', torrents: 5 },
      undefined,
      'Software · Example Vendor',
      '5 torrents',
    ],
    [
      { type: 'music', years: [], artists: ['The Synths'], torrents: 3 },
      'The Synths',
      'Music',
      '3 torrents',
    ],
    [
      {
        type: 'music',
        music_type: 'ep',
        years: [2025],
        artists: ['The Synths', 'Nova'],
        torrents: 3,
      },
      'The Synths, Nova',
      'EP · 2025',
      '3 torrents',
    ],
    [
      { type: 'music', music_type: 'album', years: [2025], artists: ['The Synths'], torrents: 3 },
      'The Synths',
      'Album · 2025',
      '3 torrents',
    ],
    [
      { type: 'book', years: [], authors: ['Ada Lovelace'], torrents: 2 },
      'Ada Lovelace',
      'Book',
      '2 torrents',
    ],
    [{ type: 'game', years: [], torrents: 7 }, undefined, 'Game', '7 torrents'],
  ]
  for (const [item, subtitle, summary, metric] of captions) {
    assert.equal(catalogCardSubtitle(item), subtitle)
    assert.equal(catalogCardSummary(item), summary)
    assert.equal(catalogMetricLabel(item), metric)
  }
})

test('trending TV metrics round per-episode and per-season averages consistently with torrent counts', () => {
  const episodic = {
    id: 10,
    type: 'tv' as const,
    title: 'Weekly Hit',
    years: [2025, 2026],
    torrents: 262,
    episodes: 4,
    torrents_per_episode: 65.5,
  }
  assert.equal(catalogMetricLabel(episodic), '66 torrents/episode')
  assert.equal(catalogCardSummary(episodic), 'Series · 2025')
  assert.equal(catalogMetricTitle(episodic), '262 torrents · 4 episodes (66 torrents/episode)')

  const singularEp = {
    id: 11,
    type: 'tv' as const,
    title: 'Daily Soap',
    years: [2024],
    torrents: 12,
    episodes: 10,
    torrents_per_episode: 1.2,
  }
  assert.equal(catalogMetricLabel(singularEp), '1 torrent/episode')
  assert.equal(catalogCardSummary(singularEp), 'Series · 2024')
  assert.equal(catalogMetricTitle(singularEp), '12 torrents · 10 episodes (1 torrent/episode)')

  const singleEp = {
    id: 12,
    type: 'tv' as const,
    title: 'Premiere',
    years: [2026],
    torrents: 125,
    episodes: 1,
    torrents_per_episode: 125.4,
  }
  assert.equal(catalogMetricLabel(singleEp), '125 torrents/episode')
  assert.equal(catalogMetricTitle(singleEp), '125 torrents · 1 episode (125 torrents/episode)')

  const multiSeason = {
    id: 13,
    type: 'tv' as const,
    title: 'Archive Packs',
    years: [2020],
    torrents: 11,
    seasons: 5,
    torrents_per_season: 2.2,
  }
  assert.equal(catalogMetricLabel(multiSeason), '2 torrents/season')
  assert.equal(catalogCardSummary(multiSeason), 'Series · 2020')
  assert.equal(catalogMetricTitle(multiSeason), '11 torrents · 5 seasons (2 torrents/season)')

  const singleSeasonRate = {
    id: 15,
    type: 'tv' as const,
    title: 'Boxed Anthology',
    years: [2021],
    torrents: 2,
    seasons: 2,
    torrents_per_season: 1,
  }
  assert.equal(catalogMetricLabel(singleSeasonRate), '1 torrent/season')
  assert.equal(catalogMetricTitle(singleSeasonRate), '2 torrents · 2 seasons (1 torrent/season)')

  const movie = {
    id: 14,
    type: 'movie' as const,
    title: 'Regular Movie',
    years: [2026],
    torrents: 20,
  }
  assert.equal(catalogMetricLabel(movie), '20 torrents')
  assert.equal(catalogMetricTitle(movie), undefined)
})
