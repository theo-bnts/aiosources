import { mkdir } from 'node:fs/promises'
import { join } from 'node:path'
import pg from 'pg'
import type { Page } from '@playwright/test'
import type { TestServer } from './server'
import { expectBarColors } from './chart-colors'
import { openDisclosure } from './disclosures'
import { test, expect, statisticValue, saveSettings } from './fixtures'

async function seedInformation(page: Page, server: TestServer) {
  const session = await (await page.request.get('/api/session')).json()
  const current = await (await page.request.get('/api/aiosources/controls')).json()
  expect(
    (
      await page.request.put('/api/aiosources/config', {
        headers: { 'X-CSRF-Token': session.csrf_token },
        data: {
          ...current.config,
          auto_sync: false,
          auto_match: false,
          openlibrary_enabled: false,
        },
      })
    ).status(),
  ).toBe(204)
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(`INSERT INTO aiosources.aio_works(media_type,tmdb_id,openlibrary_id,display_title,years) VALUES
      ('movie','101','','Example Film','{2024}'),('tv','202','','Example Series','{2025}'),('book',NULL,'OL100W','Example Book','{2023}');
      INSERT INTO aiosources.aio_titles(work_id,title,normalized) SELECT id,display_title,lower(display_title) FROM aiosources.aio_works WHERE media_type IN ('movie','tv');
      INSERT INTO aiosources.ol_authors(id,name) VALUES('OL200A','Example Author');
      INSERT INTO aiosources.ol_editions(id,work_keys,title,normalized) VALUES('OL300M',ARRAY['OL100W'],'Example Book','example book');
      UPDATE aiosources.ol_import_state SET complete=TRUE,data_complete=TRUE,position=1234,works=1,editions=1,authors=1,snapshot_at='2026-01-01T00:00:00Z',last_sync='2026-01-02';
      UPDATE aiosources.ol_changes_state SET anchor_id='100',anchor_at='2026-01-02',changes_through='2026-01-02',bootstrap_complete=TRUE;
      UPDATE aiosources.tmdb_state SET last_sync='2026-01-02',changes_through='2026-01-02',applied_through='2026-01-02',inventory_date='2026-01-01';
      INSERT INTO aiosources.operation_runs(id,kind,service,trigger,lock_key,status,processed,finished_at) VALUES
      ('video-update','metadata','tmdb','manual',0,'succeeded',2,now()),
      ('book-update','metadata','openlibrary','manual',0,'succeeded',1,now()),
      ('identification-update','matching','local','manual',0,'succeeded',3,now());
      INSERT INTO aiosources.notification_channels(id,name,type) VALUES('alerts','Example channel','ntfy');
      INSERT INTO aiosources.release_alerts(id,owner_type,work_id,media_type,channel_id)
        SELECT 'alert-'||id,'admin',id,media_type,'alerts' FROM aiosources.aio_works WHERE media_type IN ('movie','book');`)
  } finally {
    await db.end()
  }
}

