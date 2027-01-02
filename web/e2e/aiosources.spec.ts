import { openDisclosure } from './disclosures'
import { test, expect, createStremioAccess, saveSettings } from './fixtures'
import pg from 'pg'
import type { Page } from '@playwright/test'

async function expectMaintenanceFooter(page: Page) {
  const maintenance = page.locator('details#maintenance')
  await expect(maintenance).toHaveCount(1)
  await expect(maintenance.locator('xpath=ancestor::details')).toHaveCount(0)
  await expect(
    maintenance.locator('xpath=..').locator(':scope > :last-child > summary'),
  ).toHaveText('Maintenance')
}

test('metadata configuration persists and missing information explains disabled actions', async ({
  page,
}) => {
  const statisticsRequests: string[] = []
  page.on('request', (request) => {
    if (new URL(request.url()).pathname === '/api/aiosources')
      statisticsRequests.push(request.url())
  })
  await page.goto('/metadata/videos/settings')
  await expect(page.getByRole('heading', { name: 'Videos', exact: true, level: 1 })).toBeVisible()
  await expectMaintenanceFooter(page)
  await expect(
    page.getByLabel('Automatically update film & series information', { exact: true }),
  ).toBeChecked()
  await expect(page.getByLabel('Automatically identify torrents', { exact: true })).toHaveCount(0)
  await openDisclosure(page, 'Manual actions')
  await expect(
    page.getByText('Choose a TMDB read access token above to update film & series information.'),
  ).toBeVisible()
  await expect(
    page.getByRole('button', { name: 'Update film & series information', exact: true }),
  ).toBeDisabled()
  const configuration = page.getByRole('form', { name: 'Videos automatic updates', exact: true })
  await expect(page.getByLabel('TMDB requests per second', { exact: true })).toHaveValue('35')
  await openDisclosure(page, 'Request limits')
  await page.getByLabel('TMDB requests per second', { exact: true }).fill('20')
  await openDisclosure(page, 'Automatic updates')
  await page.getByLabel('Information update interval (minutes)', { exact: true }).fill('30')
  await saveSettings(configuration, '/api/aiosources/config')
  const requests = page.getByRole('form', { name: 'Videos request limits', exact: true })
  await saveSettings(requests, '/api/aiosources/config')
  await page.reload()
  await expect(
    page.getByLabel('Information update interval (minutes)', { exact: true }),
  ).toHaveValue('30')
  await expect(page.getByLabel('TMDB requests per second', { exact: true })).toHaveValue('20')
  await page.goto('/metadata/identification/settings')
  await expect(page.getByLabel('Automatically identify torrents', { exact: true })).toBeChecked()
  await expect(page.getByLabel('Identification interval (seconds)', { exact: true })).toHaveValue(
    '30',
  )
  await openDisclosure(page, 'Automatic updates')
  await page.getByLabel('Identification interval (seconds)', { exact: true }).fill('90')
  const identification = page.getByRole('form', {
    name: 'Identification automatic updates',
    exact: true,
  })
  await saveSettings(identification, '/api/aiosources/config')
  await page.reload()
  await expect(page.getByLabel('Identification interval (seconds)', { exact: true })).toHaveValue(
    '90',
  )
  await openDisclosure(page, 'Automatic updates')
  await page.getByLabel('Identification interval (seconds)', { exact: true }).fill('4')
  await expect(identification.getByRole('alert')).toHaveText(
    'Enter a whole number between 5 and 86,400.',
  )
  await expect(identification.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()
  await page.getByLabel('Identification interval (seconds)', { exact: true }).fill('5')
  await saveSettings(identification, '/api/aiosources/config')
  expect(
    (await (await page.request.get('/api/aiosources/controls')).json()).config.match_seconds,
  ).toBe(5)
  await openDisclosure(page, 'Manual actions')
  await expect(page.getByRole('button', { name: 'Identify torrents' })).toBeDisabled()
  await expect(
    page.getByText('Import an information catalog before identifying torrents.', { exact: true }),
  ).toBeVisible()
  await expect(page.getByRole('alert')).toHaveCount(0)
  expect(statisticsRequests).toHaveLength(0)
  if (process.env.QA_DIRECTORY) {
    for (const width of [1440, 390]) {
      await page.setViewportSize({ width, height: 1000 })
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
        true,
      )
      await page.screenshot({
        path: `${process.env.QA_DIRECTORY}/metadata-settings-${width}.png`,
        fullPage: true,
      })
    }
  }
})

