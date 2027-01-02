import { openPublicAccessEditor, savePublicAccessEditor } from './disclosures'
import pg from 'pg'
import { test, expect, selectMultiple } from './fixtures'

test('public connections share the shell and encrypted Torznab filters without visitor profiles', async ({
  page,
  server,
  browser,
}, testInfo) => {
  const session = await (await page.request.get('/api/session')).json()
  const headers = { 'X-CSRF-Token': session.csrf_token, Origin: server.origin }
  const definition = {
    version: 1,
    id: 'private-example',
    name: 'Example Library',
    adapter: 'http_json',
    url: server.sourceURL,
    enabled: false,
  }
  expect(
    (
      await page.request.put('/api/providers/private-example', {
        headers,
        data: { revision: '', json: JSON.stringify(definition) },
      })
    ).status(),
  ).toBe(200)
  const { config } = await (await page.request.get('/api/aiosources')).json()
  expect(
    (
      await page.request.put('/api/aiosources/config', {
        headers,
        data: {
          ...config,
          trackers: { 'private-example': { private: true, announce_secret: '' } },
        },
      })
    ).status(),
  ).toBe(204)
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  const context = await browser.newContext({ baseURL: server.origin })
  await context.route('**/*', (route) =>
    new URL(route.request().url()).origin === server.origin
      ? route.continue()
      : route.abort('blockedbyclient'),
  )
  const visitor = await context.newPage()
  try {
    await db.query(
      `INSERT INTO aiosources.torrents(provider_id,source_id,fields) VALUES('private-example','one','{"title":"Example Feature 2024","info_hash":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}')`,
    )
    await page.goto('/public-access')
    const access = await openPublicAccessEditor(page)
    await access.locator('summary').getByText('Permissions', { exact: true }).click()
    await access.getByLabel('Enable public access', { exact: true }).check()
    await access.getByLabel('Allow Torznab connections', { exact: true }).check()
    await savePublicAccessEditor(access)
    await visitor.goto('/')
    const navigation = visitor.getByRole('navigation', { name: 'Main navigation' })
    await expect(navigation.getByRole('link')).toHaveText([
      'Debrid',
      'Trending',
      'Search',
      'Torznab',
      'Stremio',
      'Shared catalogs',
    ])
    await expect(navigation.locator('a[aria-current="page"]')).toHaveText('Stremio')
    await expect(visitor.getByRole('link', { name: 'Configure Debrid', exact: true })).toBeVisible()
    await navigation.getByRole('link', { name: 'Torznab', exact: true }).click()
    await expect(
      visitor.getByRole('heading', { name: 'Torznab', exact: true, level: 1 }),
    ).toBeVisible()
    await expect(visitor.getByLabel('Sources', { exact: true })).toBeHidden()
    await expect(visitor.getByLabel('Media types', { exact: true })).toBeHidden()
    await visitor.locator('summary', { hasText: 'Filters' }).click()
    await selectMultiple(visitor, 'Media types', ['movie', 'tv'])
    await selectMultiple(visitor, 'Services', ['torbox', 'alldebrid'])
    await visitor.getByLabel('Cached results only', { exact: true }).check()
    await visitor.getByRole('button', { name: 'Create connection link', exact: true }).click()
    const key = visitor.getByLabel('API key', { exact: true })
    await expect(key).toHaveAttribute('type', 'password')
    await expect(key).not.toHaveValue('')
    await expect(visitor.getByLabel('Media types', { exact: true })).toHaveText('Videos')
    await expect(visitor.getByLabel('Services', { exact: true })).toHaveText('TorBox, AllDebrid')
    await expect(visitor.getByLabel('Cached results only', { exact: true })).toBeChecked()
    await expect(visitor.locator('dl[aria-label="Connection summary"]')).toContainText(
      'Movies · Series · TorBox · AllDebrid · Cached only',
    )
    let credential = await key.inputValue()
    const feed = async (k: string) =>
      context.request.get(`/public/torznab/api?t=search&apikey=${encodeURIComponent(k)}`)
    let result = await feed(credential)
    expect(result.status()).toBe(200)
    expect(await result.text()).toContain('total="0"')
    await expect(visitor.getByLabel('Sources', { exact: true })).toBeVisible()
    await selectMultiple(visitor, 'Media types', [])
    await visitor.getByLabel('Cached results only', { exact: true }).uncheck()
    expect(await visitor.locator('summary').allTextContents()).toEqual([
      'Filters',
      'Sorting',
      'Full endpoint URL',
    ])
    await visitor.getByRole('link', { name: 'Manage in Debrid', exact: true }).click()
    const own = 'https://announce.example/visitor-private-passkey/announce'
    const playbackForm = visitor.getByRole('form', { name: 'Announce URLs', exact: true })
    const announceField = playbackForm.getByLabel('Example Library announce URL', { exact: true })
    await announceField.fill(own)
    await announceField
      .locator('..')
      .getByRole('button', { name: 'Reveal Example Library announce URL', exact: true })
      .click()
    await expect(announceField).toHaveAttribute('type', 'text')
    await playbackForm.getByRole('button', { name: 'Save', exact: true }).click()
    await expect(announceField).toHaveValue('')
    await navigation.getByRole('link', { name: 'Torznab', exact: true }).click()
    await visitor.getByRole('button', { name: 'Create connection link', exact: true }).click()
    await expect(key).not.toHaveValue('')
    credential = await key.inputValue()
    result = await feed(credential)
    expect(result.status()).toBe(200)
    expect(await result.text()).toContain('tr=' + encodeURIComponent(own))
    const encryptedBase = credential.split('~')[0]
    await visitor.locator('summary', { hasText: 'Filters' }).click()
    await expect(visitor.getByLabel('Services', { exact: true })).toHaveText('TorBox, AllDebrid')
    await selectMultiple(visitor, 'Services', ['alldebrid'])
    credential = await key.inputValue()
    expect(credential.split('~')[0]).toBe(encryptedBase)
    const changed = await feed(credential)
    expect(changed.status()).toBe(200)
    expect(await changed.text()).toContain('tr=' + encodeURIComponent(own))
    const stored = await visitor.evaluate(() => JSON.stringify([localStorage, sessionStorage]))
    expect(stored.includes('visitor-private-passkey')).toBe(false)
    expect(stored.includes(credential)).toBe(false)
    // Announce-only setup is remembered across reloads without inventing a debrid key.
    await visitor.reload()
    await visitor.getByRole('button', { name: 'Create connection link', exact: true }).click()
    await expect(key).not.toHaveValue('')
    credential = await key.inputValue()
    expect(await (await feed(credential)).text()).toContain('tr=' + encodeURIComponent(own))
    await navigation.getByRole('link', { name: 'Debrid', exact: true }).click()
    await expect(announceField).toHaveAttribute('placeholder', /Saved on this browser/)
    await expect(visitor.getByLabel('TorBox API key', { exact: true })).toHaveValue('')
    await visitor.getByRole('button', { name: 'Forget saved credentials', exact: true }).click()
    await visitor
      .getByRole('alertdialog')
      .getByRole('button', { name: 'Forget credentials', exact: true })
      .click()
    await expect(announceField).toHaveAttribute(
      'placeholder',
      'https://tracker.example/announce?passkey=…',
    )
    await navigation.getByRole('link', { name: 'Torznab', exact: true }).click()
    await visitor.getByRole('button', { name: 'Create connection link', exact: true }).click()
    await expect(key).not.toHaveValue('')
    const withoutAnnounce = await key.inputValue()
    expect(await (await feed(withoutAnnounce)).text()).not.toContain('tr=')
    // Replacing the saved value keeps the rest of the ordinary connection flow.
    await navigation.getByRole('link', { name: 'Debrid', exact: true }).click()
    await announceField.fill(own)
    await playbackForm.getByRole('button', { name: 'Save', exact: true }).click()
    await expect(playbackForm.getByText('Changes saved.', { exact: true })).toBeVisible()
    await navigation.getByRole('link', { name: 'Torznab', exact: true }).click()
    await visitor.getByRole('button', { name: 'Create connection link', exact: true }).click()
    await expect(key).not.toHaveValue('')
    credential = await key.inputValue()
    const counts = await db.query(
      'SELECT (SELECT count(*) FROM aiosources.shares)::int AS grants,(SELECT count(*) FROM aiosources.share_requests)::int AS requests',
    )
    expect(counts.rows[0]).toEqual({ grants: 0, requests: 0 })
    await visitor.screenshot({
      path: testInfo.outputPath('public-torznab-desktop.png'),
      fullPage: true,
      animations: 'disabled',
    })
    await visitor.setViewportSize({ width: 390, height: 844 })
    expect(await visitor.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
      true,
    )
    await visitor.getByRole('button', { name: 'Open navigation', exact: true }).click()
    await expect(
      visitor
        .getByRole('dialog')
        .getByRole('navigation', { name: 'Main navigation', exact: true })
        .getByRole('link'),
    ).toHaveText(['Debrid', 'Trending', 'Search', 'Torznab', 'Stremio', 'Shared catalogs'])
    await expect(
      visitor.getByRole('dialog').getByRole('link', { name: 'Sign in', exact: true }),
    ).toBeVisible()
    await visitor.getByRole('button', { name: 'Close navigation', exact: true }).click()
    await visitor.screenshot({
      path: testInfo.outputPath('public-torznab-mobile.png'),
      fullPage: true,
      animations: 'disabled',
    })
    const reopened = await openPublicAccessEditor(page)
    await reopened.locator('summary').getByText('Permissions', { exact: true }).click()
    await reopened.getByLabel('Allow Torznab connections', { exact: true }).uncheck()
    await savePublicAccessEditor(reopened)
    expect((await feed(credential)).status()).toBe(401)
    expect((await context.request.get('/api/public-access')).status()).toBe(401)
  } finally {
    await context.close()
    await db.end()
  }
})
