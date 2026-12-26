import { expectBarColors } from './chart-colors'
import { openDisclosure } from './disclosures'
import { test, expect } from './fixtures'
import pg from 'pg'

test('statistics are the first view, settings contain configuration and statuses share semantic colors', async ({
  page,
  server,
}) => {
  const session = await (await page.request.get('/api/session')).json()
  const headers = { 'X-CSRF-Token': session.csrf_token, Origin: server.origin }
  expect(
    (
      await page.request.put('/api/providers/statistics-fixture', {
        headers,
        data: {
          revision: '',
          json: JSON.stringify({
            version: 1,
            id: 'statistics-fixture',
            name: 'Statistics fixture',
            adapter: 'http_json',
            url: server.sourceURL,
            enabled: false,
          }),
        },
      })
    ).status(),
  ).toBe(200)
  const config = (await (await page.request.get('/api/aiosources')).json()).config
  expect(
    (
      await page.request.put('/api/aiosources/config', {
        headers,
        data: { ...config, auto_match: false },
      })
    ).status(),
  ).toBe(204)
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(
      `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES ('statistics-fixture','one','{"title":"Statistics release"}')`,
    )
  } finally {
    await db.end()
  }

  for (const [base, heading, statistic] of [
    ['/sources/indexers/torrents', 'Torrents', 'Imported torrents'],
    ['/metadata/catalogs/videos', 'Videos', 'Catalog entries'],
    ['/metadata/catalogs/games', 'Games', 'Catalog entries'],
    ['/metadata/catalogs/software', 'Software', 'Applications'],
    ['/metadata/catalogs/music', 'Music', 'Stored records'],
    ['/metadata/catalogs/books', 'Books', 'Stored records'],
    ['/debrid', 'Debrid', 'Configured services'],
  ]) {
    await page.goto(`${base}/statistics`)
    const views = page.getByRole('tablist', { name: `${heading} views`, exact: true })
    await expect(views.getByRole('tab')).toHaveText(['Statistics', 'Settings', 'History'])
    await expect(views.getByRole('tab', { name: 'Statistics', exact: true })).toHaveAttribute(
      'aria-selected',
      'true',
    )
    await expect(views.locator('svg[aria-hidden="true"]')).toHaveCount(3)
    await expect(page.getByText(statistic, { exact: true }).first()).toBeVisible()
    if (base === '/sources/indexers/torrents') {
      const local = page.getByRole('group', { name: 'Imported torrents across local sources' })
      await expect(local.getByText('Statistics fixture', { exact: true })).toBeVisible()
      const slots = page.getByRole('progressbar', { name: 'Import slots across all sources' })
      await expect(slots).toHaveAttribute('aria-valuenow', '0')
      expect((await local.boundingBox())!.height).toBeGreaterThan(
        (await slots.boundingBox())!.height,
      )
      await expect(page.getByRole('region', { name: 'Source filters', exact: true })).toHaveCount(0)
    }
    await views.getByRole('tab', { name: 'Settings', exact: true }).click()
    await expect(page).toHaveURL(server.origin + base + '/settings')
    await expect(page.getByText(statistic, { exact: true })).toHaveCount(0)
    if (base === '/sources/indexers/torrents') {
      await expect(page.getByRole('region', { name: 'Source filters', exact: true })).toBeVisible()
    }
    await expect(page.locator('[role="tabpanel"] header .page-description')).toHaveCount(0)
    await expect(page.getByRole('heading', { name: 'Settings', exact: true })).toHaveCount(0)
    await views.getByRole('tab', { name: 'History', exact: true }).click()
    await expect(page.getByRole('heading', { name: 'History', exact: true })).toHaveCount(0)
    await expect(page.locator('[role="tabpanel"] header p')).toHaveCount(0)
  }
  await page.goto('/providers/settings')
  const source = page.getByRole('region', { name: 'Source Statistics fixture', exact: true })
  await expect(
    source.getByRole('switch', { name: 'Enable Statistics fixture', exact: true }),
  ).toBeVisible()
  await expect(source.getByText('Enabled', { exact: true })).toHaveCount(0)
  await expect(source.getByText('Disabled', { exact: true })).toHaveCount(0)
  await page.goto('/health')
  await expect(
    page.getByRole('heading', { name: 'PostgreSQL database', exact: true }),
  ).toBeVisible()
  await expect(page.getByText('Available', { exact: true })).toHaveCount(0)
  await page.goto('/security/limits')
  await expect(
    page.getByRole('switch', { name: 'Two-step verification', exact: true }),
  ).toHaveCount(0)
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/providers')
  await expect(
    page.getByRole('link', {
      name: 'View 1 imported torrents from Statistics fixture',
      exact: true,
    }),
  ).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  if (process.env.QA_DIRECTORY)
    await page.screenshot({ path: `${process.env.QA_DIRECTORY}/statistics-mobile.png` })
})