test('metadata automation persists schedules, retry dates and manual choices without duplicate status cards', async ({
  page,
  server,
}) => {
  await page.goto('/metadata/videos/settings')
  await expect(page.getByText('Manual actions', { exact: true })).toBeVisible()
  await expect(page.locator('summary', { hasText: /^Advanced$/ })).toHaveCount(0)
  await expect(
    page.getByRole('button', { name: 'Update film & series information', exact: true }),
  ).toHaveCount(0)
  const session = await (await page.request.get('/api/session')).json()
  const headers = { 'X-CSRF-Token': session.csrf_token, Origin: server.origin }
  expect(
    (
      await page.request.put('/api/secrets/tmdb_schedule_fixture', {
        headers,
        data: { revision: 0, value: 'synthetic-never-sent-token' },
      })
    ).status(),
  ).toBe(204)
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    // Publish a recent completion before configuring the synthetic token, so
    // enabling automation cannot make an external metadata request.
    await db.query('UPDATE aiosources.tmdb_state SET last_sync=now(),changes_through=now()')
    const current = await (await page.request.get('/api/aiosources')).json()
    expect(
      (
        await page.request.put('/api/aiosources/config', {
          headers,
          data: { ...current.config, tmdb_secret: 'tmdb_schedule_fixture' },
        })
      ).status(),
    ).toBe(204)
    await page.reload()
    const scheduled = await (await page.request.get('/api/aiosources')).json()
    expect(scheduled.automation.updates).toBe('scheduled')
    expect(new Date(scheduled.automation.next_update).getTime()).toBeGreaterThan(Date.now())
    await expect(
      page.getByRole('heading', { name: 'Film & series information', exact: true }),
    ).toHaveCount(0)
    await expect(
      page.getByRole('heading', { name: 'Torrent identification', exact: true }),
    ).toHaveCount(0)
    const form = page.getByRole('form', { name: 'Videos configuration', exact: true })
    await page
      .getByLabel('Automatically update film & series information', { exact: true })
      .uncheck()
    await saveSettings(form, '/api/aiosources/config')
    expect((await (await page.request.get('/api/aiosources')).json()).automation.updates).toBe(
      'disabled',
    )
    await page.reload()
    await expect(
      page.getByLabel('Automatically update film & series information', { exact: true }),
    ).not.toBeChecked()
    await page.getByLabel('Automatically update film & series information', { exact: true }).check()
    await saveSettings(form, '/api/aiosources/config')
    await db.query(
      "UPDATE aiosources.tmdb_state SET retry_at=now()+INTERVAL '5 minutes',sync_failures=2,error='Information update failed. Committed progress is preserved.'",
    )
    await page.reload()
    const retry = await (await page.request.get('/api/aiosources')).json()
    expect(retry.automation.updates).toBe('retry')
    await expect(page.getByRole('alert')).toHaveCount(0)
    await openDisclosure(page, 'Manual actions')
    await expect(
      page.getByRole('status').filter({ hasText: 'Committed progress is preserved.' }),
    ).toBeVisible()
    await expect(page.getByRole('link', { name: 'View history', exact: true })).toBeVisible()
    await page.setViewportSize({ width: 390, height: 844 })
    await expect(
      page.getByLabel('Information update interval (minutes)', { exact: true }),
    ).toBeHidden()
    await openDisclosure(page, 'Automatic updates')
    await expect(
      page.getByLabel('Information update interval (minutes)', { exact: true }),
    ).toBeVisible()
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  } finally {
    await db.end()
  }
})

