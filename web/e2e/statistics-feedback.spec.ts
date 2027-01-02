import pg from 'pg'
import { expectBarColors } from './chart-colors'
import { test, expect } from './fixtures'

test('connection failures in a secret dialog use one notification without replaying the write or losing its draft', async ({
  page,
  server,
}) => {
  await page.goto('/security/secrets')
  await page.getByRole('button', { name: 'Create secret', exact: true }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByLabel('Reference name', { exact: true }).fill('offline-example')
  await dialog.getByLabel('Secret value', { exact: true }).fill('synthetic-test-value')
  let attempts = 0,
    offline = true
  await page.route('**/api/secrets/offline-example', async (route) => {
    if (route.request().method() === 'PUT') attempts++
    if (offline) await route.abort('failed')
    else await route.continue()
  })
  await dialog.getByRole('button', { name: 'Create secret', exact: true }).click()
  const notification = page.locator('[data-connection-notice]')
  await expect(notification).toContainText('The server is unreachable.')
  await expect(
    page.getByRole('alert').filter({ hasText: 'The server is unreachable.' }),
  ).toHaveCount(1)
  await expect(dialog.getByRole('alert')).toHaveCount(0)
  await expect(dialog.getByLabel('Reference name', { exact: true })).toHaveValue('offline-example')
  await expect(dialog.getByLabel('Secret value', { exact: true })).toHaveValue(
    'synthetic-test-value',
  )
  expect(attempts).toBe(1)
  await notification
    .getByRole('button', { name: 'Dismiss connection notification', exact: true })
    .click()
  await expect(notification).toHaveCount(0)
  const session = await (await page.request.get('/api/session')).json()
  const created = await page.request.put('/api/secrets/offline-example', {
    headers: { 'X-CSRF-Token': session.csrf_token, Origin: server.origin },
    data: { value: 'different-synthetic-value', revision: 0 },
  })
  expect(created.status()).toBe(204)
  offline = false
  const rejected = page.waitForResponse(
    (r) => r.url().endsWith('/api/secrets/offline-example') && r.request().method() === 'PUT',
  )
  await dialog.getByRole('button', { name: 'Create secret', exact: true }).click()
  expect((await rejected).status()).toBe(409)
  await expect(dialog.getByRole('alert')).toBeVisible()
  await expect(notification).toHaveCount(0)
  expect(attempts).toBe(2)
})

test('Identification is a separate sidebar page and shared cache statistics match their own lifetime', async ({
  page,
  server,
}) => {
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    // An uncached result of a release ten days old lasts 2 hours and 24 minutes.
    await db.query(`INSERT INTO aiosources.torrents(provider_id,source_id,fields,first_seen_at)
      SELECT 'example',hash,jsonb_build_object('title','Release '||hash,'info_hash',repeat(hash,40)),now()-interval '10 days'
      FROM unnest(ARRAY['a','b','c','d']) hash;
    INSERT INTO aiosources.aio_shared_availability(service,hash,cached,checked_at,files) VALUES
     ('torbox',repeat('a',40),true,now()-interval '1 minute','[]'),
     ('torbox',repeat('b',40),false,now()-interval '2 minutes','[]'),
     ('torbox',repeat('c',40),false,now()-interval '3 hours','[]'),
     ('torbox',repeat('d',40),true,now()+interval '1 hour','[]');`)
  } finally {
    await db.end()
  }
  await page.goto('/debrid')
  const availability = page.getByRole('region', { name: 'Availability checks' })
  await expect(availability.getByRole('heading', { level: 3 })).toHaveText(['TorBox'])
  const card = availability
    .locator('section')
    .filter({ has: page.getByRole('heading', { name: 'TorBox', exact: true }) })
  await expect(card).toContainText('Reusable cache')
  await expect(card).not.toContainText('Account checks')
  await expect(card).not.toContainText('shared observations')
  await expect(card).not.toContainText('Last check:')
  await expect(card.locator('dd')).toHaveCount(0)
  await expect(card.getByRole('img', { name: 'Cached: 1 (50%)', exact: true })).toBeVisible()
  await expect(card.getByRole('img', { name: 'Not cached: 1 (50%)', exact: true })).toBeVisible()
  const response = await page.request.get('/api/debrid/statistics')
  expect(response.status()).toBe(200)
  const text = await response.text()
  expect(text).not.toContain('hash')
  expect(text).not.toContain('files')
  expect(text).not.toContain('account')
  const nav = page.getByRole('navigation', { name: 'Main navigation', exact: true })
  await nav.getByRole('link', { name: 'Identification', exact: true }).click()
  await expect(page).toHaveURL(/\/metadata\/identification\/statistics$/)
  await expect(page.getByRole('tablist').getByRole('tab')).toHaveText([
    'Statistics',
    'Matches',
    'Settings',
    'History',
  ])
  await expect(page.getByRole('tab', { name: 'Statistics', exact: true })).toHaveAttribute(
    'aria-selected',
    'true',
  )
  await expect(
    page.getByRole('heading', { name: 'Identification', exact: true, level: 1 }),
  ).toBeVisible()
  const coverage = page.getByRole('region', { name: 'Identification coverage', exact: true })
  await expect(coverage.locator('dt')).toHaveText([
    'Identified',
    'Needs review',
    'Not identified',
    'Awaiting identification',
  ])
  await expect(coverage).not.toContainText('Imported torrents')
  await expect(
    page.getByRole('region', { name: 'Identified torrents by metadata type' }),
  ).toHaveCount(0)
  await expect(nav.locator('a[aria-current="page"]')).toHaveText('Identification')
  await page.setViewportSize({ width: 390, height: 844 })
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
})

