import pg from 'pg'
import { expectBarColors } from './chart-colors'
import { test, expect } from './fixtures'
import type { SourceTorrentOverview } from '../src/lib/types'

test.use({ collectionSource: true })

test('source counts separate current decisions and incomplete imports with working filtered links', async ({
  page,
  server,
}) => {
  const session = await (await page.request.get('/api/session')).json()
  const headers = { 'X-CSRF-Token': session.csrf_token, Origin: server.origin }
  const current = await (await page.request.get('/api/aiosource')).json()
  expect(
    (
      await page.request.put('/api/aiosource/config', {
        headers,
        data: { ...current.config, auto_sync: false, auto_match: false },
      })
    ).status(),
  ).toBe(204)
  expect(
    (
      await page.request.put('/api/secrets/remote_fixture', {
        headers,
        data: { revision: 0, value: 'synthetic-remote-password' },
      })
    ).status(),
  ).toBe(204)
  for (const [id, name] of [
    ['alpha', 'Alpha source'],
    ['beta', 'Beta source'],
    ['empty', 'Empty source'],
    ['remote', 'Remote copy'],
  ]) {
    const source = {
      version: 1,
      id,
      name,
      adapter: 'http_json',
      enabled: false,
      url: id === 'remote' ? 'https://catalogue.example/api/catalogs/friend' : server.sourceURL,
      ...(id === 'remote'
        ? { http: { catalog: true }, auth: { type: 'bearer', secret_ref: 'remote_fixture' } }
        : {}),
    }
    expect(
      (
        await page.request.put(`/api/providers/${id}`, {
          headers,
          data: { json: JSON.stringify(source), revision: '' },
        })
      ).status(),
    ).toBe(200)
  }
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(`INSERT INTO aiosources.aio_works(media_type,tmdb_id,imdb_id,years)
VALUES('movie','1','tt1234567',ARRAY[2021]);
INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES
('alpha','matched','{"title":"Alpha identified release","download_url":"https://source.invalid/private-path"}'),
('alpha','unmatched','{"title":"Alpha unmatched release"}'),
('alpha','ambiguous','{"title":"Alpha review release"}'),
('alpha','pending','{"title":"Alpha pending release"}'),
('alpha','queued','{"title":"Alpha queued release"}'),
('beta','matched','{"title":"Beta identified release"}'),
('remote','matched','{"title":"Remote identified release"}');
INSERT INTO aiosources.aio_matches(provider_id,source_id,fingerprint,work_id,revision,status,reason)
SELECT provider_id,source_id,md5(fields::text),
CASE WHEN source_id IN ('matched','queued') THEN (SELECT id FROM aiosources.aio_works) ELSE NULL END,1,
CASE WHEN source_id='ambiguous' THEN 'ambiguous' WHEN source_id='unmatched' THEN 'unmatched' ELSE 'matched' END,
CASE WHEN source_id='ambiguous' THEN 'multiple plausible works' WHEN source_id='unmatched' THEN 'year conflict' ELSE 'exact alias with compatible evidence' END
FROM aiosources.torrents WHERE source_id<>'pending';
DELETE FROM aiosources.aio_match_queue WHERE source_id NOT IN ('pending','queued');
INSERT INTO aiosources.runs(id,provider_id,provider_name,mode,status,revision,config,pause_reason)
VALUES('synthetic-full','alpha','Alpha source','full','paused','fixture','{"id":"alpha","adapter":"http_json"}','manual');
INSERT INTO aiosources.pages(run_id,provider_id,page_index,body,content_type,payload_retained)
VALUES('synthetic-full','alpha',1,''::bytea,'application/json',false);
INSERT INTO aiosources.raw_records(run_id,provider_id,source_id,page_id,page_index,raw,content_type,payload_retained)
SELECT 'synthetic-full','alpha',source_id,id,1,''::bytea,'application/json',false
FROM aiosources.pages CROSS JOIN (VALUES('matched'),('new')) AS items(source_id) WHERE run_id='synthetic-full';
INSERT INTO aiosources.staged_torrents(run_id,provider_id,source_id,fields,raw_id)
SELECT run_id,provider_id,source_id,'{}'::jsonb,id FROM aiosources.raw_records WHERE run_id='synthetic-full';`)
  } finally {
    await db.end()
  }
  const response = await page.request.get('/api/source-torrent-stats')
  expect(response.status()).toBe(200)
  const text = await response.text()
  expect(text).not.toContain('private-path')
  expect(text).not.toContain('Alpha identified release')
  const body: SourceTorrentOverview = JSON.parse(text)
  expect(body.totals).toEqual({ imported: 7, awaiting_import: 2 })
  expect(body.items?.find((item) => item.provider_id === 'alpha')).toMatchObject({
    provider_id: 'alpha',
    imported: 5,
    matched: 1,
    unmatched: 1,
    ambiguous: 1,
    pending: 2,
    pending_import: { run_id: 'synthetic-full', torrents: 2, new: 1, updates: 1 },
  })
  await page.route('**/api/settings/collections', async (route) => {
    const response = await route.fetch()
    const overview = await response.json()
    await route.fulfill({
      response,
      json: {
        ...overview,
        running: 2,
        source_running: 1,
        queued: 1,
        source_queued: 1,
        settings: { ...overview.settings, workers: 4 },
      },
    })
  })
  await page.goto('/providers')
  const slots = page.getByRole('progressbar', { name: 'Import slots across all sources' })
  await expect(slots).toHaveAttribute('aria-valuenow', '2')
  await expect(slots).toHaveAttribute('aria-valuemax', '4')
  const activity = page.getByRole('group', { name: 'Active import runs' })
  await expect(activity.getByRole('button', { name: 'Running: 1 (50%)' })).toBeVisible()
  const localTotal = page.getByRole('link', { name: 'View imported torrents', exact: true })
  await expect(localTotal).toHaveText('6')
  await expect(localTotal).toHaveAttribute('href', /provider=alpha&provider=beta$/)
  const localShare = page.getByRole('group', { name: 'Imported torrents across local sources' })
  await expect(localShare.getByRole('button', { name: 'Alpha source: 5 (83.3%)' })).toBeVisible()
  const alpha = page
    .locator('section')
    .filter({ has: page.getByRole('heading', { name: 'Alpha source', exact: true }) })
  const beta = page
    .locator('section')
    .filter({ has: page.getByRole('heading', { name: 'Beta source', exact: true }) })
  await expect(
    alpha.getByRole('link', { name: 'View 5 imported torrents from Alpha source', exact: true }),
  ).toHaveText('5')
  await expect(alpha.locator('[data-slot="mini-ring"]')).toHaveCount(0)
  for (const label of [
    'Identified: 1 (20%)',
    'Not identified: 1 (20%)',
    'Needs review: 1 (20%)',
    'Awaiting identification: 2 (40%)',
  ])
    await expect(alpha.getByRole('button', { name: label, exact: true })).toBeVisible()
  const pendingGroup = alpha.getByRole('group', {
    name: 'Pending import breakdown for Alpha source',
    exact: true,
  })
  await expect(
    pendingGroup.getByRole('img', { name: 'New records: 1 (50%)', exact: true }),
  ).toBeVisible()
  await expect(
    pendingGroup.getByRole('img', { name: 'Updates: 1 (50%)', exact: true }),
  ).toBeVisible()
  await expect(alpha.getByText('New records', { exact: true })).toBeVisible()
  await expect(alpha.getByText('Updates', { exact: true })).toBeVisible()
  await expect(alpha.locator('dl')).toHaveCount(0)
  const referenceBar = await alpha
    .getByRole('group', { name: 'Identification breakdown for Alpha source', exact: true })
    .boundingBox()
  const pendingBar = await alpha
    .getByRole('group', { name: 'Pending import breakdown for Alpha source', exact: true })
    .boundingBox()
  expect(referenceBar).not.toBeNull()
  expect(pendingBar).not.toBeNull()
  expect(pendingBar!.height).toBe(referenceBar!.height)
  await expect(alpha.getByRole('link', { name: '2 awaiting import completion' })).toHaveAttribute(
    'href',
    '/sources/indexers/torrents/history/synthetic-full',
  )
  await expect(
    page.getByRole('link', { name: 'View 0 imported torrents from Empty source', exact: true }),
  ).toBeVisible()
  await beta.getByRole('button', { name: 'Identified: 1 (100%)', exact: true }).click()
  await expect(page).toHaveURL(/match_status=matched&match_provider=beta$/)
  await expect(
    page
      .locator('#matching-results')
      .getByRole('link', { name: 'Beta identified release', exact: true }),
  ).toBeVisible()
  await expect(page.locator('#matching-results')).not.toContainText('Alpha identified release')
  await page.goto('/providers')
  await alpha
    .getByRole('link', { name: 'View 5 imported torrents from Alpha source', exact: true })
    .click()
  await expect(page).toHaveURL(/\/sources\/files\/explorer\?provider=alpha$/)
  await expect(
    page.getByRole('link', { name: 'Alpha identified release', exact: true }),
  ).toBeVisible()
  await expect(
    page.getByRole('link', { name: 'Beta identified release', exact: true }),
  ).toHaveCount(0)
  await page.goto('/remotes')
  await expect(
    page.getByRole('link', { name: 'View imported torrents', exact: true }),
  ).toHaveAttribute('href', /provider=remote$/)
  const remoteShare = page.getByRole('group', { name: 'Imported torrents across remote catalogs' })
  await expect(remoteShare.getByText('Remote copy', { exact: true })).toBeVisible()
  const remoteColor = await remoteShare
    .getByRole('button', { name: /^Remote copy:/ })
    .evaluate((segment) => getComputedStyle(segment).backgroundColor)
  expect((await remoteShare.boundingBox())!.height).toBeGreaterThan(referenceBar!.height)
  const remote = page.getByRole('region', { name: 'Remote catalog Remote copy', exact: true })
  await expect(
    remote.getByRole('link', { name: 'View 1 imported torrents from Remote copy', exact: true }),
  ).toBeVisible()
  await expect(
    remote.getByRole('button', { name: 'Identified: 1 (100%)', exact: true }),
  ).toBeVisible()
  for (const meter of [
    page.getByRole('progressbar', { name: 'Enabled remote catalogs', exact: true }),
    page.getByRole('progressbar', { name: 'Synced remote catalogs', exact: true }),
    remote.getByRole('group', { name: 'Identification breakdown for Remote copy', exact: true }),
  ]) {
    const box = await meter.boundingBox()
    expect(box).not.toBeNull()
    expect(box!.height).toBe(referenceBar!.height)
  }
  await page.setViewportSize({ width: 390, height: 844 })
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.goto('/providers')
  const imported = alpha.getByRole('link', {
    name: 'View 5 imported torrents from Alpha source',
    exact: true,
  })
  const bounds = await imported.boundingBox()
  expect(bounds).not.toBeNull()
  expect(bounds!.x).toBeGreaterThanOrEqual(0)
  expect(bounds!.x + bounds!.width).toBeLessThanOrEqual(390)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)

  const fileListReads: string[] = []
  page.on('request', (request) => {
    if (new URL(request.url()).pathname === '/api/torrents') fileListReads.push(request.url())
  })
  await page.goto('/files')
  const tabs = page.getByRole('tablist', { name: 'Files views', exact: true })
  await expect(tabs.getByRole('tab')).toHaveText(['Statistics', 'Explorer'])
  await expect(tabs.getByRole('tab', { name: 'Statistics' })).toHaveAttribute(
    'aria-selected',
    'true',
  )
  await expect(page.getByRole('link', { name: 'View imported files', exact: true })).toHaveText('7')
  const origin = page.getByRole('region', { name: 'Origin', exact: true })
  await expect(origin.locator('dd')).toHaveCount(0)
  const split = origin.getByRole('group', { name: 'File origin split', exact: true })
  await expectBarColors(split, 'blue', 'lavender')
  await expect(split.getByText('Local sources')).toBeVisible()
  await expect(
    split.getByRole('img', { name: 'Local sources: 6 (85.7%)', exact: true }),
  ).toBeVisible()
  await expect(
    split.getByRole('img', { name: 'Remote catalogs: 1 (14.3%)', exact: true }),
  ).toBeVisible()
  await expect(origin.getByRole('list').getByText('Remote catalogs')).toBeVisible()
  const files = page.getByRole('region', { name: 'Files by source', exact: true })
  const originBar = await split.boundingBox()
  const labeledFilesBar = await files
    .getByRole('group', { name: 'Files distribution by source', exact: true })
    .boundingBox()
  expect(originBar).not.toBeNull()
  expect(labeledFilesBar).not.toBeNull()
  expect(originBar!.height).toBe(labeledFilesBar!.height)
  expect(labeledFilesBar!.height).toBeGreaterThan(referenceBar!.height)
  await expect(files.getByRole('table')).toHaveCount(0)
  await expect(
    files.getByRole('button', { name: 'Alpha source: 5 (71.4%)', exact: true }),
  ).toBeVisible()
  await expect(
    files.getByRole('button', { name: 'Beta source: 1 (14.3%)', exact: true }),
  ).toBeVisible()
  const remoteSegment = files.getByRole('button', { name: 'Remote copy: 1 (14.3%)', exact: true })
  await expect(remoteSegment).toBeVisible()
  await expect(remoteSegment).toHaveCSS('background-color', remoteColor)
  const overflowLegend = files.locator('[data-slot="chart-overflow-legend"]')
  await expect(overflowLegend.getByRole('link', { name: 'Alpha source', exact: true })).toHaveCount(
    0,
  )
  const remoteLink = overflowLegend.getByRole('link', { name: 'Remote copy', exact: true })
  await expect(remoteLink).toBeVisible()
  await expect(remoteLink.locator('[aria-hidden="true"]')).toHaveCSS(
    'background-color',
    remoteColor,
  )
  expect(fileListReads).toEqual([])
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await remoteLink.click()
  await expect(page).toHaveURL(/\/sources\/files\/explorer\?provider=remote$/)
  await expect(tabs.getByRole('tab', { name: 'Explorer' })).toHaveAttribute('aria-selected', 'true')
  await expect(
    page.getByRole('link', { name: 'Remote identified release', exact: true }),
  ).toBeVisible()
  await expect(
    page.getByRole('link', { name: 'Alpha identified release', exact: true }),
  ).toHaveCount(0)
  expect(server.sourceRequests()).toBe(0)
})

