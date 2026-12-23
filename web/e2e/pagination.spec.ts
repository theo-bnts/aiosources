import { test, expect } from './fixtures'
import pg from 'pg'
import { headers } from './source-fixture'

test('every list uses 50 rows while retaining its filters and legacy bookmarks', async ({
  page,
}) => {
  for (const [route, filter, api] of [
    ['/runs', 'status=failed', '/api/runs'],
    ['/metadata/history', 'status=succeeded', '/api/operations'],
    ['/debrid/history', 'service=torbox', '/api/operations'],
    ['/logs', 'service=tmdb', '/api/logs'],
    ['/addon/history', 'status=empty', '/api/stremio/requests'],
    ['/torrents', 'q=missing', '/api/torrents'],
  ]) {
    const request = page.waitForRequest(
      (request) => request.method() === 'GET' && new URL(request.url()).pathname === api,
    )
    await page.goto(`${route}?${filter}&limit=25&offset=100`)
    expect(new URL((await request).url()).searchParams.get('limit')).toBe('50')
    await expect(page.getByLabel('Rows per page', { exact: true })).toHaveCount(0)
    const [key, value] = filter.split('=')
    expect(new URL(page.url()).searchParams.get(key)).toBe(value)
  }
})

test.describe('nested history pagination', () => {
  test.use({ collectionSource: true })
  test('run tabs and occurrence histories keep independent page sizes and preserve the parent view', async ({
    page,
    server,
  }) => {
    const authorization = await headers(page, server.origin)
    const saved = await page.request.put('/api/providers/paged-source', {
      headers: authorization,
      data: {
        revision: '',
        json: JSON.stringify({
          version: 1,
          id: 'paged-source',
          name: 'Paged source',
          enabled: true,
          adapter: 'http_json',
          url: server.sourceURL,
          pagination: { type: 'none' },
          http: { items_path: '/items' },
          mapping: {
            id: '/id',
            fields: { title: '/title', info_hash: '/info_hash', size: '/size' },
          },
        }),
      },
    })
    expect(saved.status()).toBe(200)
    const started = await page.request.post('/api/runs', {
      headers: authorization,
      data: { provider_id: 'paged-source', mode: 'incremental', max_pages: 1 },
    })
    expect(started.status()).toBe(202)
    const run = await started.json()
    await expect
      .poll(async () => (await (await page.request.get(`/api/runs/${run.id}`)).json()).status)
      .toBe('succeeded')
    await page.goto(
      `/runs/${run.id}?tab=raw&raw_q=Synthetic&raw_limit=25&raw_offset=100&changes_limit=25&changes_offset=100`,
    )
    await expect(page.getByLabel('Rows per page', { exact: true })).toHaveCount(0)
    await page.getByRole('button', { name: 'Return to first page', exact: true }).click()
    expect(new URL(page.url()).searchParams.get('raw_q')).toBe('Synthetic')
    expect(new URL(page.url()).searchParams.get('changes_offset')).toBe('100')
    await page.getByRole('tab', { name: 'Published changes', exact: true }).click()
    await page.getByRole('button', { name: 'Return to first page', exact: true }).click()
    expect(new URL(page.url()).searchParams.has('changes_offset')).toBe(false)
    const torrent = (await (await page.request.get('/api/torrents')).json()).items[0]
    await page.goto(
      `/torrents?limit=25&offset=100&occurrence=${torrent.occurrence_id}&occurrence_tab=history&history_limit=25&history_offset=100&related_limit=100`,
    )
    const dialog = page.getByRole('dialog')
    await expect(dialog.getByLabel('Rows per page', { exact: true })).toHaveCount(0)
    await dialog.getByRole('button', { name: 'Return to first page', exact: true }).click()
    expect(new URL(page.url()).searchParams.has('history_offset')).toBe(false)
    expect(new URL(page.url()).searchParams.get('offset')).toBe('100')
    await dialog.getByRole('tab', { name: 'Related occurrences', exact: true }).click()
    await expect(dialog.getByLabel('Rows per page', { exact: true })).toHaveCount(0)
    await page.keyboard.press('Escape')
    await expect(dialog).toBeHidden()
    expect(new URL(page.url()).searchParams.has('history_limit')).toBe(false)
    expect(new URL(page.url()).searchParams.has('related_limit')).toBe(false)
    expect(server.sourceRequests()).toBe(1)
  })
})

