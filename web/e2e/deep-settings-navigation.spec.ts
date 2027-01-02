import { test, expect } from './fixtures'

const proxyAddress = 'socks5://gateway.example:1080'

test('creating an access from a long settings list never opens an existing hidden access', async ({
  page,
}) => {
  const session = await (await page.request.get('/api/session')).json()
  for (let index = 1; index <= 51; index++) {
    const response = await page.request.post('/api/stremio/connections', {
      headers: { 'X-CSRF-Token': session.csrf_token },
      data: {
        name: `Example access ${String(index).padStart(2, '0')}`,
        enabled: false,
        scope: 'all',
        fields: ['title', 'info_hash'],
        stream_preferences: { mode: 'all', language: '' },
      },
    })
    expect(response.status()).toBe(201)
  }
  await page.goto('/addon/settings')
  for (const keyboard of [false, true]) {
    await page.getByRole('button', { name: 'Search settings', exact: true }).click()
    const search = page.getByRole('dialog', { name: 'Search settings', exact: true })
    await expect(search.getByRole('combobox')).toBeFocused()
    await search.getByRole('combobox').fill('stremio access name')
    await expect(search.getByRole('option').first()).toContainText('Access name')
    await search.getByRole('option').first().click()
    const choices = page.getByRole('dialog', { name: 'Choose Stremio access', exact: true })
    await expect(choices.getByRole('option')).toHaveCount(51)
    await expect(choices.getByText('51 configurations · 50 shown', { exact: true })).toBeVisible()
    if (keyboard) {
      await choices.getByRole('combobox').press('ArrowUp')
      await choices.getByRole('combobox').press('Enter')
    } else await choices.getByRole('option', { name: 'Create access…', exact: true }).click()
    const editor = page.getByRole('dialog', { name: 'Create access', exact: true })
    await expect(editor.getByLabel('Access name', { exact: true })).toHaveValue('')
    await editor.getByRole('button', { name: 'Close', exact: true }).click()
  }
})

test.beforeEach(async ({ page }) => {
  const session = await (await page.request.get('/api/session')).json()
  const network = await (await page.request.get('/api/settings/network')).json()
  const response = await page.request.put('/api/settings/network', {
    headers: { 'X-CSRF-Token': session.csrf_token },
    data: {
      ...network,
      proxies: [
        { id: 'proxy-alpha', name: 'Alpha gateway' },
        { id: 'proxy-beta', name: 'Beta gateway' },
      ].map((proxy) => ({
        ...proxy,
        url: proxyAddress,
        enabled: false,
        type: '',
        username_ref: '',
        password_ref: '',
        api_password_ref: '',
      })),
    },
  })
  expect(response.status()).toBe(200)
})

test('closing a settings-linked editor keeps directory filters usable without reopening it', async ({
  page,
}) => {
  await page.goto('/network/outgoing?configure=new#setting=proxy.name')
  const editor = page.getByRole('dialog', { name: 'Add proxy', exact: true })
  await expect(editor.getByLabel('Name', { exact: true })).toBeFocused()
  await editor.getByRole('button', { name: 'Close', exact: true }).click()
  await expect(editor).toHaveCount(0)
  await page.goto('/network/outgoing?selection=unknown-proxy')
  await expect(page.getByText('No proxies match these filters', { exact: true })).toBeVisible()
  await expect(editor).toHaveCount(0)
})

test('settings search preserves a new proxy draft when opening another field in that editor', async ({
  page,
}) => {
  await page.goto('/network/outgoing?configure=new#setting=proxy.name')
  const editor = page.getByRole('dialog', { name: 'Add proxy', exact: true })
  await expect(editor.getByLabel('Name', { exact: true })).toBeFocused()
  await editor.getByLabel('Name', { exact: true }).fill('Example gateway')
  await editor.getByLabel('Proxy URL', { exact: true }).fill(proxyAddress)
  await page.keyboard.press('Control+k')
  const search = page.getByRole('dialog', { name: 'Search settings', exact: true })
  await expect(search.getByRole('combobox')).toBeFocused()
  await search.getByRole('combobox').fill('proxy username')
  await expect(search.getByRole('option').first()).toContainText('Username')
  await search.getByRole('option').first().click()
  await page
    .getByRole('dialog', { name: 'Choose proxy', exact: true })
    .getByRole('option', { name: /Add proxy/ })
    .click()
  await expect(editor.getByLabel('Username', { exact: true })).toBeVisible()
  await expect(editor.getByLabel('Name', { exact: true })).toHaveValue('Example gateway')
  await expect(editor.getByLabel('Proxy URL', { exact: true })).toHaveValue(proxyAddress)
  await expect(page.getByRole('alertdialog', { name: 'Unsaved changes' })).toHaveCount(0)
})

