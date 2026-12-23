import { openPublicAccessEditor, savePublicAccessEditor } from './disclosures'
import pg from 'pg'
import { test, expect, selectMultiple } from './fixtures'

test('public access preserves the access proxy cookie without an administrator session', async ({
  page,
  server,
  browser,
}) => {
  await page.goto('/public-access')
  const access = await openPublicAccessEditor(page)
  await access.locator('summary').getByText('Permissions', { exact: true }).click()
  await access.getByLabel('Enable public access', { exact: true }).check()
  await savePublicAccessEditor(access)

  const context = await browser.newContext({ baseURL: server.origin })
  await context.addCookies([
    {
      name: 'CF_Authorization',
      value: 'synthetic-access-session',
      url: server.origin,
      httpOnly: true,
    },
  ])
  const visitor = await context.newPage()
  const publicRequests: string[] = []
  let rejected = 0
  await context.route('**/*', async (route) => {
    const request = route.request()
    const url = new URL(request.url())
    if (url.origin !== server.origin) return route.abort('blockedbyclient')
    if (url.pathname.startsWith('/api/')) {
      const headers = await request.allHeaders()
      if (!headers.cookie?.includes('CF_Authorization=synthetic-access-session')) {
        rejected++
        // Like Access, redirect anonymous API requests to the external sign-in
        // page, which the application CSP correctly prevents fetch from loading.
        return route.fulfill({
          status: 302,
          headers: { Location: 'https://access.invalid/cdn-cgi/access/login' },
        })
      }
    }
    if (url.pathname.startsWith('/api/public/')) publicRequests.push(url.pathname)
    if (url.pathname === '/api/public/credentials') {
      expect(request.postDataJSON()).toEqual({
        services: { torbox: 'synthetic-visitor-key' },
      })
      return route.fulfill({
        json: {
          credential: 'synthetic-browser-credential-without-personal-data-012345',
          services: ['torbox'],
          manifest_url: '',
        },
      })
    }
    if (url.pathname === '/api/public/install') {
      expect(request.postDataJSON()).toEqual({
        services: {},
        credential: 'synthetic-browser-credential-without-personal-data-012345',
        preferences: { language: 'en', mode: 'all' },
      })
      return route.fulfill({
        json: {
          credential: 'synthetic-browser-credential-without-personal-data-012345',
          services: ['torbox'],
          manifest_url: `${server.origin}/public/stremio/synthetic-encrypted-link/manifest.json`,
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
    await expect(visitor.getByRole('link', { name: 'Sign in', exact: true })).toBeVisible()
    await visitor.getByRole('link', { name: 'Configure Debrid', exact: true }).click()
    await visitor.getByLabel('TorBox API key', { exact: true }).fill('synthetic-visitor-key')
    await visitor.getByRole('button', { name: 'Save', exact: true }).click()
    await expect(visitor.getByLabel('TorBox API key', { exact: true })).toHaveValue('')
    await visitor
      .getByRole('navigation', { name: 'Main navigation' })
      .getByRole('link', { name: 'Stremio', exact: true })
      .click()
    await expect(visitor.getByRole('heading', { name: 'Create installation link' })).toBeVisible()
    await visitor.getByRole('button', { name: 'Create installation link' }).click()
    await expect(visitor.getByLabel('Manifest URL', { exact: true })).toHaveValue(
      `${server.origin}/public/stremio/synthetic-encrypted-link/manifest.json`,
    )
    expect(publicRequests).toContain('/api/public/config')
    expect(publicRequests).toContain('/api/public/credentials')
    expect(publicRequests).toContain('/api/public/install')
    expect(rejected).toBe(0)
    expect((await context.cookies()).map((cookie) => cookie.name)).toEqual(['CF_Authorization'])
    expect((await context.request.get('/api/providers')).status()).toBe(401)
    const stored = await visitor.evaluate(() => JSON.stringify([localStorage, sessionStorage]))
    expect(stored.includes('synthetic-visitor-key')).toBe(false)
    expect(stored.includes('synthetic-encrypted-link')).toBe(false)
  } finally {
    await context.close()
  }
})

test('public access is opt-in and visitors get a private link without administrator menus or plaintext key storage', async ({
  page,
  server,
  browser,
}) => {
  await page.goto('/public-access')
  const access = await openPublicAccessEditor(page)
  await access.locator('summary').getByText('Permissions', { exact: true }).click()
  const enabled = access.getByLabel('Enable public access', { exact: true })
  await expect(enabled).not.toBeChecked()
  await enabled.check()
  await savePublicAccessEditor(access)
  await expect(
    page
      .getByRole('region', { name: 'Public access', exact: true })
      .getByRole('link', { name: 'Open homepage', exact: true }),
  ).toBeVisible()
  const context = await browser.newContext({ baseURL: server.origin })
  const visitor = await context.newPage()
  let submissions = 0
  // Provider validation, encryption and playback are tested against HTTP fixtures
  // in Go. This one browser response tests the form without live provider accounts.
  await context.route('**/*', async (route) => {
    const url = new URL(route.request().url())
    if (url.origin !== server.origin) return route.abort('blockedbyclient')
    if (url.pathname === '/api/public/credentials') {
      submissions++
      const body = route.request().postDataJSON()
      expect(Object.keys(body.services)).toEqual(['torbox'])
      expect(body.services.torbox === 'synthetic-visitor-key').toBe(true)
      return route.fulfill({
        json: {
          credential: 'synthetic-browser-credential-without-personal-data-012345',
          services: ['torbox'],
          manifest_url: '',
        },
      })
    }
    if (url.pathname === '/api/public/install') {
      return route.fulfill({
        json: {
          credential: 'synthetic-browser-credential-without-personal-data-012345',
          services: ['torbox'],
          manifest_url: `${server.origin}/public/stremio/synthetic-encrypted-link/manifest.json`,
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
    await expect(visitor.getByRole('link', { name: 'Sign in', exact: true })).toBeVisible()
    await visitor.getByRole('link', { name: 'Configure Debrid', exact: true }).click()
    await expect(visitor.getByLabel('AllDebrid API key', { exact: true })).toHaveAttribute(
      'type',
      'password',
    )
    const key = visitor.getByLabel('TorBox API key', { exact: true })
    await expect(key).toHaveAttribute('type', 'password')
    const save = visitor.getByRole('button', { name: 'Save', exact: true })
    await expect(save).toBeDisabled()
    await key.fill('   ')
    await expect(save).toBeDisabled()
    expect(submissions).toBe(0)
    await key.fill('synthetic-visitor-key')
    await expect(save).toBeEnabled()
    await save.click()
    await expect(key).toHaveValue('')
    await expect(save).toBeDisabled()
    expect(submissions).toBe(1)
    await visitor
      .getByRole('navigation', { name: 'Main navigation' })
      .getByRole('link', { name: 'Stremio', exact: true })
      .click()
    await visitor.getByRole('button', { name: 'Create installation link' }).click()
    await expect(visitor.getByLabel('Manifest URL', { exact: true })).toHaveValue(
      `${server.origin}/public/stremio/synthetic-encrypted-link/manifest.json`,
    )
    const stored = await visitor.evaluate(() => JSON.stringify([localStorage, sessionStorage]))
    expect(stored.includes('synthetic-visitor-key')).toBe(false)
    expect(stored.includes('synthetic-encrypted-link')).toBe(false)
    await visitor.setViewportSize({ width: 390, height: 844 })
    expect(await visitor.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
      true,
    )
    await visitor.getByRole('button', { name: 'Open navigation', exact: true }).click()
    await visitor.getByRole('link', { name: 'Sign in', exact: true }).click()
    await visitor.getByRole('tab', { name: 'Administrator', exact: true }).click()
    await expect(visitor.getByLabel('Administrator password', { exact: true })).toBeVisible()
    // A link to an administration page keeps its address through the sign-in.
    await visitor.goto('/browse/search?q=Example#results')
    await visitor.getByRole('tab', { name: 'Administrator', exact: true }).click()
    try {
      await visitor.getByLabel('Administrator password', { exact: true }).fill(server.password)
    } catch {
      throw new Error('Could not fill the isolated administrator credential.')
    }
    await visitor.getByRole('button', { name: 'Sign in', exact: true }).click()
    await expect(visitor.getByRole('heading', { name: 'Search', exact: true })).toBeVisible()
    await expect(visitor).toHaveURL(`${server.origin}/browse/search?q=Example#results`)
    await context.clearCookies()
    await visitor.goto('/')
    const reopened = await openPublicAccessEditor(page)
    await reopened.getByLabel('Enable public access', { exact: true }).uncheck()
    await savePublicAccessEditor(reopened)
    await expect(visitor.getByLabel('Password', { exact: true })).toBeVisible()
    await expect(visitor.getByLabel('Manifest URL', { exact: true })).toHaveCount(0)
  } finally {
    await context.close()
  }
})

test('Stremio history distinguishes public streams, manifests and playback with safe provider diagnostics', async ({
  page,
  server,
}) => {
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(`INSERT INTO aiosources.stremio_requests(created_at,media_type,resource,duration_ms,outcome,matched,eligible,invalid_hash,wrong_episode,private_unavailable,file_unavailable,returned,truncated,results,origin,kind,service,calls)
      VALUES(now(),'invalid','Manifest',2,'results',0,0,0,0,0,0,0,false,'[]','public','manifest','','[]'),
      (now(),'movie','imdb:tt1234567',20,'results',0,0,0,0,0,0,0,false,'[]','public','playback','torbox','[{"phase":"provider_playback","duration_ms":10,"http_status":200,"error_code":""}]'),
      (now(),'movie','imdb:tt1234567',20,'empty',0,0,0,0,0,0,0,false,'[]','private','stream','','[]')`)
  } finally {
    await db.end()
  }
  await page.goto('/connections/stremio/history')
  await selectMultiple(page, 'Installation', ['public'])
  await selectMultiple(page, 'Request type', ['playback'])
  await expect(page.getByRole('link', { name: 'imdb:tt1234567', exact: true })).toHaveCount(1)
  await expect(page.getByRole('link', { name: 'Manifest', exact: true })).toHaveCount(0)
  const listURL = page.url()
  await page.getByRole('link', { name: 'imdb:tt1234567', exact: true }).click()
  await expect(page.getByRole('region', { name: 'Provider calls' })).toContainText(
    'Resolve playback link',
  )
  await expect(page.getByRole('region', { name: 'Provider calls' })).toContainText('HTTP 200')
  await expect(page.getByRole('heading', { name: 'Returned results', exact: true })).toHaveCount(0)
  await expect(page.getByText('Completed', { exact: true })).toHaveCount(2)
  await page.getByRole('link', { name: 'Stremio history', exact: true }).click()
  await expect(page).toHaveURL(listURL)
  await selectMultiple(page, 'Request type', ['manifest'])
  await page.getByRole('link', { name: 'Manifest', exact: true }).click()
  await expect(page.getByText('Manifest returned.', { exact: true })).toBeVisible()
  await expect(page.getByRole('region', { name: 'Provider calls' })).toHaveCount(0)
})
