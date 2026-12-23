import { expectBarColors } from './chart-colors'
import { openDisclosure } from './disclosures'
import pg from 'pg'
import { test, expect } from './fixtures'

test('historical source errors, events and activity logs use sentence case without rewriting data', async ({
  page,
  server,
}) => {
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(`INSERT INTO aiosources.runs(id,provider_id,provider_name,mode,status,revision,config,error,finished_at)
      VALUES('historical-error','synthetic','Synthetic source','full','failed','','{}','source response could not be processed',now());
      INSERT INTO aiosources.events(run_id,kind,message,data)
      VALUES('historical-error','source_error','source pagination did not advance','{"failure_code":"stalled"}');
      INSERT INTO aiosources.activity_logs(event_id,level,kind,message)
      VALUES('historical-error','error','system.fixture','source response could not be processed')`)
    await page.goto('/runs/historical-error')
    await expect(page.getByRole('alert')).toContainText('Source response could not be processed')
    await page.getByRole('tab', { name: 'Events', exact: true }).click()
    await expect(page.getByRole('table')).toContainText('Source pagination did not advance')
    await page.goto('/logs')
    await expect(page.getByRole('table')).toContainText('Source response could not be processed')
    const stored = await db.query("SELECT error FROM aiosources.runs WHERE id='historical-error'")
    expect(stored.rows[0].error).toBe('source response could not be processed')
  } finally {
    try {
      await db.query(
        "DELETE FROM aiosources.events WHERE run_id='historical-error'; DELETE FROM aiosources.runs WHERE id='historical-error'",
      )
    } finally {
      await db.end()
    }
  }
})

test('action confirmations use the shared opaque notification, field errors stay in the dialog, and sign out clears notifications', async ({
  page,
  server,
}) => {
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/security/secrets')
  await page.getByRole('button', { name: 'Create secret', exact: true }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByLabel('Reference name', { exact: true }).fill('synthetic-reference')
  await dialog.getByLabel('Secret value', { exact: true }).fill('synthetic-secret-never-notified')
  await dialog.getByRole('button', { name: 'Create secret', exact: true }).click()
  const notification = page.locator('[data-notification]')
  await expect(notification).toContainText('Secret “synthetic-reference” was created.')
  await expect(page.getByRole('main')).not.toContainText('was created.')
  await expect(notification).not.toContainText('synthetic-secret-never-notified')
  const background = await notification.evaluate((node) => getComputedStyle(node).backgroundColor)
  expect(background).not.toMatch(/transparent|rgba\([^)]*,\s*0\)/)
  const box = await notification.boundingBox()
  expect(box).not.toBeNull()
  expect(box!.x + box!.width).toBeLessThanOrEqual(390)
  expect(box!.y + box!.height).toBeLessThanOrEqual(844)
  await page.getByRole('button', { name: 'Create secret', exact: true }).click()
  // Opening a dialog must not hide a pending confirmation behind its overlay.
  const notificationLayer = await notification.evaluate((element) => {
    const viewport = element.closest('[data-radix-toast-viewport]') ?? element.parentElement!
    return Number(getComputedStyle(viewport).zIndex)
  })
  const dialogLayer = await dialog.evaluate((element) => Number(getComputedStyle(element).zIndex))
  expect(notificationLayer).toBeGreaterThan(dialogLayer)
  const generatedReference = await dialog.getByLabel('Reference name', { exact: true }).inputValue()
  await dialog.getByLabel('Reference name', { exact: true }).fill('synthetic-reference')
  await dialog.getByLabel('Secret value', { exact: true }).fill('different-synthetic-secret')
  await dialog.getByRole('button', { name: 'Create secret', exact: true }).click()
  await expect(dialog.getByRole('alert')).toBeVisible()
  await expect(dialog).toBeVisible()
  await dialog.getByLabel('Reference name', { exact: true }).fill(generatedReference)
  await dialog.getByLabel('Secret value', { exact: true }).fill('')
  await dialog.getByRole('button', { name: 'Close', exact: true }).click()
  await expect(dialog).toBeHidden()
  // A confirmation from the authenticated console must not survive into login.
  await page.getByRole('button', { name: 'Open navigation', exact: true }).click()
  await expect(notification).toBeVisible()
  await page.getByRole('button', { name: 'Sign out', exact: true }).click()
  await expect(page.getByRole('button', { name: 'Sign in', exact: true })).toBeVisible()
  await expect(notification).toHaveCount(0)
  // Restore the authenticated fixture for its independent no-collection check.
  // Never include the temporary password in failure output.
  try {
    await page.getByRole('tab', { name: 'Administrator', exact: true }).click()
    await page.getByLabel('Administrator password', { exact: true }).fill(server.password)
    await page.getByRole('button', { name: 'Sign in', exact: true }).click()
    await expect(page.getByRole('button', { name: 'Create secret', exact: true })).toBeVisible()
  } catch {
    throw new Error('Could not restore the isolated administrator session.')
  }
  await expect(notification).toHaveCount(0)
})

