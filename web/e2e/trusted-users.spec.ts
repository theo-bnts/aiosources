import {
  test,
  httpsTest,
  catalogVisitor,
  expect,
  createVisitorCatalog,
  mutationHeaders,
  saveAntivirus,
  saveSettings,
} from './fixtures'
import { openDisclosure, openPublicAccessEditor, savePublicAccessEditor } from './disclosures'

httpsTest('trusted users have no admin access', async ({ page, server, browser }) => {
  await page.goto('/trusted-users')
  await expect(page).toHaveURL(/\/administration\/users$/)
  await expect(page.getByRole('heading', { name: 'Users', exact: true, level: 1 })).toBeVisible()
  await expect(page.getByRole('tablist', { name: 'Users views', exact: true })).toHaveCount(0)
  await expect(page.getByRole('region', { name: 'Public access', exact: true })).toBeVisible()
  await expect(
    page
      .getByRole('navigation', { name: 'Main navigation', exact: true })
      .locator('a[aria-current="page"]'),
  ).toHaveText('Users')
  await page.getByRole('button', { name: 'Add user', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: 'Add trusted user', exact: true })
  await expect(
    dialog.getByRole('switch', { name: 'Enable account', exact: true }),
  ).not.toBeChecked()
  if (process.env.QA_DIRECTORY) {
    await page.screenshot({
      path: `${process.env.QA_DIRECTORY}/trusted-new-desktop.png`,
      fullPage: true,
      animations: 'disabled',
    })
    await page.setViewportSize({ width: 390, height: 844 })
    await page.screenshot({
      path: `${process.env.QA_DIRECTORY}/trusted-new-mobile.png`,
      fullPage: true,
      animations: 'disabled',
    })
    await page.setViewportSize({ width: 1440, height: 1100 })
  }
  await dialog.getByLabel('Email', { exact: true }).fill('reader@mail.example')
  try {
    await dialog.getByLabel('Password', { exact: true }).fill('reader-' + server.password)
  } catch {
    throw new Error('Could not fill the isolated trusted-user credential.')
  }
  await dialog.getByRole('switch', { name: 'Enable account', exact: true }).check()
  const permissions = dialog
    .locator('details')
    .filter({ has: page.locator('summary').getByText('Permissions', { exact: true }) })
  await expect(permissions).not.toHaveAttribute('open', '')
  await permissions.locator('summary').getByText('Permissions', { exact: true }).click()
  await expect(
    dialog.getByRole('switch', { name: 'Allow shared catalogs', exact: true }),
  ).toBeChecked()
  const seederPermission = dialog.getByRole('switch', { name: 'Allow seeder checks' })
  await expect(seederPermission).toBeChecked()
  await seederPermission.uncheck()
  for (const name of [
    'Allow Trending',
    'Allow Search',
    'Allow Torznab connections',
    'Allow Stremio connections',
    'Allow shared catalogs',
  ])
    await dialog.getByRole('switch', { name, exact: true }).check()
  await dialog.getByRole('button', { name: 'Create user', exact: true }).click()
  await expect(dialog).toBeHidden()
  await expect(
    page.getByRole('heading', { name: 'reader@mail.example', exact: true }),
  ).toBeVisible()
  if (process.env.QA_DIRECTORY)
    await page.screenshot({
      path: `${process.env.QA_DIRECTORY}/trusted-settings-desktop.png`,
      fullPage: true,
      animations: 'disabled',
    })
  const context = await catalogVisitor(browser, server)
  const visitor = await context.newPage()
  try {
    await visitor.goto('/user-login')
    const email = visitor.getByLabel('Email', { exact: true })
    await expect(email).toHaveAttribute('type', 'email')
    await expect(email).toHaveAttribute('autocomplete', 'username')
    await email.fill('reader@mail.example')
    try {
      await visitor.getByLabel('Password', { exact: true }).fill('reader-' + server.password)
    } catch {
      throw new Error('Could not fill the isolated trusted-user credential.')
    }
    await visitor.getByRole('button', { name: 'Sign in', exact: true }).click()
    await expect(
      visitor.getByRole('heading', { name: 'Stremio', exact: true, level: 1 }),
    ).toBeVisible()
    const navigation = visitor.getByRole('navigation', { name: 'Main navigation', exact: true })
    await expect(navigation.getByRole('heading')).toHaveText(['Browse', 'Connections'])
    await expect(navigation.getByRole('link')).toHaveText([
      'Trending',
      'Search',
      'Torznab',
      'Stremio',
      'Shared catalogs',
    ])
    await expect(navigation.getByRole('link', { name: 'Administration', exact: true })).toHaveCount(
      0,
    )
    await expect(
      visitor.getByRole('heading', { name: 'Connect your debrid services', exact: true }),
    ).toHaveCount(0)
    await visitor.getByRole('button', { name: 'Create installation link', exact: true }).click()
    const manifest = await visitor.getByLabel('Manifest URL', { exact: true }).inputValue()
    expect((await context.request.get(new URL(manifest).pathname)).status()).toBe(200)
    expect((await context.request.get('/api/secrets')).status()).toBe(401)
    // Restore the role after intentionally probing an admin-only endpoint.
    await visitor.reload()
    await navigation.getByRole('link', { name: 'Shared catalogs', exact: true }).click()
    await expect(visitor.locator('dl[aria-label="Connection summary"]')).toContainText(
      'Torrents + details · Metadata · Debrid cache',
    )
    await openDisclosure(visitor, 'Shared data')
    await visitor.getByLabel('Torrent records', { exact: true }).uncheck()
    await visitor.getByRole('button', { name: 'Debrid services', exact: true }).click()
    await visitor.getByRole('menuitemcheckbox', { name: 'TorBox', exact: true }).check()
    await visitor.keyboard.press('Escape')
    const readCatalog = await createVisitorCatalog(visitor)
    expect((await readCatalog()).entities).toEqual({
      torrents: false,
      metadata: true,
      availability: true,
      availability_services: ['torbox'],
    })
    await openDisclosure(page, 'Trusted shared catalog data')
    const policy = page.getByRole('form', { name: 'Trusted shared catalog data', exact: true })
    await policy.getByLabel('Torrent records', { exact: true }).uncheck()
    await policy.getByLabel('Debrid cache observations', { exact: true }).uncheck()
    await saveSettings(policy, '/api/trusted-catalog')
    const summary = visitor.locator('dl[aria-label="Connection summary"]')
    await expect(summary.getByText('Metadata', { exact: true })).toBeVisible()
    await expect(summary).not.toContainText('Published fields')
    const payload = await readCatalog()
    expect(payload.entities).toEqual({ torrents: false, metadata: true })
    expect(payload.items).toEqual([])
    await navigation.getByRole('link', { name: 'Search', exact: true }).click()
    await expect(visitor.getByLabel('Title, author or identifier', { exact: true })).toBeVisible()
    await expect(visitor.getByLabel('AllDebrid API key', { exact: true })).toHaveCount(0)
    await visitor.getByLabel('Title, author or identifier', { exact: true }).fill('Example')
    await visitor.getByRole('button', { name: 'Search', exact: true }).click()
    await expect(visitor.getByText('No matching titles', { exact: true })).toBeVisible()
    await visitor.getByRole('tab', { name: 'Torrents' }).click()
    await expect(visitor.getByRole('tab', { name: 'Settings' })).toHaveCount(0)
    await openDisclosure(visitor, 'Sorting')
    await expect(
      visitor.getByLabel('Sort by', { exact: true }).locator('option[value="seeders"]'),
    ).toHaveCount(0)
    expect((await (await context.request.get('/api/trusted/config')).json()).seeders_enabled).toBe(
      false,
    )
    await page
      .locator('section')
      .filter({ has: page.getByRole('heading', { name: 'reader@mail.example', exact: true }) })
      .getByRole('button', { name: 'Edit', exact: true })
      .click()
    const edit = page.getByRole('dialog', { name: 'Edit trusted user', exact: true })
    await edit.getByRole('switch', { name: 'Enable account', exact: true }).uncheck()
    await edit.getByRole('button', { name: 'Save', exact: true }).click()
    await expect(edit).toBeHidden()
    expect((await context.request.get(new URL(manifest).pathname)).status()).toBe(401)
    await visitor.reload()
    await expect(visitor.getByRole('tab', { name: 'Trusted user', exact: true })).toBeVisible()
  } finally {
    await context.close()
  }
})

