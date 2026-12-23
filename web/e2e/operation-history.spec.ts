import { openDisclosure } from './disclosures'
import pg from 'pg'
import { test, expect, selectMultiple } from './fixtures'

test('metadata and debrid histories have consistent filters, pagination and retained details', async ({
  page,
  server,
}) => {
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(`INSERT INTO aiosources.operation_runs(id,kind,service,trigger,lock_key,status,phase,processed,errors,results,finished_at,error)
      VALUES('metadata-failed','metadata','tmdb','automatic',0,'failed','details',242000,1,'{}',now(),'Information update failed. Committed progress is preserved.'),
      ('cache-success','cache','torbox','playback',0,'succeeded','availability',2,0,'{"cached":1,"uncached":1}',now(),''),
      ('cache-failed','cache','alldebrid','playback',0,'failed','availability',0,1,'{}',now(),'Cache verification failed. Saved availability is preserved.'),
      ('cleanup-success','cleanup','alldebrid','automatic',0,'succeeded','cleanup',1,0,'{"cleaned":1}',now(),'')`)
    await db.query(`INSERT INTO aiosources.operation_runs(id,kind,service,trigger,lock_key,status,phase,processed,results,finished_at)
      SELECT 'matching-'||n,'matching','local','automatic',0,'succeeded','identification',7,'{"matched":5,"unmatched":2}',now() FROM generate_series(1,55) n`)
    await db.query(
      `INSERT INTO aiosources.operation_events(run_id,phase,processed,errors) SELECT id,status,processed,errors FROM aiosources.operation_runs`,
    )
  } finally {
    await db.end()
  }
  await page.goto('/metadata/identification/history')
  await expect(page.getByRole('link', { name: 'Torrent identification', exact: true })).toHaveCount(
    50,
  )
  await page.getByRole('button', { name: 'Next', exact: true }).click()
  await expect(page).toHaveURL(/offset=50/)
  await expect(page.getByRole('link', { name: 'Torrent identification', exact: true })).toHaveCount(
    5,
  )
  await page.goto('/metadata/videos/history')
  const navigation = page.getByRole('navigation', { name: 'Main navigation', exact: true })
  await expect(navigation.locator('a[aria-current="page"]')).toHaveText('Videos')
  await expect(page.getByRole('link', { name: 'Cache verification', exact: true })).toHaveCount(0)
  await expect(page.getByLabel('Operation', { exact: true })).toHaveCount(0)
  await expect(page.getByRole('link', { name: 'Information update', exact: true })).toHaveCount(1)
  await selectMultiple(page, 'Status', ['succeeded'])
  await expect(page.getByText('No runs in this view', { exact: true })).toBeVisible()
  await selectMultiple(page, 'Status', ['failed'])
  const metadataView = page.url()
  await page.getByRole('link', { name: 'Information update', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Information update', exact: true })).toBeVisible()
  await expect(page.getByRole('alert')).toHaveText(
    'Information update failed. Committed progress is preserved.',
  )
  await expect(page.getByRole('region', { name: 'Operation events', exact: true })).toContainText(
    'Failed',
  )
  const labelGrowth = await page.locator('.statistic-card dt').evaluateAll((labels) =>
    labels.flatMap((label) => {
      const trigger = label.querySelector<HTMLElement>('[data-slot="info-trigger"]')
      if (!trigger) return []
      const before = label.getBoundingClientRect().height
      trigger.style.display = 'none'
      const after = label.getBoundingClientRect().height
      trigger.style.removeProperty('display')
      return [before - after]
    }),
  )
  expect(labelGrowth.length).toBeGreaterThan(0)
  expect(labelGrowth.every((growth) => growth === 0)).toBe(true)
  await page.reload()
  await expect(page.getByText('metadata-failed', { exact: true })).toBeVisible()
  await page.getByRole('link', { name: 'Video history', exact: true }).click()
  await expect(page).toHaveURL(metadataView)
  await page.goto('/debrid')
  await page.getByRole('tab', { name: 'History', exact: true }).click()
  await expect(navigation.locator('a[aria-current="page"]')).toHaveText('Debrid')
  await expect(page.getByRole('link', { name: 'Cache verification', exact: true })).toHaveCount(2)
  await expect(
    page.getByRole('link', { name: 'Temporary magnet cleanup', exact: true }),
  ).toHaveCount(1)
  await expect(page.getByRole('link', { name: 'Information update', exact: true })).toHaveCount(0)
  await selectMultiple(page, 'Service', ['torbox'])
  const debridView = page.url()
  await expect(page.getByRole('link', { name: 'Cache verification', exact: true })).toHaveCount(1)
  await expect(
    page.getByRole('link', { name: 'Temporary magnet cleanup', exact: true }),
  ).toHaveCount(0)
  await page.getByRole('link', { name: 'Cache verification', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Cache verification', exact: true })).toBeVisible()
  await expect(page.locator('dl')).toContainText('Cached')
  await expect(page.locator('dl')).toContainText('Not cached')
  await expect(page.getByRole('alert')).toHaveCount(0)
  await page.getByRole('link', { name: 'Debrid history', exact: true }).click()
  await expect(page).toHaveURL(debridView)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(
    true,
  )
})

test('a real manual identification appears in metadata history without mixing source imports', async ({
  page,
  server,
}) => {
  const session = await (await page.request.get('/api/session')).json()
  const current = await (await page.request.get('/api/aiosources')).json()
  const saved = await page.request.put('/api/aiosources/config', {
    headers: { 'X-CSRF-Token': session.csrf_token, Origin: server.origin },
    data: { ...current.config, auto_match: false, auto_sync: false },
  })
  expect(saved.status()).toBe(204)
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(
      `INSERT INTO aiosources.aio_works(media_type,tmdb_id,imdb_id,years) VALUES('movie','101','tt1234567','{2021}')`,
    )
    await db.query(
      `INSERT INTO aiosources.aio_titles(work_id,title,normalized) SELECT id,'Synthetic Movie','synthetic movie' FROM aiosources.aio_works WHERE tmdb_id='101'`,
    )
    await db.query(
      `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('fixture','one','{"title":"Synthetic Movie 2021","imdb_id":"tt1234567","info_hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}')`,
    )
  } finally {
    await db.end()
  }
  await page.goto('/metadata/identification/settings')
  await openDisclosure(page, 'Manual actions')
  await page.getByRole('button', { name: 'Identify torrents', exact: true }).click()
  await expect
    .poll(async () => {
      const response = await page.request.get('/api/operations?kind=matching&status=succeeded')
      expect(response.status()).toBe(200)
      return (await response.json()).total
    })
    .toBe(1)
  await page.getByRole('tab', { name: 'History', exact: true }).click()
  await page.getByRole('link', { name: 'Torrent identification', exact: true }).click()
  await expect(page.locator('dl')).toContainText('Identified')
  await expect(page.getByText('Local identification · Manual', { exact: true })).toBeVisible()
  expect((await (await page.request.get('/api/runs')).json()).items).toEqual([])
})

test('the last events of an operation appear when it ends on screen', async ({ page }) => {
  let status = 'running'
  const run = () => ({
    id: 'synthetic-operation',
    kind: 'metadata',
    service: 'tmdb',
    trigger: 'manual',
    resource: '',
    status,
    phase: 'changes',
    processed: 1,
    errors: status === 'failed' ? 1 : 0,
    results: {},
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:10Z',
    finished_at: status === 'failed' ? '2026-01-01T00:00:10Z' : null,
  })
  const event = (id: number, phase: string) => ({
    id,
    run_id: 'synthetic-operation',
    phase,
    processed: 1,
    errors: 0,
    created_at: '2026-01-01T00:00:00Z',
  })
  await page.route('**/api/operations/synthetic-operation', (route) =>
    route.fulfill({ json: run() }),
  )
  await page.route('**/api/operations/synthetic-operation/events?**', (route) => {
    const items = [event(1, 'Synthetic first step')]
    if (status === 'failed') items.unshift(event(2, 'Synthetic failure reason'))
    return route.fulfill({ json: { items, total: items.length, limit: 50, offset: 0 } })
  })
  await page.clock.install()
  await page.goto('/metadata/catalogs/videos/history/synthetic-operation')
  await expect(page.getByRole('cell', { name: 'Synthetic first step' })).toBeVisible()
  // The summary is read before the events: they no longer refresh once it ended.
  status = 'failed'
  await page.clock.runFor(31_000)
  await expect(page.getByText('Failed', { exact: true }).first()).toBeVisible()
  await expect(page.getByRole('cell', { name: 'Synthetic failure reason' })).toBeVisible()
})
