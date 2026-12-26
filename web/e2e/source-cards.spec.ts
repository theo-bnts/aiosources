import pg from 'pg'
import { test, expect } from './fixtures'

test.describe('source cards', () => {
  test.use({ collectionSource: true })

  test('schedule precedes Last run and Next disappears while an import is active or blocked', async ({
    page,
    server,
  }) => {
    const session = await (await page.request.get('/api/session')).json()
    const source = {
      version: 1,
      id: 'example',
      name: 'Example collection',
      adapter: 'http_json',
      enabled: true,
      url: server.sourceURL,
      schedule: { enabled: true, every: '1h' },
    }
    const response = await page.request.put('/api/providers/example', {
      headers: { 'X-CSRF-Token': session.csrf_token },
      data: { json: JSON.stringify(source), revision: '' },
    })
    expect(response.status()).toBe(200)
    const revision = (await response.json()).revision
    const db = new pg.Client({ connectionString: server.databaseURL })
    await db.connect()
    try {
      await db.query(
        `INSERT INTO aiosources.runs(id,provider_id,provider_name,mode,status,revision,config,finished_at)
        VALUES('card-run','example','Example collection','full','succeeded',$1,$2,now())`,
        [revision, source],
      )
      await page.reload()
      const card = page.getByRole('region', { name: 'Source Example collection', exact: true })
      await expect(card).toBeVisible()
      await expect(card.locator('dt')).toHaveText(['Schedule', 'Last run'])
      await expect(card.getByRole('link', { name: 'Every 1 hour', exact: true })).toHaveAttribute(
        'href',
        '/sources/indexers/torrents/settings/example#schedules',
      )
      await expect(card.getByRole('link', { name: 'Completed', exact: true })).toHaveAttribute(
        'href',
        '/sources/indexers/torrents/history/card-run',
      )
      await expect(card.getByText(/^Next:/)).toBeVisible()
      await expect(card.getByText('Adapter', { exact: true })).toHaveCount(0)
      await expect(card.getByText('Configuration', { exact: true })).toHaveCount(0)
      await expect(
        card.getByRole('button', { name: 'Run manual import', exact: true }),
      ).toBeEnabled()
      await expect(card.getByRole('link', { name: 'Edit', exact: true })).toBeVisible()
      await expect(card.getByRole('button', { name: 'Delete', exact: true })).toBeVisible()

      await db.query(
        `UPDATE aiosources.runs SET status='running',finished_at=NULL WHERE id='card-run'`,
      )
      await page.reload()
      await expect(card.getByText('Running', { exact: true })).toBeVisible()
      await expect(card.getByText(/^Next:/)).toHaveCount(0)
      await expect(card).not.toContainText('Import in progress')
      await expect(
        card.getByRole('button', { name: 'Run manual import', exact: true }),
      ).toBeDisabled()
      await card.getByRole('button', { name: 'About Run manual import', exact: true }).click()
      await expect(
        page.getByText('An import is already in progress.', { exact: true }),
      ).toBeVisible()
      await page.keyboard.press('Escape')

      await db.query(
        `UPDATE aiosources.runs SET status='succeeded',finished_at=now() WHERE id='card-run'`,
      )
      await page.reload()
      await expect(card.getByText(/^Next:/)).toBeVisible()

      await db.query(
        `UPDATE aiosources.runs SET status='paused',pause_reason='manual' WHERE id='card-run'`,
      )
      await page.reload()
      await expect(card.getByText('Paused', { exact: true })).toBeVisible()
      await expect(card.getByText(/^Next:/)).toHaveCount(0)
      await expect(
        card.getByRole('link', { name: 'Existing run needs review in History', exact: true }),
      ).toHaveAttribute('href', '/sources/indexers/torrents/history/card-run')
      await expect(card).not.toContainText('explicit resume')
      await page.setViewportSize({ width: 390, height: 844 })
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
        true,
      )
      expect(server.sourceRequests()).toBe(0)
    } finally {
      await db.end()
    }
  })

  test('source details show what is left without blocking imports or deletion', async ({
    page,
    server,
  }) => {
    const session = await (await page.request.get('/api/session')).json()
    const fields = { title: '/title', info_hash: '/infoHash', category: '/category' }
    const source = {
      version: 1,
      id: 'example',
      name: 'Example collection',
      adapter: 'http_json',
      enabled: true,
      url: server.sourceURL,
      pagination: { type: 'page', in: 'query', page_param: 'page', size_param: 'limit', start: 1 },
      mapping: { id: '/id', fields },
      traversal: {
        window_pages: 10,
        total_mode: 'at_least',
        total_paths: ['/total'],
        scopes: [{ id: 'all', match: { category: '2000' } }],
        enrich_fields: ['external_ids'],
        metadata_after_incremental: true,
        id_recovery: {
          first: 1,
          discovery_query: { sort: 'desc' },
          resolve_url: '/resolve/{id}',
          resolve_pattern: '^[a-f0-9]{40}$',
          detail_url: '/detail/{value}',
          mapping: { id: '/id', fields: { ...fields, external_ids: '/externalIds' } },
        },
      },
      schedule: { enabled: true, every: '1h' },
    }
    const response = await page.request.put('/api/providers/example', {
      headers: { 'X-CSRF-Token': session.csrf_token },
      data: { json: JSON.stringify(source), revision: '' },
    })
    expect(response.status(), await response.text()).toBe(200)
    const revision = (await response.json()).revision
    const db = new pg.Client({ connectionString: server.databaseURL })
    await db.connect()
    try {
      await db.query(
        `INSERT INTO aiosources.torrents(provider_id,source_id,fields)
        SELECT 'example',n::text,jsonb_build_object('title','Synthetic release '||n) FROM generate_series(1,1234) n`,
      )
      await db.query(
        `INSERT INTO aiosources.metadata_queue(provider_id,source_id,published_at)
        SELECT provider_id,source_id,now() FROM aiosources.torrents`,
      )
      await db.query(
        `INSERT INTO aiosources.runs(id,provider_id,provider_name,mode,status,revision,config)
        VALUES('details-run','example','Example collection','metadata','running',$1,$2)`,
        [revision, source],
      )
      await page.reload()
      const card = page.getByRole('region', { name: 'Source Example collection', exact: true })
      await expect(card.getByText('Source details · 1,234 left', { exact: true })).toBeVisible()
      await expect(card.getByText(/^Next:/)).toBeVisible()
      await expect(
        card.getByRole('button', { name: 'Run manual import', exact: true }),
      ).toBeEnabled()
      await expect(card.getByRole('button', { name: 'Delete', exact: true })).toBeEnabled()
      await page.setViewportSize({ width: 320, height: 800 })
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
        true,
      )
      await card.getByRole('link', { name: 'Running', exact: true }).click()
      await expect(page).toHaveURL(/\/history\/details-run$/)
      await page.getByRole('button', { name: 'About Fetch source details', exact: true }).click()
      await expect(page.getByText(/^Fills the configured fields still missing/)).toBeVisible()
      expect(server.sourceRequests()).toBe(0)
    } finally {
      await db.end()
    }
  })
})