test('information recovery and schedules stay consistent without asking to erase an existing catalog', async ({
  page,
  server,
}) => {
  const session = await (await page.request.get('/api/session')).json()
  const headers = { 'X-CSRF-Token': session.csrf_token, Origin: server.origin }
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(`UPDATE aiosources.tmdb_state SET last_sync=now()-interval '20 days',changes_through=now()-interval '20 days',applied_through=now()-interval '20 days';
      UPDATE aiosources.ol_import_state SET complete=TRUE,data_complete=TRUE,last_sync=now();
      UPDATE aiosources.ol_changes_state SET bootstrap_complete=TRUE,changes_through=now(),checked_at=now(),retry_at=now()+interval '1 hour';`)
    expect(
      (
        await page.request.put('/api/secrets/information_recovery_fixture', {
          headers,
          data: { revision: 0, value: 'synthetic-never-sent-token' },
        })
      ).status(),
    ).toBe(204)
    const current = await (await page.request.get('/api/aiosources/controls')).json()
    expect(
      (
        await page.request.put('/api/aiosources/config', {
          headers,
          data: {
            ...current.config,
            auto_sync: false,
            tmdb_secret: 'information_recovery_fixture',
            openlibrary_enabled: true,
          },
        })
      ).status(),
    ).toBe(204)
    await page.goto('/metadata')
    await expect(page.getByText('Recovery pending', { exact: true })).toBeVisible()
    await expect(page.getByText('Changes applied through', { exact: true })).toBeVisible()
    await expect(page.getByText('Authors', { exact: true })).toHaveCount(0)
    await page.goto('/metadata/books')
    await expect(page.getByText('Changes applied through', { exact: true })).toBeVisible()
    await expect(page.getByText('Next automatic update', { exact: true })).toBeVisible()
    const status = await (await page.request.get('/api/aiosources')).json()
    expect(status.recovery_required).toBe(true)
    expect(new Date(status.books.next_update).getTime() - Date.now()).toBeGreaterThan(50 * 60_000)
    await expect(page.getByRole('alert')).toHaveCount(0)
    await page.goto('/metadata/videos/settings')
    await openDisclosure(page, 'Manual actions')
    await expect(
      page.getByRole('status').filter({ hasText: 'Video information needs recovery.' }),
    ).toBeVisible()
    await expect(
      page.getByRole('button', { name: 'Update film & series information', exact: true }),
    ).toBeEnabled()
    await page.setViewportSize({ width: 390, height: 844 })
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  } finally {
    await db.end()
  }
})

test('Stremio manifest works without admin cookies and replacement revokes the previous token', async ({
  page,
  server,
}) => {
  const access = await createStremioAccess(page)
  await page.goto('/addon/settings')
  await expect(page.getByRole('heading', { name: 'Stremio', exact: true })).toBeVisible()
  await expect(page.getByText('Legacy installation', { exact: true })).toHaveCount(0)
  await expect(page.locator('summary', { hasText: /^Maintenance$/ })).toHaveCount(0)
  const original = access.manifestURL
  const manifest = await page.request.get(original, { headers: { Cookie: '' } })
  expect(manifest.status()).toBe(200)
  expect((await manifest.json()).name).toBe('AIOSources · Test installation')
  const streamURL = original.replace('manifest.json', 'stream/movie/tt1234567.json')
  expect((await (await page.request.get(streamURL)).json()).streams).toEqual([])
  const card = page.getByRole('region', { name: 'Access Test installation', exact: true })
  await card.getByRole('button', { name: 'Replace installation key', exact: true }).click()
  await page
    .getByRole('alertdialog')
    .getByRole('button', { name: 'Replace installation key', exact: true })
    .click()
  const manifestField = page.getByLabel('Manifest URL', { exact: true })
  await expect(manifestField).toBeVisible()
  const updated = await manifestField.inputValue()
  expect(updated).not.toBe(original)
  expect((await page.request.get(original)).status()).toBe(401)
  expect((await page.request.get(updated, { headers: { Cookie: '' } })).status()).toBe(200)
  expect(new URL(updated).origin).toBe(server.origin)
})

test('debrid settings validate, persist and expose no default trackers', async ({ page }) => {
  await page.goto('/debrid/settings')
  await expect(page.getByRole('heading', { name: 'Debrid', exact: true, level: 1 })).toBeVisible()
  await expectMaintenanceFooter(page)
  await expect(page.getByLabel('AllDebrid API key', { exact: true })).toHaveValue('')
  await expect(page.getByLabel('TorBox API key', { exact: true })).toHaveValue('')
  const configuration = page.getByRole('form', { name: 'Cache availability', exact: true })
  await openDisclosure(page, 'Cache availability')
  await page.getByLabel('Cache validity (minutes)', { exact: true }).fill('1440')
  await saveSettings(configuration, '/api/aiosources/config')
  await page.reload()
  await expect(page.getByLabel('Cache validity (minutes)', { exact: true })).toHaveValue('1440')
  await expect(page.getByLabel('Stream response timeout (seconds)', { exact: true })).toHaveCount(0)
  await expect(page.getByRole('alert')).toHaveCount(0)
  const sources = await (await page.request.get('/api/providers')).json()
  expect(sources.items).toEqual([])
})

