import { openDisclosure } from './disclosures'
import { test, expect, selectMultiple } from './fixtures'
import pg from 'pg'
import { createSource } from './source-fixture'

test.describe('real local imports', () => {
  test.use({ collectionSource: true })
  test('simple import actions preserve Preview, initial Full, Incremental and explicit rebuild behavior', async ({
    page,
    server,
  }) => {
    test.setTimeout(90_000)
    await createSource(page, server.sourceURL, 'action-source', {
      enabled: true,
      pagination: { type: 'none' },
      http: { items_path: '/items' },
      mapping: { id: '/id', fields: { title: '/title', info_hash: '/info_hash', size: '/size' } },
    })
    let latestRun = ''
    for (const [index, action] of ['preview', 'incremental', 'incremental', 'full'].entries()) {
      await page.goto('/providers/settings')
      await page
        .getByRole('region', { name: 'Source Synthetic usability source', exact: true })
        .getByRole('button', { name: 'Run manual import', exact: true })
        .click()
      const dialog = page.getByRole('dialog')
      await expect(dialog.getByRole('combobox', { name: 'Source', exact: true })).toHaveCount(0)
      await expect(dialog.locator('#collect-provider')).toHaveText('Synthetic usability source')
      await expect(dialog.getByLabel('Action', { exact: true }).getByRole('option')).toHaveText([
        'Preview',
        'Update',
        '(Re)build',
      ])
      await expect(
        dialog.getByRole('option', { name: 'Fetch source details', exact: true }),
      ).toHaveCount(0)
      await expect(dialog.getByText(/Applied limits:/)).toHaveCount(0)
      await dialog.getByLabel('Action', { exact: true }).selectOption(action)
      if (index === 1) {
        await expect(
          dialog.getByText('Import new torrents; the first import is Full.', { exact: true }),
        ).toHaveCount(0)
        await dialog.getByText('Import limits', { exact: true }).click()
        await dialog.getByLabel('Page budget per attempt', { exact: true }).fill('1')
        await dialog.getByLabel('Duration budget per attempt (seconds)', { exact: true }).fill('30')
        await dialog.getByLabel('Known-page boundary', { exact: true }).fill('1')
      }
      const response = page.waitForResponse(
        (value) =>
          new URL(value.url()).pathname === '/api/runs' && value.request().method() === 'POST',
      )
      await dialog.getByRole('button', { name: 'Run manual import', exact: true }).click()
      const created = await response
      expect(created.status()).toBe(202)
      const request = created.request().postDataJSON()
      expect(request.mode).toBe(action)
      if (index === 1)
        expect(request).toMatchObject({ max_pages: 1, max_duration_seconds: 30, known_pages: 1 })
      else expect(request.max_pages).toBeUndefined()
      const run = await created.json()
      latestRun = run.id
      expect(run.mode).toBe(index === 1 ? 'full' : action)
      expect(Boolean(run.initial_full)).toBe(index === 1)
      await expect
        .poll(async () => {
          const state = await (await page.request.get(`/api/runs/${run.id}`)).json()
          if (state.status === 'failed') {
            const events = await (await page.request.get(`/api/runs/${run.id}/events`)).json()
            throw new Error(
              `Local fixture import failed: ${JSON.stringify({ error: state.error, events: events.items?.map((event: { kind: string; message: string }) => ({ kind: event.kind, message: event.message })) })}`,
            )
          }
          return state.status
        })
        .toBe('succeeded')
      expect((await (await page.request.get('/api/torrents')).json()).total).toBe(
        index === 0 ? 0 : 1,
      )
    }
    expect(server.sourceRequests()).toBe(4)

    // An unfinished rebuild advances against the total of the source, not against
    // the page budget of one attempt.
    await page.route(`**/api/runs/${latestRun}`, async (route) => {
      const run = await (await route.fetch()).json()
      const progress = { distinct_records: 120, source_total: 320, pages: 40, max_pages: 5 }
      await route.fulfill({ json: { ...run, status: 'paused', ...progress } })
    })
    await page.goto(`/runs/${latestRun}`)
    await expect(page.getByRole('progressbar')).toHaveCount(1)
    await expect(
      page.getByRole('progressbar', { name: 'Records against the total of the source' }),
    ).toHaveAttribute('aria-valuenow', '120')
    await expect(page.getByText('/ 320', { exact: true })).toBeVisible()
    await expect(page.getByText('/ 5', { exact: true })).toHaveCount(0)
  })
})

