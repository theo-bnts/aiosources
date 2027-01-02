import { join } from 'node:path'
import { savedCatalogEntities } from '../src/features/connections/lib/saved-options'
import {
  test,
  httpsTest,
  catalogVisitor,
  expect,
  createVisitorCatalog,
  saveSettings,
} from './fixtures'
import { openDisclosure, openPublicAccessEditor, savePublicAccessEditor } from './disclosures'

test('HTTP instances explain why public and trusted catalog links are unavailable', async ({
  page,
  server,
  browser,
}) => {
  const session = await (await page.request.get('/api/session')).json()
  const headers = { 'X-CSRF-Token': session.csrf_token, Origin: server.origin }
  const access = await (await page.request.get('/api/public-access')).json()
  const enabled = await page.request.put('/api/public-access', {
    headers,
    data: { ...access, enabled: true, catalog_enabled: true },
  })
  expect(enabled.status()).toBe(204)
  const account = { email: 'catalog@mail.example', password: 'synthetic account password' }
  const created = await page.request.post('/api/trusted-users', {
    headers,
    data: { ...account, enabled: true, catalog_enabled: true },
  })
  expect(created.status()).toBe(201)
  const context = await browser.newContext({
    baseURL: server.origin,
    viewport: { width: 320, height: 844 },
  })
  const visitor = await context.newPage()
  try {
    for (const audience of ['public', 'trusted']) {
      const requestHeaders: Record<string, string> = { Origin: server.origin }
      const trusted = audience === 'trusted'
      if (trusted) {
        const login = await context.request.post('/api/trusted/login', {
          data: account,
          headers: requestHeaders,
        })
        expect(login.status()).toBe(200)
        requestHeaders['X-CSRF-Token'] = (await login.json()).csrf_token
      }
      await visitor.goto('/' + audience + '/sharing')
      await expect(
        visitor.getByRole('heading', { name: 'HTTPS public address required' }),
      ).toBeVisible()
      await expect(visitor.getByRole('button', { name: 'Create connection link' })).toBeDisabled()
      expect(await visitor.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
        true,
      )
      const install = await context.request.post(
        trusted ? '/api/trusted/connections/catalog' : '/api/public/catalogs/install',
        {
          headers: requestHeaders,
          data: trusted ? { catalog: {} } : {},
        },
      )
      expect(install.status()).toBe(422)
      expect((await install.json()).error).toContain('HTTPS')
      expect((await context.request.get('/' + audience + '/catalogs/example')).status()).toBe(503)
    }
  } finally {
    await context.close()
  }
})