test('trusted account controls fit on mobile and saved permissions remain explicit', async ({
  page,
  server,
}) => {
  await page.setViewportSize({ width: 375, height: 812 })
  await page.goto('/trusted-users')
  await page.getByRole('button', { name: 'Add user', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: 'Add trusted user', exact: true })
  await dialog.getByLabel('Email', { exact: true }).fill('mobile.reader@mail.example')
  try {
    await dialog.getByLabel('Password', { exact: true }).fill('reader-' + server.password)
  } catch {
    throw new Error('Could not fill the isolated trusted-user credential.')
  }
  const permissions = dialog.locator('details').filter({
    has: page.locator('summary').getByText('Permissions', { exact: true }),
  })
  // Help and disclosure are distinct actions. A summary's center can land on
  // the help icon at narrow widths, depending on the platform's font metrics.
  await dialog.getByRole('button', { name: 'About Permissions', exact: true }).click()
  await expect(page.getByRole('dialog', { name: 'About Permissions', exact: true })).toBeVisible()
  await expect(permissions).not.toHaveAttribute('open', '')
  await page.keyboard.press('Escape')
  await permissions.locator('summary').getByText('Permissions', { exact: true }).click()
  await expect(permissions).toHaveAttribute('open', '')
  await dialog.getByRole('switch', { name: 'Allow Torznab connections', exact: true }).check()
  // Credential managers can populate the native field without a React event.
  try {
    await dialog.getByLabel('Password', { exact: true }).evaluate((element, password) => {
      ;(element as HTMLInputElement).value = password
    }, 'reader-' + server.password)
  } catch {
    throw new Error('Could not populate the isolated trusted-user credential.')
  }
  await dialog.getByRole('button', { name: 'Create user', exact: true }).click()
  await expect(dialog).toBeHidden()
  await page
    .locator('section')
    .filter({
      has: page.getByRole('heading', { name: 'mobile.reader@mail.example', exact: true }),
    })
    .getByRole('button', { name: 'Edit', exact: true })
    .click()
  const edit = page.getByRole('dialog', { name: 'Edit trusted user', exact: true })
  await expect(edit.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()
  await expect(edit.getByRole('switch', { name: 'Enable account', exact: true })).not.toBeChecked()
  await expect(edit.getByLabel('Replace password', { exact: true })).toHaveAttribute(
    'autocomplete',
    'new-password',
  )
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth - innerWidth),
  ).toBeLessThanOrEqual(0)
  const widths = await edit.evaluate((node) => ({
    content: node.scrollWidth,
    visible: node.clientWidth,
  }))
  expect(widths.content - widths.visible).toBeLessThanOrEqual(1)
  if (process.env.QA_DIRECTORY)
    await page.screenshot({
      path: `${process.env.QA_DIRECTORY}/trusted-editor-mobile.png`,
      fullPage: true,
      animations: 'disabled',
    })
  await page.keyboard.press('Escape')
  await expect(edit).toBeHidden()
  await page.getByRole('button', { name: 'Delete', exact: true }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Delete user' }).click()
  await expect(
    page.getByText('Trusted user “mobile.reader@mail.example” deleted.', { exact: true }),
  ).toBeVisible()
  await expect(
    page.getByRole('heading', { name: 'mobile.reader@mail.example', exact: true }),
  ).toHaveCount(0)
})

