import pg from 'pg'
import { test, expect } from './fixtures'

test.use({ collectionSource: true })

test('returning through a processed record and its run retains the original history filters', async ({
  page,
  server,
}) => {
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  let recordID: string
  try {
    await db.query(`INSERT INTO aiosources.runs(id,provider_id,provider_name,mode,status,revision,config,finished_at)
      VALUES('nested-run','nested-source','Nested source','preview','succeeded','','{}',now())`)
    const result = await db.query(`WITH saved_page AS (
      INSERT INTO aiosources.pages(run_id,provider_id,page_index,content_type)
      VALUES('nested-run','nested-source',1,'application/json') RETURNING id
    )
    INSERT INTO aiosources.raw_records(run_id,provider_id,source_id,page_id,page_index,content_type,fields)
    SELECT 'nested-run','nested-source','record',id,1,'application/json','{"title":"Example record"}'
    FROM saved_page RETURNING id::text`)
    recordID = result.rows[0].id
  } finally {
    await db.end()
  }
  await page.goto('/sources/indexers/torrents/history?provider=nested-source&status=succeeded')
  const origin = page.url()
  await page.getByRole('link', { name: 'Open run nested-run', exact: true }).click()
  await page.getByRole('tab', { name: 'Processed records', exact: true }).click()
  await page.getByRole('link', { name: `View record ${recordID}`, exact: true }).click()
  await page.reload()
  await page.locator('main').getByRole('link', { name: 'Processed records', exact: true }).click()
  await expect(page).toHaveURL(/\/sources\/indexers\/torrents\/history\/nested-run\?tab=raw$/)
  await page
    .locator('main')
    .getByRole('link', { name: /^(Torrent history|History)$/ })
    .click()
  await expect(page).toHaveURL(origin)
})

