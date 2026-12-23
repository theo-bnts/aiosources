import assert from 'node:assert/strict'
import test from 'node:test'

import {
  alertCardMetric,
  alertCardSubtitle,
  alertCardSummary,
  findAlert,
  formatAlertEpisode,
  formatAlertFiltersSummary,
  formatAlertSize,
  groupAlertsByCategory,
  hasActiveAlertFilters,
  notificationChannelTypeGroups,
  notificationChannelTypeLabel,
  notificationChannelTypes,
  ownAlerts,
  parseAlertSizeInput,
  type ReleaseAlert,
} from '../src/lib/notification-types.ts'

test('parseAlertSizeInput accepts human decimal/binary sizes and exact byte counts', () => {
  assert.deepEqual(parseAlertSizeInput(''), {})
  assert.deepEqual(parseAlertSizeInput('0'), {})
  assert.deepEqual(parseAlertSizeInput('1048576'), { bytes: 1048576 })
  assert.deepEqual(parseAlertSizeInput('1 GB'), { bytes: 1_000_000_000 })
  assert.deepEqual(parseAlertSizeInput('1.5 GiB'), { bytes: 1_610_612_736 })
  assert.deepEqual(parseAlertSizeInput('500 MB'), { bytes: 500_000_000 })
  assert.deepEqual(parseAlertSizeInput('1,5 Go'), { bytes: 1_500_000_000 })
  assert.ok(parseAlertSizeInput('-5 GB').error)
  assert.ok(parseAlertSizeInput('lots').error)
})

test('formatAlertSize preserves clean round-trip units', () => {
  assert.equal(formatAlertSize(1_000_000_000), '1 GB')
  assert.equal(formatAlertSize(1024 ** 3), '1 GiB')
  assert.equal(formatAlertSize(2_000_000_000), '2 GB')
  assert.equal(formatAlertSize(1536 * 1024 ** 2), '1536 MiB')
  assert.equal(formatAlertSize(512_000_000), '512 MB')
  assert.equal(formatAlertSize(0), '')
  // The card of the alert shows the size with the unit it was typed in.
  assert.deepEqual(formatAlertFiltersSummary({ min_size: 1024 ** 3 }), ['Min 1 GiB'])
  // A size that is no whole number of units still reads back as typed.
  const typed = parseAlertSizeInput('1023.4 MiB').bytes
  assert.equal(formatAlertSize(typed), '1023.4 MiB')
})

test('an alert found outside the Alerts page is always the one of the person signed in', () => {
  const alert = (id: string, fields: Partial<ReleaseAlert>) =>
    ({ id, owner_type: 'admin', work_id: 1, ...fields }) as ReleaseAlert
  const alerts = [
    alert('reader-movie', { owner_type: 'trusted' }),
    alert('reader-episode', { owner_type: 'trusted', work_id: 2, season: 1, episode: 1 }),
    alert('episode', { work_id: 2, season: 2, episode: 1 }),
    alert('movie', {}),
  ]
  const movie = { id: 1, type: 'movie' }
  const series = { id: 2, type: 'tv' }

  const administrator = ownAlerts(alerts, false)
  assert.equal(findAlert(administrator, movie)?.id, 'movie')
  assert.equal(findAlert(administrator, series, 1, 1), undefined)
  assert.equal(findAlert(administrator, series, 2, 1)?.id, 'episode')
  assert.equal(findAlert(administrator, series)?.id, 'episode')
  assert.equal(findAlert(administrator, series, 2, NaN), undefined)
  assert.equal(findAlert(administrator, { id: 3, type: 'movie' }), undefined)

  // The server only sends trusted users their own alerts.
  assert.equal(findAlert(ownAlerts(alerts.slice(0, 2), true), movie)?.id, 'reader-movie')
  assert.deepEqual(ownAlerts(null, false), [])
})

