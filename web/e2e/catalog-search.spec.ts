import { openDisclosure } from './disclosures'
import type { Page } from '@playwright/test'
import pg from 'pg'
import { test, expect, selectMultiple, createStremioAccess, saveSettings } from './fixtures'
import type { TestServer } from './server'

async function seedCatalog(page: Page, server: TestServer, debrid = false) {
  const session = await (await page.request.get('/api/session')).json()
  const headers = { 'X-CSRF-Token': session.csrf_token, Origin: server.origin }
  for (const [id, name] of [
    ['alpha', 'Alpha source'],
    ['zulu', 'Zulu source'],
  ]) {
    expect(
      (
        await page.request.put(`/api/providers/${id}`, {
          headers,
          data: {
            revision: '',
            json: JSON.stringify({
              version: 1,
              id,
              name,
              adapter: 'http_json',
              enabled: false,
              url: server.sourceURL,
            }),
          },
        })
      ).status(),
    ).toBe(200)
  }
  const status = await (await page.request.get('/api/aiosources')).json()
  status.config.auto_sync = false
  status.config.auto_match = false
  status.config.trackers = {
    alpha: { private: true, announce_secret: '' },
    zulu: { private: false, announce_secret: '' },
  }
  if (debrid) {
    expect(
      (
        await page.request.put('/api/secrets/catalog_fixture', {
          headers,
          data: { revision: 0, value: 'synthetic-never-sent-catalog-key' },
        })
      ).status(),
    ).toBe(204)
    status.config.torbox_secret = 'catalog_fixture'
  }
  expect(
    (await page.request.put('/api/aiosources/config', { headers, data: status.config })).status(),
  ).toBe(204)
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(`INSERT INTO aiosources.aio_works(media_type,tmdb_id,imdb_id,years,display_title)
      VALUES('movie','101','tt1234567',ARRAY[2026],'Example Film: New Day'),('tv','202','tt2345678',ARRAY[2026],'Example Series');
      INSERT INTO aiosources.aio_titles(work_id,title,normalized) SELECT id,display_title,CASE WHEN media_type='movie' THEN 'example film new day' ELSE 'example series' END FROM aiosources.aio_works;
      INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES
      ('alpha','film-one','{"title":"Example-Film.New.Day.2026.1080p","info_hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","size":100,"imdb_id":"tt1234567"}'),
      ('zulu','film-two','{"title":"Example-Film.New.Day.2026.2160p","info_hash":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","size":200,"imdb_id":"tt1234567"}'),
      ('alpha','series-one','{"title":"Example.Series.S02E03.1080p","info_hash":"cccccccccccccccccccccccccccccccccccccccc","size":100,"imdb_id":"tt2345678"}');
      INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
      SELECT t.provider_id,t.source_id,t.fields_fingerprint,w.id,w.revision,'matched','native identifier' FROM aiosources.torrents t JOIN aiosources.aio_works w ON w.imdb_id=t.fields->>'imdb_id';
      DELETE FROM aiosources.aio_match_queue;
      INSERT INTO aiosources.aio_shared_availability(service,hash,cached,checked_at,files) VALUES
      ('torbox','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',true,now(),'[{"path":"Example.Film.New.Day.2026.mkv","size":100}]'),
      ('torbox','bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb',false,now(),'[]'),
      ('torbox','cccccccccccccccccccccccccccccccccccccccc',true,now(),'[{"path":"Example.Series.S02E03.mkv","size":100}]');`)
    const works = await db.query('SELECT id,media_type FROM aiosources.aio_works')
    return Object.fromEntries(works.rows.map((row) => [row.media_type, String(row.id)])) as Record<
      string,
      string
    >
  } finally {
    await db.end()
  }
}

test('catalog covers preserve natural aspect ratios at uniform height, keep default placeholders, and gray out unavailable titles', async ({
  page,
  server,
}) => {
  const ids = await seedCatalog(page, server)
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(`UPDATE aiosources.aio_works SET poster_path=CASE WHEN media_type='movie' THEN '/portrait.jpg' ELSE '/landscape.jpg' END;
      INSERT INTO aiosources.aio_works(media_type,tmdb_id,imdb_id,years,display_title,poster_path)
      VALUES
        ('movie','102','tt1234568',ARRAY[2026],'Example Narrow','/narrow.jpg'),
        ('movie','103','tt1234569',ARRAY[2026],'Example Blank',''),
        ('movie','104','tt1234570',ARRAY[2026],'Example Upcoming','/portrait.jpg');
      INSERT INTO aiosources.aio_works(media_type,igdb_id,years,display_title,poster_path)
      VALUES('game','303',ARRAY[2026],'Example Game','syntheticSquare');
      INSERT INTO aiosources.aio_titles(work_id,title,normalized)
      SELECT id,display_title,lower(display_title) FROM aiosources.aio_works WHERE tmdb_id IN ('102','103','104') OR igdb_id='303';
      INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES
      ('zulu','film-narrow','{"title":"Example.Narrow.2026.1080p","info_hash":"1111111111111111111111111111111111111111","size":150,"imdb_id":"tt1234568"}'),
      ('zulu','film-blank','{"title":"Example.Blank.2026.1080p","info_hash":"2222222222222222222222222222222222222222","size":120,"imdb_id":"tt1234569"}'),
      ('zulu','game-one','{"title":"Example.Game.Windows.v1.2.3","info_hash":"dddddddddddddddddddddddddddddddddddddddd","size":300,"igdb_id":"303"}');
      INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
      SELECT t.provider_id,t.source_id,t.fields_fingerprint,w.id,w.revision,'matched','native identifier'
      FROM aiosources.torrents t JOIN aiosources.aio_works w ON w.imdb_id=t.fields->>'imdb_id'
      WHERE w.tmdb_id IN ('102','103');
      INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
      SELECT t.provider_id,t.source_id,t.fields_fingerprint,w.id,w.revision,'matched','native identifier'
      FROM aiosources.torrents t JOIN aiosources.aio_works w ON w.igdb_id=t.fields->>'igdb_id'
      WHERE w.media_type='game';
      UPDATE aiosources.aio_matches m SET revision=w.revision FROM aiosources.aio_works w WHERE w.id=m.work_id;
      DELETE FROM aiosources.aio_match_queue;`)
  } finally {
    await db.end()
  }
  await page.route(/https:\/\/(image\.tmdb\.org|images\.igdb\.com)\//, async (route) => {
    const url = route.request().url()
    const [width, height] = url.includes('narrow')
      ? [72, 144]
      : url.includes('portrait')
        ? [48, 72]
        : url.includes('landscape')
          ? [144, 96]
          : [96, 96]
    await route.fulfill({
      contentType: 'image/svg+xml',
      body: `<svg xmlns="http://www.w3.org/2000/svg" width="${width}" height="${height}"><rect width="100%" height="100%" fill="#80c6b6"/></svg>`,
    })
  })
  for (const width of [1440, 390, 320]) {
    await page.setViewportSize({ width, height: 1000 })
    await page.goto('/search?q=example')
    await expect(page.locator('main h2')).toHaveText(['Videos', 'Games'])
    const cards = page.locator('[data-slot="catalog-card"]')
    await expect(cards).toHaveCount(5)
    const covers = page.locator('[data-slot="catalog-card"] img')
    await expect(covers).toHaveCount(4)
    await expect
      .poll(() =>
        page.locator('[data-slot="catalog-card-frame"]').evaluateAll((boxes) =>
          boxes.every((box) => {
            const rect = box.getBoundingClientRect()
            const img = box.querySelector('img')
            if (!img) return Math.abs(rect.width / rect.height - 2 / 3) < 0.03
            if (img.naturalWidth === 0 || img.naturalHeight === 0) return false
            const expected = img.naturalWidth / img.naturalHeight
            const style = getComputedStyle(img)
            return (
              Math.abs(rect.width / rect.height - expected) < 0.03 &&
              style.objectFit === 'contain' &&
              style.filter === 'none' &&
              Number(style.opacity) === 1
            )
          }),
        ),
      )
      .toBe(true)
    const expectedHeight = width >= 640 ? 240 : 216
    const frameHeights = await page
      .locator('[data-slot="catalog-card-frame"]')
      .evaluateAll((boxes) => boxes.map((box) => box.getBoundingClientRect().height))
    for (const height of frameHeights) {
      expect(Math.abs(height - expectedHeight)).toBeLessThan(1)
    }
    const videoCards = page.locator('[data-slot="catalog-rail"][data-category="videos"] a')
    await expect(videoCards).toHaveCount(4)
    await page.keyboard.press('Tab')
    await videoCards.nth(0).focus()
    await expect(videoCards.nth(0).locator('[data-slot="catalog-card-frame"]')).toHaveCSS(
      'outline-style',
      'solid',
    )
    const firstBox = (await videoCards.nth(0).boundingBox())!
    const secondBox = (await videoCards.nth(1).boundingBox())!
    expect(Math.abs(firstBox.y - secondBox.y)).toBeLessThan(2)
    expect(secondBox.x).toBeGreaterThan(firstBox.x + firstBox.width / 2)
    await expect(page.locator('[data-slot="catalog-rail"][data-category="videos"]')).toContainText(
      'Movie · 2026',
    )
    await expect(page.locator('[data-slot="catalog-rail"][data-category="videos"]')).toContainText(
      'Series · 2026',
    )
    await expect(page.locator('[data-slot="catalog-rail"][data-category="videos"]')).toContainText(
      '1 torrent/episode',
    )
    await expect(
      page
        .locator('[data-slot="catalog-rail"][data-category="videos"]')
        .locator('[title="1 torrent · 1 episode (1 torrent/episode)"]'),
    ).toBeVisible()
    await expect(
      page.locator('[data-slot="catalog-rail"][data-category="videos"]'),
    ).not.toContainText('tt1234567')
    await expect(page.locator('[data-slot="catalog-rail"][data-category="games"]')).toContainText(
      'Game · 2026',
    )
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
    await page.goto(`/search/${ids.movie}`)
    const cover = page.locator('[data-slot="catalog-cover"]')
    await expect(cover.locator('img')).toBeVisible()
    const box = await cover.boundingBox()
    expect(box && Math.abs(box.width - box.height) < 1).toBe(true)
    // A small image is enlarged to the height of its box.
    await expect
      .poll(async () => Math.abs((await cover.locator('img').boundingBox())!.height - box!.height))
      .toBeLessThan(1)
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  }

  // Titles with no torrents show a grayed-out poster when included in Search.
  await page.setViewportSize({ width: 1440, height: 1000 })
  await page.goto('/search?q=example&unavailable=true')
  const upcomingCard = page.locator('[data-slot="catalog-card"]', { hasText: 'Example Upcoming' })
  await expect(upcomingCard).toBeVisible()
  const upcomingFrame = upcomingCard.locator('[data-slot="catalog-card-frame"]')
  await expect(upcomingFrame).toHaveAttribute('data-unavailable', 'true')
  const upcomingStyle = await upcomingFrame.locator('img').evaluate((img) => {
    const style = getComputedStyle(img)
    return { filter: style.filter, opacity: Number(style.opacity) }
  })
  expect(upcomingStyle.filter).toContain('grayscale(1)')
  expect(upcomingStyle.opacity).toBeLessThan(0.7)
})