test('trusted personal credentials reuse the public forms and remember announces separately from anonymous visitors', async ({
  page,
  server,
  browser,
}) => {
  const session = await (await page.request.get('/api/session')).json()
  const headers = { Origin: server.origin, 'X-CSRF-Token': session.csrf_token }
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
            adapter: 'json',
            url: server.sourceURL,
            enabled: false,
          }),
        },
      })
    ).status(),
  ).toBe(200)
  await page.goto('/trusted-users')
  await page.getByRole('button', { name: 'Add user', exact: true }).click()
  const editor = page.getByRole('dialog', { name: 'Add trusted user', exact: true })
  await editor.getByLabel('Email', { exact: true }).fill('personal.reader@mail.example')
  await editor.getByLabel('Password', { exact: true }).fill('synthetic personal password')
  await editor.getByRole('switch', { name: 'Enable account', exact: true }).check()
  await editor.locator('summary').getByText('Permissions', { exact: true }).click()
  for (const name of ['Allow Search', 'Allow Torznab connections', 'Allow Stremio connections'])
    await editor.getByRole('switch', { name, exact: true }).check()
  await editor.locator('summary').filter({ hasText: 'Credentials' }).click()
  for (const name of ['Use instance debrid accounts', 'Use instance announce URLs']) {
    const option = editor.getByRole('switch', { name, exact: true })
    await expect(option).toBeChecked()
    await option.uncheck()
  }
  await editor.getByRole('button', { name: 'Create user', exact: true }).click()
  await expect(editor).toBeHidden()
  const context = await browser.newContext({ baseURL: server.origin })
  const visitor = await context.newPage()
  try {
    await visitor.goto('/user-login')
    await visitor.getByLabel('Email', { exact: true }).fill('personal.reader@mail.example')
    await visitor.getByLabel('Password', { exact: true }).fill('synthetic personal password')
    await visitor.getByRole('button', { name: 'Sign in', exact: true }).click()
    await expect(visitor.getByRole('link', { name: 'Configure Debrid', exact: true })).toBeVisible()
    const navigation = visitor.getByRole('navigation', { name: 'Main navigation', exact: true })
    // Torznab needs neither a debrid key nor a saved announce URL.
    await navigation.getByRole('link', { name: 'Torznab', exact: true }).click()
    await visitor.getByRole('button', { name: 'Create connection link', exact: true }).click()
    await expect(visitor.getByLabel('API key', { exact: true })).not.toHaveValue('')
    await navigation.getByRole('link', { name: 'Debrid', exact: true }).click()
    const debridForm = visitor.getByRole('form', { name: 'Debrid configuration', exact: true })
    const playbackForm = visitor.getByRole('form', { name: 'Announce URLs', exact: true })
    await expect(visitor.locator('section.section-card')).toHaveCount(2)
    await expect(
      debridForm.getByRole('heading', { name: 'Debrid settings', exact: true, level: 2 }),
    ).toBeVisible()
    await expect(
      playbackForm.getByRole('heading', { name: 'Announce URLs', exact: true, level: 2 }),
    ).toBeVisible()
    await expect(debridForm.getByLabel('TorBox API key', { exact: true })).toBeVisible()
    const own = 'https://announce.example/synthetic-personal-passkey/announce'
    const announce = playbackForm.getByLabel('Example Library announce URL', { exact: true })
    await announce.fill(own)
    await playbackForm.getByRole('button', { name: 'Save', exact: true }).click()
    await expect(announce).toHaveValue('')
    await expect(announce).toHaveAttribute(
      'placeholder',
      'Saved on this browser · enter a URL to replace it',
    )
    await navigation.getByRole('link', { name: 'Torznab', exact: true }).click()
    await visitor.getByRole('button', { name: 'Create connection link', exact: true }).click()
    await expect(visitor.getByLabel('API key', { exact: true })).not.toHaveValue('')
    const key = await visitor.getByLabel('API key', { exact: true }).inputValue()
    expect(
      (
        await context.request.get('/trusted/torznab/api?t=caps&apikey=' + encodeURIComponent(key))
      ).status(),
    ).toBe(200)
    const stored = await visitor.evaluate(() => JSON.stringify(localStorage))
    expect(stored).not.toContain(own)
    expect(stored).not.toContain('synthetic personal password')
    expect(stored).toContain('aiosources.public.credentials.trusted:')
    expect(
      await visitor.evaluate(() => localStorage.getItem('aiosources.public.credentials')),
    ).toBeNull()
    // A credential that the instance can no longer read must not block a new entry.
    await visitor.evaluate(() => {
      const name = Object.keys(localStorage).find((key) => key.includes('.trusted:'))!
      const saved = JSON.parse(localStorage.getItem(name)!)
      localStorage.setItem(name, JSON.stringify({ ...saved, credential: 'x'.repeat(64) }))
    })
    await visitor.goto('/trusted/debrid')
    const refusal = playbackForm.getByText(
      'Your saved credentials are no longer available. Enter them again.',
      { exact: true },
    )
    await announce.fill(own)
    await playbackForm.getByRole('button', { name: 'Save', exact: true }).click()
    await expect(refusal).toBeVisible()
    await expect(announce).toHaveValue(own)
    await playbackForm.getByRole('button', { name: 'Save', exact: true }).click()
    await expect(playbackForm.getByText('Changes saved.', { exact: true })).toBeVisible()
    await expect(announce).toHaveValue('')
    // A refused key stays in the form next to the message that names its service.
    const torbox = debridForm.getByLabel('TorBox API key', { exact: true })
    await visitor.route('**/api/trusted/credentials', (route) =>
      route.fulfill({
        status: 502,
        json: { error: 'TorBox: The provider refused the credential.', code: 'authentication' },
      }),
    )
    await torbox.fill('synthetic-refused-key')
    await debridForm.getByRole('button', { name: 'Save', exact: true }).click()
    await expect(visitor.getByText(/^TorBox: The provider refused/)).toBeVisible()
    await expect(torbox).toHaveValue('synthetic-refused-key')
    await expect(debridForm.getByRole('button', { name: 'Save', exact: true })).toBeEnabled()
    await torbox.fill('')
    // Without a configured address, the pages say so before anything is typed.
    await visitor.route('**/api/trusted/config', async (route) => {
      const response = await route.fetch()
      const info = await response.json()
      expect(info.connection_ready).toBe(true)
      await route.fulfill({ response, json: { ...info, connection_ready: false } })
    })
    const missingAddress = visitor.getByRole('heading', {
      name: 'Instance address required',
      exact: true,
    })
    await visitor.reload()
    await expect(missingAddress).toBeVisible()
    await torbox.fill('synthetic-unsaved-key')
    await expect(debridForm.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()
    await torbox.fill('')
    await navigation.getByRole('link', { name: 'Torznab', exact: true }).click()
    await expect(missingAddress).toBeVisible()
    await expect(
      visitor.getByRole('button', { name: 'Create connection link', exact: true }),
    ).toBeDisabled()
    await navigation.getByRole('link', { name: 'Stremio', exact: true }).click()
    await expect(missingAddress).toBeVisible()
    await expect(visitor.getByRole('link', { name: 'Configure Debrid', exact: true })).toBeVisible()
    await expect(
      visitor.getByRole('heading', { name: 'Create installation link', exact: true }),
    ).toHaveCount(0)
    await expect(
      visitor.getByRole('button', { name: 'Create installation link', exact: true }),
    ).toHaveCount(0)
    expect((await context.request.get('/api/secrets')).status()).toBe(401)
  } finally {
    await context.close()
  }
})