test('deleting an edited source removes its data, retains secrets and returns to the original list', async ({
  page,
  server,
}) => {
  const session = await (await page.request.get('/api/session')).json()
  const headers = { 'X-CSRF-Token': session.csrf_token, Origin: server.origin }
  expect(
    (
      await page.request.put('/api/secrets/deletion-key', {
        headers,
        data: { revision: 0, value: 'synthetic-deletion-test-value' },
      })
    ).status(),
  ).toBe(204)
  const source = {
    version: 1,
    id: 'disposable',
    name: 'Disposable archive',
    adapter: 'http_json',
    url: server.sourceURL,
    enabled: false,
    auth: { type: 'bearer', secret_ref: 'deletion-key' },
  }
  expect(
    (
      await page.request.put('/api/providers/disposable', {
        headers,
        data: { revision: '', json: JSON.stringify(source) },
      })
    ).status(),
  ).toBe(200)
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(
      `INSERT INTO aiosources.runs(id,provider_id,provider_name,mode,status,revision,config,finished_at) VALUES('disposable-run','disposable','Disposable archive','full','paused','',$1,now())`,
      [source],
    )
    await db.query(
      `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('disposable','one','{"title":"Synthetic release"}')`,
    )
  } finally {
    await db.end()
  }
  await page.goto('/providers/settings?q=Disposable')
  await page
    .getByRole('region', { name: 'Source Disposable archive', exact: true })
    .getByRole('link', { name: 'Edit', exact: true })
    .click()
  await page.getByLabel('Display name', { exact: true }).fill('Unsaved source name')
  await page.getByRole('button', { name: 'Delete source', exact: true }).click()
  const confirm = page.getByRole('alertdialog')
  await expect(confirm).toContainText('Stored secrets')
  await confirm.getByRole('button', { name: 'Delete', exact: true }).click()
  await expect(page).toHaveURL(/\/sources\/indexers\/torrents\/settings\?q=Disposable$/)
  await expect(
    page.getByText('Source “Disposable archive” deleted.', { exact: true }),
  ).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Unsaved changes', exact: true })).toHaveCount(0)
  expect((await page.request.get('/api/runs/disposable-run')).status()).toBe(404)
  expect((await page.request.get('/api/providers/disposable')).status()).toBe(404)
  const secrets = await (await page.request.get('/api/secrets')).json()
  expect(secrets.items.some((secret: { name: string }) => secret.name === 'deletion-key')).toBe(
    true,
  )
  expect(server.sourceRequests()).toBe(0)
})