test('Search displays the same release details as Stremio at desktop and mobile widths', async ({
  page,
  server,
}) => {
  const ids = await seedCatalog(page, server)
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(`UPDATE aiosources.torrents SET fields=fields||'{
      "title":"Example-Film.New.Day.2026.FRENCH.2160p.WEB-DL.H265.HDR10+.DTS.5.1.EXTENDED",
      "languages":["fra","eng"],"sublangs":["fra"],"duration":5400,
      "release_group":"ExampleGroup","published_at":"2026-10-09T12:00:00Z"
    }' WHERE provider_id='zulu' AND source_id='film-two';
    UPDATE aiosources.aio_matches m SET fingerprint=t.fields_fingerprint
    FROM aiosources.torrents t WHERE m.provider_id=t.provider_id AND m.source_id=t.source_id;
    DELETE FROM aiosources.aio_match_queue;`)
  } finally {
    await db.end()
  }
  const access = await createStremioAccess(page)
  const response = await page.request.get(
    access.manifestPath.replace('/manifest.json', '/stream/movie/tt1234567.json'),
  )
  expect(response.status()).toBe(200)
  const streams = (await response.json()).streams
  const stream = streams.find(
    (item: { behaviorHints: { indexer: string } }) => item.behaviorHints.indexer === 'Zulu source',
  )
  expect(stream).toBeDefined()
  const releases = await (await page.request.get(`/api/catalog/${ids.movie}/releases`)).json()
  const release = releases.items.find((item: { provider: string }) => item.provider === 'zulu')
  expect(stream.description).toBe(release.presentation.details.join('\n'))
  expect(stream.name).toBe(
    [...release.presentation.highlights, release.presentation.language].join('\n'),
  )
  expect(stream.behaviorHints.filename).toBe(release.title)
  for (const width of [1440, 390, 320]) {
    await page.setViewportSize({ width, height: 1000 })
    await page.goto(`/search/${ids.movie}`)
    const presentation = page
      .locator('[data-slot="release-presentation"]')
      .filter({ hasText: release.title })
    await expect(presentation.getByText(release.title, { exact: true })).toHaveCount(1)
    for (const highlight of release.presentation.highlights) {
      await expect(presentation.getByText(highlight, { exact: true })).toHaveCount(1)
    }
    await expect(
      presentation.getByText(release.presentation.language, { exact: true }),
    ).toBeVisible()
    for (const detail of release.presentation.details) {
      await expect(presentation.getByText(detail, { exact: true })).toHaveCount(1)
    }
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  }
})

test('search and settings inputs match on mobile and combined filters stay usable at every width', async ({
  page,
  server,
}) => {
  const ids = await seedCatalog(page, server, true)
  for (const width of [1440, 390, 320]) {
    await page.setViewportSize({ width, height: 1000 })
    await page.goto('/search?q=example')
    const appearance = (element: HTMLElement) => {
      const style = getComputedStyle(element)
      return {
        height: element.getBoundingClientRect().height,
        font: style.fontFamily,
        size: style.fontSize,
        weight: style.fontWeight,
      }
    }
    const inputAppearance = await page
      .getByLabel('Title, author or identifier', { exact: true })
      .evaluate(appearance)
    if (width < 1024)
      await page.getByRole('button', { name: 'Open navigation', exact: true }).click()
    const searchAppearance = await page
      .getByRole('button', { name: 'Search settings', exact: true })
      .evaluate(appearance)
    if (width < 1024) {
      await page.keyboard.press('Escape')
      await expect(page.getByRole('dialog')).toHaveCount(0)
    }
    expect(inputAppearance).toEqual(searchAppearance)
    await openDisclosure(page, 'Filters')
    await selectMultiple(page, 'Type', ['movie', 'tv'])
    await page.getByRole('button', { name: 'Search', exact: true }).click()
    await expect(page.locator('[data-result-count]')).toHaveText('2 titles')
    await page.reload()
    await expect(page.getByLabel('Type', { exact: true })).toHaveText('Videos')
    await page.goto(`/search/${ids.movie}`)
    await openDisclosure(page, 'Filters')
    await selectMultiple(page, 'Source', ['alpha', 'zulu'])
    await expect(page.locator('[data-result-count]')).toHaveText('2 source releases')
    await page.goto('/metadata/identification/results')
    await openDisclosure(page, 'Filters')
    await selectMultiple(page, 'Identification result', ['matched', 'pending'])
    await selectMultiple(page, 'Source', ['alpha', 'zulu'])
    await page.getByRole('button', { name: 'Search', exact: true }).click()
    await expect(page.locator('[data-result-count]')).toHaveText('3 torrents')
    await page.goto('/runs')
    await selectMultiple(page, 'Source', ['alpha', 'zulu'])
    await selectMultiple(page, 'Status', [
      'queued',
      'running',
      'paused',
      'succeeded',
      'failed',
      'cancelled',
    ])
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  }
})

test('all three searches accept spaced and dotted title fragments and show totals', async ({
  page,
  server,
}) => {
  await seedCatalog(page, server)
  for (const q of [
    'Example-Film.New.Day',
    'Example.Film.New.Day',
    'Example Film New Day',
    'Example-Film New Day',
    'xample New',
  ]) {
    await page.goto(`/search?q=${encodeURIComponent(q)}`)
    await expect(page.locator('[data-result-count]')).toHaveText('1 title')
    await page.goto(`/torrents?q=${encodeURIComponent(q)}`)
    await expect(page.locator('[data-result-count]')).toHaveText('2 torrents')
    await expect(page.locator('main tbody tr')).toHaveCount(2)
    await page.goto('/metadata/identification/results')
    await expect(page.locator('#matching-status')).toHaveText('All results')
    await expect(page.locator('main details[open]')).toHaveCount(0)
    const input = page.getByLabel('Title, source ID or info hash', { exact: true })
    await expect(input).toHaveAttribute(
      'placeholder',
      'Search title fragments, source IDs or info hashes',
    )
    await input.fill(q)
    await page.getByRole('button', { name: 'Search', exact: true }).click()
    await expect(page.locator('[data-result-count]')).toHaveText('2 torrents')
    await expect(page.locator('main tbody tr')).toHaveCount(2)
  }
  await openDisclosure(page, 'Filters')
  await selectMultiple(page, 'Identification result', ['matched'])
  await page
    .getByLabel('Title, source ID or info hash', { exact: true })
    .fill('example film new day')
  await page.getByRole('button', { name: 'Search', exact: true }).click()
  await expect(page.locator('[data-result-count]')).toHaveText('2 torrents')
  await expect(page.locator('main tbody tr')).toHaveCount(2)
})