test('Public offers instance credentials only after explicit administrator authorization', async ({
  page,
  server,
  browser,
}) => {
  await page.goto('/public-access')
  const form = await openPublicAccessEditor(page)
  await form.locator('summary').getByText('Permissions', { exact: true }).click()
  await form.getByRole('switch', { name: 'Enable public access', exact: true }).check()
  await form.getByRole('switch', { name: 'Allow seeder checks' }).uncheck()
  await form.locator('summary').filter({ hasText: 'Credentials' }).click()
  for (const name of ['Use instance debrid accounts', 'Use instance announce URLs']) {
    const option = form.getByRole('switch', { name, exact: true })
    await expect(option).not.toBeChecked()
    await option.check()
  }
  await savePublicAccessEditor(form)
  const context = await browser.newContext({ baseURL: server.origin })
  const visitor = await context.newPage()
  try {
    await visitor.goto('/public')
    await expect(
      visitor.getByRole('heading', { name: 'Create installation link', exact: true }),
    ).toBeVisible()
    await expect(visitor.getByLabel('TorBox API key', { exact: true })).toHaveCount(0)
    await expect(visitor.getByRole('heading', { name: 'Announce URLs', exact: true })).toHaveCount(
      0,
    )
    await visitor.getByRole('button', { name: 'Create installation link', exact: true }).click()
    await expect(visitor.getByLabel('Manifest URL', { exact: true })).not.toHaveValue('')
    const manifest = await visitor.getByLabel('Manifest URL', { exact: true }).inputValue()
    expect((await context.request.get(new URL(manifest).pathname)).status()).toBe(200)
    const publicInfo = await (await context.request.get('/api/public/config')).json()
    expect(publicInfo.seeders_enabled).toBe(false)
    const editAgain = await openPublicAccessEditor(page)
    await openDisclosure(editAgain, 'Permissions')
    const allowSeeders = editAgain.getByRole('switch', { name: 'Allow seeder checks' })
    await expect(allowSeeders).not.toBeChecked()
    await allowSeeders.check()
    await editAgain.locator('summary').filter({ hasText: 'Credentials' }).click()
    await editAgain
      .getByRole('switch', { name: 'Use instance debrid accounts', exact: true })
      .uncheck()
    await savePublicAccessEditor(editAgain)
    expect((await context.request.get(new URL(manifest).pathname)).status()).toBe(401)
    await visitor.reload()
    await expect(visitor.getByRole('link', { name: 'Configure Debrid', exact: true })).toBeVisible()
    await visitor.getByRole('link', { name: 'Configure Debrid', exact: true }).click()
    await expect(visitor.getByLabel('TorBox API key', { exact: true })).toBeVisible()
  } finally {
    await context.close()
  }
})