httpsTest('public catalog links respect revocation', async ({ page, server, browser }) => {
  await page.goto('/public-access')
  const access = await openPublicAccessEditor(page)
  await access.locator('summary').getByText('Permissions', { exact: true }).click()
  const catalog = access.getByRole('switch', { name: 'Allow shared catalogs', exact: true })
  await expect(catalog).toBeDisabled()
  await expect(catalog).toBeChecked()
  await access.getByRole('switch', { name: 'Enable public access', exact: true }).check()
  await expect(catalog).toBeEnabled()
  await access.getByLabel('Allow Trending', { exact: true }).uncheck()
  await access.getByLabel('Allow Search', { exact: true }).uncheck()
  await access.getByLabel('Allow Torznab connections', { exact: true }).uncheck()
  await access.getByRole('switch', { name: 'Allow Stremio connections', exact: true }).uncheck()
  await savePublicAccessEditor(access)

  await openDisclosure(page, 'Public shared catalog data')
  const policy = page.getByRole('form', { name: 'Public shared catalog data', exact: true })
  for (const name of [
    'Film and series information',
    'Debrid cache observations',
    'Identifiers and episodes',
    'Audio and video information',
    'File information',
  ])
    await policy.getByRole('switch', { name, exact: true }).uncheck()
  await policy.getByRole('button', { name: 'Published fields', exact: true }).click()
  for (const field of ['Size', 'Info hash', 'Publication date', 'Category', 'Categories'])
    await page.getByRole('menuitemcheckbox', { name: field, exact: true }).uncheck()
  await page.keyboard.press('Escape')
  await saveSettings(policy, '/api/public-catalog')
  await expect(access).toBeHidden()
  const configured = await (await page.request.get('/api/public-catalog')).json()
  expect(configured.policy.fields).toEqual(['title'])
  expect(configured.policy.catalog_entities).toEqual({ languages: true })

  const context = await catalogVisitor(browser, server)
  const visitor = await context.newPage()
  try {
    await visitor.goto('/public')
    await expect(visitor).toHaveURL(/\/public\/connections\/shared-catalogs$/)
    const nav = visitor.getByRole('navigation', { name: 'Main navigation' })
    await expect(nav.getByRole('heading', { name: 'Connections', exact: true })).toBeVisible()
    await expect(nav.getByRole('link', { name: 'Shared catalogs', exact: true })).toBeVisible()
    await expect(nav.getByRole('link', { name: 'Stremio', exact: true })).toHaveCount(0)
    await expect(nav.getByRole('link', { name: 'Torznab', exact: true })).toHaveCount(0)
    await expect(visitor.getByRole('textbox', { name: /API key|announce/ })).toHaveCount(0)
    for (const title of ['Filters', 'Shared data'])
      await expect(
        visitor
          .locator('summary')
          .filter({ hasText: new RegExp(`^${title}$`) })
          .locator('..'),
      ).not.toHaveAttribute('open')
    await openDisclosure(visitor, 'Shared data')
    await expect(
      visitor.getByRole('switch', { name: 'Audio and subtitle languages', exact: true }),
    ).toBeChecked()
    await expect(visitor.getByRole('heading', { name: 'Metadata', exact: true })).toHaveCount(0)
    await expect(visitor.getByRole('heading', { name: 'Debrid', exact: true })).toHaveCount(0)
    await expect(visitor.locator('dl[aria-label="Connection summary"]')).toContainText(
      'Torrents + details',
    )
    await visitor.getByRole('button', { name: 'Create connection link', exact: true }).click()
    const url = new URL(await visitor.getByLabel('Catalog URL', { exact: true }).inputValue())
    expect(url.protocol).toBe('https:')
    const endpoint = url.pathname
    const password = await visitor.getByLabel('Sharing password', { exact: true }).inputValue()
    expect(endpoint).toMatch(/^\/public\/catalogs\//)
    expect(password.length).toBeGreaterThan(32)
    await expect(visitor.getByLabel('Sharing password', { exact: true })).toHaveAttribute(
      'type',
      'password',
    )
    const exported = await context.request.get(endpoint, {
      headers: { Authorization: `Bearer ${password}` },
    })
    expect(exported.status()).toBe(200)
    expect(exported.headers()['cache-control']).toBe('no-store')
    expect((await exported.json()).checkpoint).toBeTruthy()
    expect((await (await page.request.get('/api/shares')).json()).items).toEqual([])
    for (const width of [390, 1280]) {
      await visitor.setViewportSize({ width, height: 844 })
      if (width === 390) {
        await visitor.getByRole('button', { name: 'Open navigation', exact: true }).click()
        await expect(
          visitor.getByRole('link', { name: 'Shared catalogs', exact: true }).last(),
        ).toBeVisible()
        await visitor.keyboard.press('Escape')
        await expect(visitor.getByRole('dialog')).toHaveCount(0)
      }
      expect(await visitor.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
        true,
      )
      if (process.env.QA_DIRECTORY)
        await visitor.screenshot({
          path: join(process.env.QA_DIRECTORY, `public-sharing-${width}.png`),
          fullPage: true,
        })
    }
    const reopened = await openPublicAccessEditor(page)
    await reopened.locator('summary').getByText('Permissions', { exact: true }).click()
    await reopened.getByRole('switch', { name: 'Allow shared catalogs', exact: true }).uncheck()
    await savePublicAccessEditor(reopened)
    await expect(visitor.getByRole('tab', { name: 'Trusted user', exact: true })).toBeVisible()
    expect(
      (
        await context.request.get(endpoint, { headers: { Authorization: `Bearer ${password}` } })
      ).status(),
    ).toBe(401)
  } finally {
    await context.close()
  }
})

test('public catalog permissions preserve drafts while reviewing a concurrent administrator change', async ({
  page,
}) => {
  await page.goto('/public-access')
  await openDisclosure(page, 'Public shared catalog data')
  const policy = page.getByRole('form', { name: 'Public shared catalog data', exact: true })
  await policy.getByRole('switch', { name: 'Audio and subtitle languages', exact: true }).uncheck()
  const latest = await (await page.request.get('/api/public-catalog')).json()
  const session = await (await page.request.get('/api/session')).json()
  const response = await page.request.put('/api/public-catalog', {
    headers: { 'X-CSRF-Token': session.csrf_token },
    data: {
      ...latest.policy,
      fields: ['title'],
      catalog_entities: savedCatalogEntities({
        ...latest.policy.catalog_entities,
        availability: false,
        files: false,
      }),
    },
  })
  expect(response.status()).toBe(204)
  await expect(
    policy.getByRole('button', { name: 'Reload and keep my changes', exact: true }),
  ).toBeVisible({ timeout: 10_000 })
  await expect(policy.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()
  await policy.getByRole('button', { name: 'Reload and keep my changes', exact: true }).click()
  await expect(
    policy.getByRole('switch', { name: 'Audio and subtitle languages', exact: true }),
  ).not.toBeChecked()
  await expect(
    policy.getByRole('switch', { name: 'File information', exact: true }),
  ).not.toBeChecked()
  await expect(policy.getByRole('button', { name: 'Published fields', exact: true })).toHaveText(
    'Title',
  )
  await saveSettings(policy, '/api/public-catalog')
  const saved = await (await page.request.get('/api/public-catalog')).json()
  expect(saved.policy.fields).toEqual(['title'])
  expect(saved.policy.catalog_entities.languages ?? false).toBe(false)
  expect(saved.policy.catalog_entities.files ?? false).toBe(false)
  expect(saved.policy.catalog_entities.availability ?? false).toBe(false)

  // Returning to the saved policy keeps hidden choices local until the next revision.
  const cache = policy.getByLabel('Debrid cache observations', { exact: true })
  await cache.check()
  await policy.getByRole('button', { name: 'Debrid services', exact: true }).click()
  await page.getByRole('menuitemcheckbox', { name: 'TorBox', exact: true }).check()
  await page.keyboard.press('Escape')
  await cache.uncheck()
  await expect(policy.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()
  const updated = await page.request.put('/api/public-catalog', {
    headers: { 'X-CSRF-Token': session.csrf_token },
    data: {
      ...saved.policy,
      catalog_entities: savedCatalogEntities({
        ...saved.policy.catalog_entities,
        availability: true,
        availability_services: ['alldebrid'],
      }),
    },
  })
  expect(updated.status()).toBe(204)
  await expect(policy.getByRole('button', { name: 'Debrid services', exact: true })).toHaveText(
    'AllDebrid',
  )
  await expect(policy.getByRole('button', { name: 'Reload and keep my changes' })).toHaveCount(0)
})

httpsTest('policy changes clear stale public links', async ({ page, server, browser }) => {
  await page.goto('/public-access')
  const access = await openPublicAccessEditor(page)
  await access.locator('summary').getByText('Permissions', { exact: true }).click()
  await access.getByLabel('Enable public access', { exact: true }).check()
  await access.getByLabel('Allow shared catalogs', { exact: true }).check()
  await savePublicAccessEditor(access)
  const context = await catalogVisitor(browser, server)
  const visitor = await context.newPage()
  try {
    await visitor.goto('/public/sharing')
    await visitor.getByRole('button', { name: 'Create connection link', exact: true }).click()
    await expect(visitor.getByLabel('Catalog URL', { exact: true })).toBeVisible()
    await openDisclosure(visitor, 'Shared data')
    await visitor
      .getByRole('switch', { name: 'Audio and subtitle languages', exact: true })
      .uncheck()
    await expect(visitor.getByLabel('Catalog URL', { exact: true })).toHaveCount(0)
    await visitor.getByRole('button', { name: 'Create connection link', exact: true }).click()
    await expect(visitor.getByLabel('Catalog URL', { exact: true })).toBeVisible()
    await openDisclosure(page, 'Public shared catalog data')
    const policy = page.getByRole('form', { name: 'Public shared catalog data', exact: true })
    await policy
      .getByRole('switch', { name: 'Audio and subtitle languages', exact: true })
      .uncheck()
    await saveSettings(policy, '/api/public-catalog')
    await expect(visitor.getByLabel('Catalog URL', { exact: true })).toHaveCount(0)
    await openDisclosure(visitor, 'Shared data')
    await expect(
      visitor.getByRole('switch', { name: 'Audio and subtitle languages', exact: true }),
    ).toHaveCount(0)
    await expect(
      visitor.getByRole('button', { name: 'Create connection link', exact: true }),
    ).toBeEnabled()
  } finally {
    await context.close()
  }
})

httpsTest('public cache-only rules spare trusted users', async ({ page, server, browser }) => {
  await page.goto('/public-access')
  const access = await openPublicAccessEditor(page)
  await access.locator('summary').getByText('Permissions', { exact: true }).click()
  await access.getByLabel('Enable public access', { exact: true }).check()
  await access.getByLabel('Allow shared catalogs', { exact: true }).check()
  await savePublicAccessEditor(access)

  await openDisclosure(page, 'Public shared catalog data')
  const pubPolicy = page.getByRole('form', { name: 'Public shared catalog data', exact: true })
  await pubPolicy.getByRole('switch', { name: 'Torrent records', exact: true }).uncheck()
  await pubPolicy
    .getByRole('switch', { name: 'Film and series information', exact: true })
    .uncheck()
  await pubPolicy.getByRole('switch', { name: 'Debrid cache observations', exact: true }).check()
  await pubPolicy.getByRole('button', { name: 'Debrid services', exact: true }).click()
  await page.getByRole('menuitemcheckbox', { name: 'TorBox', exact: true }).check()
  await page.keyboard.press('Escape')
  await saveSettings(pubPolicy, '/api/public-catalog')

  await openDisclosure(page, 'Trusted shared catalog data')
  const trustedPolicy = page.getByRole('form', {
    name: 'Trusted shared catalog data',
    exact: true,
  })
  await expect(
    trustedPolicy.getByRole('switch', { name: 'Torrent records', exact: true }),
  ).toBeChecked()

  const context = await catalogVisitor(browser, server)
  const visitor = await context.newPage()
  try {
    await visitor.goto('/public/sharing')
    await expect(visitor.locator('dl[aria-label="Connection summary"]')).toContainText(
      'Debrid cache (TorBox)',
    )
    await openDisclosure(visitor, 'Shared data')
    await expect(visitor.getByRole('heading', { name: 'Torrents', exact: true })).toHaveCount(0)
    await expect(visitor.getByRole('heading', { name: 'Metadata', exact: true })).toHaveCount(0)
    await expect(
      visitor.getByRole('switch', { name: 'Debrid cache observations', exact: true }),
    ).toBeChecked()
    const readCatalog = await createVisitorCatalog(visitor)
    const payload = await readCatalog()
    expect(payload.version).toBe(4)
    expect(payload.entities).toEqual({
      torrents: false,
      availability: true,
      availability_services: ['torbox'],
    })
    expect(payload.items).toEqual([])
  } finally {
    await context.close()
  }
})

for (const audience of ['Public', 'Trusted']) {
  test(
    audience + ' keeps nested choices when a draft returns to metadata only',
    async ({ page }) => {
      const title = audience + ' shared catalog data'
      const endpoint = '/api/' + audience.toLowerCase() + '-catalog'
      await page.goto('/administration/users')
      await openDisclosure(page, title)
      const form = page.getByRole('form', { name: title, exact: true })
      const torrents = form.getByRole('switch', { name: 'Torrent records', exact: true })
      const cache = form.getByRole('switch', { name: 'Debrid cache observations', exact: true })
      const save = form.getByRole('button', { name: 'Save', exact: true })
      await torrents.uncheck()
      await cache.uncheck()
      await saveSettings(form, endpoint)

      await cache.check()
      const services = form.getByRole('button', { name: 'Debrid services', exact: true })
      await services.click()
      await page.getByRole('menuitemcheckbox', { name: 'TorBox', exact: true }).check()
      await page.keyboard.press('Escape')
      await cache.uncheck()
      await expect(save).toBeDisabled()
      await torrents.check()
      await form.getByLabel('File information', { exact: true }).check()
      const fields = form.getByRole('button', { name: 'Published fields', exact: true })
      await fields.click()
      await page.getByRole('menuitemcheckbox', { name: 'Size', exact: true }).uncheck()
      await page.keyboard.press('Escape')
      await torrents.uncheck()
      await expect(save).toBeDisabled()

      await cache.check()
      await torrents.check()
      await expect(services).toHaveText('TorBox')
      await expect(form.getByLabel('File information', { exact: true })).toBeChecked()
      await saveSettings(form, endpoint)
      const saved = await (await page.request.get(endpoint)).json()
      expect(saved.policy.fields).toEqual(saved.fields.filter((field: string) => field !== 'size'))
      expect(saved.policy.catalog_entities).toEqual({
        files: true,
        metadata: true,
        availability: true,
        availability_services: ['torbox'],
      })
    },
  )

  test(
    audience + ' basic torrents policy stays editable after reloading Users',
    async ({ page }) => {
      const title = audience + ' shared catalog data'
      await page.goto('/administration/users')
      await openDisclosure(page, title)
      const form = page.getByRole('form', { name: title, exact: true })
      for (const name of [
        'Identifiers and episodes',
        'Audio and subtitle languages',
        'Audio and video information',
        'File information',
        'Film and series information',
        'Debrid cache observations',
      ])
        await form.getByRole('switch', { name, exact: true }).uncheck()
      await saveSettings(form, '/api/' + audience.toLowerCase() + '-catalog')
      await page.reload()
      await openDisclosure(page, title)
      await expect(form.getByRole('switch', { name: 'Torrent records', exact: true })).toBeChecked()
      await expect(form.getByRole('switch', { checked: true })).toHaveCount(1)
      await expect(form.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()
    },
  )
}

test('switching data types off and on preserves narrower choices in the same draft', async ({
  page,
}) => {
  await page.goto('/administration/users')
  const title = 'Trusted shared catalog data'
  await openDisclosure(page, title)
  const form = page.getByRole('form', { name: title, exact: true })
  const fields = form.getByRole('button', { name: 'Published fields', exact: true })
  await fields.click()
  await page.getByRole('menuitemcheckbox', { name: 'Size', exact: true }).uncheck()
  await page.keyboard.press('Escape')
  const services = form.getByRole('button', { name: 'Debrid services', exact: true })
  await services.click()
  await page.getByRole('menuitemcheckbox', { name: 'TorBox', exact: true }).check()
  await page.keyboard.press('Escape')
  const before = await fields.innerText()
  for (const name of ['Torrent records', 'Debrid cache observations']) {
    const option = form.getByRole('switch', { name, exact: true })
    await option.uncheck()
    await option.check()
  }
  await expect(fields).toHaveText(before)
  await expect(services).toHaveText('TorBox')
  await expect(form.getByRole('switch', { name: 'File information', exact: true })).toBeChecked()
})