test('video and book workspaces keep separate counts and histories under one Metadata category', async ({
  page,
  server,
}) => {
  await seedInformation(page, server)
  const fullStatisticsReads: string[] = []
  page.on('request', (request) => {
    const path = new URL(request.url()).pathname
    if (path === '/api/aiosources' || path.startsWith('/api/aiosources/identification'))
      fullStatisticsReads.push(request.url())
  })
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: 1000 })
    for (const [section, label, operation] of [
      ['videos', 'Videos', 'video-update'],
      ['books', 'Books', 'book-update'],
    ]) {
      await page.goto(`/metadata/${section}`)
      await expect(page.getByRole('heading', { name: label, exact: true, level: 1 })).toBeVisible()
      await expect(page.getByRole('tablist').getByRole('tab')).toHaveText([
        'Statistics',
        'Settings',
        'History',
      ])
      const overview = page.getByRole('region', { name: 'Catalog overview' })
      if (section === 'books') {
        await expect(overview.locator('dt')).toHaveText(['Stored records', 'Information pending'])
        await expect(overview.locator('dd').first()).toHaveText('3')
        await expect(
          overview.getByRole('link', { name: 'View information pending' }),
        ).toHaveAttribute('href', '/metadata/catalogs/books/history')
        const bar = overview.getByRole('group', { name: 'Stored Open Library records' })
        await expectBarColors(bar, 'blue', 'lavender', 'mint')
        for (const label of ['Catalog entries', 'Editions', 'Authors']) {
          await expect(bar.getByRole('img', { name: `${label}: 1 (33.3%)` })).toBeVisible()
        }
        await expect(bar.getByText('Editions')).toBeVisible()
      } else {
        await expect(statisticValue(overview, /^Catalog entries$/)).toHaveText('2')
        const bar = overview.getByRole('group', { name: 'Video catalog by type' })
        await expectBarColors(bar, 'blue', 'lavender')
        await expect(bar.getByRole('img', { name: 'Movies: 1 (50%)' })).toBeVisible()
        await expect(bar.getByRole('img', { name: 'Series: 1 (50%)' })).toBeVisible()
        await expect(bar.getByText('Movies')).toBeVisible()
      }
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
        true,
      )
      if (process.env.QA_DIRECTORY) {
        await mkdir(process.env.QA_DIRECTORY, { recursive: true })
        await page.screenshot({
          path: join(process.env.QA_DIRECTORY, `metadata-${section}-${width}.png`),
          fullPage: true,
        })
      }
      // A stale service filter cannot make another workspace's runs appear.
      await page.goto(`/metadata/${section}/history?service=other&kind=matching`)
      await expect(page.locator('main tbody tr')).toHaveCount(1)
      await expect(
        page.getByRole('link', { name: `Open run ${operation}`, exact: true }),
      ).toBeVisible()
      await expect(page.getByLabel('Operation', { exact: true })).toHaveCount(0)
      await page.getByRole('link', { name: `Open run ${operation}`, exact: true }).click()
      await expect(page.getByText(operation, { exact: true })).toBeVisible()
      await page
        .getByRole('link', {
          name: section === 'books' ? 'Book history' : 'Video history',
          exact: true,
        })
        .click()
      await expect(page).toHaveURL(
        new RegExp(`/metadata/catalogs/${section}/history\\?service=other&kind=matching$`),
      )
    }
  }
  await page.goto('/metadata/identification/history')
  expect(fullStatisticsReads, 'Information and history pages must not scan identification').toEqual(
    [],
  )
  await expect(page.getByRole('tablist').getByRole('tab')).toHaveText([
    'Statistics',
    'Matches',
    'Settings',
    'History',
  ])
  await expect(page.locator('main tbody tr')).toHaveCount(1)
  await expect(
    page.getByRole('link', { name: 'Open run identification-update', exact: true }),
  ).toBeVisible()
  await page.getByRole('tab', { name: 'Matches', exact: true }).click()
  const subviews = page.getByRole('group', { name: 'Matches view', exact: true })
  for (const width of [390, 1440]) {
    await page.setViewportSize({ width, height: 1000 })
    const primaryBarBox = (await page.locator('[data-slot="tabs-scroll"]').boundingBox())!
    const subviewsBox = (await subviews.boundingBox())!
    expect(Math.abs(subviewsBox.width - primaryBarBox.width)).toBeLessThanOrEqual(2)
  }
  await expect(subviews.getByRole('button', { name: 'Results', exact: true })).toHaveAttribute(
    'aria-pressed',
    'true',
  )
  await expect(
    subviews.getByRole('button', { name: 'Correspondences', exact: true }),
  ).toHaveAttribute('aria-pressed', 'false')
  const filters = page.getByRole('form', { name: 'Identification filters', exact: true })
  await expect(filters).toBeVisible()
  expect(fullStatisticsReads, 'Results should not request global identification counts').toEqual([])
  await subviews.getByRole('button', { name: 'Correspondences', exact: true }).click()
  await expect(page).toHaveURL(/\/metadata\/identification\/correspondences$/)
  await expect(page.getByRole('tab', { name: 'Matches', exact: true })).toHaveAttribute(
    'aria-selected',
    'true',
  )
  await expect(
    subviews.getByRole('button', { name: 'Correspondences', exact: true }),
  ).toHaveAttribute('aria-pressed', 'true')
  await expect(
    page.getByRole('form', { name: 'Correspondence filters', exact: true }),
  ).toBeVisible()
  expect(
    fullStatisticsReads,
    'Correspondences should not request global identification counts',
  ).toEqual([])
  await page.getByRole('tab', { name: 'Statistics', exact: true }).click()
  await expect(page).toHaveURL(/\/metadata\/identification\/statistics$/)
  const statistics = page.getByRole('region', { name: 'Identification statistics', exact: true })
  await expect(statistics).toBeVisible()
  await expect(filters).toHaveCount(0)
  await statistics.getByRole('link', { name: 'View identified torrents', exact: true }).click()
  await expect(page).toHaveURL(/\/metadata\/identification\/results\?match_status=matched$/)
  await expect(page.getByRole('tab', { name: 'Matches', exact: true })).toHaveAttribute(
    'aria-selected',
    'true',
  )
  await expect(subviews.getByRole('button', { name: 'Results', exact: true })).toHaveAttribute(
    'aria-pressed',
    'true',
  )
  await expect(filters).toBeVisible()
  await page.goto('/metadata/settings#setting=metadata.books')
  await expect(page).toHaveURL(/\/metadata\/catalogs\/books\/settings#setting=metadata.books$/)
  await expect(page.getByLabel('Automatically update book information')).toBeFocused()
  await page.goto('/metadata/settings#setting=metadata.match')
  await expect(page).toHaveURL(/\/metadata\/identification\/settings#setting=metadata.match$/)
  await expect(page.getByLabel('Automatically identify torrents')).toBeFocused()
  await page.goto('/metadata/history?service=openlibrary&status=succeeded&limit=25')
  await expect(page).toHaveURL(/\/metadata\/catalogs\/books\/history\?status=succeeded&limit=25$/)
  await page.goto('/metadata/history/book-update')
  await expect(page).toHaveURL(/\/metadata\/catalogs\/books\/history\/book-update$/)
  await expect(page.getByRole('tab', { name: 'History', exact: true })).toHaveAttribute(
    'aria-selected',
    'true',
  )
})