test('catalog search groups clean titles, sorts source versions and retains the list when returning', async ({
  page,
  server,
}) => {
  const ids = await seedCatalog(page, server, true)
  await page.goto('/search')
  await page.getByLabel('Title, author or identifier', { exact: true }).fill('example new day')
  await page.getByRole('button', { name: 'Search', exact: true }).click()
  await expect(page.locator('[data-result-count]')).toHaveText('1 title')
  await expect(page.locator('[data-slot="catalog-card"]')).toHaveCount(1)
  await page.getByRole('link', { name: 'Example Film: New Day', exact: true }).click()
  await expect(page).toHaveURL(
    (url) =>
      url.pathname === `/browse/search/${ids.movie}` &&
      url.searchParams.get('q') === 'example new day',
  )
  const filters = page.getByRole('region', { name: 'Source release filters', exact: true })
  await openDisclosure(filters, 'Filters')
  await expect(
    page.getByRole('switch', { name: 'Cached results only', exact: true }),
  ).not.toBeChecked()
  await page.getByRole('switch', { name: 'Cached results only', exact: true }).check()
  await expect(page.locator('[data-result-count]')).toHaveText('1 source release')
  await expect(page.getByRole('button', { name: 'Add to debrid', exact: true })).toHaveCount(0)
  await page.getByRole('switch', { name: 'Cached results only', exact: true }).uncheck()
  await expect(page.locator('[data-result-count]')).toHaveText('2 source releases')
  await page.reload()
  await openDisclosure(filters, 'Filters')
  await expect(
    page.getByRole('switch', { name: 'Cached results only', exact: true }),
  ).not.toBeChecked()
  await expect(page.locator('[data-result-count]')).toHaveText('2 source releases')
  await page.locator('summary', { hasText: /^Sorting$/ }).click()
  await expect(page.getByLabel('Sort by', { exact: true })).toHaveValue('')
  await expect(
    filters.getByRole('switch', { name: 'Filter languages', exact: true }),
  ).not.toBeChecked()
  await expect(page.getByRole('button', { name: 'Download', exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Add to debrid', exact: true })).toBeVisible()
  await page.getByLabel('Sort by', { exact: true }).selectOption('size')
  await expect(page.locator('main tbody tr').first()).toContainText('2160p')
  await selectMultiple(page, 'Source', ['alpha'])
  await expect(page.locator('[data-result-count]')).toHaveText('1 source release')
  await page.getByLabel('Source', { exact: true }).click()
  await expect(page.getByRole('menuitemcheckbox')).toHaveText(['Alpha source', 'Zulu source'])
  await page.keyboard.press('Escape')
  await page.getByRole('main').getByRole('link', { name: 'Search', exact: true }).click()
  await expect(page).toHaveURL(
    (url) => url.pathname === '/browse/search' && url.searchParams.get('q') === 'example new day',
  )
  await expect(page.getByLabel('Title, author or identifier', { exact: true })).toHaveValue(
    'example new day',
  )
  await page.goto(`/search/${ids.tv}?cached_only=false`)
  await expect(page.getByLabel('Season', { exact: true })).toHaveValue('2')
  await expect(page.getByLabel('Episode', { exact: true })).toHaveValue('3')
  await expect(page.locator('[data-result-count]')).toHaveText('1 source release')
  await page.getByLabel('Episode', { exact: true }).fill('4')
  await page.getByRole('button', { name: 'Show episode', exact: true }).click()
  await expect(page.locator('[data-result-count]')).toHaveText('0 source releases')
  await expect(page.getByRole('button', { name: 'Download', exact: true })).toHaveCount(0)
})

test('catalog year is a single optional filter and survives opening a title and returning', async ({
  page,
  server,
}) => {
  await seedCatalog(page, server)
  await page.goto('/search')
  await page.getByLabel('Title, author or identifier', { exact: true }).fill('example')
  await openDisclosure(page, 'Filters')
  await page.getByLabel('Year', { exact: true }).fill('2025')
  await page.getByRole('button', { name: 'Search', exact: true }).click()
  await expect(page.locator('[data-result-count]')).toHaveText('0 titles')
  await openDisclosure(page, 'Filters')
  await page.getByLabel('Year', { exact: true }).fill('2026')
  await selectMultiple(page, 'Type', ['tv'])
  await page.getByRole('button', { name: 'Search', exact: true }).click()
  await expect(page.locator('[data-result-count]')).toHaveText('1 title')
  await page.getByRole('link', { name: 'Example Series', exact: true }).click()
  await page.getByRole('main').getByRole('link', { name: 'Search', exact: true }).click()
  await expect(page.getByLabel('Year', { exact: true })).toHaveValue('2026')
  await expect(page.getByLabel('Type', { exact: true })).toHaveText('Series')
  await openDisclosure(page, 'Filters')
  await page.getByLabel('Year', { exact: true }).fill('')
  await selectMultiple(page, 'Type', [''])
  await page.getByRole('button', { name: 'Search', exact: true }).click()
  await expect(page.locator('[data-result-count]')).toHaveText('2 titles')
  await page.getByRole('button', { name: 'Clear filters', exact: true }).click()
  await expect(page).toHaveURL(/\/browse\/search$/)
  await expect(page.getByLabel('Title, author or identifier', { exact: true })).toHaveValue('')
  await expect(page.getByLabel('Year', { exact: true })).toHaveValue('')
  await expect(page.getByLabel('Type', { exact: true })).toHaveText('All media')
  // Clearing must also discard a draft that has not been submitted yet.
  await page.getByLabel('Title, author or identifier', { exact: true }).fill('Unsubmitted title')
  await openDisclosure(page, 'Filters')
  await page.getByLabel('Year', { exact: true }).fill('2026')
  await selectMultiple(page, 'Type', ['movie'])
  await page.getByRole('button', { name: 'Clear filters', exact: true }).click()
  await expect(page.getByLabel('Title, author or identifier', { exact: true })).toHaveValue('')
  await expect(page.getByLabel('Year', { exact: true })).toHaveValue('')
  await expect(page.getByLabel('Type', { exact: true })).toHaveText('All media')
})

for (const [code, status] of [
  ['not_cached', 409],
  ['not_found', 404],
] as const) {
  test(`readiness stops on ${code} and an explicit retry starts a new preparation`, async ({
    page,
    server,
  }) => {
    const ids = await seedCatalog(page, server, true)
    await page.clock.install()
    let calls = 0
    const requests: Array<{ path: string; input: Record<string, unknown> }> = []
    await page.route(
      /\/api\/(?:catalog\/[^/]+\/download|operations\/[^/]+\/download)$/,
      async (route) => {
        calls++
        const input = route.request().postDataJSON()
        requests.push({ path: new URL(route.request().url()).pathname, input })
        await route.fulfill({
          status: calls === 2 ? status : 202,
          contentType: 'application/json',
          body: JSON.stringify(
            calls === 2
              ? { code, error: 'The file is no longer available at the provider.' }
              : {
                  status: 'pending',
                  operation_id: calls === 1 ? 'synthetic-preparation' : 'synthetic-retry',
                  preparation_id: calls === 1 ? '7' : '8',
                },
          ),
        })
      },
    )
    await page.goto(`/search/${ids.movie}?cached_only=false`)
    await page.getByRole('button', { name: 'Add to debrid', exact: true }).click()
    await expect(page.getByText('Preparing', { exact: true })).toBeVisible()
    await page.clock.runFor(15_001)
    await expect(page.getByText('Not ready', { exact: true })).toBeVisible()
    await expect(page.locator('[data-request-notice]')).toContainText(
      'The file is no longer available',
    )
    await expect.poll(() => page.context().pages().length).toBe(1)
    await page.clock.runFor(60_001)
    expect(calls).toBe(2)
    expect(requests[0].input.allow_uncached).toBe(true)
    expect(requests[1]).toEqual({
      path: '/api/operations/synthetic-preparation/download',
      input: {},
    })
    await expect(page.getByRole('button', { name: 'Add to debrid', exact: true })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Download file', exact: true })).toHaveCount(0)
    await expect(page.getByRole('link', { name: 'View operation', exact: true })).toHaveAttribute(
      'href',
      '/debrid/history/synthetic-preparation',
    )
    await page.getByRole('button', { name: 'Add to debrid', exact: true }).click()
    await expect.poll(() => requests.length).toBe(3)
    expect(requests[2].path).toBe(`/api/catalog/${ids.movie}/download`)
    expect(requests[2].input.allow_uncached).toBe(true)
    expect(requests[2].input.preparation_id).toBeUndefined()
    await expect(page.getByRole('link', { name: 'View operation', exact: true })).toHaveAttribute(
      'href',
      '/debrid/history/synthetic-retry',
    )
  })
}

test('mobile download controls handle pending and ready responses without keeping links across episode changes', async ({
  page,
  server,
}) => {
  const ids = await seedCatalog(page, server, true)
  await page.setViewportSize({ width: 390, height: 844 })
  await page.clock.install()
  let calls = 0
  let referrer: string | undefined
  await page.context().route('**/api/catalog-downloads/ephemeral-link', async (route) => {
    referrer = route.request().headers()['referer']
    await route.fulfill({
      contentType: 'application/octet-stream',
      headers: {
        'Content-Disposition': 'attachment; filename="example.mkv"',
        'X-Frame-Options': 'SAMEORIGIN',
        'Content-Security-Policy': "default-src 'none'; frame-ancestors 'self'",
      },
      body: 'Synthetic download contents',
    })
  })
  // Only provider resolution is simulated in this browser scenario. Search,
  // authorization, data, cache evidence and selection use the real backend;
  // HTTP/service tests exercise both real provider adapters against local stubs.
  await page.route(
    /\/api\/(?:catalog\/[^/]+\/download|operations\/[^/]+\/download)$/,
    async (route) => {
      const request = route.request()
      const data = request.postDataJSON()
      expect(request.method()).toBe('POST')
      expect(request.headers()['x-csrf-token']).toBeTruthy()
      if (calls === 0) {
        expect(Object.keys(data).sort()).toEqual([
          'allow_uncached',
          'episode',
          'fingerprint',
          'occurrence_id',
          'season',
          'service',
        ])
        expect(data.service).toBe('torbox')
        expect(data.allow_uncached).toBe(false)
      } else expect(data).toEqual({})
      calls++
      await route.fulfill({
        status: calls === 1 ? 202 : 200,
        contentType: 'application/json',
        body: JSON.stringify({
          status: calls === 1 ? 'pending' : 'ready',
          operation_id: 'synthetic-download',
          ...(calls > 1 ? { url: '/api/catalog-downloads/ephemeral-link' } : {}),
        }),
      })
    },
  )
  await page.goto(`/search/${ids.tv}?cached_only=false`)
  await page.getByRole('button', { name: 'Download', exact: true }).click()
  await expect(page.getByText('Not ready', { exact: true })).toBeVisible()
  await expect.poll(() => page.context().pages().length).toBe(1)
  const started = page.waitForEvent('download')
  await page.getByRole('button', { name: 'Check cached file', exact: true }).click()
  const downloaded = await started
  expect(downloaded.suggestedFilename()).toBe('example.mkv')
  expect(await downloaded.failure()).toBeNull()
  expect(referrer).toBeUndefined()
  const link = page.getByRole('button', { name: 'Download file', exact: true })
  await expect(page.locator('iframe[data-catalog-download]')).toHaveAttribute(
    'src',
    server.origin + '/api/catalog-downloads/ephemeral-link',
  )
  expect(page.context().pages()).toHaveLength(1)
  const operation = page.getByRole('link', { name: 'View operation', exact: true })
  await expect(operation).toHaveAttribute('data-slot', 'button')
  const actions = await Promise.all([link.boundingBox(), operation.boundingBox()])
  expect(actions.every(Boolean)).toBe(true)
  expect(
    actions[1]!.x >= actions[0]!.x + actions[0]!.width + 6 ||
      actions[1]!.y >= actions[0]!.y + actions[0]!.height + 6,
  ).toBe(true)
  await expect(page.locator('[data-notification]')).toContainText('The download link is ready.')
  expect(
    await page.evaluate(() => ({
      storage: JSON.stringify(localStorage),
      overflow: document.documentElement.scrollWidth > innerWidth,
    })),
  ).toEqual({ storage: expect.not.stringContaining('ephemeral-link'), overflow: false })
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(`UPDATE aiosources.torrents SET fields=jsonb_set(fields,'{title}','"Example.Series.S02E03.UPDATED.1080p"') WHERE source_id='series-one';
      UPDATE aiosources.aio_matches m SET fingerprint=t.fields_fingerprint FROM aiosources.torrents t WHERE m.provider_id=t.provider_id AND m.source_id=t.source_id;
      DELETE FROM aiosources.aio_match_queue;`)
  } finally {
    await db.end()
  }
  await page.clock.runFor(30_001)
  await expect(page.getByRole('main')).toContainText('Example.Series.S02E03.UPDATED.1080p')
  await expect(link).toHaveCount(0)
  await page.getByLabel('Episode', { exact: true }).fill('4')
  const episodeResults = page.waitForResponse(
    (response) =>
      new URL(response.url()).pathname === `/api/catalog/${ids.tv}/releases` &&
      new URL(response.url()).searchParams.get('episode') === '4',
  )
  await page.getByLabel('Episode', { exact: true }).evaluate((element) => {
    const field = element as HTMLInputElement
    field.form!.requestSubmit()
    const current = document.getElementById(field.id) as HTMLInputElement
    current.value = '5'
    current.dispatchEvent(new Event('input', { bubbles: true }))
  })
  expect((await episodeResults).ok()).toBe(true)
  await expect(page).toHaveURL((url) => url.searchParams.get('episode') === '4')
  await expect(page.getByLabel('Episode', { exact: true })).toHaveValue('5')
  await expect(page.getByLabel('Episode', { exact: true })).toBeFocused()
  await expect(link).toHaveCount(0)
})

test('ready download actions expire with the link lifetime supplied by the server', async ({
  page,
  server,
}) => {
  const ids = await seedCatalog(page, server, true)
  await page.clock.install()
  let preparations = 0
  await page.route('**/api/catalog/*/download', async (route) => {
    preparations++
    await route.fulfill({
      json: {
        status: 'ready',
        operation_id: 'synthetic-expiry',
        url: '/api/catalog-downloads/expiring',
        url_valid_seconds: 60,
      },
    })
  })
  await page.route('**/api/catalog-downloads/expiring', (route) =>
    route.fulfill({
      contentType: 'application/octet-stream',
      headers: { 'Content-Disposition': 'attachment; filename="example.mkv"' },
      body: 'Synthetic attachment',
    }),
  )
  await page.goto(`/search/${ids.movie}?cached_only=false`)
  await page.getByRole('button', { name: 'Download', exact: true }).click()
  await expect(page.getByRole('button', { name: 'Download file', exact: true })).toBeVisible()
  await page.clock.fastForward(61_000)
  await expect(page.getByRole('button', { name: 'Download file', exact: true })).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Download', exact: true })).toBeVisible()
  expect(preparations).toBe(1)
  // Once prepared, a file that was not cached before no longer has to be added.
  const row = page.getByRole('row').filter({ hasText: '2160p' })
  await row.getByRole('button', { name: 'Add to debrid', exact: true }).click()
  await expect(row.getByRole('button', { name: 'Download file', exact: true })).toBeVisible()
  await page.clock.fastForward(61_000)
  await expect(row.getByRole('button', { name: 'Download', exact: true })).toBeVisible()
  await expect(row.getByRole('button', { name: 'Add to debrid', exact: true })).toHaveCount(0)
  await expect(row).toContainText('Cached')
})

test('releases explain once why they cannot be downloaded', async ({ page, server }) => {
  const ids = await seedCatalog(page, server)
  for (const width of [1440, 320]) {
    await page.setViewportSize({ width, height: 1000 })
    for (const path of [
      `/search/${ids.movie}?cached_only=false`,
      '/search/torrents?q=example+film',
    ]) {
      await page.goto(path)
      await expect(page.getByText('2160p').first()).toBeVisible()
      await expect(page.getByText('to download these versions.')).toHaveCount(1)
      await expect(
        page.getByRole('link', { name: 'Configure a debrid service', exact: true }),
      ).toHaveCount(1)
      await expect(page.getByRole('columnheader', { name: 'Download', exact: true })).toHaveCount(0)
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(
        width,
      )
    }
  }
  // The last version disappears while its page is open.
  await page.goto(`/search/${ids.movie}?cached_only=true`)
  await openDisclosure(page, 'Filters')
  await expect(page.getByText('No cached versions match these filters.')).toBeVisible()
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(`DELETE FROM aiosources.torrents WHERE source_id LIKE 'film-%'`)
  } finally {
    await db.end()
  }
  // The same message can show for an instant while the list loads: check the answer first.
  const answered = page.waitForResponse((response) => response.url().includes('cached_only=false'))
  await page.getByRole('switch', { name: 'Cached results only', exact: true }).click()
  expect((await answered).status()).toBe(200)
  await expect(page.getByText('No source has a version of this title at the moment.')).toBeVisible()
})

test('a private source without an announce URL is explained in both searches', async ({
  page,
  server,
}) => {
  const ids = await seedCatalog(page, server, true)
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(`UPDATE aiosources.aio_shared_availability SET cached=false,files='[]'`)
  } finally {
    await db.end()
  }
  for (const path of [
    `/search/${ids.movie}?cached_only=false`,
    '/search/torrents?q=example+film',
  ]) {
    await page.goto(path)
    await expect(page.getByText('2160p').first()).toBeVisible()
    await expect(
      page.getByText('Private sources without an announce URL allow cached downloads only.'),
    ).toHaveCount(1)
  }
})

test('a time limit is searched once complete and results stay while filters load', async ({
  page,
  server,
}) => {
  const ids = await seedCatalog(page, server, true)
  await page.goto(`/search/${ids.movie}?cached_only=false`)
  const rows = page.getByText('2160p')
  await expect(rows.first()).toBeVisible()
  await openDisclosure(page, 'Filters')
  let release!: () => void
  const held = new Promise<void>((resolve) => (release = resolve))
  const requests: string[] = []
  await page.route('**/api/catalog/*/releases?**', async (route) => {
    requests.push(new URL(route.request().url()).searchParams.get('response_seconds') ?? '')
    await held
    await route.continue()
  })
  const history = await page.evaluate(() => window.history.length)
  const seconds = page.getByLabel('Stream response timeout (seconds)', { exact: true })
  await seconds.pressSequentially('25')
  expect(requests).toEqual([])
  await seconds.press('Enter')
  await expect.poll(() => requests).toEqual(['25'])
  expect(await page.evaluate(() => window.history.length)).toBeLessThanOrEqual(history + 1)
  await expect(rows.first()).toBeVisible()
  release()
  await expect(page.getByText('1 active', { exact: true })).toBeVisible()
  await expect(rows.first()).toBeVisible()
})

test('an uncached download starts automatically when the provider becomes ready', async ({
  page,
  server,
}) => {
  const ids = await seedCatalog(page, server, true)
  await page.clock.install()
  let calls = 0
  let downloadReferrer: string | undefined
  await page.context().route('**/api/catalog-downloads/prepared-download', async (route) => {
    downloadReferrer = route.request().headers()['referer']
    await route.fulfill({
      contentType: 'application/octet-stream',
      headers: { 'Content-Disposition': 'attachment; filename="prepared.mkv"' },
      body: 'Synthetic prepared download',
    })
  })
  await page.route(
    /\/api\/(?:catalog\/[^/]+\/download|operations\/[^/]+\/download)$/,
    async (route) => {
      calls++
      if (calls === 1) expect(route.request().postDataJSON().allow_uncached).toBe(true)
      else expect(route.request().postDataJSON()).toEqual({})
      await route.fulfill({
        status: calls === 1 ? 202 : 200,
        contentType: 'application/json',
        body: JSON.stringify({
          status: calls === 1 ? 'pending' : 'ready',
          operation_id: 'synthetic-preparation',
          ...(calls === 1 ? { preparation_id: '7' } : {}),
          ...(calls > 1 ? { url: '/api/catalog-downloads/prepared-download' } : {}),
        }),
      })
    },
  )
  await page.goto(`/search/${ids.movie}?cached_only=false`)
  const started = page.waitForEvent('download')
  await page.getByRole('button', { name: 'Add to debrid', exact: true }).click()
  await expect(page.getByText('Preparing', { exact: true })).toBeVisible()
  expect(page.context().pages()).toHaveLength(1)
  await page.clock.runFor(15_001)
  const downloaded = await started
  expect(calls).toBe(2)
  expect(downloaded.suggestedFilename()).toBe('prepared.mkv')
  expect(await downloaded.failure()).toBeNull()
  expect(downloadReferrer).toBeUndefined()
  await expect(page.getByRole('button', { name: 'Download file', exact: true })).toBeVisible()
})

test('failed preparations remain in the application and can be retried', async ({
  page,
  server,
}) => {
  const ids = await seedCatalog(page, server, true)
  let fail = true
  await page.route(
    /\/api\/(?:catalog\/[^/]+\/download|operations\/[^/]+\/download)$/,
    async (route) => {
      await route.fulfill({
        status: fail ? 503 : 200,
        contentType: 'application/json',
        body: JSON.stringify(
          fail
            ? { error: 'Temporary provider failure' }
            : {
                status: 'ready',
                operation_id: 'synthetic-ready',
                url: '/api/catalog-downloads/manual-fallback',
              },
        ),
      })
    },
  )
  await page.goto(`/search/${ids.movie}?cached_only=false`)
  await page.getByRole('button', { name: 'Download', exact: true }).click()
  await expect(page.locator('[data-request-notice]')).toContainText('Temporary provider failure')
  await expect.poll(() => page.context().pages().length).toBe(1)
  fail = false
  await page.route('**/api/catalog-downloads/manual-fallback', (route) =>
    route.fulfill({
      contentType: 'application/octet-stream',
      headers: { 'Content-Disposition': 'attachment; filename="retry.mkv"' },
      body: 'Synthetic retry',
    }),
  )
  const started = page.waitForEvent('download')
  await page.getByRole('button', { name: 'Download', exact: true }).click()
  await expect(page.getByRole('button', { name: 'Download file', exact: true })).toBeVisible()
  expect((await started).suggestedFilename()).toBe('retry.mkv')
  await expect(page.locator('[data-notification]')).toContainText('The download link is ready.')
  expect(page.context().pages()).toHaveLength(1)
})

test('leaving a title cancels its unfinished request without opening a tab', async ({
  page,
  server,
}) => {
  const ids = await seedCatalog(page, server, true)
  let finish = () => {}
  let markRequested = () => {}
  const requested = new Promise<void>((resolve) => {
    markRequested = resolve
  })
  await page.route(
    /\/api\/(?:catalog\/[^/]+\/download|operations\/[^/]+\/download)$/,
    async (route) => {
      await new Promise<void>((resolve) => {
        finish = () => {
          void route
            .abort()
            .catch(() => {})
            .finally(resolve)
        }
        markRequested()
      })
    },
  )
  await page.goto(`/search/${ids.movie}?cached_only=false`)
  await page.getByRole('button', { name: 'Download', exact: true }).click()
  try {
    await requested
    expect(page.context().pages()).toHaveLength(1)
    await page.getByRole('main').getByRole('link', { name: 'Search', exact: true }).click()
    expect(page.context().pages()).toHaveLength(1)
    await expect(page.getByRole('button', { name: 'Download file', exact: true })).toHaveCount(0)
  } finally {
    finish()
  }
})

test('an added file can be followed and downloaded from its original history operation', async ({
  page,
  server,
}) => {
  const ids = await seedCatalog(page, server, true)
  const operation = '30000000-0000-4000-8000-000000000001'
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(
      `INSERT INTO aiosources.operation_runs(id,kind,service,trigger,resource,lock_key,status,phase,processed,finished_at) VALUES($1,'download','torbox','manual','movie:tt1234567',1,'succeeded','waiting',1,now());
    `,
      [operation],
    )
    await db.query(
      `INSERT INTO aiosources.operation_downloads(run_id,work_id,input,account)
      SELECT $1,$2,jsonb_build_object('occurrence_id',occurrence_id,'fingerprint',fields_fingerprint,'service','torbox','allow_uncached',false,'preparation_id','7'),'synthetic-account'
      FROM aiosources.torrents WHERE source_id='film-two'`,
      [operation, ids.movie],
    )
    await page.clock.install()
    await page.route(/\/api\/(?:catalog\/[^/]+\/download|operations\/[^/]+\/download)$/, (route) =>
      route.fulfill({
        status: 202,
        json: { status: 'pending', operation_id: operation, preparation_id: '7' },
      }),
    )
    let checks = 0
    await page.route(`**/api/operations/${operation}/download`, async (route) => {
      expect(route.request().headers()['x-csrf-token']).toBeTruthy()
      expect(route.request().postDataJSON()).toEqual({})
      checks++
      if (checks > 1)
        await db.query("UPDATE aiosources.operation_runs SET phase='ready' WHERE id=$1", [
          operation,
        ])
      await route.fulfill({
        status: checks > 1 ? 200 : 202,
        json: {
          status: checks > 1 ? 'ready' : 'pending',
          operation_id: operation,
          ...(checks > 1 ? { url: '/api/catalog-downloads/followed' } : { preparation_id: '7' }),
        },
      })
    })
    await page.route('**/api/catalog-downloads/followed', (route) =>
      route.fulfill({
        contentType: 'application/octet-stream',
        headers: { 'Content-Disposition': 'attachment; filename="followed.mkv"' },
        body: 'Synthetic followed download',
      }),
    )
    await page.goto(`/browse/search/${ids.movie}?cached_only=false`)
    const releasesView = page.url()
    await page.getByRole('button', { name: 'Add to debrid', exact: true }).click()
    await page.getByRole('link', { name: 'View operation', exact: true }).click()
    await expect(page).toHaveURL(new RegExp(`/debrid/history/${operation}$`))
    await expect(page.getByRole('region', { name: 'Download', exact: true })).toBeVisible()
    await expect
      .poll(async () => {
        await page.clock.runFor(15_001)
        return checks
      })
      .toBeGreaterThan(0)
    const download = page.getByRole('button', { name: 'Download file', exact: true })
    await expect
      .poll(async () => {
        await page.clock.runFor(15_001)
        return download.isVisible()
      })
      .toBe(true)
    const started = page.waitForEvent('download')
    await download.click()
    expect((await started).suggestedFilename()).toBe('followed.mkv')
    expect(page.context().pages()).toHaveLength(1)
    await expect(page).toHaveURL(new RegExp(`/debrid/history/${operation}$`))
    await page.getByRole('link', { name: 'Source releases', exact: true }).click()
    await expect(page).toHaveURL(releasesView)
  } finally {
    await db.end()
  }
})

