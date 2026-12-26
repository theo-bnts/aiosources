import { openDisclosure } from './disclosures'
import pg from 'pg'
import { test, expect, selectMultiple, createStremioAccess } from './fixtures'
import type { Page } from '@playwright/test'
import type { TestServer } from './server'

async function reviewFixture(page: Page, server: TestServer) {
  const session = await (await page.request.get('/api/session')).json()
  const headers = { 'X-CSRF-Token': session.csrf_token, Origin: server.origin }
  const initial = await (await page.request.get('/api/aiosources')).json()
  expect(
    (
      await page.request.put('/api/aiosources/config', {
        headers,
        data: { ...initial.config, auto_match: false },
      })
    ).status(),
  ).toBe(204)
  expect(
    (
      await page.request.put('/api/providers/review-fixture', {
        headers,
        data: {
          revision: '',
          json: JSON.stringify({
            version: 1,
            id: 'review-fixture',
            name: 'Review fixture',
            adapter: 'http_json',
            url: server.sourceURL,
            enabled: false,
          }),
        },
      })
    ).status(),
  ).toBe(200)
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(`
      INSERT INTO aiosources.aio_works(media_type,tmdb_id,imdb_id,years)
        VALUES('movie','9001','tt1000001',ARRAY[2024]);
      INSERT INTO aiosources.aio_titles(work_id,title,normalized)
        SELECT id,'Review Example','review example' FROM aiosources.aio_works;
      INSERT INTO aiosources.torrents(provider_id,source_id,fields)
        VALUES('review-fixture','one','{"title":"Review Example 2024"}');
      INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,revision,status,reason)
        SELECT provider_id,source_id,md5(fields::text),1,'ambiguous','multiple plausible works'
        FROM aiosources.torrents;
      DELETE FROM aiosources.aio_match_queue;
    `)
  } finally {
    await db.end()
  }
  await page.goto('/metadata/identification/results')
  await page.getByRole('button', { name: 'Review Review Example 2024', exact: true }).click()
  const editor = page.getByRole('dialog', { name: 'Review identification', exact: true })
  await editor.getByRole('radio', { name: 'Choose Review Example' }).check()
  return editor
}

test('reviewing changed metadata clears the old choice and refreshes candidate revisions', async ({
  page,
  server,
}) => {
  const editor = await reviewFixture(page, server)
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query('UPDATE aiosources.aio_works SET revision=revision+1')
  } finally {
    await db.end()
  }
  const rejection = page.waitForResponse(
    (response) =>
      response.url().includes('/api/aiosources/matches/') && response.request().method() === 'PUT',
  )
  await editor.getByRole('button', { name: 'Confirm identification', exact: true }).click()
  expect((await rejection).status()).toBe(409)
  await editor.getByRole('button', { name: 'Review latest data', exact: true }).click()
  const confirmation = page.getByRole('alertdialog')
  await confirmation.getByRole('button', { name: 'Load current information', exact: true }).click()
  await expect(confirmation).toHaveCount(0)
  await expect(
    editor.getByRole('button', { name: 'Confirm identification', exact: true }),
  ).toBeDisabled()
  const candidate = editor.getByRole('radio', { name: 'Choose Review Example' })
  await expect(candidate).not.toBeChecked()
  await candidate.check()
  const saved = page.waitForResponse(
    (response) =>
      response.url().includes('/api/aiosources/matches/') && response.request().method() === 'PUT',
  )
  await editor.getByRole('button', { name: 'Confirm identification', exact: true }).click()
  expect((await saved).status()).toBe(204)
  await expect(editor).toHaveCount(0)
  await openDisclosure(page, 'Filters')
  await selectMultiple(page, 'Identification result', ['matched'])
  await page
    .getByRole('form', { name: 'Identification filters', exact: true })
    .getByRole('button', { name: 'Search', exact: true })
    .click()
  await expect(page.getByRole('row').filter({ hasText: 'Review Example 2024' })).toContainText(
    'Identified',
  )
})