test('public sources take their own announce URL and never reuse the private one', async ({
  page,
  server,
}) => {
  const session = await (await page.request.get('/api/session')).json()
  const headers = { 'X-CSRF-Token': session.csrf_token }
  expect(
    (
      await page.request.put('/api/providers/example', {
        headers,
        data: {
          json: JSON.stringify({
            version: 1,
            id: 'example',
            name: 'Example source',
            adapter: 'http_json',
            enabled: false,
            url: server.sourceURL,
          }),
          revision: '',
        },
      })
    ).status(),
  ).toBe(200)
  expect(
    (
      await page.request.put('/api/secrets/example-announce', {
        headers,
        data: { revision: 0, value: 'https://announce.example/synthetic-secret' },
      })
    ).status(),
  ).toBe(204)
  const { config } = await (await page.request.get('/api/aiosources')).json()
  expect(
    (
      await page.request.put('/api/aiosources/config', {
        headers,
        data: {
          ...config,
          trackers: { example: { private: true, announce_secret: 'example-announce' } },
        },
      })
    ).status(),
  ).toBe(204)
  await page.goto('/debrid/settings')
  const form = page.getByRole('form', { name: 'Announce URLs', exact: true })
  const privateSource = form.getByRole('switch', { name: 'Private source', exact: true })
  const announce = form.getByLabel('Announce URL secret', { exact: true })
  await expect(announce).toBeEnabled()
  await expect(announce).toHaveValue('example-announce')
  const replaceAnnounce = form.getByRole('button', { name: 'Replace announce URL', exact: true })
  await expect(replaceAnnounce).toBeEnabled()
  await privateSource.uncheck()
  await expect(announce).toBeEnabled()
  await expect(announce).toHaveValue('')
  await privateSource.check()
  await expect(announce).toHaveValue('example-announce')
  await privateSource.uncheck()
  await announce.selectOption('example-announce')
  await form.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(form.getByText('Changes saved.', { exact: true })).toBeVisible()
  await page.reload()
  await expect(privateSource).not.toBeChecked()
  await expect(announce).toBeEnabled()
  await expect(replaceAnnounce).toBeEnabled()
  await expect(announce).toHaveValue('example-announce')
})