test.describe('Calendar dates in metadata statistics', () => {
  test.use({ locale: 'fr-FR', timezoneId: 'America/Los_Angeles' })

  test('export dates follow interface preferences without shifting the export day', async ({
    page,
    server,
  }) => {
    await seedInformation(page, server)
    const exportDate = statisticValue(page, /^Export date$/)
    await page.goto('/metadata/videos')
    await expect(exportDate).toHaveText('1 janv. 2026')
    await page.goto('/metadata/books')
    await expect(exportDate).toHaveText('1 janv. 2026')
    await page.getByRole('button', { name: 'Interface preferences', exact: true }).click()
    const preferences = page.getByRole('dialog', { name: 'Interface preferences', exact: true })
    await preferences.getByLabel('Date format', { exact: true }).selectOption('english')
    await preferences.getByRole('button', { name: 'Close', exact: true }).click()
    await expect(exportDate).toHaveText('1 Jan 2026')
  })
})

test('workspace saves preserve other provider settings and protect drafts between workspaces', async ({
  page,
}) => {
  await page.goto('/metadata/videos/settings')
  await openDisclosure(page, 'Request limits')
  await page.getByLabel('TMDB requests per second', { exact: true }).fill('20')
  await openDisclosure(page, 'Automatic updates')
  await page.getByLabel('Information update interval (minutes)', { exact: true }).fill('30')
  await page.getByLabel('Automatically update film & series information').uncheck()
  const videos = page.getByRole('form', { name: 'Videos configuration', exact: true })
  await saveSettings(videos, '/api/aiosources/config')
  for (const name of ['Videos automatic updates', 'Videos request limits']) {
    const block = page.getByRole('form', { name, exact: true })
    await saveSettings(block, '/api/aiosources/config')
  }
  await page.goto('/metadata/books/settings')
  await expect(page.getByLabel('TMDB requests per second')).toHaveCount(0)
  await expect(page.getByLabel('Automatically identify torrents')).toHaveCount(0)
  await openDisclosure(page, 'Automatic updates')
  await page.getByLabel('Book information update interval (minutes)', { exact: true }).fill('45')
  const books = page.getByRole('form', { name: 'Books automatic updates', exact: true })
  await saveSettings(books, '/api/aiosources/config')
  await page.goto('/metadata/identification/settings')
  await openDisclosure(page, 'Automatic updates')
  await page.getByLabel('Identification interval (seconds)', { exact: true }).fill('120')
  const identification = page.getByRole('form', {
    name: 'Identification automatic updates',
    exact: true,
  })
  await saveSettings(identification, '/api/aiosources/config')
  const saved = (await (await page.request.get('/api/aiosources/controls')).json()).config
  expect(saved).toMatchObject({
    tmdb_requests_per_second: 20,
    sync_minutes: 30,
    auto_sync: false,
    openlibrary_minutes: 45,
    match_seconds: 120,
  })
  await openDisclosure(page, 'Automatic updates')
  await page.getByLabel('Identification interval (seconds)', { exact: true }).fill('180')
  if (page.viewportSize()!.width < 1024)
    await page.getByRole('button', { name: 'Open navigation', exact: true }).click()
  const menu = page.getByRole('navigation', { name: 'Main navigation', exact: true })
  await menu.getByRole('button', { name: 'Catalogs', exact: true }).click()
  await menu.getByRole('link', { name: 'Books', exact: true }).click()
  const guard = page.getByRole('alertdialog', { name: 'Unsaved changes', exact: true })
  await expect(guard).toBeVisible()
  await guard.getByRole('button', { name: 'Keep editing', exact: true }).click()
  await expect(page.getByLabel('Identification interval (seconds)')).toHaveValue('180')
  await page.getByRole('tab', { name: 'History', exact: true }).click()
  await guard.getByRole('button', { name: 'Discard changes', exact: true }).click()
  await expect(page).toHaveURL(/\/metadata\/identification\/history$/)
  expect((await (await page.request.get('/api/aiosources/controls')).json()).config).toEqual(saved)
})