test('a failed third Search category preserves a trusted session and completed results', async ({
  page,
  server,
  browser,
}) => {
  const session = await (await page.request.get('/api/session')).json()
  const created = await page.request.post('/api/trusted-users', {
    headers: { 'X-CSRF-Token': session.csrf_token, Origin: server.origin },
    data: {
      email: 'search.reader@mail.example',
      password: 'reader-' + server.password,
      enabled: true,
    },
  })
  expect(created.status()).toBe(201)
  const context = await browser.newContext({ baseURL: server.origin })
  const visitor = await context.newPage()
  let releaseBooks!: () => void
  const books = new Promise<void>((resolve) => {
    releaseBooks = resolve
  })
  let recovered = false
  let searched = 0
  let sessionProbes = 0
  await context.route('**/*', async (route) => {
    const url = new URL(route.request().url())
    if (url.origin !== server.origin) return route.abort('blockedbyclient')
    if (url.pathname === '/api/session') sessionProbes++
    if (url.pathname === '/api/trusted/catalog/search') {
      searched++
      const kind = url.searchParams.get('type') || ''
      if (kind === 'ebook,audiobook,book') {
        await books
        if (!recovered)
          return route.fulfill({
            status: 401,
            json: { error: 'Synthetic provider credential failure.' },
          })
      }
      if (kind === 'software' || kind === 'music') {
        return route.fulfill({
          json: { items: [], total: 0, limit: 50, offset: 0 },
        })
      }
      const index = ['movie,tv', 'game', 'ebook,audiobook,book'].indexOf(kind)
      return route.fulfill({
        json: {
          items: [
            {
              id: index + 1,
              type: ['movie', 'game', 'book'][index],
              title: ['Example Video', 'Example Game', 'Example Book'][index],
              years: [2026],
              releases: 1,
              providers: [],
              ranking: { precision: 4, relevance: 1, year: 2026 - index },
            },
          ],
          total: 1,
          limit: 50,
          offset: 0,
        },
      })
    }
    return route.continue()
  })
  try {
    await visitor.goto('/login')
    await visitor.getByLabel('Email', { exact: true }).fill('search.reader@mail.example')
    try {
      await visitor.getByLabel('Password', { exact: true }).fill('reader-' + server.password)
    } catch {
      throw new Error('Could not populate isolated trusted credentials.')
    }
    await visitor.getByRole('button', { name: 'Sign in', exact: true }).click()
    await expect(
      visitor.getByRole('heading', { name: 'Stremio', exact: true, level: 1 }),
    ).toBeVisible()
    await visitor.goto('/trusted/search?q=example')
    await expect.poll(() => searched).toBe(5)
    await expect(visitor.locator('[data-slot="catalog-card-title"]')).toHaveText([
      'Example Video',
      'Example Game',
    ])
    await expect(
      visitor.locator('summary').getByText('Debrid services', { exact: true }),
    ).toHaveCount(0)
    releaseBooks()
    await expect(
      visitor.getByText('Synthetic provider credential failure.', { exact: true }),
    ).toBeVisible()
    await expect.poll(() => sessionProbes).toBeGreaterThanOrEqual(2)
    await expect(visitor.getByRole('tab', { name: 'Trusted user', exact: true })).toHaveCount(0)
    await expect(visitor.locator('[data-slot="catalog-card-title"]')).toHaveText([
      'Example Video',
      'Example Game',
    ])
    expect((await context.request.get('/api/trusted/config')).status()).toBe(200)
    recovered = true
    await visitor.getByRole('button', { name: 'Try again', exact: true }).click()
    await expect(visitor.locator('[data-slot="catalog-card-title"]')).toHaveText([
      'Example Video',
      'Example Game',
      'Example Book',
    ])
  } finally {
    releaseBooks()
    await context.close()
  }
})