test.describe('browser language preferences', () => {
  test.use({ locale: 'fr-FR' })
  test('identification review pre-fills the year and uses the same localized titles as Search', async ({
    page,
    server,
  }) => {
    await seedCatalog(page, server)
    const db = new pg.Client({ connectionString: server.databaseURL })
    await db.connect()
    try {
      await db.query(
        `UPDATE aiosources.aio_works SET localized_titles='{"fr":"Long Métrage Exemple","en":"Example Feature"}' WHERE media_type='movie'`,
      )
    } finally {
      await db.end()
    }
    await page.goto('/metadata/identification/results?match_status=all&match_q=example+film')
    await page
      .getByRole('button', { name: 'Review Example-Film.New.Day.2026.1080p', exact: true })
      .click()
    const dialog = page.getByRole('dialog')
    await expect(dialog.getByLabel('Year', { exact: true })).toHaveValue('2026')
    await expect(dialog.getByRole('radio', { name: 'Choose Long Métrage Exemple' })).toBeVisible()
    await dialog.getByLabel('Year', { exact: true }).fill('2020')
    await expect(dialog.getByRole('radio')).toHaveCount(0)
    await dialog.getByLabel('Year', { exact: true }).fill('')
    await expect(dialog.getByRole('radio', { name: 'Choose Long Métrage Exemple' })).toBeVisible()
  })
  test('localized titles and the optional shared language filter remain offline and largest first', async ({
    page,
    server,
  }) => {
    const ids = await seedCatalog(page, server)
    const db = new pg.Client({ connectionString: server.databaseURL })
    await db.connect()
    try {
      await db.query(`UPDATE aiosources.aio_works SET localized_titles='{"fr":"Film Exemple","en":"Example Film: New Day"}' WHERE media_type='movie';
    INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES
     ('alpha','french','{"title":"Example.Film.New.Day.2026.FRENCH","info_hash":"dddddddddddddddddddddddddddddddddddddddd","size":500,"imdb_id":"tt1234567"}'),
     ('alpha','german','{"title":"Example.Film.New.Day.2026.GERMAN","info_hash":"eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee","size":1000,"imdb_id":"tt1234567"}'),
     ('alpha','multi','{"title":"Example.Film.New.Day.2026.MULTI","info_hash":"ffffffffffffffffffffffffffffffffffffffff","size":300,"imdb_id":"tt1234567"}');
    INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
     SELECT t.provider_id,t.source_id,t.fields_fingerprint,w.id,w.revision,'matched','fixture' FROM aiosources.torrents t JOIN aiosources.aio_works w ON w.imdb_id=t.fields->>'imdb_id' WHERE t.source_id IN ('french','german','multi');DELETE FROM aiosources.aio_match_queue;`)
    } finally {
      await db.end()
    }
    await page.goto('/search?q=example')
    await expect(page.getByRole('link', { name: 'Film Exemple', exact: true })).toBeVisible()
    await page.goto(`/search/${ids.movie}?cached_only=false`)
    await openDisclosure(page, 'Filters')
    await expect(
      page.getByRole('switch', { name: 'Filter languages', exact: true }),
    ).not.toBeChecked()
    await page.getByRole('switch', { name: 'Filter languages', exact: true }).check()
    await expect(page.locator('[data-result-count]')).toHaveText('4 source releases')
    await expect(page.locator('main tbody tr').first()).toContainText('FRENCH')
    await expect(page.locator('main tbody')).not.toContainText('GERMAN')
    await page.getByLabel('Include', { exact: true }).selectOption('preferred')
    await expect(page.locator('[data-result-count]')).toHaveText('1 source release')
    // Like the other filters, it stays with the address and does not follow to another tab.
    await page.reload()
    await expect(page.locator('[data-result-count]')).toHaveText('1 source release')
    const newTab = await page.context().newPage()
    await newTab.goto(`/search/${ids.movie}?cached_only=false`)
    await expect(newTab.locator('[data-result-count]')).toHaveText('5 source releases')
    await newTab.close()
    await openDisclosure(page, 'Filters')
    await page.getByRole('switch', { name: 'Filter languages', exact: true }).click()
    await expect(page.locator('[data-result-count]')).toHaveText('5 source releases')
    await expect(page.locator('main tbody tr').first()).toContainText('GERMAN')
    await page.goto('/addon/settings')
    await page.getByRole('button', { name: 'Create access', exact: true }).click()
    const editor = page.getByRole('dialog')
    await editor.locator('summary', { hasText: /^Filters$/ }).click()
    await expect(editor.getByLabel('Preferred language', { exact: true })).toHaveValue('')
    await expect(
      editor.getByRole('switch', { name: 'Filter languages', exact: true }),
    ).not.toBeChecked()
    await editor.getByRole('switch', { name: 'Filter languages', exact: true }).check()
    await expect(
      editor.getByRole('switch', { name: 'Filter languages', exact: true }),
    ).toBeChecked()
  })
})