test('unavailable source counts preserve source controls and retry without inventing zero totals', async ({
  page,
  server,
}) => {
  const session = await (await page.request.get('/api/session')).json()
  expect(
    (
      await page.request.put('/api/providers/example', {
        headers: { 'X-CSRF-Token': session.csrf_token, Origin: server.origin },
        data: {
          revision: '',
          json: JSON.stringify({
            version: 1,
            id: 'example',
            name: 'Example source',
            adapter: 'http_json',
            url: server.sourceURL,
            enabled: false,
          }),
        },
      })
    ).status(),
  ).toBe(200)
  let failed = true
  await page.route('**/api/source-torrent-stats', async (route) => {
    if (failed)
      await route.fulfill({
        status: 503,
        json: { error: 'Source counts are temporarily unavailable.' },
      })
    else await route.continue()
  })
  await page.goto('/providers')
  await expect(page.getByText('Counts unavailable', { exact: true })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Example source', exact: true })).toBeVisible()
  await expect(page.getByRole('link', { name: /^View \d+ imported torrents/ })).toHaveCount(0)
  failed = false
  await page.getByRole('button', { name: 'Try again', exact: true }).click()
  await expect(
    page.getByRole('link', { name: 'View 0 imported torrents from Example source', exact: true }),
  ).toBeVisible()
  await expect(page.getByText('Counts unavailable', { exact: true })).toHaveCount(0)
  expect(server.sourceRequests()).toBe(0)
})

test.describe('touch chart tooltips', () => {
  test.use({ hasTouch: true, isMobile: true, viewport: { width: 390, height: 844 } })

  test('first tap previews tooltip and second tap opens the link', async ({ page }) => {
    await page.route('**/api/providers', async (route) => {
      await route.fulfill({
        json: {
          items: [
            {
              id: 'alpha',
              name: 'Alpha source',
              adapter: 'http_json',
              enabled: true,
              valid: true,
              remote_catalog: false,
            },
            {
              id: 'beta',
              name: 'Beta source',
              adapter: 'http_json',
              enabled: true,
              valid: true,
              remote_catalog: false,
            },
          ],
        },
      })
    })
    await page.route('**/api/source-torrent-stats', async (route) => {
      await route.fulfill({
        json: {
          totals: { imported: 100, awaiting_import: 0 },
          items: [
            {
              provider_id: 'alpha',
              imported: 90,
              matched: 80,
              ambiguous: 5,
              unmatched: 5,
              pending: 0,
            },
            {
              provider_id: 'beta',
              imported: 10,
              matched: 10,
              ambiguous: 0,
              unmatched: 0,
              pending: 0,
            },
          ],
        },
      })
    })

    await page.goto('/files')
    const files = page.getByRole('region', { name: 'Files by source', exact: true })
    const origin = page.getByRole('group', { name: 'File origin split', exact: true })
    const local = origin.getByRole('img', { name: 'Local sources: 100 (100%)' })
    await expectBarColors(origin, 'blue')
    await expect(local.getByText('Local sources')).toBeVisible()
    const distribution = files.getByRole('group', { name: 'Files distribution by source' })
    expect((await origin.boundingBox())!.height).toBe((await distribution.boundingBox())!.height)
    await local.tap()
    await expect(page.getByRole('tooltip')).toContainText('of 100 imported files')
    await page.getByText('Imported files', { exact: true }).tap()
    await expect(page.getByRole('tooltip')).toHaveCount(0)

    const alphaSegment = files.getByRole('button', { name: 'Alpha source: 90 (90%)', exact: true })
    await alphaSegment.tap()
    await expect(page).toHaveURL(/\/sources\/files\/statistics$/)
    await expect(page.getByRole('tooltip')).toContainText('Tap again to open')

    await page.getByText('Imported files', { exact: true }).tap()
    await expect(page.getByRole('tooltip')).toHaveCount(0)

    const betaLink = files
      .locator('[data-slot="chart-overflow-legend"]')
      .getByRole('link', { name: 'Beta source', exact: true })
    await betaLink.tap()
    await expect(page).toHaveURL(/\/sources\/files\/statistics$/)
    await expect(page.getByRole('tooltip')).toContainText('Beta source')

    await betaLink.tap()
    await expect(page).toHaveURL(/\/sources\/files\/explorer\?provider=beta$/)
  })
})