test.describe('import processing diagnostics', () => {
  test.use({ collectionSource: true })
  test('real Preview diagnostics filter errors without losing accepted samples or raw-payload semantics', async ({
    page,
    server,
  }) => {
    const session = await (await page.request.get('/api/session')).json()
    const headers = { 'X-CSRF-Token': session.csrf_token, Origin: server.origin }
    const source = {
      version: 1,
      id: 'diagnostic-import',
      name: 'Diagnostic import',
      adapter: 'http_json',
      url: server.sourceURL,
      enabled: true,
      pagination: { type: 'none' },
      http: { items_path: '/items' },
      mapping: { id: '/id', fields: { title: '/title' } },
      schedule: { enabled: false },
    }
    expect(
      (
        await page.request.put('/api/providers/diagnostic-import', {
          headers,
          data: { json: JSON.stringify(source), revision: '' },
        })
      ).status(),
    ).toBe(200)
    const response = await page.request.post('/api/runs', {
      headers,
      data: { provider_id: 'diagnostic-import', mode: 'preview', max_pages: 1 },
    })
    expect(response.status()).toBe(202)
    const run = await response.json()
    await expect
      .poll(async () => (await (await page.request.get(`/api/runs/${run.id}`)).json()).status)
      .toBe('succeeded')
    const db = new pg.Client({ connectionString: server.databaseURL })
    await db.connect()
    try {
      await db.query(
        `INSERT INTO aiosources.raw_records(run_id,provider_id,source_id,page_id,page_index,content_type,fields,error,ignored,auxiliary)
SELECT run_id,provider_id,'synthetic-error',id,0,content_type,'{"title":"Rejected sample"}','Missing source identifier',false,false FROM aiosources.pages WHERE run_id=$1;
`,
        [run.id],
      )
    } finally {
      await db.end()
    }
    await page.goto(`/raw?run=${run.id}`)
    const breakdown = page.getByRole('status', {
      name: /1 errors?, 0 ignored, 0 enrichment, 1 accepted/i,
    })
    await expect(breakdown).toBeVisible()
    await expect(breakdown.getByRole('button')).toHaveText([
      'Errors',
      'Ignored',
      'Enrichment',
      'Accepted',
    ])
    await openDisclosure(page, 'Filters')
    await selectMultiple(page, 'Processing result', ['error'])
    await expect(page.locator('[data-result-count]')).toHaveText('1 processed record')
    await expect(page.getByRole('link', { name: 'Rejected sample', exact: true })).toBeVisible()
    await expect(page.getByText('Missing source identifier', { exact: true })).toBeVisible()
    await page.getByRole('link', { name: 'Rejected sample', exact: true }).click()
    await expect(page).toHaveURL(/\/sources\/indexers\/torrents\/history\/raw\/\d+$/)
    await expect(page.getByRole('heading', { name: /^Processed record #\d+$/ })).toBeVisible()
    await expect(page.locator('.cm-content')).toContainText('Rejected sample')
    await page.goBack()
    await expect(page.getByLabel('Processing result', { exact: true })).toHaveText('Errors')
    await openDisclosure(page, 'Filters')
    await selectMultiple(page, 'Processing result', ['accepted'])
    await expect(page.getByRole('link', { name: 'Rejected sample', exact: true })).toHaveCount(0)
    await expect(page.getByRole('table')).toContainText('Accepted')
    expect(server.sourceRequests()).toBe(1)
  })
})