test('direct torrent Search is always reachable and reuses release formatting without metadata matches', async ({
  page,
  server,
  browser,
}) => {
  const ids = await seedCatalog(page, server, true)
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query('DELETE FROM aiosources.aio_matches; DELETE FROM aiosources.aio_match_queue;')
  } finally {
    await db.end()
  }
  for (const width of [1440, 390, 320]) {
    await page.setViewportSize({ width, height: 1000 })
    await page.goto('/browse/search')
    const searchTabs = page.getByRole('tablist', { name: 'Search views', exact: true })
    await expect(searchTabs.getByRole('tab')).toHaveText(['Titles', 'Torrents', 'Settings'])
    const titlesTab = searchTabs.getByRole('tab', { name: 'Titles', exact: true })
    const torrentsTab = searchTabs.getByRole('tab', { name: 'Torrents', exact: true })
    await expect(titlesTab).toHaveAttribute('aria-selected', 'true')
    await expect(
      page.getByRole('button', { name: 'Include titles without releases', exact: true }),
    ).toHaveCount(0)
    await expect(
      page.getByRole('link', { name: 'Search torrents directly', exact: true }),
    ).toHaveCount(0)
    await torrentsTab.click()
    await expect(page).toHaveURL(/\/browse\/search\/torrents$/)
    await expect(torrentsTab).toHaveAttribute('aria-selected', 'true')
    await expect(page.getByRole('heading', { name: 'Find a torrent', exact: true })).toBeVisible()
    // Touch swipe does not switch tabs on desktop viewports with a fine pointer.
    await page.locator('[data-slot="tabs-content"][data-state="active"]').evaluate((element) => {
      const dispatch = (type: string, x: number, y: number) => {
        const touch = new Touch({
          identifier: 1,
          target: element,
          clientX: x,
          clientY: y,
          pageX: x,
          pageY: y,
        })
        element.dispatchEvent(
          new TouchEvent(type, {
            bubbles: true,
            cancelable: true,
            touches: type === 'touchend' ? [] : [touch],
            targetTouches: type === 'touchend' ? [] : [touch],
            changedTouches: [touch],
          }),
        )
      }
      dispatch('touchstart', 60, 400)
      dispatch('touchmove', 170, 404)
      dispatch('touchend', 170, 404)
    })
    await expect(page).toHaveURL(/\/browse\/search\/torrents$/)
    await expect(torrentsTab).toHaveAttribute('aria-selected', 'true')
    await titlesTab.click()
    await expect(page).toHaveURL(/\/browse\/search$/)
    await expect(titlesTab).toHaveAttribute('aria-selected', 'true')
    await page.getByLabel('Title, author or identifier', { exact: true }).fill('Example Film')
    await torrentsTab.click()
    await expect(page).toHaveURL(/\/browse\/search\/torrents\?q=Example(?:%20|\+)Film/)
    await expect(page.locator('[data-result-count]')).toHaveText('2 torrents')
    await titlesTab.click()
    await expect(page).toHaveURL(/\/browse\/search\?q=Example(?:%20|\+)Film/)
    await expect(page.locator('[data-result-count]')).toHaveText('0 titles')
    await expect(
      page.getByRole('button', { name: 'Include titles without releases', exact: true }),
    ).toHaveCount(0)
    await torrentsTab.click()
    await expect(page).toHaveURL(/\/browse\/search\/torrents\?q=Example(?:%20|\+)Film/)
    await expect(page.locator('[data-result-count]')).toHaveText('2 torrents')
    await expect(page.locator('[data-slot="release-presentation"]')).toHaveCount(2)
    await expect(page.getByRole('button', { name: 'Download', exact: true })).toHaveCount(1)
    await expect(page.getByRole('button', { name: 'Add to debrid', exact: true })).toHaveCount(1)
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  }
  const mobileContext = await browser.newContext({
    baseURL: server.origin,
    storageState: await page.context().storageState(),
    viewport: { width: 390, height: 844 },
    isMobile: true,
    hasTouch: true,
  })
  try {
    const mobile = await mobileContext.newPage()
    await mobile.goto('/browse/search/torrents')
    await mobile.locator('[data-slot="tabs-content"][data-state="active"]').evaluate((element) => {
      const dispatch = (type: string, x: number, y: number) => {
        const touch = new Touch({
          identifier: 1,
          target: element,
          clientX: x,
          clientY: y,
          pageX: x,
          pageY: y,
        })
        element.dispatchEvent(
          new TouchEvent(type, {
            bubbles: true,
            cancelable: true,
            touches: type === 'touchend' ? [] : [touch],
            targetTouches: type === 'touchend' ? [] : [touch],
            changedTouches: [touch],
          }),
        )
      }
      dispatch('touchstart', 60, 400)
      dispatch('touchmove', 170, 404)
      dispatch('touchend', 170, 404)
    })
    await expect(mobile).toHaveURL(/\/browse\/search$/)
  } finally {
    await mobileContext.close()
  }
  const response = await page.request.get('/api/catalog/torrents?q=Example%20Film')
  expect(response.status()).toBe(200)
  const body = await response.json()
  expect(body.items.map((row: { size: number }) => row.size)).toEqual([200, 100])
  expect(ids.movie).toBeTruthy()
})

