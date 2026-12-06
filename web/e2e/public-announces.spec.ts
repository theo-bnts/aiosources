import { test, expect } from './fixtures'

test('visitor announce fields are opt-in, use source names and clear personal inputs without retaining plaintext credentials', async ({
  page,
  server,
  browser,
}, testInfo) => {
  const session = await (await page.request.get('/api/session')).json()
  const headers = { 'X-CSRF-Token': session.csrf_token, Origin: server.origin }
  expect(
    (
      await page.request.put('/api/providers/private-example', {
        headers,
        data: {
          revision: '',
          json: JSON.stringify({
            version: 1,
            id: 'private-example',
            name: 'Example Library',
            adapter: 'http_json',
            url: server.sourceURL,
            enabled: false,
          }),
        },
      })
    ).status(),
  ).toBe(200)
  // No playback-settings save: new sources already default to private in the
  // administrator interface and must offer the same optional visitor field.
  await page.goto('/public-access')
  const access = page.getByRole('form', { name: 'Public', exact: true })
  await access.locator('summary').getByText('Permissions', { exact: true }).click()
  await access.getByLabel('Enable public access', { exact: true }).check()
  await access.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(access.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()
  const context = await browser.newContext({ baseURL: server.origin })
  const visitor = await context.newPage()
  const ownAnnounce = 'https://announce.example.invalid/visitor-private-passkey/announce?mode=own'
  let submissions = 0
  await context.route('**/*', async (route) => {
    const url = new URL(route.request().url())
    if (url.origin !== server.origin) return route.abort('blockedbyclient')
    if (url.pathname === '/api/public/credentials') {
      submissions++
      if (submissions === 1) {
        expect(route.request().postDataJSON()).toEqual({
          services: { torbox: 'synthetic-visitor-key' },
        })
        return route.fulfill({
          json: {
            credential: 'synthetic-browser-credential-without-personal-data-step1',
            services: ['torbox'],
            announces: [],
            manifest_url: '',
          },
        })
      }
      expect(route.request().postDataJSON()).toEqual({
        services: {},
        credential: 'synthetic-browser-credential-without-personal-data-step1',
        announces: { 'private-example': ownAnnounce },
      })
      return route.fulfill({
        json: {
          credential: 'synthetic-browser-credential-without-personal-data-012345',
          services: ['torbox'],
          announces: ['private-example'],
          manifest_url: '',
        },
      })
    }
    if (url.pathname === '/api/public/install') {
      expect(route.request().postDataJSON()).toEqual({
        services: {},
        credential: 'synthetic-browser-credential-without-personal-data-012345',
        preferences: { language: 'en', mode: 'all' },
      })
      return route.fulfill({
        json: {
          credential: 'synthetic-browser-credential-without-personal-data-012345',
          services: ['torbox'],
          announces: ['private-example'],
          manifest_url: `${server.origin}/public/stremio/encrypted-own-configuration/manifest.json`,
        },
      })
    }
    return route.continue()
  })
  try {
    await visitor.goto('/')
    await expect(
      visitor.getByRole('heading', { name: 'Connect your debrid services' }),
    ).toBeVisible()
    await expect(visitor.getByRole('heading', { name: 'Create installation link' })).toHaveCount(0)
    await expect(access.getByLabel('Expose source names and filters', { exact: true })).toHaveCount(
      0,
    )
    await visitor.getByRole('link', { name: 'Configure Debrid', exact: true }).click()
    const debridForm = visitor.getByRole('form', { name: 'Debrid configuration', exact: true })
    const playbackForm = visitor.getByRole('form', { name: 'Private source playback', exact: true })
    await expect(
      debridForm.getByRole('heading', { name: 'Debrid settings', exact: true, level: 2 }),
    ).toBeVisible()
    await expect(
      playbackForm.getByRole('heading', { name: 'Private source playback', exact: true, level: 2 }),
    ).toBeVisible()
    await expect(visitor.locator('section.section-card')).toHaveCount(2)
    await expect(visitor.locator('summary', { hasText: 'Private source playback' })).toHaveCount(0)
    await expect(debridForm.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()
    await expect(playbackForm.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()
    const announce = playbackForm.getByLabel('Example Library announce URL', { exact: true })
    await expect(announce).toBeVisible()
    await expect(announce).toHaveAttribute('type', 'password')
    await expect(announce).toHaveAttribute('autocomplete', 'off')
    await debridForm.getByLabel('TorBox API key', { exact: true }).fill('synthetic-visitor-key')
    await announce.fill(ownAnnounce)
    await debridForm.getByRole('button', { name: 'Save', exact: true }).click()
    await expect(debridForm.getByLabel('TorBox API key', { exact: true })).toHaveValue('')
    await expect(debridForm.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()
    // Saving debrid keys must preserve the unsaved draft in Private source playback.
    await expect(announce).toHaveValue(ownAnnounce)
    await playbackForm.getByRole('button', { name: 'Save', exact: true }).click()
    await expect(announce).toHaveValue('')
    await expect(playbackForm.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()
    expect(submissions).toBe(2)
    await visitor
      .getByRole('navigation', { name: 'Main navigation' })
      .getByRole('link', { name: 'Stremio', exact: true })
      .click()
    await expect(visitor.getByRole('heading', { name: 'Create installation link' })).toBeVisible()
    expect(await visitor.locator('summary').allTextContents()).toEqual(['Filters', 'Sorting'])
    await expect(visitor.getByLabel('Preferred language', { exact: true })).toBeHidden()
    await visitor.locator('summary', { hasText: 'Filters' }).click()
    await expect(visitor.getByLabel('Preferred language', { exact: true })).toBeVisible()
    await expect(visitor.getByLabel('Media types', { exact: true })).toBeVisible()
    await expect(visitor.getByLabel('Cached results only', { exact: true })).toBeVisible()
    await visitor.getByRole('button', { name: 'Create installation link' }).click()
    await expect(visitor.getByLabel('Manifest URL', { exact: true })).toHaveValue(
      `${server.origin}/public/stremio/encrypted-own-configuration/manifest.json`,
    )
    const stored = await visitor.evaluate(() => JSON.stringify([localStorage, sessionStorage]))
    expect(stored.includes('visitor-private-passkey')).toBe(false)
    expect(stored.includes('synthetic-visitor-key')).toBe(false)
    expect(stored.includes('encrypted-own-configuration')).toBe(false)
    await visitor.screenshot({ path: testInfo.outputPath('public-desktop.png'), fullPage: true })
    await visitor.setViewportSize({ width: 390, height: 844 })
    expect(await visitor.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
      true,
    )
    await expect(
      visitor.getByRole('button', { name: 'Open navigation', exact: true }),
    ).toBeVisible()
    await visitor.screenshot({ path: testInfo.outputPath('public-mobile.png'), fullPage: true })
  } finally {
    await context.close()
  }
})

test('reviewing concurrent public settings preserves only fields edited locally', async ({
  page,
  server,
}) => {
  const session = await (await page.request.get('/api/session')).json()
  const headers = { 'X-CSRF-Token': session.csrf_token, Origin: server.origin }
  await page.goto('/public-access')
  const access = page.getByRole('form', { name: 'Public', exact: true })
  await access.locator('summary').getByText('Permissions', { exact: true }).click()
  await access.getByLabel('Enable public access', { exact: true }).check()
  const saved = await (await page.request.get('/api/public-access')).json()
  expect(
    (
      await page.request.put('/api/public-access', {
        headers,
        data: { ...saved, torznab_enabled: false },
      })
    ).status(),
  ).toBe(204)
  // Saving with the earlier revision must fail, then review merges the other
  // administrator's optional field instead of silently reverting it to false.
  await access.getByRole('button', { name: 'Save', exact: true }).click()
  await access.getByRole('button', { name: 'Load latest settings', exact: true }).click()
  await expect(access.getByLabel('Allow Torznab connections', { exact: true })).not.toBeChecked()
  await expect(access.getByLabel('Enable public access', { exact: true })).toBeChecked()
  await access.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(access.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()
  const after = await (await page.request.get('/api/public-access')).json()
  expect(after.enabled).toBe(true)
  expect(after.torznab_enabled).toBe(false)
})