test('manual action failures use notifications without replaying a rejected operation', async ({
  page,
  server,
}) => {
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(
      "INSERT INTO aiosources.aio_works(media_type,tmdb_id,imdb_id,years) VALUES('movie','1001','tt1000001',ARRAY[2021])",
    )
  } finally {
    await db.end()
  }
  let writes = 0
  await page.route('**/api/aiosources/match', (route) => {
    writes++
    return route.fulfill({
      status: 409,
      contentType: 'application/json',
      body: JSON.stringify({ error: 'Synthetic task is already running.' }),
    })
  })
  await page.goto('/metadata/identification/settings')
  await openDisclosure(page, 'Manual actions')
  await page.getByRole('button', { name: 'Identify torrents', exact: true }).click()
  const notice = page.locator('[data-request-notice]')
  await expect(notice).toContainText('Synthetic task is already running.')
  await expect(page.getByRole('main')).not.toContainText('Synthetic task is already running.')
  expect(writes).toBe(1)
  await notice.getByRole('button', { name: 'Dismiss notification', exact: true }).click()
  await expect(notice).toHaveCount(0)
  expect(writes).toBe(1)
})

test('a service failure appears only in the notification area and disappears when its view is left', async ({
  page,
}) => {
  await page.route('**/api/debrid/statistics', (route) =>
    route.fulfill({
      status: 503,
      contentType: 'application/json',
      body: JSON.stringify({ error: 'Synthetic service unavailable.' }),
    }),
  )
  await page.goto('/debrid')
  const notice = page.locator('[data-request-notice]')
  await expect(notice).toContainText('Synthetic service unavailable.')
  await expect(page.getByRole('main')).not.toContainText('Synthetic service unavailable.')
  await expect(
    page.getByRole('alert').filter({ hasText: 'Synthetic service unavailable.' }),
  ).toHaveCount(1)
  await page.goto('/logs')
  await expect(notice).toHaveCount(0)
})