test('catalog releases and direct torrents show ready downloads immediately while checking pending cache on the fly', async ({
  page,
  server,
}) => {
  const ids = await seedCatalog(page, server, true)
  let releaseStream!: () => void
  const streamReady = new Promise<void>((resolve) => {
    releaseStream = resolve
  })
  const availabilityRequests: Array<{ path: string; body: Record<string, unknown> }> = []
  let sawDeferParam = false

  await page.route(`**/api/catalog/${ids.movie}/releases**`, async (route) => {
    const url = new URL(route.request().url())
    if (url.searchParams.get('defer_cache') === 'true') sawDeferParam = true
    await route.fulfill({
      json: {
        total: 2,
        limit: 50,
        offset: 0,
        items: [
          {
            occurrence_id: 'occ-ready',
            fingerprint: 'fp-ready',
            provider: 'alpha',
            provider_name: 'Alpha source',
            title: 'Example-Film.New.Day.2026.2160p',
            size: 200,
            languages: ['EN'],
            presentation: { highlights: ['2160p'], details: ['📦 200 B'] },
            services: [{ service: 'torbox', state: 'cached', can_add: true }],
          },
          {
            occurrence_id: 'occ-checking',
            fingerprint: 'fp-checking',
            provider: 'zulu',
            provider_name: 'Zulu source',
            title: 'Example-Film.New.Day.2026.1080p',
            size: 100,
            languages: ['EN'],
            presentation: { highlights: ['1080p'], details: ['📦 100 B'] },
            services: [
              { service: 'torbox', state: 'checking', can_add: true },
              { service: 'alldebrid', state: 'checking', can_add: true },
            ],
          },
        ],
      },
    })
  })

  await page.route(`**/api/catalog/${ids.movie}/availability`, async (route) => {
    availabilityRequests.push({
      path: new URL(route.request().url()).pathname,
      body: route.request().postDataJSON(),
    })
    await streamReady
    await route.fulfill({
      status: 200,
      contentType: 'application/x-ndjson',
      body: [
        JSON.stringify({
          updates: [
            {
              occurrence_id: 'occ-checking',
              service: {
                service: 'torbox',
                state: 'cached',
                can_add: true,
                filename: 'Example.Film.1080p.mkv',
                size: 100,
              },
            },
          ],
        }),
        JSON.stringify({
          updates: [
            {
              occurrence_id: 'occ-checking',
              service: { service: 'alldebrid', state: 'uncached', can_add: true },
            },
          ],
        }),
        JSON.stringify({ done: true }),
      ].join('\n'),
    })
  })

  try {
    await page.goto(`/browse/search/${ids.movie}`)
    await expect(page.locator('[data-result-count]')).toHaveText('2 source releases')
    expect(sawDeferParam).toBe(true)
    // Already-cached torrent is immediately downloadable while unchecked ones show loading buttons.
    await expect(page.getByRole('button', { name: 'Download', exact: true })).toHaveCount(1)
    await expect(page.getByRole('button', { name: 'Download', exact: true })).toBeEnabled()
    const tbChecking = page.getByRole('button', { name: 'Checking TorBox…', exact: true })
    const adChecking = page.getByRole('button', { name: 'Checking AllDebrid…', exact: true })
    await expect(tbChecking).toBeVisible()
    await expect(tbChecking).toBeDisabled()
    await expect(tbChecking).toHaveAttribute('aria-busy', 'true')
    await expect(adChecking).toBeVisible()
    await expect(adChecking).toBeDisabled()
    for (const button of [adChecking, tbChecking]) {
      await expect(button).toHaveText('')
      await expect(button.locator('svg')).toBeVisible()
    }
    await expect(page.getByText('Checking', { exact: true })).toHaveCount(0)
    await expect.poll(() => availabilityRequests.length).toBe(1)
    expect(availabilityRequests[0].body).toEqual({
      skip_seeders: true,
      items: [{ occurrence_id: 'occ-checking' }],
    })
    for (const width of [1440, 390, 320]) {
      await page.setViewportSize({ width, height: 1000 })
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
        true,
      )
    }

    // Once the availability stream delivers results, buttons update in place.
    releaseStream()
    await expect(page.getByRole('button', { name: 'Checking TorBox…', exact: true })).toHaveCount(0)
    await expect(
      page.getByRole('button', { name: 'Checking AllDebrid…', exact: true }),
    ).toHaveCount(0)
    await expect(page.getByRole('button', { name: 'Download', exact: true })).toHaveCount(2)
    await expect(page.getByRole('button', { name: 'Add to debrid', exact: true })).toHaveCount(1)
  } finally {
    releaseStream()
    await page.unroute(`**/api/catalog/${ids.movie}/releases**`)
    await page.unroute(`**/api/catalog/${ids.movie}/availability`)
  }

  // A failing availability stream must settle checking buttons to Cache unverified.
  await page.route('**/api/catalog/torrents**', async (route) => {
    const url = new URL(route.request().url())
    if (url.pathname === '/api/catalog/torrents/availability') {
      await route.fulfill({
        status: 503,
        contentType: 'application/json',
        body: JSON.stringify({ error: 'Temporary provider outage' }),
      })
      return
    }
    expect(url.searchParams.get('defer_cache')).toBe('true')
    await route.fulfill({
      json: {
        total: 1,
        limit: 50,
        offset: 0,
        items: [
          {
            occurrence_id: 'occ-direct-fail',
            fingerprint: 'fp-direct',
            provider: 'zulu',
            provider_name: 'Zulu source',
            title: 'Direct.Example.2026.1080p',
            size: 150,
            languages: [],
            presentation: { highlights: ['1080p'], details: ['📦 150 B'] },
            services: [{ service: 'torbox', state: 'checking', can_add: true }],
          },
        ],
      },
    })
  })
  try {
    await page.goto('/browse/search/torrents?q=Direct%20Example')
    await expect(page.getByText('Cache unverified', { exact: true })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Checking TorBox…', exact: true })).toHaveCount(0)
    await expect(page.getByRole('button', { name: 'Add to debrid', exact: true })).toBeVisible()
    await expect(page.getByText(/could not be checked/)).toHaveCount(0)

    // A refused key is named once above the results instead of on every release.
    await page.route('**/api/catalog/torrents/availability', (route) =>
      route.fulfill({
        contentType: 'application/x-ndjson',
        body: `${JSON.stringify({ done: true, service_errors: { torbox: 'authentication' } })}\n`,
      }),
    )
    await page.reload()
    await expect(
      page.getByText('Some releases could not be checked. TorBox: Key or subscription rejected', {
        exact: true,
      }),
    ).toBeVisible()
    await expect(page.getByText('Cache unverified', { exact: true })).toBeVisible()
  } finally {
    await page.unroute('**/api/catalog/torrents/availability')
    await page.unroute('**/api/catalog/torrents**')
  }
})

