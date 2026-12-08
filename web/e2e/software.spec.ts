import pg from 'pg'
import { test, expect } from './fixtures'
import { openDisclosure } from './disclosures'

test('Software uses independent settings blocks, catalog filters and responsive navigation', async ({
  page,
}) => {
  await page.goto('/metadata/software/settings')
  await expect(page.getByRole('heading', { name: 'Software', exact: true, level: 1 })).toBeVisible()
  await expect(
    page.getByRole('tablist', { name: 'Software views', exact: true }).getByRole('tab'),
  ).toHaveText(['Statistics', 'Settings', 'History'])
  await expect(
    page.getByLabel('Automatically update software information', { exact: true }),
  ).not.toBeChecked()

  await openDisclosure(page, 'Catalog filters')
  const catalog = page.getByRole('form', { name: 'Software catalog filters', exact: true })
  await expect(
    catalog.getByRole('switch', {
      name: 'Include commercial & vendor catalog (NVD CPE)',
      exact: true,
    }),
  ).toBeChecked()
  await expect(
    catalog.getByRole('switch', {
      name: 'Exclude web plugins, CMS extensions and developer libraries',
      exact: true,
    }),
  ).toBeChecked()
  await expect(
    catalog.getByRole('switch', { name: 'Include operating systems', exact: true }),
  ).not.toBeChecked()
  const iconsSwitch = catalog.getByRole('switch', {
    name: 'Include software icons index',
    exact: true,
  })
  await expect(iconsSwitch).toBeChecked()
  await iconsSwitch.uncheck()
  await catalog.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(catalog.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()

  await openDisclosure(page, 'Automatic updates')
  const updates = page.getByRole('form', { name: 'Software automatic updates', exact: true })
  await updates
    .getByLabel('Software information update interval (minutes)', { exact: true })
    .fill('180')
  await updates.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(updates.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()

  await page.reload()
  await openDisclosure(page, 'Catalog filters')
  await expect(
    page.getByRole('switch', { name: 'Include software icons index', exact: true }),
  ).not.toBeChecked()
  await openDisclosure(page, 'Automatic updates')
  await expect(
    page.getByLabel('Software information update interval (minutes)', { exact: true }),
  ).toHaveValue('180')

  await openDisclosure(page, 'Manual actions')
  await expect(
    page.getByRole('button', { name: 'Update software information', exact: true }),
  ).toBeEnabled()
  await openDisclosure(page, 'Maintenance')
  await expect(
    page.getByRole('button', { name: 'Reset software information', exact: true }),
  ).toBeEnabled()

  await page.setViewportSize({ width: 390, height: 844 })
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth - innerWidth),
  ).toBeLessThanOrEqual(0)
})