test('Back between settings-linked editors protects the current unsaved connection', async ({
  page,
}) => {
  await page.goto('/network/outgoing?configure=proxy-alpha#setting=proxy.name')
  const editor = page.getByRole('dialog', { name: 'Edit proxy', exact: true })
  await expect(editor.getByLabel('Name', { exact: true })).toBeFocused()
  await editor.getByRole('button', { name: 'Close', exact: true }).click()
  await page.getByRole('button', { name: 'Search settings', exact: true }).click()
  const search = page.getByRole('dialog', { name: 'Search settings', exact: true })
  await expect(search.getByRole('combobox')).toBeFocused()
  await search.getByRole('combobox').fill('proxy name')
  await expect(search.getByRole('option').first()).toContainText('Name')
  await search.getByRole('option').first().click()
  await page
    .getByRole('dialog', { name: 'Choose proxy', exact: true })
    .getByRole('option', { name: /Beta gateway/ })
    .click()
  await expect(editor.getByLabel('Name', { exact: true })).toBeFocused()
  await editor.getByLabel('Name', { exact: true }).fill('Unsaved gateway')
  await page.goBack()
  const guard = page.getByRole('alertdialog', { name: 'Unsaved changes', exact: true })
  await expect(guard).toBeVisible()
  await guard.getByRole('button', { name: 'Keep editing', exact: true }).click()
  await expect(editor.getByLabel('Name', { exact: true })).toHaveValue('Unsaved gateway')
  await expect(page).toHaveURL(/configure=proxy-beta/)
  await page.goBack()
  await guard.getByRole('button', { name: 'Discard changes', exact: true }).click()
  await expect(editor.getByLabel('Name', { exact: true })).toHaveValue('Alpha gateway')
})

test('a field search preserves a manually opened new editor and can reopen it after closing', async ({
  page,
}) => {
  await page.goto('/network/outgoing')
  await page.getByRole('button', { name: 'Add proxy', exact: true }).click()
  const editor = page.getByRole('dialog', { name: 'Add proxy', exact: true })
  await expect(editor.getByLabel('Name', { exact: true })).toBeFocused()
  await editor.getByLabel('Name', { exact: true }).fill('Manual draft')
  for (let attempt = 0; attempt < 2; attempt++) {
    await page.keyboard.press('Control+k')
    const search = page.getByRole('dialog', { name: 'Search settings', exact: true })
    await expect(search.getByRole('combobox')).toBeFocused()
    await search.getByRole('combobox').fill('proxy username')
    await expect(search.getByRole('option').first()).toContainText('Username')
    await search.getByRole('option').first().click()
    await page
      .getByRole('dialog', { name: 'Choose proxy', exact: true })
      .getByRole('option', { name: /Add proxy/ })
      .click()
    await expect(editor.getByLabel('Username', { exact: true })).toBeFocused()
    await expect(editor.getByLabel('Name', { exact: true })).toHaveValue(
      attempt === 0 ? 'Manual draft' : '',
    )
    await editor.getByRole('button', { name: 'Close', exact: true }).click()
    if (attempt === 0)
      await page
        .getByRole('alertdialog', { name: 'Unsaved changes', exact: true })
        .getByRole('button', { name: 'Discard changes', exact: true })
        .click()
    await expect(editor).toHaveCount(0)
  }
})

for (const format of ['stremio', 'torznab'] as const) {
  test(`${format} protects unsaved access settings when navigating Back to another access`, async ({
    page,
  }) => {
    const session = await (await page.request.get('/api/session')).json()
    const endpoint = format === 'stremio' ? '/api/stremio/connections' : '/api/torznab/endpoints'
    const route = format === 'stremio' ? '/addon/settings' : '/torznab'
    const ids: string[] = []
    for (const name of ['First access', 'Second access']) {
      const response = await page.request.post(endpoint, {
        headers: { 'X-CSRF-Token': session.csrf_token },
        data: {
          name,
          enabled: false,
          scope: 'all',
          fields: ['title', 'info_hash'],
          ...(format === 'stremio'
            ? { stream_preferences: { mode: 'all', language: '' } }
            : { torznab_preferences: {} }),
        },
      })
      expect(response.status()).toBe(201)
      ids.push((await response.json()).share.id)
    }
    await page.goto(`${route}?configure=${ids[0]}#setting=${format}.name`)
    const editor = page.getByRole('dialog', { name: 'Edit access', exact: true })
    await expect(editor.getByLabel('Access name', { exact: true })).toBeFocused()
    await editor.getByRole('button', { name: 'Close', exact: true }).click()
    await page.getByRole('button', { name: 'Search settings', exact: true }).click()
    const search = page.getByRole('dialog', { name: 'Search settings', exact: true })
    await expect(search.getByRole('combobox')).toBeFocused()
    await search.getByRole('combobox').fill(`${format} access name`)
    await expect(search.getByRole('option').first()).toContainText('Access name')
    await search.getByRole('option').first().click()
    await page
      .getByRole('dialog', {
        name: format === 'stremio' ? 'Choose Stremio access' : 'Choose Torznab access',
        exact: true,
      })
      .getByRole('option', { name: /Second access/ })
      .click()
    await expect(editor.getByLabel('Access name', { exact: true })).toBeFocused()
    await editor.getByLabel('Access name', { exact: true }).fill('Unsaved access')
    await page.goBack()
    const guard = page.getByRole('alertdialog', { name: 'Unsaved changes', exact: true })
    await expect(guard).toBeVisible()
    await guard.getByRole('button', { name: 'Keep editing', exact: true }).click()
    await expect(editor.getByLabel('Access name', { exact: true })).toHaveValue('Unsaved access')
    await page.goBack()
    await guard.getByRole('button', { name: 'Discard changes', exact: true }).click()
    await expect(editor.getByLabel('Access name', { exact: true })).toHaveValue('First access')
  })
}