test('catalog bars show record totals separately from icon and cover coverage', async ({
  page,
  server,
}) => {
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(`
      UPDATE aiosources.sw_sync_state SET works=75,icons=60,nvd_entries=90,winget_entries=9,homebrew_entries=1,
        icons_indexed=80,winget_icons_indexed=52,caskflow_icons_indexed=20,wikidata_icons_indexed=8;
      UPDATE aiosources.igdb_state SET works=100,main_games=70,dlc=15,expansions=10;
      UPDATE aiosources.mb_state SET works=20,releases=50,artists=24,labels=6,covers=15;
    `)
  } finally {
    await db.end()
  }

  await page.goto('/metadata/catalogs/software/statistics')
  const sources = page.getByRole('region', { name: 'Source entries' })
  await expect(sources.locator('dd')).toHaveText(['100'])
  const software = sources.getByRole('group', { name: 'Software source entries breakdown' })
  await expectBarColors(software, 'blue', 'lavender', 'mint')
  await expect(software.getByText('NVD CPE entries')).toBeVisible()
  await expect(software.getByRole('img', { name: 'WinGet packages: 9 (9%)' })).toBeVisible()
  const casks = sources.getByRole('list').getByRole('img', { name: 'Homebrew Casks: 1 (1%)' })
  await casks.focus()
  await expect(page.getByRole('tooltip')).toContainText('of 100 total entries')
  const icons = page.getByRole('progressbar', { name: 'Software icon coverage' })
  await expect(icons).toHaveAttribute('aria-valuemax', '75')
  expect((await software.boundingBox())!.height).toBeGreaterThan(
    (await icons.boundingBox())!.height,
  )

  await openDisclosure(page, 'Import details')
  const indexed = page.getByRole('group', { name: 'Indexed icons by source' })
  await expectBarColors(indexed, 'lavender', 'mint', 'peach')
  await expect(indexed.getByRole('img', { name: 'WinGet: 52 (65%)' })).toBeVisible()
  await expect(indexed.getByRole('img', { name: 'CaskFlow: 20 (25%)' })).toBeVisible()
  await expect(indexed.getByRole('img', { name: 'Wikidata: 8 (10%)' })).toBeVisible()
  await expect(indexed.getByText('WinGet', { exact: true })).toBeVisible()

  await page.goto('/metadata/catalogs/games/statistics')
  const games = page.getByRole('group', { name: 'Game catalog by type' })
  await expectBarColors(games, 'blue', 'lavender', 'mint', 'neutral')
  await expect(games.getByText('Main games', { exact: true })).toBeVisible()
  for (const label of [
    'Main games: 70 (70%)',
    'DLC: 15 (15%)',
    'Expansions: 10 (10%)',
    'Other: 5 (5%)',
  ])
    await expect(games.getByRole('img', { name: label })).toBeVisible()

  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/metadata/catalogs/music/statistics')
  const overview = page.getByRole('region', { name: 'Catalog overview' })
  await expect(overview.locator('dt')).toHaveText(['Stored records', 'Cover Art Archive covers'])
  await expect(overview.locator('dt + dd')).toHaveText(['100', '15'])
  const music = overview.getByRole('group', { name: 'Stored MusicBrainz records' })
  await expectBarColors(music, 'blue', 'lavender', 'mint', 'peach')
  await expect(music.getByRole('img')).toHaveCount(4)
  await expect(music.getByRole('img', { name: 'Release groups: 20 (20%)' })).toBeVisible()
  await expect(music.getByRole('img', { name: 'Artists: 24 (24%)' })).toBeVisible()
  await expect(music.getByRole('img', { name: 'Labels: 6 (6%)' })).toBeVisible()
  await expect(music.getByText('Releases', { exact: true })).toBeVisible()
  await music.getByRole('img', { name: 'Releases: 50 (50%)' }).hover()
  await expect(page.getByRole('tooltip')).toContainText('of 100 stored records')
  const covers = overview.getByRole('progressbar', { name: 'Cover art coverage' })
  await expect(covers).toHaveAttribute('aria-valuemax', '20')
  expect((await music.boundingBox())!.height).toBeGreaterThan((await covers.boundingBox())!.height)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
})