test('book reset stays visible across pages without tying its lifetime to the browser', async ({
  page,
  server,
}) => {
  await seedInformation(page, server)
  await page.setViewportSize({ width: 390, height: 844 })
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query('BEGIN')
    await db.query('SELECT pg_advisory_xact_lock(1768843109,4)')
    await page.goto('/metadata/books/settings#maintenance')
    const reset = page.getByRole('button', { name: 'Reset book information', exact: true })
    await reset.click()
    const confirmation = page.getByRole('alertdialog', {
      name: 'Reset book information?',
      exact: true,
    })
    await confirmation.getByRole('button', { name: 'Reset book information', exact: true }).click()
    await expect(confirmation).toBeHidden()
    await expect(page.getByLabel('Maintenance status')).toContainText('being reset')
    await expect(reset).toBeDisabled()
    await openDisclosure(page, 'Catalog filters')
    await expect(
      page.getByRole('switch', { name: 'Relevant editions only', exact: true }),
    ).toBeDisabled()
    if (process.env.QA_DIRECTORY) {
      await mkdir(process.env.QA_DIRECTORY, { recursive: true })
      await page.screenshot({
        path: join(process.env.QA_DIRECTORY, 'book-reset-mobile.png'),
        fullPage: true,
      })
    }
    await page.getByRole('tab', { name: 'Statistics', exact: true }).click()
    await expect(page.getByText('Reset in progress', { exact: true })).toBeVisible()
    await db.query('ROLLBACK')
    await expect
      .poll(
        async () =>
          (await (await page.request.get('/api/aiosources/controls')).json()).maintenance?.status,
      )
      .toBe('succeeded')
    await expect(statisticValue(page, /^Stored records$/)).toHaveText('0')
    await expect(page.getByRole('group', { name: 'Stored Open Library records' })).toHaveCount(0)
  } finally {
    await db.query('ROLLBACK')
    await db.end()
  }
})