test('alert episode and filter summaries format cleanly for display', () => {
  assert.equal(formatAlertEpisode(1, 2), 'S01E02')
  assert.equal(formatAlertEpisode(undefined, 2), '')
  assert.equal(hasActiveAlertFilters({}), false)
  assert.equal(hasActiveAlertFilters({ language_mode: 'all' }), false)
  assert.equal(hasActiveAlertFilters({ min_size: 1_000_000_000 }), true)
  assert.deepEqual(
    formatAlertFiltersSummary(
      {
        providers: ['src-a'],
        language: 'fr',
        language_mode: 'multi',
        min_size: 1_000_000_000,
        cached_only: true,
      },
      (id) => (id === 'src-a' ? 'Tracker A' : id),
    ),
    ['Tracker A', 'FR + MULTI', 'Min 1 GB', 'Cached only'],
  )
  assert.equal(notificationChannelTypeLabel('discord'), 'Discord')
  assert.equal(notificationChannelTypeLabel('webhook'), 'Generic webhook')
  assert.deepEqual(
    notificationChannelTypeGroups.map((group) => ({
      label: group.label,
      values: group.options.map((option) => option.value),
    })),
    [
      { label: 'Generic', values: ['webhook'] },
      { label: 'Messaging', values: ['discord', 'slack', 'telegram'] },
      { label: 'Push services', values: ['gotify', 'ntfy'] },
    ],
  )
  assert.deepEqual(
    notificationChannelTypes.map((option) => option.value),
    ['webhook', 'discord', 'slack', 'telegram', 'gotify', 'ntfy'],
  )
})

test('groupAlertsByCategory mirrors Search category order and hides empty categories', () => {
  const sample = (partial: Partial<ReleaseAlert>): ReleaseAlert => ({
    id: 'a-1',
    owner_type: 'admin',
    work_id: 1,
    media_type: 'movie',
    title: 'Sample',
    channel_id: 'ch-1',
    channel_name: 'Discord Movies',
    channel_type: 'discord',
    filters: {},
    status: 'watching',
    attempts: 0,
    next_attempt: '2026-11-28T12:00:00Z',
    revision: 1,
    created_at: '2026-11-28T12:00:00Z',
    updated_at: '2026-11-28T12:00:00Z',
    ...partial,
  })
  const movie = sample({
    id: 'a-movie',
    work_id: 10,
    media_type: 'movie',
    title: 'Zelo 3',
    years: [2027],
  })
  const episode = sample({
    id: 'a-tv',
    work_id: 11,
    media_type: 'tv',
    title: 'Cloud Chronicle',
    season: 2,
    episode: 4,
    filters: { min_size: 1_000_000_000 },
  })
  const album = sample({
    id: 'a-music',
    work_id: 12,
    media_type: 'music',
    title: 'Next Album',
    artists: ['Synthetic Duo'],
    music_type: 'album',
    years: [2026],
    status: 'retrying',
    last_error: 'HTTP 500',
  })

  const grouped = groupAlertsByCategory([album, episode, movie])
  assert.deepEqual(
    grouped.map((section) => section.category.id),
    ['videos', 'music'],
  )
  assert.equal(grouped[0].category.frame, 'portrait')
  assert.equal(grouped[1].category.frame, 'square')
  assert.deepEqual(
    grouped[0].items.map((item) => item.id),
    ['a-tv', 'a-movie'],
  )
  assert.equal(alertCardSummary(movie), 'Movie · 2027')
  assert.equal(alertCardSummary(episode), 'Series · S02E04')
  assert.equal(alertCardSubtitle(album), 'Synthetic Duo')
  assert.equal(alertCardSummary(album), 'Album · 2026')
  assert.equal(alertCardMetric(episode).label, 'Discord Movies · Min 1 GB')
  assert.equal(alertCardMetric(album).label, 'Retrying delivery')
  assert.match(alertCardMetric(album).title, /HTTP 500/)
})
