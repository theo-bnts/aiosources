import pg from 'pg'
import type { Locator, Page } from '@playwright/test'
import { test, expect, mutationHeaders } from './fixtures'

// The seeded run must not count as one started by an editor.
test.use({ collectionSource: true })

const longName = 'Example source with a very long name '.repeat(4).trim()

async function expectInside(page: Page, locator: Locator) {
  await expect(locator).toBeVisible()
  const box = (await locator.boundingBox())!
  expect(box.x).toBeGreaterThanOrEqual(0)
  expect(box.x + box.width).toBeLessThanOrEqual(page.viewportSize()!.width)
}

test('statuses and actions stay on screen on phones and beside long names', async ({
  page,
  server,
}) => {
  const headers = await mutationHeaders(page)
  const secret = `example_${'long_reference_'.repeat(7)}key`
  expect(
    (
      await page.request.put(`/api/secrets/${secret}`, {
        headers,
        data: { value: 'synthetic-value', revision: 0 },
      })
    ).ok(),
  ).toBe(true)
  const definition = {
    version: 1,
    id: 'long-name',
    name: longName,
    enabled: false,
    adapter: 'http_json',
    url: server.sourceURL,
  }
  expect(
    (
      await page.request.put('/api/providers/long-name', {
        headers,
        data: { revision: '', json: JSON.stringify(definition) },
      })
    ).status(),
  ).toBe(200)
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(
      `INSERT INTO aiosources.runs(id,provider_id,provider_name,mode,status,revision,config,finished_at)
        VALUES('long-name-run','long-name',$1,'preview','succeeded','','{}',now())`,
      [longName],
    )
    await db.query(`
      INSERT INTO aiosources.operation_runs(id,kind,service,trigger,lock_key,status,resource,finished_at)
        VALUES('long-name-operation','cache','torbox','playback',0,'succeeded','${longName}',now());
      INSERT INTO aiosources.stremio_requests(created_at,media_type,resource,duration_ms,outcome,matched,eligible,invalid_hash,wrong_episode,private_unavailable,file_unavailable,returned,truncated,results)
        VALUES(now(),'movie','imdb:tt1000001',1,'empty',0,0,0,0,0,0,0,false,'[]');
      INSERT INTO aiosources.torrents(provider_id,source_id,fields)
        VALUES('long-name','one','{"title":"Example release"}')`)
  } finally {
    await db.end()
  }

  const main = page.getByRole('main')
  for (const width of [1440, 390, 320]) {
    await page.setViewportSize({ width, height: 900 })
    for (const [path, target] of [
      ['/runs', main.getByText('Completed', { exact: true })],
      ['/debrid/history', main.getByText('Completed', { exact: true })],
      ['/addon/history', main.locator('[data-slot="badge"]', { hasText: 'No results' })],
      ['/administration/security/active-sessions', main.getByRole('button', { name: 'Sign out' })],
      ['/secrets', main.getByRole('button', { name: 'Replace' })],
      ['/secrets', main.getByRole('button', { name: `Delete secret ${secret}` })],
    ] as const) {
      await page.goto(path)
      await expectInside(page, target)
    }
    for (const path of ['/sources/indexers/torrents/statistics', '/sources/files/statistics']) {
      await page.goto(path)
      await expect(main.locator('[data-slot="segment-label"]').first()).toBeAttached()
      if (width < 768)
        await expect(
          main.locator('[data-slot="chart-legend-item"]', { hasText: longName }).first(),
        ).toBeVisible()
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
        true,
      )
    }
  }
})