test('turning access off warns and asks before revoking links', async ({ page }) => {
  await page.goto('/administration/users')
  const created = await page.request.post('/api/trusted-users', {
    headers: await mutationHeaders(page),
    data: {
      email: 'reader@mail.example',
      password: 'synthetic reader password',
      enabled: true,
      stremio_enabled: true,
    },
  })
  expect(created.status()).toBe(201)
  const user = async () => (await (await page.request.get('/api/trusted-users')).json()).items[0]
  const publicAccess = async () => (await page.request.get('/api/public-access')).json()
  const { revision } = await user()
  await page.reload()
  const confirmation = page.getByRole('alertdialog')

  const account = page.getByRole('switch', { name: 'Enable reader@mail.example', exact: true })
  await account.click()
  await confirmation.getByRole('button', { name: 'Back', exact: true }).click()
  await expect(account).toBeChecked()
  expect(await user()).toMatchObject({ enabled: true, revision })

  await page.getByRole('button', { name: 'Edit', exact: true }).last().click()
  const editor = page.getByRole('dialog', { name: 'Edit trusted user', exact: true })
  const warning = editor.getByText(
    'Saving signs this user out and revokes their links and saved keys.',
    { exact: true },
  )
  await expect(warning).toHaveCount(0)
  await editor.getByLabel('Email', { exact: true }).fill('renamed@mail.example')
  await expect(warning).toBeVisible()
  await editor.getByLabel('Email', { exact: true }).fill('reader@mail.example')
  await expect(warning).toHaveCount(0)
  await page.keyboard.press('Escape')

  await account.click()
  await confirmation.getByRole('button', { name: 'Disable access', exact: true }).click()
  await expect(confirmation).toBeHidden()
  await expect(account).not.toBeChecked()
  expect((await user()).enabled).toBe(false)
  await account.click()
  await expect(account).toBeChecked()
  await expect(confirmation).toBeHidden()

  const visitors = page.getByRole('switch', { name: 'Enable public access', exact: true })
  await visitors.click()
  await expect(visitors).toBeChecked()
  const publicEditor = await openPublicAccessEditor(page)
  const publicWarning = publicEditor.getByText('Saving revokes existing public links.', {
    exact: true,
  })
  await openDisclosure(page, 'Permissions')
  await publicEditor.getByRole('switch', { name: 'Allow Trending', exact: true }).click()
  await expect(publicWarning).toHaveCount(0)
  await publicEditor.getByRole('switch', { name: 'Enable public access', exact: true }).click()
  await expect(publicWarning).toBeVisible()
  await publicEditor.getByRole('switch', { name: 'Enable public access', exact: true }).click()
  await publicEditor.getByRole('switch', { name: 'Allow Trending', exact: true }).click()
  await page.keyboard.press('Escape')
  await visitors.click()
  await confirmation.getByRole('button', { name: 'Back', exact: true }).click()
  expect((await publicAccess()).enabled).toBe(true)
  await visitors.click()
  await confirmation.getByRole('button', { name: 'Disable access', exact: true }).click()
  await expect(visitors).not.toBeChecked()
  expect((await publicAccess()).enabled).toBe(false)
})