test('catalog search streams live tracker seeders, distinguishes zero from unknown and sorts by seeders', async ({
  page,
  server,
}) => {
  const ids = await seedCatalog(page, server, true)
  const session = await (await page.request.get('/api/session')).json()
  const { config } = await (await page.request.get('/api/aiosources/controls')).json()
  expect(
    (
      await page.request.put('/api/aiosources/config', {
        headers: { 'X-CSRF-Token': session.csrf_token, Origin: server.origin },
        data: { ...config, auto_seeders: true },
      })
    ).status(),
  ).toBe(204)
  let releaseSeeders!: () => void
  const seederStreamReady = new Promise<void>((resolve) => {
    releaseSeeders = resolve
  })
  const seederStreamRequests: Array<Record<string, unknown>> = []
  const requestedSortings: string[] = []

  await page.route(`**/api/catalog/${ids.movie}/releases**`, async (route) => {
    const url = new URL(route.request().url())
    const sorting = url.searchParams.get('sorting') || ''
    requestedSortings.push(sorting)
    if (sorting.includes('"seeders"')) {
      await route.fulfill({
        json: {
          total: 3,
          limit: 50,
          offset: 0,
          items: [
            {
              occurrence_id: 'occ-high',
              fingerprint: 'fp-high',
              provider: 'zulu',
              provider_name: 'Zulu source',
              title: 'Example-Film.New.Day.2026.2160p',
              size: 200,
              languages: ['EN'],
              presentation: { highlights: ['2160p'], details: ['📦 200 B'] },
              services: [{ service: 'torbox', state: 'cached', can_add: true }],
              seeders: { state: 'known', seeders: 37, leechers: 4 },
            },
            {
              occurrence_id: 'occ-zero',
              fingerprint: 'fp-zero',
              provider: 'zulu',
              provider_name: 'Zulu source',
              title: 'Example-Film.New.Day.2026.1080p',
              size: 100,
              languages: ['EN'],
              presentation: { highlights: ['1080p'], details: ['📦 100 B'] },
              services: [{ service: 'torbox', state: 'cached', can_add: true }],
              seeders: { state: 'known', seeders: 0, leechers: 0 },
            },
            {
              occurrence_id: 'occ-unknown',
              fingerprint: 'fp-unknown',
              provider: 'alpha',
              provider_name: 'Alpha source',
              title: 'Example-Film.New.Day.2026.720p',
              size: 50,
              languages: ['EN'],
              presentation: { highlights: ['720p'], details: ['📦 50 B'] },
              services: [{ service: 'torbox', state: 'cached', can_add: true }],
              seeders: { state: 'unknown' },
            },
          ],
        },
      })
      return
    }
    await route.fulfill({
      json: {
        total: 3,
        limit: 50,
        offset: 0,
        items: [
          {
            occurrence_id: 'occ-high',
            fingerprint: 'fp-high',
            provider: 'zulu',
            provider_name: 'Zulu source',
            title: 'Example-Film.New.Day.2026.2160p',
            size: 200,
            languages: ['EN'],
            presentation: { highlights: ['2160p'], details: ['📦 200 B'] },
            services: [{ service: 'torbox', state: 'cached', can_add: true }],
            seeders: { state: 'checking' },
          },
          {
            occurrence_id: 'occ-zero',
            fingerprint: 'fp-zero',
            provider: 'zulu',
            provider_name: 'Zulu source',
            title: 'Example-Film.New.Day.2026.1080p',
            size: 100,
            languages: ['EN'],
            presentation: { highlights: ['1080p'], details: ['📦 100 B'] },
            services: [{ service: 'torbox', state: 'cached', can_add: true }],
            seeders: { state: 'checking' },
          },
          {
            occurrence_id: 'occ-unknown',
            fingerprint: 'fp-unknown',
            provider: 'alpha',
            provider_name: 'Alpha source',
            title: 'Example-Film.New.Day.2026.720p',
            size: 50,
            languages: ['EN'],
            presentation: { highlights: ['720p'], details: ['📦 50 B'] },
            services: [{ service: 'torbox', state: 'cached', can_add: true }],
            seeders: { state: 'unknown' },
          },
        ],
      },
    })
  })

  await page.route(`**/api/catalog/${ids.movie}/availability`, async (route) => {
    seederStreamRequests.push(route.request().postDataJSON())
    await seederStreamReady
    await route.fulfill({
      status: 200,
      contentType: 'application/x-ndjson',
      body: [
        JSON.stringify({
          seeder_updates: [
            { occurrence_id: 'occ-high', seeders: { state: 'known', seeders: 37, leechers: 4 } },
            { occurrence_id: 'occ-zero', seeders: { state: 'known', seeders: 0, leechers: 0 } },
          ],
        }),
        JSON.stringify({ done: true }),
      ].join('\n'),
    })
  })

  try {
    await page.goto(`/browse/search/${ids.movie}`)
    await expect(page.getByRole('status', { name: 'Checking seeders' })).toHaveCount(2)
    await expect(page.getByText('Seeders unknown', { exact: true })).toHaveCount(1)
    await expect.poll(() => seederStreamRequests.length).toBe(1)
    expect(seederStreamRequests[0]).toEqual({
      items: [
        { occurrence_id: 'occ-high', skip_availability: true },
        { occurrence_id: 'occ-zero', skip_availability: true },
      ],
    })

    releaseSeeders()
    await expect(page.getByRole('status', { name: 'Checking seeders' })).toHaveCount(0)
    await expect(page.getByText('37 seeders', { exact: true })).toBeVisible()
    await expect(page.getByText('0 seeders', { exact: true })).toBeVisible()
    await expect(page.getByText('Seeders unknown', { exact: true })).toBeVisible()

    // Select Seeders in Sorting and verify it queries with seeders sorting cleanly at every width.
    await page.locator('summary', { hasText: /^Sorting$/ }).click()
    await page.getByLabel('Sort by', { exact: true }).selectOption('seeders')
    await expect
      .poll(() =>
        requestedSortings.some((value) => value === '[{"field":"seeders","direction":"desc"}]'),
      )
      .toBe(true)
    for (const width of [1440, 390, 320]) {
      await page.setViewportSize({ width, height: 1000 })
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
        true,
      )
    }
  } finally {
    releaseSeeders()
    await page.unroute(`**/api/catalog/${ids.movie}/releases**`)
    await page.unroute(`**/api/catalog/${ids.movie}/availability`)
  }
})