test('a failed review reload keeps its confirmation and selection until it can be retried', async ({
  page,
  server,
}) => {
  const editor = await reviewFixture(page, server)
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query('UPDATE aiosources.aio_works SET revision=revision+1')
  } finally {
    await db.end()
  }
  await editor.getByRole('button', { name: 'Confirm identification', exact: true }).click()
  await expect(
    editor.getByRole('button', { name: 'Review latest data', exact: true }),
  ).toBeVisible()
  let fail = true
  await page.route('**/api/aiosources/matches/*', (route) => {
    if (fail && route.request().method() === 'GET')
      return route.fulfill({
        status: 503,
        json: { error: 'The test storage is temporarily unavailable.' },
      })
    return route.continue()
  })
  await editor.getByRole('button', { name: 'Review latest data', exact: true }).click()
  const confirmation = page.getByRole('alertdialog')
  await confirmation.getByRole('button', { name: 'Load current information', exact: true }).click()
  await expect(page.locator('[data-request-notice]')).toContainText('temporarily unavailable')
  await expect(confirmation.getByRole('alert')).toHaveCount(0)
  await expect(confirmation).toBeVisible()
  await expect(
    page.getByRole('radio', { name: 'Choose Review Example', includeHidden: true }),
  ).toBeChecked()
  fail = false
  await confirmation.getByRole('button', { name: 'Load current information', exact: true }).click()
  await expect(confirmation).toHaveCount(0)
  await expect(
    editor.getByRole('button', { name: 'Confirm identification', exact: true }),
  ).toBeDisabled()
  // Cancel only after the successful, explicit reload discarded the old selection.
  await editor.getByRole('button', { name: 'Close', exact: true }).click()
})

test('identification search distinguishes unavailable results from an empty or incomplete query', async ({
  page,
  server,
}) => {
  const editor = await reviewFixture(page, server)
  const query = editor.getByLabel('Title, author or identifier', { exact: true })
  await page.route('**/api/aiosources/candidates?**', (route) =>
    route.fulfill({ status: 422, json: { error: 'The search could not be completed.' } }),
  )
  await query.fill('Example title')
  await editor.getByRole('button', { name: 'Search', exact: true }).click()
  await expect(editor.getByRole('alert')).toBeVisible()
  await expect(
    editor.getByRole('heading', { name: 'No candidates in this view', exact: true }),
  ).toHaveCount(0)
  await page.unrouteAll({ behavior: 'wait' })
  await query.fill('a')
  await editor.getByRole('button', { name: 'Search', exact: true }).click()
  await expect(
    editor.getByRole('status').filter({ hasText: 'Enter at least 3 characters' }),
  ).toBeVisible()
  await expect(
    editor.getByRole('heading', { name: 'No candidates in this view', exact: true }),
  ).toHaveCount(0)
  await query.fill('Nonexistent synthetic title')
  await editor.getByRole('button', { name: 'Search', exact: true }).click()
  await expect(
    editor.getByRole('heading', { name: 'No candidates in this view', exact: true }),
  ).toBeVisible()
  await editor.getByRole('button', { name: 'Close', exact: true }).click()
  await page
    .getByRole('alertdialog')
    .getByRole('button', { name: 'Discard changes', exact: true })
    .click()
})

test('failed candidate loading does not discard a review when the source record also changed', async ({
  page,
  server,
}) => {
  const editor = await reviewFixture(page, server)
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(`UPDATE aiosources.torrents SET fields=fields || '{"size":1024}'::jsonb`)
  } finally {
    await db.end()
  }
  await editor.getByRole('button', { name: 'Confirm identification', exact: true }).click()
  await expect(
    editor.getByRole('button', { name: 'Review latest data', exact: true }),
  ).toBeVisible()
  let fail = true
  await page.route(/\/api\/aiosources\/candidates\?/, (route) =>
    fail
      ? route.fulfill({ status: 503, json: { error: 'Candidates are temporarily unavailable.' } })
      : route.continue(),
  )
  await editor.getByRole('button', { name: 'Review latest data', exact: true }).click()
  const confirmation = page.getByRole('alertdialog')
  await confirmation.getByRole('button', { name: 'Load current information', exact: true }).click()
  await expect(page.locator('[data-request-notice]')).toContainText('temporarily unavailable')
  await expect(confirmation.getByRole('alert')).toHaveCount(0)
  await expect(confirmation).toBeVisible()
  await expect(
    page.getByRole('radio', { name: 'Choose Review Example', includeHidden: true }),
  ).toBeChecked()
  fail = false
  await confirmation.getByRole('button', { name: 'Load current information', exact: true }).click()
  await expect(confirmation).toHaveCount(0)
  await expect(
    editor.getByRole('button', { name: 'Confirm identification', exact: true }),
  ).toBeDisabled()
})