test('empty histories and searches return to the first page without losing filters', async ({
  page,
  server,
}) => {
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(`INSERT INTO aiosources.operation_runs(id,kind,service,trigger,lock_key,status,finished_at)
      VALUES('retained-metadata','metadata','tmdb','manual',0,'succeeded',now())`)
  } finally {
    await db.end()
  }
  const views = [
    ['/runs', 'status=failed'],
    ['/metadata/history', 'status=succeeded'],
    ['/debrid/history', 'service=torbox'],
    ['/logs', 'service=tmdb'],
    ['/addon/history', 'status=empty'],
    ['/torrents', 'q=nonexistent'],
  ]
  for (const [route, filter] of views) {
    await page.goto(`${route}?${filter}&offset=1000000`)
    await page.getByRole('button', { name: 'Return to first page', exact: true }).click()
    await expect.poll(() => new URL(page.url()).searchParams.has('offset')).toBe(false)
    const [key, value] = filter.split('=')
    expect(new URL(page.url()).searchParams.get(key)).toBe(value)
    if (route === '/metadata/history')
      await expect(
        page.getByRole('link', { name: 'Information update', exact: true }),
      ).toBeVisible()
    await page
      .locator('main')
      .getByRole('button', { name: 'Clear filters', exact: true })
      .first()
      .click()
    await expect.poll(() => new URL(page.url()).searchParams.has(key)).toBe(false)
  }
  await page.goto('/metadata/history?offset=1000000')
  await expect(page.getByText('No results on this page · 1 total', { exact: true })).toBeVisible()
  await page.goto('/logs')
  const query = page.getByLabel('Search text', { exact: true })
  await query.fill('unapplied search')
  await page.getByRole('button', { name: 'Clear filters', exact: true }).click()
  await expect(query).toHaveValue('')
  await page.goto('/torrents')
  const title = page.getByLabel('Search text', { exact: true })
  await title.fill('unapplied title')
  await page.getByRole('button', { name: 'Clear filters', exact: true }).click()
  await expect(title).toHaveValue('')
})

test('empty identification and operation event pages recover without discarding filters or page sizes', async ({
  page,
  server,
}) => {
  await page.goto(
    '/metadata?match_status=unmatched&match_provider=example&match_q=missing&match_limit=25&match_offset=100#matching-results',
  )
  const results = page.locator('#matching-results')
  await results.getByRole('button', { name: 'Return to first page', exact: true }).click()
  await expect.poll(() => new URL(page.url()).searchParams.has('match_offset')).toBe(false)
  expect(new URL(page.url()).searchParams.has('match_limit')).toBe(false)
  await expect(results.getByLabel('Identification result', { exact: true })).toHaveText(
    'Not identified',
  )
  await expect(results.getByLabel('Title, source ID or info hash', { exact: true })).toHaveValue(
    'missing',
  )
  await results.getByRole('button', { name: 'Clear filters', exact: true }).click()
  await expect(results.getByLabel('Identification result', { exact: true })).toHaveText(
    'All results',
  )
  await expect(results.getByLabel('Source', { exact: true })).toHaveText('All sources')
  await expect(results.getByLabel('Title, source ID or info hash', { exact: true })).toHaveValue('')
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(`INSERT INTO aiosources.operation_runs(id,kind,service,trigger,lock_key,status,phase,finished_at)
      VALUES('retained-update','metadata','tmdb','manual',0,'succeeded','details',now())`)
    await db.query(`INSERT INTO aiosources.operation_events(run_id,phase,processed,errors)
      VALUES('retained-update','details',5,0)`)
  } finally {
    await db.end()
  }
  await page.goto('/metadata/history/retained-update?limit=25&offset=100')
  const events = page.getByRole('region', { name: 'Operation events', exact: true })
  await events.getByRole('button', { name: 'Return to first page', exact: true }).click()
  await expect.poll(() => new URL(page.url()).searchParams.has('offset')).toBe(false)
  await expect(events.getByRole('cell', { name: '5', exact: true })).toBeVisible()
  await page.getByRole('link', { name: 'History', exact: true }).last().click()
  await expect(page).toHaveURL(server.origin + '/metadata/catalogs/videos/history')
})