test('a new account keeps its form usable when a later step or the account itself is refused', async ({
  page,
}) => {
  await saveAntivirus(page, { enabled: true })
  let refusals = 1
  await page.route('**/api/settings/security/virustotal', async (route) => {
    if (route.request().method() !== 'PUT' || !refusals) return route.fallback()
    refusals--
    await route.fulfill({
      status: 409,
      json: { error: 'The state has changed. Reload before trying again.' },
    })
  })
  await page.goto('/administration/users')
  await page.getByRole('button', { name: 'Add user', exact: true }).click()
  const editor = page.getByRole('dialog', { name: /^(Add|Edit) trusted user$/ })
  const save = editor.getByRole('button', { name: /^(Create user|Save)$/ })
  const conflict = editor.getByText('This account changed elsewhere.', { exact: false })
  await editor.getByLabel('Email', { exact: true }).fill('reader@mail.example')
  await editor.getByLabel('Password', { exact: true }).fill('synthetic reader password')
  await editor.locator('summary').getByText('Permissions', { exact: true }).click()
  await editor.getByRole('switch', { name: 'Allow antivirus scanning', exact: true }).click()
  await save.click()
  await expect(conflict).toBeVisible()
  await expect(
    editor.getByRole('heading', { name: 'Edit trusted user', exact: true }),
  ).toBeVisible()
  await editor.getByRole('button', { name: 'Reload and keep my changes', exact: true }).click()
  await expect(conflict).toBeHidden()
  await save.click()
  await expect(editor).toBeHidden()
  const users = await (await page.request.get('/api/trusted-users')).json()
  expect(users.items).toHaveLength(1)

  await page.getByRole('button', { name: 'Add user', exact: true }).click()
  await editor.getByLabel('Email', { exact: true }).fill('reader@mail.example')
  const password = editor.getByLabel('Password', { exact: true })
  await password.fill('synthetic second password')
  await save.click()
  await expect(editor.getByRole('alert')).toBeVisible()
  await expect(password).toHaveValue('synthetic second password')
})