test('Optional NVD API key uses Secrets and never appears in configuration responses', async ({
  page,
}) => {
  await page.goto('/metadata/software/settings')
  await page.getByRole('button', { name: 'Add NVD API key', exact: true }).click()
  const editor = page.getByRole('dialog')
  await editor.getByLabel('NVD API key (optional)', { exact: true }).fill('synthetic-nvd-api-key')
  await editor.getByRole('button', { name: 'Store and select', exact: true }).click()
  await expect(editor).toHaveCount(0)
  const storedNotice = page.getByText(
    'Stored securely and selected. The selection applies when this configuration is saved. The entry remains in Secrets if you discard these changes.',
    { exact: true },
  )
  await expect(storedNotice).toBeVisible()
  const main = page.getByRole('form', { name: 'Software configuration', exact: true })
  await main.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(main.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()
  await expect(storedNotice).toHaveCount(0)

  const response = await page.request.get('/api/aiosource/controls')
  const body = await response.text()
  expect(body).not.toContain('synthetic-nvd-api-key')
  expect(JSON.parse(body).config.software_nvd_secret).toMatch(/^software_nvd_api_key_/)

  await page.getByRole('tab', { name: 'History', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Software', exact: true, level: 1 })).toBeVisible()
  expect(
    (await (await page.request.get('/api/operations?kind=metadata&service=software')).json()).items,
  ).toEqual([])
})

test('Software history renders NVD feed labels, HTTP diagnostics and safe failure messages', async ({
  page,
  server,
}) => {
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(`INSERT INTO aiosources.operation_runs(id,kind,service,trigger,resource,lock_key,status,phase,processed,errors,results,created_at,finished_at,error)
      VALUES
      ('software-ok','metadata','software','manual','software',0,'succeeded','completed',1240,0,'{"nvd_checked":1,"sources_synced":4,"full_import":1}',now()-interval '2 seconds',now(),''),
      ('software-legacy','metadata','software','automatic','software',0,'failed','software_nvd_incremental',0,1,'{"snapshot_checked":1}',now()-interval '1 second',now(),'NIST NVD rejected the configured API key. Check the secret.')`)
    await db.query(`INSERT INTO aiosources.operation_events(run_id,phase,processed,errors,duration_ms,http_status,error_code)
      VALUES
      ('software-ok','configuration',0,0,0,0,''),
      ('software-ok','software_nvd_meta',0,0,0,0,''),
      ('software-ok','software_nvd_meta',0,0,145,200,''),
      ('software-ok','software_winget',820,0,0,0,''),
      ('software-ok','software_winget',0,0,310,304,''),
      ('software-ok','succeeded',1240,0,0,0,''),
      ('software-legacy','software_nvd_incremental',0,0,0,0,''),
      ('software-legacy','software_nvd_incremental',0,1,210,403,'authentication'),
      ('software-legacy','failed',0,1,0,0,'')`)
  } finally {
    await db.end()
  }

  await page.goto('/metadata/software/history')
  await expect(page.getByRole('link', { name: 'Information update', exact: true })).toHaveCount(2)
  await expect(
    page.getByText('NIST NVD rejected the configured API key. Check the secret.', { exact: true }),
  ).toBeVisible()

  await page.getByRole('link', { name: 'Open run software-ok', exact: true }).click()
  await expect(page.locator('dl')).toContainText('NVD feed checked')
  await expect(page.locator('dl')).toContainText('Software sources updated')
  await expect(page.locator('dl')).toContainText('Full NVD snapshot imported')
  await expect(page.locator('dl')).not.toContainText('Cleanup records checked')

  const okEvents = page.getByRole('region', { name: 'Operation events', exact: true })
  await expect(okEvents).toContainText('Checking NIST NVD CPE feed')
  await expect(okEvents).toContainText('Request NIST NVD CPE metadata')
  await expect(okEvents).toContainText('145 ms · HTTP 200')
  await expect(okEvents).toContainText('Importing Microsoft WinGet packages')
  await expect(okEvents).toContainText('Download Microsoft WinGet archive')
  await expect(okEvents).toContainText('310 ms · HTTP 304')

  await page.goto('/metadata/software/history/software-legacy')
  await expect(page.getByRole('alert')).toHaveText(
    'NIST NVD rejected the configured API key. Check the secret.',
  )
  await expect(page.locator('dl')).toContainText('NVD feed checked')
  await expect(page.locator('dl')).not.toContainText('Cleanup records checked')
  const failEvents = page.getByRole('region', { name: 'Operation events', exact: true })
  await expect(failEvents).toContainText('Request NIST NVD CPE changes')
  await expect(failEvents).toContainText('210 ms · HTTP 403 · Key or subscription rejected')
})

test('Multi-file software release supports one-click Download all, file picker fallback and direct-routing notice', async ({
  page,
  server,
}) => {
  const session = await (await page.request.get('/api/session')).json()
  const headers = { 'X-CSRF-Token': session.csrf_token, Origin: server.origin }
  const source = {
    version: 1,
    id: 'soft-archive-fixture',
    name: 'Example software',
    adapter: 'json',
    url: server.sourceURL,
    enabled: false,
  }
  expect(
    (
      await page.request.put('/api/providers/soft-archive-fixture', {
        headers,
        data: { revision: '', json: JSON.stringify(source) },
      })
    ).status(),
  ).toBe(200)
  expect(
    (
      await page.request.put('/api/secrets/soft_archive_ad', {
        headers,
        data: { revision: 0, value: 'synthetic-never-sent-ad-key' },
      })
    ).status(),
  ).toBe(204)
  const status = await (await page.request.get('/api/aiosource')).json()
  Object.assign(status.config, {
    auto_sync: false,
    auto_match: false,
    software_enabled: false,
    alldebrid_secret: 'soft_archive_ad',
    trackers: { 'soft-archive-fixture': { private: true, announce_secret: '' } },
  })
  expect(
    (await page.request.put('/api/aiosource/config', { headers, data: status.config })).status(),
  ).toBe(204)

  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  let workID = ''
  try {
    await db.query(`INSERT INTO aiosources.aio_works(media_type,software_key,display_title,years,software_data)
      VALUES('software','winget:archive.studio','Archive Studio',ARRAY[2026],'{"vendor":"Example"}');
      INSERT INTO aiosources.aio_titles(work_id,title,normalized)
      SELECT id,display_title,'archive studio' FROM aiosources.aio_works WHERE software_key='winget:archive.studio';
      INSERT INTO aiosources.torrents(provider_id,source_id,fields)
      VALUES('soft-archive-fixture','suite','{"title":"Archive.Studio.2026.v4.x64","info_hash":"1111111111111111111111111111111111111111","size":4096,"categories":[4000]}');
      INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
      SELECT t.provider_id,t.source_id,t.fields_fingerprint,w.id,w.revision,'matched','fixture'
      FROM aiosources.torrents t JOIN aiosources.aio_works w ON w.software_key='winget:archive.studio'
      WHERE t.provider_id='soft-archive-fixture' AND t.source_id='suite';
      DELETE FROM aiosources.aio_match_queue;
      INSERT INTO aiosources.aio_shared_availability(service,hash,cached,checked_at,files)
      VALUES('alldebrid','1111111111111111111111111111111111111111',true,now(),'[{"path":"ArchiveStudio/setup.exe","size":1024},{"path":"ArchiveStudio/data1.bin","size":2048},{"path":"ArchiveStudio/data2.bin","size":1024}]');`)
    const rows = await db.query(
      "SELECT id FROM aiosources.aio_works WHERE software_key='winget:archive.studio'",
    )
    workID = String(rows.rows[0].id)
  } finally {
    await db.end()
  }

  await page.goto(`/browse/search/${workID}`)
  const row = page.locator('tbody tr').first()
  await expect(row).toContainText('3 files')
  const downloadAll = row.getByRole('button', { name: 'Download all', exact: true })
  const chooseFile = row.getByRole('button', { name: 'Choose file', exact: true })
  await expect(downloadAll).toBeVisible()
  await expect(chooseFile).toBeVisible()

  let sawAllFiles = false
  let sawReset = false
  let sawSingle = false
  await page.route(`**/api/catalog/${workID}/download`, async (route) => {
    const body = route.request().postDataJSON()
    expect(body.all_files).toBe(true)
    expect(body.service).toBe('alldebrid')
    sawAllFiles = true
    return route.fulfill({
      json: {
        status: 'ready',
        archive: true,
        file_count: 3,
        size: 4096,
        filename: 'Archive.Studio.2026.v4.x64.zip',
        delivery: 'relay',
        url: '/api/catalog-downloads/synthetic-archive',
        operation_id: 'synthetic-archive-op',
      },
    })
  })
  await page.route('**/api/operations/synthetic-archive-op/download', async (route) => {
    const body = route.request().postDataJSON()
    if (body.all_files === false) {
      sawReset = true
      return route.fulfill({
        status: 202,
        json: {
          status: 'pending',
          operation_id: 'synthetic-archive-op',
          archive_available: true,
          files: [
            { path: 'ArchiveStudio/setup.exe', size: 1024 },
            { path: 'ArchiveStudio/data1.bin', size: 2048 },
            { path: 'ArchiveStudio/data2.bin', size: 1024 },
          ],
        },
      })
    }
    expect(body.file).toBe('ArchiveStudio/setup.exe')
    sawSingle = true
    return route.fulfill({
      json: {
        status: 'ready',
        url: '/api/catalog-downloads/synthetic-setup',
        filename: 'setup.exe',
        operation_id: 'synthetic-archive-op',
      },
    })
  })
  await page.context().route('**/api/catalog-downloads/synthetic-archive', (route) =>
    route.fulfill({
      contentType: 'application/zip',
      headers: { 'Content-Disposition': 'attachment; filename="Archive.Studio.2026.v4.x64.zip"' },
      body: 'PK\x05\x06' + '\x00'.repeat(18),
    }),
  )
  await page.context().route('**/api/catalog-downloads/synthetic-setup', (route) =>
    route.fulfill({
      contentType: 'application/octet-stream',
      headers: { 'Content-Disposition': 'attachment; filename="setup.exe"' },
      body: 'setup',
    }),
  )

  const mobileWebKit = page.context().browser()?.browserType().name() === 'webkit'
  const archiveDelivery = mobileWebKit
    ? page.waitForResponse(
        (r) => new URL(r.url()).pathname === '/api/catalog-downloads/synthetic-archive',
      )
    : page.waitForEvent('download')
  await downloadAll.click()
  const archiveAttachment = await archiveDelivery
  if ('suggestedFilename' in archiveAttachment) {
    expect(archiveAttachment.suggestedFilename()).toBe('Archive.Studio.2026.v4.x64.zip')
  }
  expect(sawAllFiles).toBe(true)
  await expect(row.getByRole('button', { name: 'Download archive', exact: true })).toBeVisible()
  await expect(row.getByRole('link', { name: 'View operation', exact: true })).toBeVisible()

  // Switch from ready archive to choosing an individual file.
  await row.getByRole('button', { name: 'Choose file', exact: true }).click()
  expect(sawReset).toBe(true)
  await expect(row).toContainText('3 files · 4 KiB')
  const fileSelect = row.getByLabel('File', { exact: true })
  await expect(fileSelect).toBeVisible()
  await fileSelect.selectOption('ArchiveStudio/setup.exe')
  const singleDelivery = mobileWebKit
    ? page.waitForResponse(
        (r) => new URL(r.url()).pathname === '/api/catalog-downloads/synthetic-setup',
      )
    : page.waitForEvent('download')
  await row.getByRole('button', { name: 'Download', exact: true }).click()
  await singleDelivery
  expect(sawSingle).toBe(true)
  await expect(row.getByRole('button', { name: 'Download all', exact: true })).toBeVisible()

  // Switching AllDebrid downloads to client_direct hides Download all and surfaces clear guidance.
  await page.unroute(`**/api/catalog/${workID}/download`)
  const net = await (await page.request.get('/api/settings/network')).json()
  net.overrides = { ...(net.overrides ?? {}), 'download:alldebrid': 'client_direct' }
  expect((await page.request.put('/api/settings/network', { headers, data: net })).status()).toBe(
    200,
  )

  await page.reload()
  await expect(row.getByRole('button', { name: 'Download all', exact: true })).toHaveCount(0)
  await row.getByRole('button', { name: 'Choose file', exact: true }).click()
  await expect(row.getByLabel('File', { exact: true })).toBeVisible()
  await expect(row).toContainText('Archive downloads require server-relayed download routing.')

  // Also check real backend 409 rejection when forcing all_files: true under client_direct.
  const releases = await (await page.request.get(`/api/catalog/${workID}/releases`)).json()
  const rel = releases.items[0]
  const rejected = await page.request.post(`/api/catalog/${workID}/download`, {
    headers,
    data: {
      occurrence_id: rel.occurrence_id,
      fingerprint: rel.fingerprint,
      service: 'alldebrid',
      all_files: true,
      allow_uncached: false,
    },
  })
  expect(rejected.status()).toBe(409)
  expect((await rejected.json()).code).toBe('direct_download')

  await page.setViewportSize({ width: 390, height: 844 })
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth - innerWidth),
  ).toBeLessThanOrEqual(0)
})