test('maintenance remains available during identification and acknowledges reset before a slow refresh', async ({
  page,
  server,
}) => {
  await seedInformation(page, server)
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  let resumeStatus = () => {}
  let statusResumed = Promise.resolve()
  let holdStatus = false
  let heldReads = 0
  const pauseStatus = () => {
    holdStatus = true
    heldReads = 0
    statusResumed = new Promise<void>((resolve) => {
      resumeStatus = resolve
    })
  }
  await page.route('**/api/aiosources/controls', async (route) => {
    if (holdStatus) {
      heldReads++
      await statusResumed
    }
    await route.continue()
  })
  try {
    await db.query(`INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES
      ('example','book','{"title":"Example Book EPUB","info_hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}');
      INSERT INTO aiosources.aio_match_queue(provider_id,source_id) VALUES('example','book') ON CONFLICT DO NOTHING`)
    await db.query('BEGIN')
    // Matching takes a shared snapshot of this row. Keep its transaction
    // waiting so the real worker cannot finish before we inspect maintenance.
    await db.query('SELECT metadata_generation FROM aiosources.aio_state FOR UPDATE')
    await page.goto('/metadata/identification/settings#maintenance')
    await openDisclosure(page, 'Manual actions')
    pauseStatus()
    const identify = page.getByRole('button', { name: 'Identify torrents', exact: true })
    await identify.click()
    await expect(identify).toBeDisabled()
    await expect(
      page.getByRole('button', { name: 'Stop identification', exact: true }),
    ).toBeVisible()
    await expect.poll(() => heldReads).toBeGreaterThan(0)
    holdStatus = false
    resumeStatus()
    await expect
      .poll(
        async () => (await (await page.request.get('/api/aiosources/controls')).json()).matching,
      )
      .toBe(true)
    for (const [section, label] of [
      ['videos', 'Reset video information'],
      ['identification', 'Reset identifications'],
      ['books', 'Reset book information'],
    ]) {
      await page.goto(`/metadata/${section}/settings#maintenance`)
      await expect(page.getByRole('button', { name: label, exact: true })).toBeEnabled()
    }
    await page.setViewportSize({ width: 390, height: 844 })
    const reset = page.getByRole('button', { name: 'Reset book information', exact: true })
    await reset.click()
    const confirmation = page.getByRole('alertdialog', {
      name: 'Reset book information?',
      exact: true,
    })
    await expect(confirmation).toContainText(
      'Information updates and identification will be stopped first.',
    )
    pauseStatus()
    await confirmation.getByRole('button', { name: 'Reset book information', exact: true }).click()
    // The write has already been admitted. A status read must not hold the
    // confirmation open, even when that refresh cannot return yet.
    await expect(confirmation).toBeHidden()
    await expect.poll(() => heldReads).toBeGreaterThan(0)
    await expect(reset).toBeDisabled()
    await expect(page.getByLabel('Maintenance status')).toContainText(
      'Stopping information updates and identification',
    )
    if (process.env.QA_DIRECTORY) {
      await mkdir(process.env.QA_DIRECTORY, { recursive: true })
      await page.screenshot({
        path: join(process.env.QA_DIRECTORY, 'reset-stopping-mobile.png'),
        fullPage: true,
      })
    }
    await expect
      .poll(
        async () => (await (await page.request.get('/api/aiosources/controls')).json()).matching,
      )
      .toBe(false)
    expect(
      (
        await db.query(
          "SELECT count(*)::int AS count FROM aiosources.aio_works WHERE media_type='book'",
        )
      ).rows[0].count,
    ).toBe(1)
    holdStatus = false
    resumeStatus()
    await expect(page.getByLabel('Maintenance status')).toContainText('being reset')
    await db.query('ROLLBACK')
    await expect(page.getByLabel('Maintenance status')).toContainText('reset completed on')
    await expect(reset).toBeEnabled()
    const data = await (await page.request.get('/api/aiosources')).json()
    expect(data.status.video_works).toBe(2)
    expect(data.books.works).toBe(0)
  } finally {
    holdStatus = false
    resumeStatus()
    await db.query('ROLLBACK')
    await db.end()
  }
})

for (const section of ['videos', 'books'] as const) {
  test(`${section} maintenance clears its catalog and history through the ordinary confirmation`, async ({
    page,
    server,
  }) => {
    await seedInformation(page, server)
    const books = section === 'books'
    if (books) await page.setViewportSize({ width: 390, height: 844 })
    const label = books ? 'Reset book information' : 'Reset video information'
    const otherLabel = books ? 'Reset video information' : 'Reset book information'
    await page.goto(`/metadata/${section}/settings#maintenance`)
    await expect(page.getByRole('button', { name: otherLabel, exact: true })).toHaveCount(0)
    await page.getByRole('button', { name: label, exact: true }).click()
    const confirmation = page.getByRole('alertdialog', { name: `${label}?`, exact: true })
    await expect(confirmation).toContainText('related automatic and manual identifications')
    await expect(confirmation).toContainText('availability observations')
    await expect(confirmation).toContainText('along with 1 active alert.')
    await expect(confirmation).toContainText(
      'Other information catalogs, sources, settings and files in your debrid accounts are retained',
    )
    await confirmation.getByRole('button', { name: label, exact: true }).click()
    await expect(confirmation).toBeHidden()
    await expect
      .poll(async () => {
        const state = await (await page.request.get('/api/aiosources/controls')).json()
        return state.maintenance?.status
      })
      .toBe('succeeded')
    await expect(page.getByLabel('Maintenance status')).toContainText('reset completed on')
    const data = await (await page.request.get('/api/aiosources')).json()
    expect(data.status.video_works).toBe(books ? 2 : 0)
    expect(data.status.works).toBe(books ? 2 : 1)
    expect(data.books).toMatchObject(
      books
        ? { works: 0, editions: 0, authors: 0, position: 0 }
        : { works: 1, editions: 1, authors: 1, position: 1234 },
    )
    await page.getByRole('tab', { name: 'History', exact: true }).click()
    await expect(page).toHaveURL(new RegExp(`/metadata/catalogs/${section}/history$`))
    await expect(page.getByText('No runs in this view', { exact: true })).toBeVisible()
    await page.goto(`/metadata/${books ? 'videos' : 'books'}/settings#maintenance`)
    await expect(page.getByRole('button', { name: otherLabel, exact: true })).toBeVisible()
    await expect(page.getByRole('button', { name: label, exact: true })).toHaveCount(0)
  })
}