test('Stremio charts count requests once and open the matching history filters', async ({
  page,
  server,
}) => {
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(`
      INSERT INTO aiosources.stremio_requests(created_at,media_type,resource,duration_ms,outcome,matched,eligible,invalid_hash,wrong_episode,private_unavailable,file_unavailable,returned,truncated,results,origin,kind)
      SELECT now(),'movie','imdb:tt1234567',25,outcome,0,0,0,0,0,0,returned,true,'[]',origin,kind
      FROM (VALUES
        ('stream','private','results',12),('manifest','public','results',0),
        ('stream','private','empty',0),('playback','public','pending',0),
        ('playback','public','failed',0),
        ('stream','trusted','busy',0)
      ) AS fixture(kind,origin,outcome,returned)`)
  } finally {
    await db.end()
  }
  const path = '/connections/stremio/statistics'
  await page.goto(path)
  const status = page.getByRole('group', { name: 'Stremio request outcomes' })
  await expect(page.getByRole('region', { name: 'Request outcomes' }).locator('dd')).toHaveText([
    '2',
    '1',
    '2',
    '1',
  ])
  await expect(page.getByRole('region', { name: 'Performance' }).locator('dd').first()).toHaveText(
    '12',
  )
  await expect(status.getByRole('button', { name: 'Completed: 2 (33.3%)' })).toBeVisible()
  await expect(status.getByRole('button', { name: 'Pending: 1 (16.7%)' })).toBeVisible()
  const origin = page.getByRole('group', { name: 'Stremio requests by installation' })
  const kind = page.getByRole('group', { name: 'Stremio requests by type' })
  await expectBarColors(origin, 'blue', 'lavender', 'mint')
  await expectBarColors(kind, 'blue', 'lavender', 'mint')
  await expect(status.locator('[data-segment-id="results"]')).toHaveCSS(
    'background-color',
    'rgb(110, 231, 183)',
  )
  await expect(origin.getByText('Private', { exact: true })).toBeVisible()
  await expect(page.getByText(/^6 requests since /)).toBeVisible()
  await expect(kind.getByText('Playback', { exact: true })).toBeVisible()
  for (const bar of [origin, kind])
    expect((await bar.boundingBox())!.height).toBeGreaterThan((await status.boundingBox())!.height)
  await origin.getByRole('button', { name: 'Public installation: 3 (50%)' }).click()
  await expect(page).toHaveURL(/history\?origin=public$/)
  await expect(page.locator('main tbody tr')).toHaveCount(3)
  await page.goto('/connections/stremio/history?origin=trusted')
  await page.locator('main tbody tr').getByRole('link').first().click()
  await expect(page.getByText(/This limit is fixed/)).toBeVisible()
  await expect(page.getByText(/Trusted installation/)).toBeVisible()
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto(path)
  await expect(kind).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await kind.getByRole('button', { name: 'Manifest: 1 (16.7%)' }).click()
  await expect(page).toHaveURL(/history\?kind=manifest$/)
  await expect(page.locator('main tbody tr')).toHaveCount(1)

  // With no stream requests, Manifest is the first visible category.
  await page.route('**/api/stremio/statistics', async (route) => {
    const response = await route.fetch()
    await route.fulfill({ response, json: { ...(await response.json()), stream_requests: 0 } })
  })
  await page.goto(path)
  await expectBarColors(kind, 'blue', 'lavender')
  await expect(kind.locator('[data-slot="chart-segment"]').first()).toHaveAttribute(
    'data-segment-id',
    'manifest',
  )
})