test('manual review selects a local work, protects drafts, publishes it and supports undo', async ({
  page,
  server,
}) => {
  const session = await (await page.request.get('/api/session')).json()
  const headers = { 'X-CSRF-Token': session.csrf_token, Origin: server.origin }
  const status = await (await page.request.get('/api/aiosources')).json()
  expect(
    (
      await page.request.put('/api/aiosources/config', {
        headers,
        data: {
          ...status.config,
          auto_sync: false,
          auto_match: false,
          trackers: { example: { private: false, announce_secret: '' } },
        },
      })
    ).status(),
  ).toBe(204)
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(`INSERT INTO aiosources.aio_works(media_type,tmdb_id,imdb_id,years) VALUES('movie','101','tt1234567',ARRAY[2021]),('movie','102','tt2345678',ARRAY[2024]);
  INSERT INTO aiosources.aio_titles(work_id,title,normalized) SELECT id,CASE tmdb_id WHEN '101' THEN 'Example Film' ELSE 'Example Film Returns' END,CASE tmdb_id WHEN '101' THEN 'example film' ELSE 'example film returns' END FROM aiosources.aio_works;
  INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('example','review-item','{"title":"Example.Film.2021.1080p","info_hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","download_url":"https://source.example/synthetic-private-value"}');
  DELETE FROM aiosources.aio_match_queue;
  INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,status,reason) SELECT provider_id,source_id,md5(fields::text),'ambiguous','multiple plausible works' FROM aiosources.torrents;`)
  } finally {
    await db.end()
  }
  await page.goto('/metadata/identification/results')
  await page.getByRole('button', { name: 'Review Example.Film.2021.1080p', exact: true }).click()
  let dialog = page.getByRole('dialog')
  await expect(dialog.getByLabel('Year', { exact: true })).toHaveValue('2021')
  await expect(dialog.locator('[data-result-count]')).toHaveText('1 candidate')
  await expect(dialog.getByRole('radio', { name: 'Choose Example Film' })).toBeVisible()
  await dialog.getByRole('radio', { name: 'Choose Example Film' }).check()
  await page.setViewportSize({ width: 390, height: 844 })
  await expect
    .poll(() =>
      dialog.evaluate((element) => {
        const r = element.getBoundingClientRect()
        return r.x >= 0 && r.y >= 0 && r.right <= innerWidth && r.bottom <= innerHeight
      }),
    )
    .toBe(true)
  await expect
    .poll(() =>
      dialog
        .getByLabel('Title, author or identifier', { exact: true })
        .evaluate((element) => element.getBoundingClientRect().width),
    )
    .toBeGreaterThan(300)
  await dialog.getByRole('button', { name: 'Close', exact: true }).click()
  await expect(page.getByRole('alertdialog')).toContainText('identification review')
  await page.getByRole('button', { name: 'Keep editing', exact: true }).click()
  const saving = page.waitForResponse(
    (r) =>
      r.request().method() === 'PUT' &&
      new URL(r.url()).pathname.startsWith('/api/aiosources/matches/'),
  )
  await dialog.getByRole('button', { name: 'Confirm identification', exact: true }).click()
  expect((await saving).status()).toBe(204)
  await expect(dialog).toBeHidden()
  await openDisclosure(page, 'Filters')
  await selectMultiple(page, 'Identification result', ['matched'])
  await page
    .getByRole('form', { name: 'Identification filters', exact: true })
    .getByRole('button', { name: 'Search', exact: true })
    .click()
  await expect(page.locator('#matching-results')).toContainText('tt1234567')
  const { manifestPath } = await createStremioAccess(page)
  const streams = await page.request.get(
    manifestPath.replace('/manifest.json', '/stream/movie/tt1234567.json'),
  )
  expect(streams.status()).toBe(200)
  expect((await streams.json()).streams).toHaveLength(1)
  await page.getByRole('button', { name: 'Review Example.Film.2021.1080p', exact: true }).click()
  dialog = page.getByRole('dialog')
  await dialog.getByRole('button', { name: 'Use automatic matching', exact: true }).click()
  const undoing = page.waitForResponse(
    (r) =>
      r.request().method() === 'PUT' &&
      new URL(r.url()).pathname.startsWith('/api/aiosources/matches/'),
  )
  await page
    .getByRole('alertdialog')
    .getByRole('button', { name: 'Use automatic matching', exact: true })
    .click()
  const undoResponse = await undoing
  expect(undoResponse.status()).toBe(204)
  expect(undoResponse.request().postDataJSON().automatic).toBe(true)
  await expect(dialog).toBeHidden()
  const diagnostics = await (await page.request.get('/api/aiosources/matches')).json()
  expect(diagnostics.items[0].status).toBe('pending')
  expect(JSON.stringify(diagnostics)).not.toContain('synthetic-private-value')
})