for (const width of [1440, 390]) {
  test(`storage keeps a compact summary and reveals allocation and recoverable imports at ${width}px`, async ({
    page,
    server,
  }) => {
    await page.setViewportSize({ width, height: 1000 })
    const now = new Date().toISOString()
    const part = (key: string, bytes: number, table_bytes: number, index_bytes: number) => ({
      key,
      bytes,
      table_bytes,
      index_bytes,
    })
    await page.route('**/api/system-health', (route) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          checked_at: now,
          next_check_at: now,
          status: 'healthy',
          database: {
            available: true,
            measured_at: now,
            total_bytes: 2000000000,
            relation_bytes: 1900000000,
            other_database_bytes: 100000000,
            categories: [
              {
                ...part('sources', 1500000000, 1000000000, 500000000),
                details: [
                  part('imports', 900000000, 600000000, 300000000),
                  part('published', 500000000, 350000000, 150000000),
                  part('source-history', 100000000, 50000000, 50000000),
                ],
              },
              {
                ...part('metadata', 400000000, 300000000, 100000000),
                details: [part('information', 400000000, 300000000, 100000000)],
              },
            ],
          },
          disk: {
            available: true,
            scope: 'synthetic',
            measured_at: now,
            total_bytes: 10000000000,
            available_bytes: 8000000000,
            free_bytes: 8000000000,
          },
          source_storage: [{ provider_id: 'local-synthetic', bytes: 1500000000 }],
          metadata_storage: [
            {
              type: 'books',
              bytes: 180000000,
              table_bytes: 130000000,
              index_bytes: 50000000,
              estimated: true,
            },
            {
              type: 'music',
              bytes: 100000000,
              table_bytes: 75000000,
              index_bytes: 25000000,
              estimated: true,
            },
            {
              type: 'software',
              bytes: 60000000,
              table_bytes: 45000000,
              index_bytes: 15000000,
              estimated: true,
            },
            {
              type: 'videos',
              bytes: 40000000,
              table_bytes: 30000000,
              index_bytes: 10000000,
              estimated: true,
            },
            {
              type: 'games',
              bytes: 20000000,
              table_bytes: 15000000,
              index_bytes: 5000000,
              estimated: true,
            },
          ],
          import_storage_available: true,
          retained_import_count: 1,
          cancelled_import_count: 1,
          retained_imports: [
            {
              run_id: 'synthetic-cancelled',
              provider_id: 'local-synthetic',
              provider_name: 'Readable source name',
              status: 'cancelled',
              created_at: now,
              bytes: 900000000,
            },
          ],
        }),
      }),
    )
    const session = await (await page.request.get('/api/session')).json()
    const saved = await page.request.put('/api/providers/local-synthetic', {
      headers: { 'X-CSRF-Token': session.csrf_token, Origin: server.origin },
      data: {
        revision: '',
        json: JSON.stringify({
          version: 1,
          id: 'local-synthetic',
          name: 'Readable source name',
          enabled: false,
          adapter: 'http_json',
          url: server.sourceURL,
        }),
      },
    })
    expect(saved.ok()).toBe(true)
    if (width === 390) {
      await page.evaluate(() => {
        localStorage.setItem(
          'aiosources.interface.preferences',
          JSON.stringify({ accentColor: 'peach' }),
        )
      })
    }
    await page.goto('/health')
    const diskBar = page.getByRole('group', { name: 'Local filesystem capacity', exact: true })
    await expect(diskBar).toBeVisible()
    const databaseBar = page.getByRole('group', {
      name: 'PostgreSQL allocation by data, indexes and overhead',
    })
    await expectBarColors(databaseBar, 'blue', 'lavender', 'neutral')
    await expect(diskBar.locator('[data-segment-id="free"]')).toHaveCSS(
      'background-color',
      width === 390 ? 'rgb(242, 191, 160)' : 'rgb(178, 211, 240)',
    )
    await expect(databaseBar.getByText('Data', { exact: true })).toBeVisible()
    await expect(databaseBar.getByText('Indexes', { exact: true })).toBeVisible()
    await expect(databaseBar.getByRole('img', { name: /^Overhead: .*\(5%\)$/ })).toBeVisible()
    await expect(page.getByRole('list', { name: /PostgreSQL allocation/ })).toHaveText('Overhead')
    expect((await databaseBar.boundingBox())!.height).toBeGreaterThan(
      (await diskBar.boundingBox())!.height,
    )
    const diskLabels = await diskBar
      .locator('[data-slot="chart-segment"]')
      .evaluateAll((nodes) => nodes.map((node) => node.getAttribute('data-segment-id')))
    expect(diskLabels).toEqual(['used', 'free'])
    const storage = page.getByRole('region', { name: 'Where storage is used', exact: true })
    await expect(
      storage.getByRole('group', { name: 'Database storage breakdown by category', exact: true }),
    ).toBeVisible()
    const sourcesPanel = storage.locator('#storage-sources')
    await expect(sourcesPanel.getByRole('heading', { name: 'Sources', exact: true })).toBeVisible()
    await expect(
      sourcesPanel.getByRole('heading', { name: 'By purpose', exact: true }),
    ).toBeVisible()
    await expect(
      sourcesPanel
        .getByRole('group', { name: 'Sources allocation by purpose', exact: true })
        .getByRole('img', { name: /^Prepared imports and resume state:/ }),
    ).toBeVisible()
    await expect(
      sourcesPanel.getByRole('heading', { name: 'By source (estimated)', exact: true }),
    ).toBeVisible()
    await expect(
      sourcesPanel
        .getByRole('group', { name: 'Estimated storage allocation by source', exact: true })
        .getByRole('img', { name: /^Readable source name:/ }),
    ).toBeVisible()
    await expect(
      sourcesPanel.getByRole('heading', { name: 'Imports with prepared data', exact: true }),
    ).toBeVisible()
    await expect(sourcesPanel.locator('details')).toHaveCount(0)
    await expect(sourcesPanel.locator('table')).toHaveCount(1)
    const cancelledNotice = sourcesPanel.locator('.notice-warning')
    await expect(cancelledNotice).toHaveText('1 cancelled import retains prepared data.')
    await sourcesPanel
      .getByRole('button', { name: 'About Imports with prepared data', exact: true })
      .click()
    await expect(
      page.getByRole('dialog', { name: 'About Imports with prepared data', exact: true }),
    ).toContainText('Includes unpublished records and resume state.')
    await page.keyboard.press('Escape')
    await expect(
      sourcesPanel.getByRole('link', { name: /Open import from Readable source name/ }),
    ).toHaveAttribute('href', '/sources/indexers/torrents/history/synthetic-cancelled')
    await expect(sourcesPanel.getByText('Cancelled', { exact: true })).toBeVisible()
    const metadataPanel = storage.locator('#storage-metadata')
    await expectBarColors(
      metadataPanel.getByRole('group', { name: 'Metadata storage by catalog type' }),
      'pink',
      'peach',
      'mint',
      'blue',
      'lavender',
    )
    await expect(
      metadataPanel.getByRole('heading', { name: 'Metadata', exact: true }),
    ).toBeVisible()
    await expect(
      metadataPanel.getByRole('heading', { name: 'By metadata type', exact: true }),
    ).toBeVisible()
    await expect(metadataPanel.locator('table')).toHaveCount(0)
    for (const label of ['Books', 'Music', 'Software', 'Videos', 'Games']) {
      await expect(
        metadataPanel.getByRole('button', { name: new RegExp(`^${label}: `) }),
      ).toBeVisible()
    }
    expect(
      await storage
        .locator('[data-slot="table-container"]')
        .first()
        .evaluate((table) => table.scrollWidth <= table.clientWidth + 1),
    ).toBe(true)
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
    // The report above keeps listing the import until the next measurement.
    await page.route('**/api/runs/synthetic-cancelled/discard-preparation', (route) =>
      route.fulfill({ json: {} }),
    )
    await sourcesPanel.getByRole('button', { name: /^Discard prepared data for/ }).click()
    await page
      .getByRole('alertdialog')
      .getByRole('button', { name: 'Discard prepared data', exact: true })
      .click()
    await expect(page.getByText('Prepared data discarded.', { exact: true })).toBeVisible()
    await expect(cancelledNotice).toHaveCount(0)
    await expect(
      sourcesPanel.getByRole('heading', { name: 'Imports with prepared data', exact: true }),
    ).toHaveCount(0)
    await metadataPanel.getByRole('button', { name: /^Books: / }).click()
    await expect(page).toHaveURL(/\/metadata\/catalogs\/books\/statistics$/)
  })
}