test('the Statistics tab preserves unsaved settings until an explicit discard', async ({
  page,
}) => {
  await page.goto('/metadata/videos/settings')
  await openDisclosure(page, 'Automatic updates')
  const interval = page.getByLabel('Information update interval (minutes)', { exact: true })
  const original = await interval.inputValue()
  const changed = original === '30' ? '45' : '30'
  await interval.fill(changed)
  await page.getByRole('tab', { name: 'Statistics', exact: true }).click()
  const prompt = page.getByRole('alertdialog')
  await prompt.getByRole('button', { name: 'Keep editing', exact: true }).click()
  await expect(interval).toHaveValue(changed)
  await page.getByRole('tab', { name: 'Statistics', exact: true }).click()
  await prompt.getByRole('button', { name: 'Discard changes', exact: true }).click()
  await expect(page).toHaveURL(/\/metadata\/catalogs\/videos\/statistics$/)
  await page.getByRole('tab', { name: 'Settings', exact: true }).click()
  await expect(interval).toHaveValue(original)
})

test('debrid statistics summarize shared observations without counting them as unique torrents', async ({
  page,
}) => {
  await page.route('**/api/debrid/statistics', (route) =>
    route.fulfill({
      json: {
        items: [
          {
            service: 'alldebrid',
            cached: 30,
            uncached: 10,
            last_checked: '',
            checks: { cached: 3, uncached: 2, last_checked: null },
          },
          {
            service: 'torbox',
            cached: 20,
            uncached: 40,
            last_checked: '',
            checks: { cached: 1, uncached: 4, last_checked: null },
          },
        ],
      },
    }),
  )
  await page.goto('/debrid')
  const shared = page.getByRole('region', { name: 'Reusable cache', exact: true })
  await expect(shared.locator('dd')).toHaveText(['50', '50'])
  await expect(shared.getByRole('img', { name: 'Cached: 50 (50%)', exact: true })).toBeVisible()
  await expect(shared.getByRole('img', { name: 'Not cached: 50 (50%)', exact: true })).toBeVisible()
  const accounts = page.getByRole('region', { name: 'Instance accounts', exact: true })
  await expect(accounts).toContainText('Account checks10')
  const statistics = page.getByRole('region', { name: 'Availability checks', exact: true })
  await expect(statistics.getByRole('heading', { level: 3 })).toHaveText(['AllDebrid', 'TorBox'])
  const allDebrid = statistics
    .locator('section')
    .filter({ has: page.getByRole('heading', { name: 'AllDebrid', exact: true }) })
  await expect(allDebrid).toContainText('Account checks')
  await expect(allDebrid).toContainText('Reusable cache')
  await expect(allDebrid).not.toContainText('Last check:')
  const observedGroup = allDebrid.getByRole('group', {
    name: 'AllDebrid account checks',
    exact: true,
  })
  await expect(
    observedGroup.getByRole('img', { name: 'Cached: 3 (60%)', exact: true }),
  ).toBeVisible()
  await expect(
    observedGroup.getByRole('img', { name: 'Not cached: 2 (40%)', exact: true }),
  ).toBeVisible()
  const reusableGroup = allDebrid.getByRole('group', {
    name: 'AllDebrid reusable cache',
    exact: true,
  })
  await expect(
    reusableGroup.getByRole('img', { name: 'Cached: 30 (75%)', exact: true }),
  ).toBeVisible()
  await expect(
    reusableGroup.getByRole('img', { name: 'Not cached: 10 (25%)', exact: true }),
  ).toBeVisible()
  const sharedBar = await shared
    .getByRole('group', { name: 'Reusable cache ratio', exact: true })
    .boundingBox()
  const statusPill = await accounts
    .getByRole('group', { name: 'Configured debrid services', exact: true })
    .locator('[data-slot="status-pill"]')
    .first()
    .boundingBox()
  const providerObservedBar = await observedGroup.boundingBox()
  const providerReusableBar = await reusableGroup.boundingBox()
  expect(sharedBar).not.toBeNull()
  expect(statusPill).not.toBeNull()
  expect(providerObservedBar).not.toBeNull()
  expect(providerReusableBar).not.toBeNull()
  expect(statusPill!.height).toBe(sharedBar!.height)
  expect(providerObservedBar!.height).toBe(sharedBar!.height)
  expect(providerReusableBar!.height).toBe(sharedBar!.height)
})