test('an unlinked torrent stays visible and can be restored', async ({ page, server }) => {
  await seedInformation(page, server)
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(`INSERT INTO aiosources.torrents(provider_id,source_id,fields)
      SELECT 'copies-'||n,'item',jsonb_build_object('title','Example.Film.2024.1080p.BluRay.x264-EXGRP','info_hash',repeat('1',40),'size',8431912347)
      FROM generate_series(1,2) n;
      INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
      SELECT t.provider_id,t.source_id,t.fields_fingerprint,w.id,w.revision,'matched','fixture'
      FROM aiosources.torrents t JOIN aiosources.aio_works w ON w.tmdb_id='101' WHERE t.provider_id LIKE 'copies-%';
      DELETE FROM aiosources.aio_match_queue`)
  } finally {
    await db.end()
  }
  const session = await (await page.request.get('/api/session')).json()
  const recompute = await page.request.post('/api/aiosources/recompute-correspondences', {
    headers: { 'X-CSRF-Token': session.csrf_token },
  })
  expect(recompute.ok()).toBe(true)
  for (const width of [1440, 320]) {
    await page.setViewportSize({ width, height: 1000 })
    await page.goto('/metadata/identification/correspondences')
    await page.getByRole('button', { name: 'Inspect correspondence Example Film' }).click()
    const dialog = page.getByRole('dialog')
    await dialog
      .getByRole('button', { name: /^Unlink / })
      .first()
      .click()
    await page.getByRole('button', { name: 'Unlink torrent', exact: true }).click()
    await expect(dialog).toHaveCount(0)
    await expect(page.getByText('No correspondences in this view')).toBeVisible()
    await openDisclosure(page.getByRole('form', { name: 'Correspondence filters' }), 'Filters')
    const excludedFilter = page.getByRole('switch', { name: 'Excluded torrents' })
    await excludedFilter.click()
    await expect(excludedFilter).toBeChecked()
    await expect(page.getByLabel('Match rule', { exact: true })).toHaveCount(0)
    const excluded = page.getByRole('list', { name: 'Excluded torrents' }).getByRole('listitem')
    await expect(excluded).toHaveCount(1)
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(
      width,
    )
    await excluded.getByRole('button', { name: /^Restore / }).click()
    await expect(page.getByText('No excluded torrents')).toBeVisible()
  }
})

test('optional information settings stay collapsed outside the essential card', async ({
  page,
}) => {
  for (const [route, section, label] of [
    ['/metadata/videos/settings', 'Automatic updates', 'Information update interval (minutes)'],
    ['/metadata/books/settings', 'Catalog filters', 'Relevant editions only'],
    ['/metadata/identification/settings', 'Automatic updates', 'Identification interval (seconds)'],
    ['/debrid/settings', 'Cache availability', 'Cached and maximum uncached validity (minutes)'],
  ]) {
    await page.goto(route)
    const control = page.getByLabel(label, { exact: true })
    await expect(control).toBeHidden()
    const detail = page
      .locator('details')
      .filter({ has: page.locator('summary', { hasText: new RegExp(`^${section}$`) }) })
    await expect(
      detail.locator('xpath=ancestor::section[contains(@class,"section-card")]'),
    ).toHaveCount(0)
    await openDisclosure(page, section)
    await expect(control).toBeVisible()
    const form = control.locator('xpath=ancestor::form')
    await expect(form.getByRole('button', { name: 'Save', exact: true })).toHaveCount(1)
  }
})