test('uncached results are rechecked after a share of the release age or a fixed time', async ({
  page,
}) => {
  await page.goto('/debrid/settings')
  const configuration = page.getByRole('form', { name: 'Cache availability', exact: true })
  const mode = configuration.getByLabel('Recheck uncached results', { exact: true })
  const share = configuration.getByLabel('Share of the release age (%)', { exact: true })
  const minutes = configuration.getByLabel('Uncached result validity (minutes)', { exact: true })
  const saved = async () => {
    const { config } = await (await page.request.get('/api/aiosources')).json()
    return [config.uncached_mode, config.uncached_percent, config.uncached_minutes]
  }
  await openDisclosure(page, 'Cache availability')
  await expect(mode).toHaveValue('release_age')
  await expect(share).toHaveValue('1')
  await expect(minutes).toHaveCount(0)
  await share.fill('5')
  await saveSettings(configuration, '/api/aiosources/config')
  expect(await saved()).toEqual(['release_age', 5, 15])
  // An invalid number must not block the form once its field is hidden.
  await openDisclosure(page, 'Cache availability')
  await share.fill('0')
  await expect(configuration.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()
  await mode.selectOption('fixed')
  await expect(share).toHaveCount(0)
  await expect(minutes).toHaveValue('15')
  await minutes.fill('90')
  await saveSettings(configuration, '/api/aiosources/config')
  expect(await saved()).toEqual(['fixed', 5, 90])
  await page.reload()
  await openDisclosure(page, 'Cache availability')
  await expect(mode).toHaveValue('fixed')
  await expect(minutes).toHaveValue('90')
  for (const width of [1100, 320]) {
    await page.setViewportSize({ width, height: 1000 })
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
    if (process.env.QA_DIRECTORY)
      await page.screenshot({
        path: `${process.env.QA_DIRECTORY}/uncached-results-${width}.png`,
        fullPage: true,
      })
  }
})

test('private playback saves independently and fields have space below their labels', async ({
  page,
  server,
}) => {
  await page.goto('/providers/new')
  await page.getByRole('button', { name: 'Use JSON', exact: true }).click()
  await page.getByLabel('Import a source JSON definition', { exact: true }).setInputFiles({
    name: 'synthetic-private-source.json',
    mimeType: 'application/json',
    buffer: Buffer.from(
      JSON.stringify({
        version: 1,
        id: 'private-playback',
        name: 'Synthetic private source',
        adapter: 'http_json',
        url: server.sourceURL,
        enabled: false,
      }),
    ),
  })
  await page.getByRole('button', { name: 'Replace editor content', exact: true }).click()
  await page.getByRole('button', { name: 'Visual stages', exact: true }).click()
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(page).toHaveURL(/\/sources\/indexers\/torrents\/settings\/private-playback$/)
  await page.goto('/secrets')
  const announce = 'https://tracker.example/synthetic%2Fkey/announce?source=one'
  for (const [name, value] of [
    ['private_announce_url', announce],
    ['invalid_announce_url', 'synthetic-key'],
  ]) {
    await page
      .locator('.page-heading')
      .getByRole('button', { name: 'Create secret', exact: true })
      .click()
    const dialog = page.getByRole('dialog')
    await dialog.getByLabel('Reference name', { exact: true }).fill(name)
    await dialog.getByLabel('Secret value', { exact: true }).fill(value)
    await dialog.getByRole('button', { name: 'Create secret', exact: true }).click()
    await expect(dialog).toHaveCount(0)
  }
  await page.goto('/debrid/settings')
  const configuration = page.getByRole('form', { name: 'Cache availability', exact: true })
  const playback = page.getByRole('form', { name: 'Announce URLs', exact: true })
  const source = page.locator('div.border-t').filter({
    has: page.getByRole('heading', { name: 'Synthetic private source', exact: true }),
  })
  await expect(source.getByRole('switch', { name: 'Private source' })).toBeChecked()
  const selector = source.getByLabel('Announce URL secret', { exact: true })
  const stored = await (await page.request.get('/api/aiosources')).json()
  // Invalid fields in the separate configuration form cannot prevent saving
  // playback settings, and its draft must never be published by that save.
  await openDisclosure(page, 'Cache availability')
  await page.getByLabel('Cache validity (minutes)', { exact: true }).fill('0')
  await selector.selectOption('invalid_announce_url')
  await playback.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(playback.getByRole('alert')).toHaveCount(1)
  await expect(configuration.getByRole('alert')).toHaveText(
    'Enter a whole number between 5 and 43,200.',
  )
  await openDisclosure(page, 'Cache availability')
  await page.getByLabel('Cache validity (minutes)', { exact: true }).fill('1')
  await expect(playback.getByRole('alert')).toHaveCount(1)
  await openDisclosure(page, 'Cache availability')
  await page.getByLabel('Cache validity (minutes)', { exact: true }).fill('0')
  await expect(selector).toHaveValue('invalid_announce_url')
  await expect(page.getByLabel('Cache validity (minutes)', { exact: true })).toHaveValue('0')
  await selector.selectOption('')
  await expect(playback.getByRole('alert')).toHaveCount(0)
  await expect(selector).toHaveValue('')
  await expect(page.getByLabel('Cache validity (minutes)', { exact: true })).toHaveValue('0')
  await selector.selectOption('private_announce_url')
  await expect(configuration.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()
  await saveSettings(playback, '/api/aiosources/config')
  await expect(page.getByLabel('Cache validity (minutes)', { exact: true })).toHaveValue('0')
  expect((await (await page.request.get('/api/aiosources')).json()).config.cache_minutes).toBe(
    stored.config.cache_minutes,
  )
  // Saving the other form keeps a pending source edit intact and unpublished.
  await openDisclosure(page, 'Cache availability')
  await page.getByLabel('Cache validity (minutes)', { exact: true }).fill('1500')
  await source.getByRole('switch', { name: 'Private source' }).uncheck()
  await saveSettings(configuration, '/api/aiosources/config')
  await expect(source.getByRole('switch', { name: 'Private source' })).not.toBeChecked()
  await expect(playback.getByRole('button', { name: 'Save', exact: true })).toBeEnabled()
  const independent = await (await page.request.get('/api/aiosources')).json()
  expect(independent.config.cache_minutes).toBe(1500)
  expect(independent.config.trackers['private-playback'].private).toBe(true)
  await source.getByRole('switch', { name: 'Private source' }).check()
  await expect(source.getByRole('switch', { name: 'Private source' })).toBeChecked()
  await expect(page.getByLabel('Cache validity (minutes)', { exact: true })).toHaveValue('1500')
  // The playback draft can save again against the refreshed revision.
  await source.getByRole('switch', { name: 'Private source' }).uncheck()
  await saveSettings(playback, '/api/aiosources/config')
  expect(
    (await (await page.request.get('/api/aiosources')).json()).config.trackers['private-playback']
      .private,
  ).toBe(false)
  // The private URL can hold a passkey: the public source starts without it.
  await expect(selector).toBeEnabled()
  await expect(selector).toHaveValue('')
  await source.getByRole('switch', { name: 'Private source' }).check()
  await expect(selector).toHaveValue('')
  await selector.selectOption('private_announce_url')
  await saveSettings(playback, '/api/aiosources/config')
  await page.reload()
  await expect(selector).toHaveValue('private_announce_url')
  await expect(page.getByLabel('Announce URL (without passkey)', { exact: true })).toHaveCount(0)
  await expect(page.getByLabel('Passkey secret', { exact: true })).toHaveCount(0)
  const response = await page.request.get('/api/aiosources')
  const body = await response.text()
  expect(body).not.toContain(announce)
  expect(body).not.toContain('synthetic%2Fkey')
  expect(JSON.parse(body).config.trackers['private-playback']).toEqual({
    private: true,
    announce_secret: 'private_announce_url',
  })
  const assertSpacing = async (id: string) => {
    const label = page.locator(`label[for="${id}"]`)
    const field = page.locator(`[id="${id}"]`)
    await expect(label).toBeVisible()
    await expect(field).toBeVisible()
    // An opening dialog scales its children briefly. Check the settled layout,
    // while still failing if the actual label/field spacing is too small.
    await expect
      .poll(async () => {
        const [labelBox, fieldBox] = await Promise.all([label.boundingBox(), field.boundingBox()])
        return labelBox && fieldBox ? fieldBox.y - (labelBox.y + labelBox.height) : 0
      })
      .toBeGreaterThanOrEqual(6)
  }
  await assertSpacing('announce-private-playback')
  await openDisclosure(page, 'Cache availability')
  await assertSpacing('cache_minutes')
  await assertSpacing('alldebrid_secret')
  const assertPlaybackFooter = async () => {
    const field = await selector.boundingBox()
    const button = await playback.getByRole('button', { name: 'Save', exact: true }).boundingBox()
    expect(field).not.toBeNull()
    expect(button).not.toBeNull()
    expect(button!.y).toBeGreaterThan(field!.y + field!.height)
  }
  await assertPlaybackFooter()
  await page.setViewportSize({ width: 390, height: 844 })
  await assertSpacing('announce-private-playback')
  await assertPlaybackFooter()
  await page.goto('/metadata/videos/settings')
  await assertSpacing('tmdb_secret')
  await openDisclosure(page, 'Automatic updates')
  await assertSpacing('sync_minutes')
  await page.goto('/metadata/identification/settings')
  await openDisclosure(page, 'Automatic updates')
  await assertSpacing('match_seconds')
  await page.goto('/addon/settings')
  await page.getByRole('button', { name: 'Create access', exact: true }).click()
  await assertSpacing('share-name')
  await expect(page.getByRole('alert')).toHaveCount(0)
})