test('matching counters open real filtered diagnostics, explain decisions and use the browser timezone', async ({
  page,
  server,
}) => {
  const session = await (await page.request.get('/api/session')).json()
  const current = await (await page.request.get('/api/aiosources')).json()
  expect(
    (
      await page.request.put('/api/aiosources/config', {
        headers: { 'X-CSRF-Token': session.csrf_token, Origin: server.origin },
        data: { ...current.config, auto_match: false },
      })
    ).status(),
  ).toBe(204)
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(`INSERT INTO aiosources.aio_works(media_type,tmdb_id,imdb_id,display_title,years) VALUES('movie','1','tt1234567','Example Film',ARRAY[2021]);
UPDATE aiosources.tmdb_state SET last_sync='2026-01-02T03:04:00Z';
INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES
('diagnostic-source','matched','{"title":"Identified release","download_url":"https://source.example/private-path"}'),
('diagnostic-source','ambiguous','{"title":"Ambiguous release"}'),
('diagnostic-source','unmatched','{"title":"Wrong year release"}'),
('diagnostic-source','pending','{"title":"Pending release"}');
INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
SELECT provider_id,source_id,md5(fields::text),CASE WHEN source_id='matched' THEN (SELECT id FROM aiosources.aio_works) ELSE NULL END,1,
CASE WHEN source_id='matched' THEN 'matched' WHEN source_id='ambiguous' THEN 'ambiguous' ELSE 'unmatched' END,
CASE WHEN source_id='ambiguous' THEN 'multiple plausible works' WHEN source_id='unmatched' THEN 'year conflict' ELSE 'exact alias with compatible evidence' END FROM aiosources.torrents WHERE source_id<>'pending';
DELETE FROM aiosources.aio_match_queue WHERE source_id<>'pending';`)
    await db.query(
      "UPDATE aiosources.aio_matches SET updated_at='2026-01-02T03:04:00Z' WHERE provider_id='diagnostic-source'",
    )
  } finally {
    await db.end()
  }
  await page.goto('/providers/settings')
  await page
    .getByRole('navigation', { name: 'Main navigation' })
    .getByRole('link', { name: 'Identification', exact: true })
    .click()
  const formatted = await page.evaluate(() =>
    new Intl.DateTimeFormat(undefined, {
      dateStyle: 'medium',
      timeStyle: 'short',
    }).format(new Date('2026-01-02T03:04:00Z')),
  )
  const results = page.locator('#matching-results')
  await expect(
    page.getByRole('region', { name: 'Identification statistics', exact: true }),
  ).toBeVisible()
  await page.getByRole('link', { name: 'View needs review', exact: true }).click()
  await expect(results.getByRole('link', { name: 'Ambiguous release', exact: true })).toBeVisible()
  await expect(results).toContainText(formatted)
  await expect(results).toContainText('Several films or series are plausible')
  await openDisclosure(page, 'Filters')
  await selectMultiple(results, 'Identification result', ['unmatched'])
  await results.getByRole('button', { name: 'Search', exact: true }).click()
  await expect(results.getByRole('link', { name: 'Wrong year release', exact: true })).toBeVisible()
  await expect(results).toContainText('The release year disagrees')
  await openDisclosure(page, 'Filters')
  await selectMultiple(results, 'Identification result', ['pending'])
  await results.getByRole('button', { name: 'Search', exact: true }).click()
  await expect(results.getByRole('link', { name: 'Pending release', exact: true })).toBeVisible()
  await expect(results).not.toContainText('tt1234567')
  await openDisclosure(page, 'Filters')
  await selectMultiple(results, 'Identification result', ['matched'])
  await results.getByRole('button', { name: 'Search', exact: true }).click()
  await expect(results).toContainText('tt1234567')
  await expect(results).toContainText('Identified as Example Film · Movie · 2021')
  await results.getByRole('link', { name: 'Identified release', exact: true }).click()
  await expect(page.getByRole('dialog')).toBeVisible()
  const diagnostic = await (await page.request.get('/api/aiosources/matches?status=matched')).text()
  expect(diagnostic).not.toContain('private-path')
  await page.getByRole('dialog').getByRole('button', { name: 'Close', exact: true }).click()
  await page.goto('/metadata?match_status=matched')
  await page.setViewportSize({ width: 390, height: 844 })
  const cards = page.getByRole('list', { name: 'Identification results', exact: true })
  await expect(cards.getByRole('link', { name: 'Identified release', exact: true })).toBeVisible()
  await expect(cards).toContainText('Title and supporting information agree.')
  await expect(cards).toContainText('tt1234567')
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
})