test('metadata shares use only identified torrents and stay readable on mobile', async ({
  page,
  server,
}) => {
  const session = await (await page.request.get('/api/session')).json()
  const { config } = await (await page.request.get('/api/aiosources/controls')).json()
  const saved = await page.request.put('/api/aiosources/config', {
    headers: { 'X-CSRF-Token': session.csrf_token },
    data: { ...config, auto_match: false },
  })
  expect(saved.status()).toBe(204)
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(`INSERT INTO aiosources.aio_works(media_type,tmdb_id,openlibrary_id,igdb_id,musicbrainz_id,years) VALUES
      ('book',NULL,'OL1W','','','{}'), ('movie','1','','','','{}'), ('tv','2','','','','{}'),
      ('game',NULL,'','3','','{}'), ('music',NULL,'','','12345678-1234-1234-1234-123456789abc','{}');
    INSERT INTO aiosources.torrents(provider_id,source_id,fields)
      SELECT 'example',n::text,jsonb_build_object('title','Release '||n) FROM generate_series(1,20) n;
    INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
      SELECT t.provider_id,t.source_id,t.fields_fingerprint,w.id,w.revision,'matched','fixture'
      FROM aiosources.torrents t JOIN aiosources.aio_works w ON w.media_type=CASE
        WHEN t.source_id::int<=8 THEN 'book' WHEN t.source_id::int<=12 THEN 'movie'
        WHEN t.source_id::int=13 THEN 'tv' WHEN t.source_id::int<=15 THEN 'music' ELSE 'game' END;
    DELETE FROM aiosources.aio_match_queue WHERE source_id::int<=16;`)
  } finally {
    await db.end()
  }
  await page.goto('/metadata/identification/statistics')
  const linked = page.getByRole('progressbar', { name: 'Linked torrents' })
  await expect(linked).toHaveAttribute('aria-valuemax', '20')
  await expect(linked).toHaveAttribute('aria-valuenow', '0')
  const breakdown = page.getByRole('region', { name: 'Identified torrents by metadata type' })
  const bar = breakdown.getByRole('group', {
    name: 'Share of identified torrents by metadata type',
  })
  await expect(bar.getByRole('img')).toHaveCount(4)
  await expectBarColors(bar, 'pink', 'blue', 'peach', 'lavender')
  await expect(breakdown).not.toContainText('%')
  await expect(breakdown).not.toContainText('Software')
  const books = bar.getByRole('img', { name: 'Books: 8 (50%)' })
  await expect(books.getByText('Books')).toBeVisible()
  await books.hover()
  const tooltip = page.getByRole('tooltip')
  await expect(tooltip).toContainText('50%')
  await expect(tooltip).toContainText('of 16 identified torrents')
  await page.mouse.move(0, 0, { steps: 12 })
  await expect(tooltip).toBeHidden()

  await page.setViewportSize({ width: 390, height: 844 })
  await expect(books.getByText('Books')).toBeVisible()
  await expect(bar.getByText('Videos')).toBeVisible()
  await expect(bar.getByText('Games')).toBeHidden()
  const legend = breakdown.getByRole('list')
  await expect(legend.getByRole('listitem')).toHaveText(['Music', 'Games'])
  await expect(breakdown).not.toContainText('%')
  await legend.getByRole('img', { name: 'Games: 1 (6.3%)' }).focus()
  await expect(tooltip).toContainText('6.3%')
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
})