test.describe('returning from details', () => {
  test.use({ collectionSource: true })
  test('paused runs explain manual recovery and link directly to their own source settings', async ({
    page,
    server,
  }) => {
    const session = await (await page.request.get('/api/session')).json()
    const definition = {
      version: 1,
      id: 'example',
      name: 'Example source',
      enabled: false,
      adapter: 'http_json',
      url: server.sourceURL,
    }
    expect(
      (
        await page.request.put('/api/providers/example', {
          headers: { 'X-CSRF-Token': session.csrf_token, Origin: server.origin },
          data: { revision: '', json: JSON.stringify(definition) },
        })
      ).status(),
    ).toBe(200)
    expect(
      (
        await page.request.put('/api/secrets/remote-password', {
          headers: { 'X-CSRF-Token': session.csrf_token, Origin: server.origin },
          data: { value: 'synthetic-sharing-password', revision: 0 },
        })
      ).status(),
    ).toBe(204)
    const remote = {
      version: 1,
      id: 'remote-copy',
      name: 'Remote copy',
      enabled: false,
      adapter: 'http_json',
      url: 'https://remote.example/api/catalogs/shared',
      auth: { type: 'bearer', secret_ref: 'remote-password' },
      http: { catalog: true, method: 'GET', items_path: '/items' },
      pagination: {
        type: 'cursor',
        in: 'query',
        cursor_param: 'cursor',
        size_param: 'limit',
        next_path: '/next_cursor',
        start: 0,
      },
      mapping: { id: '/id', fields: {} },
      catalog_sync: { enabled: false, interval_minutes: 60 },
    }
    expect(
      (
        await page.request.put('/api/providers/remote-copy', {
          headers: { 'X-CSRF-Token': session.csrf_token, Origin: server.origin },
          data: { revision: '', json: JSON.stringify(remote) },
        })
      ).status(),
    ).toBe(200)
    const db = new pg.Client({ connectionString: server.databaseURL })
    await db.connect()
    try {
      await db.query(
        `INSERT INTO aiosources.runs(id,provider_id,provider_name,mode,status,trigger,revision,config,pause_reason,finished_at)
        VALUES('quota-hold','example','Example source','full','paused','scheduled','',$1,'quota',now()),
              ('progress-hold','example','Example source','full','paused','scheduled','',$1,'no_progress',now()),
              ('budget-hold','example','Example source','full','paused','scheduled','',$1,'budget',now()),
              ('interrupted-hold','example','Example source','full','paused','manual','',$1,'interrupted',now())`,
        [JSON.stringify({ ...definition, enabled: true })],
      )
      await db.query(
        `INSERT INTO aiosources.runs(id,provider_id,provider_name,mode,status,trigger,revision,config,pause_reason,finished_at)
        VALUES('remote-hold','remote-copy','Remote copy','incremental','paused','scheduled','',$1,'budget',now())`,
        [JSON.stringify(remote)],
      )
    } finally {
      await db.end()
    }
    for (const run of ['quota-hold', 'progress-hold']) {
      await page.goto(`/runs/${run}`)
      await expect(
        page.getByRole('status').filter({ hasText: 'not continue automatically' }),
      ).toBeVisible()
      await expect(page.getByRole('button', { name: 'Keep paused', exact: true })).toHaveCount(0)
      await expect(page.getByRole('button', { name: 'Resume', exact: true })).toBeEnabled()
      await expect(
        page.getByRole('link', { name: 'View source settings', exact: true }),
      ).toHaveCount(0)
    }
    await page.goto('/runs/interrupted-hold')
    await expect(page.getByRole('button', { name: 'Keep paused', exact: true })).toBeVisible()
    await page.getByRole('button', { name: 'Keep paused', exact: true }).click()
    await expect(page.getByRole('status').filter({ hasText: 'Manual hold:' })).toBeVisible()
    await page.reload()
    await expect(page.getByRole('status').filter({ hasText: 'Manual hold:' })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Keep paused', exact: true })).toHaveCount(0)
    await page.goto('/runs/budget-hold')
    await page.getByRole('link', { name: 'View source settings', exact: true }).click()
    await expect(page).toHaveURL(/\/sources\/indexers\/torrents\/settings\/example#schedules$/)
    await expect(page.getByRole('tab', { name: 'Schedules', exact: true })).toHaveAttribute(
      'aria-selected',
      'true',
    )
    // A remote catalog has its own editor, opened on its synchronization.
    await page.goto('/sources/remote-catalogs/history/remote-hold')
    await page.getByRole('link', { name: 'View source settings', exact: true }).click()
    const editor = page.getByRole('dialog')
    await expect(editor.getByLabel('Display name', { exact: true })).toHaveValue('Remote copy')
    await expect(
      editor.getByLabel('Synchronization interval (minutes)', { exact: true }),
    ).toBeVisible()
    expect(server.sourceRequests()).toBe(0)
  })
  test('source edits and run tabs return to the originating filters and page, including after reload', async ({
    page,
    server,
  }) => {
    const session = await (await page.request.get('/api/session')).json()
    const definition = {
      version: 1,
      id: 'example',
      name: 'Example source',
      enabled: false,
      adapter: 'http_json',
      url: server.sourceURL,
    }
    const saved = await page.request.put('/api/providers/example', {
      headers: { 'X-CSRF-Token': session.csrf_token, Origin: server.origin },
      data: { revision: '', json: JSON.stringify(definition) },
    })
    expect(saved.status()).toBe(200)
    await page.goto('/sources/indexers/torrents/settings?q=Example&state=disabled')
    const sourcesView = page.url()
    await page.getByRole('link', { name: 'Example source', exact: true }).click()
    await page.reload()
    await page.getByRole('link', { name: 'All sources', exact: true }).click()
    await expect(page).toHaveURL(sourcesView)
    await page.getByRole('link', { name: 'Add source', exact: true }).click()
    await page.getByRole('button', { name: 'Use JSON', exact: true }).click()
    await page.locator('input[type="file"]').setInputFiles({
      name: 'source.json',
      mimeType: 'application/json',
      buffer: Buffer.from(JSON.stringify({ ...definition, id: 'added', name: 'Example added' })),
    })
    await page.getByRole('button', { name: 'Replace editor content', exact: true }).click()
    await page.getByRole('button', { name: 'Save', exact: true }).click()
    await expect(page).toHaveURL(/\/sources\/indexers\/torrents\/settings\/added$/)
    await page.getByRole('link', { name: 'All sources', exact: true }).click()
    await expect(page).toHaveURL(sourcesView)
    const db = new pg.Client({ connectionString: server.databaseURL })
    await db.connect()
    try {
      await db.query(
        `INSERT INTO aiosources.runs(id,provider_id,provider_name,mode,status,revision,config,finished_at)
        SELECT 'saved-run-'||n,'example','Example source','preview','succeeded','',$1::jsonb,now()
        FROM generate_series(1,51) n`,
        [JSON.stringify(definition)],
      )
      await db.query(`INSERT INTO aiosources.events(run_id,kind,message)
        SELECT 'saved-run-1','page_saved','Synthetic event '||n FROM generate_series(1,55) n`)
    } finally {
      await db.end()
    }
    await page.goto(
      '/sources/indexers/torrents/history?provider=example&status=succeeded&limit=50&offset=50',
    )
    const importsView = page.url()
    await page.getByRole('link', { name: /^Open run saved-run-/ }).click()
    await page.getByRole('tab', { name: 'Published changes', exact: true }).click()
    await page.getByRole('tab', { name: 'Processed records', exact: true }).click()
    await page.reload()
    await page.getByRole('link', { name: 'Torrent history', exact: true }).click()
    await expect(page).toHaveURL(importsView)
    await page.goto('/runs')
    await page
      .getByRole('link', { name: /^Open run saved-run-/ })
      .first()
      .click()
    await page.getByRole('link', { name: 'Torrent history', exact: true }).last().click()
    await expect(page).toHaveURL(server.origin + '/sources/indexers/torrents/history')
    await page.goto('/runs/saved-run-1')
    await expect(page.getByRole('region', { name: 'Run events', exact: true })).toBeVisible()
    for (const width of [1920, 390]) {
      await page.setViewportSize({ width, height: 1100 })
      const workspace = page.locator('#main-content .page').first()
      const expected = await workspace.evaluate((element) => {
        const styles = getComputedStyle(element)
        return {
          left: element.getBoundingClientRect().left + parseFloat(styles.paddingLeft),
          width:
            element.clientWidth - parseFloat(styles.paddingLeft) - parseFloat(styles.paddingRight),
        }
      })
      const body = await page.locator('#main-content .page').last().boundingBox()
      expect(body!.x).toBeCloseTo(expected.left, 0)
      expect(body!.width).toBeCloseTo(expected.width, 0)
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
        true,
      )
    }
    await page.setViewportSize({ width: 1440, height: 1100 })
    await expect(page.getByRole('tab', { name: 'Resume point', exact: true })).toHaveCount(0)
    const events = page.getByRole('region', { name: 'Run events', exact: true })
    await expect(events.getByRole('button', { name: 'Next', exact: true })).toHaveCount(1)
    await expect(events.getByRole('button', { name: 'Previous', exact: true })).toHaveCount(1)
    await expect(events.getByRole('button', { name: 'First', exact: true })).toBeDisabled()
    await expect(events.getByRole('button', { name: 'Last', exact: true })).toBeEnabled()
    await expect(events.getByRole('row').nth(1)).toContainText('Synthetic event 55')
    const next = events.getByRole('button', { name: 'Next', exact: true })
    expect(
      await next.evaluate((button) =>
        Boolean(
          button.compareDocumentPosition(button.closest('section')!.querySelector('table')!) &
          Node.DOCUMENT_POSITION_PRECEDING,
        ),
      ),
    ).toBe(true)
    await next.click()
    await expect(events.getByRole('row')).toHaveCount(6)
    await expect(events.getByRole('row').nth(1)).toContainText('Synthetic event 5')
    await expect(page).toHaveURL(/events_offset=50/)
    await page.reload()
    await expect(events.getByRole('row')).toHaveCount(6)
    await events.getByRole('button', { name: 'First', exact: true }).click()
    await expect(events.getByRole('row')).toHaveCount(51)
    await expect(events.getByRole('row').nth(1)).toContainText('Synthetic event 55')
    await events.getByRole('button', { name: 'Last', exact: true }).click()
    await expect(events.getByRole('row')).toHaveCount(6)
    await events.getByRole('button', { name: 'Previous', exact: true }).click()
    await expect(events.getByRole('row')).toHaveCount(51)
    expect(server.sourceRequests()).toBe(0)
  })
})