test('automatic seeder checks stay off across searches unless sorting is confirmed', async ({
  page,
  server,
}) => {
  const ids = await seedCatalog(page, server, true)
  const toggle = page.getByRole('switch', { name: 'Automatically check seeders' })
  await page.goto('/browse/search')
  await page.getByRole('tab', { name: 'Settings', exact: true }).click()
  const checks = page.locator('summary', { hasText: /^Availability checks$/ })
  await expect(checks).toBeVisible()
  await expect(toggle).toBeHidden()
  await openDisclosure(page, 'Availability checks')
  await expect(toggle).not.toBeChecked()
  const helpName = 'About Automatically check seeders'
  const help = page.getByRole('dialog', { name: helpName })
  await expect(page.getByText('The server checks trackers')).toBeHidden()
  await page.getByRole('button', { name: helpName }).click()
  await expect(help).toContainText('sorting by seeders asks for confirmation')
  await expect(help.getByRole('link', { name: 'Users' })).toHaveAttribute(
    'href',
    '/administration/users',
  )
  await page.keyboard.press('Escape')
  await expect(help).toBeHidden()
  await expect(toggle).not.toBeChecked()
  for (const enabled of [true, false]) {
    await toggle.setChecked(enabled)
    await checks.click()
    await expect(toggle).toBeHidden()
    await openDisclosure(page, 'Availability checks')
    await expect(toggle).toBeChecked({ checked: enabled })

    await saveSettings(page, '/api/aiosources/config')
    await expect
      .poll(
        async () =>
          (await (await page.request.get('/api/aiosources/controls')).json()).config.auto_seeders,
      )
      .toBe(enabled)
    await page.reload()
    await openDisclosure(page, 'Availability checks')
    await expect(toggle).toBeChecked({ checked: enabled })
  }

  const queries: URLSearchParams[] = []
  const streams: Array<{ skip_seeders?: boolean }> = []
  await page.route(/\/api\/catalog\/(?:\d+\/releases|torrents)\?/, async (route) => {
    const params = new URL(route.request().url()).searchParams
    queries.push(params)
    if (params.get('skip_seeders') === 'true') {
      const response = await route.fetch()
      const data = await response.json()
      expect(data.items.length).toBeGreaterThan(0)
      for (const item of data.items) expect(item.seeders).toBeUndefined()
      data.items[0].services = [{ service: 'torbox', state: 'checking', can_add: false }]
      await route.fulfill({ json: data })
    } else {
      await route.fulfill({ json: { items: [], total: 0, offset: 0, limit: 50 } })
    }
  })
  await page.route('**/api/catalog/*/availability', async (route) => {
    streams.push(route.request().postDataJSON())
    await route.fulfill({ contentType: 'application/x-ndjson', body: '{"done":true}\n' })
  })

  await page.goto(`/browse/search/${ids.movie}`)
  await expect.poll(() => streams.length).toBe(1)
  expect(streams[0].skip_seeders).toBe(true)
  await expect(page.locator('[data-slot="release-seeders"]')).toHaveCount(0)
  await openDisclosure(page, 'Sorting')
  const sort = page.getByLabel('Sort by', { exact: true })
  const prompt = page.getByRole('alertdialog', { name: 'Check seeders for this search?' })
  await sort.selectOption('size')
  await expect.poll(() => queries.at(-1)?.get('sorting')).toContain('size')
  await sort.selectOption('seeders')
  await expect(prompt).toBeVisible()
  await prompt.getByRole('button', { name: 'Back', exact: true }).click()
  await expect(sort).toHaveValue('size')
  expect(queries.every((query) => query.get('skip_seeders') === 'true')).toBe(true)
  await sort.selectOption('seeders')
  await prompt.getByRole('button', { name: 'Check and sort' }).click()
  await expect.poll(() => queries.at(-1)?.get('sorting')).toContain('seeders')
  expect(queries.at(-1)?.get('confirm_seeders')).toBe('true')
  await expect(prompt).toBeHidden()

  const count = queries.length
  await page.reload()
  await expect(prompt).toBeVisible()
  expect(queries).toHaveLength(count)
  await page.keyboard.press('Escape')
  await expect.poll(() => queries.length).toBeGreaterThan(count)
  expect(queries.at(-1)?.get('skip_seeders')).toBe('true')
  expect(queries.at(-1)?.has('sorting')).toBe(false)

  await page.goto('/browse/search/torrents?q=Example')
  await openDisclosure(page, 'Filters')
  await expect(toggle).toHaveCount(0)
  await expect.poll(() => queries.at(-1)?.get('q')).toBe('Example')
  expect(queries.at(-1)?.get('skip_seeders')).toBe('true')
  await openDisclosure(page, 'Sorting')
  await sort.selectOption('seeders')
  await prompt.getByRole('button', { name: 'Check and sort' }).click()
  await expect.poll(() => queries.at(-1)?.get('sorting')).toContain('seeders')
  await expect(toggle).toHaveCount(0)
  await page.getByLabel('Title or info hash').fill('Film')
  await page.getByRole('button', { name: 'Search', exact: true }).click()
  await expect(prompt).toBeVisible()
  expect(queries.at(-1)?.get('q')).toBe('Example')
  await prompt.getByRole('button', { name: 'Back', exact: true }).click()
  await expect.poll(() => queries.at(-1)?.get('q')).toBe('Film')
  expect(queries.at(-1)?.get('skip_seeders')).toBe('true')
  expect(streams.every((stream) => stream.skip_seeders)).toBe(true)
  await page.goto('/browse/search/torrents')
  await openDisclosure(page, 'Sorting')
  await sort.selectOption('seeders')
  await expect(prompt).toBeHidden()
  await page.getByLabel('Title or info hash').fill('Example')
  await page.getByRole('button', { name: 'Search', exact: true }).click()
  await expect(prompt).toBeVisible()
  await prompt.getByRole('button', { name: 'Back', exact: true }).click()
  await expect(sort).toHaveValue('')
  await expect(page.locator('[data-result-count]')).toHaveText('3 torrents')
  expect(queries.at(-1)?.get('skip_seeders')).toBe('true')
})

test('a public search follows the instance setting and loses seeder sorting when permission is revoked', async ({
  page,
  server,
  browser,
}) => {
  await seedCatalog(page, server, true)
  const session = await (await page.request.get('/api/session')).json()
  const headers = { 'X-CSRF-Token': session.csrf_token, Origin: server.origin }
  async function setPermission(enabled: boolean) {
    const current = await (await page.request.get('/api/public-access')).json()
    expect(
      (
        await page.request.put('/api/public-access', {
          headers,
          data: { ...current, enabled: true, use_instance_debrid: true, seeders_enabled: enabled },
        })
      ).status(),
    ).toBe(204)
  }
  await setPermission(true)
  const context = await browser.newContext({ baseURL: server.origin })
  try {
    const visitor = await context.newPage()
    // This private fixture has a cached release and no announce URL.
    await visitor.goto('/public/browse/search/torrents?q=Film&provider=alpha')
    await expect(visitor.locator('[data-result-count]')).toHaveText('1 torrent')
    await expect(visitor.locator('[data-slot="release-seeders"]')).toHaveCount(0)
    await openDisclosure(visitor, 'Sorting')
    const sort = visitor.getByLabel('Sort by', { exact: true })
    await sort.selectOption('seeders')
    const prompt = visitor.getByRole('alertdialog')
    await expect(prompt).toBeVisible()
    await prompt.getByRole('button', { name: 'Check and sort' }).click()
    await expect(visitor.locator('[data-slot="release-seeders"]')).toHaveText('Seeders unknown')
    const bookmark = visitor.url()
    await setPermission(false)
    await visitor.goto(bookmark)
    await expect(visitor).toHaveURL((url) => !url.searchParams.has('sorting'))
    await expect(prompt).toHaveCount(0)
    await expect(visitor.locator('[data-result-count]')).toHaveText('1 torrent')
    await expect(visitor.locator('[data-slot="release-seeders"]')).toHaveCount(0)
    await openDisclosure(visitor, 'Sorting')
    await expect(sort.locator('option[value="seeders"]')).toHaveCount(0)
    const query = new URL(bookmark).searchParams
    query.set('confirm_seeders', 'true')
    expect((await context.request.get('/api/public/catalog/torrents?' + query)).status()).toBe(422)
  } finally {
    await context.close()
  }
})

test('an interrupted availability check is asked again at the next refresh', async ({
  page,
  server,
}) => {
  const ids = await seedCatalog(page, server, true)
  await page.clock.install()
  await page.route(`**/api/catalog/${ids.movie}/releases**`, (route) =>
    route.fulfill({
      json: {
        total: 1,
        limit: 50,
        offset: 0,
        items: [
          {
            occurrence_id: 'occ-interrupted',
            fingerprint: 'fp-interrupted',
            provider: 'alpha',
            provider_name: 'Alpha source',
            title: 'Example-Film.New.Day.2026.1080p',
            size: 100,
            languages: ['EN'],
            presentation: { highlights: ['1080p'], details: ['📦 100 B'] },
            services: [{ service: 'torbox', state: 'checking', can_add: true }],
          },
        ],
      },
    }),
  )
  let checks = 0
  await page.route(`**/api/catalog/${ids.movie}/availability`, (route) => {
    checks++
    if (checks === 1)
      return route.fulfill({ status: 503, json: { error: 'Temporary provider outage' } })
    return route.fulfill({
      contentType: 'application/x-ndjson',
      body: [
        JSON.stringify({
          updates: [
            {
              occurrence_id: 'occ-interrupted',
              service: { service: 'torbox', state: 'cached', can_add: true },
            },
          ],
        }),
        JSON.stringify({ done: true }),
      ].join('\n'),
    })
  })
  await page.goto(`/browse/search/${ids.movie}`)
  await expect(page.getByText('Cache unverified', { exact: true })).toBeVisible()
  await page.clock.runFor(30_001)
  await expect(page.getByRole('button', { name: 'Download', exact: true })).toBeEnabled()
  await expect(page.getByText('Cache unverified', { exact: true })).toHaveCount(0)
  expect(checks).toBe(2)
})
