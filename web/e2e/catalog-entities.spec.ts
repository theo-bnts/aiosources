import { join } from 'node:path'
import { test, expect, addRemotePassword } from './fixtures'
import { openDisclosure } from './disclosures'

const dataOptions = [
  'Torrent records',
  'Identifiers and episodes',
  'Audio and subtitle languages',
  'Audio and video information',
  'File information',
  'Film and series information',
  'Debrid cache observations',
]

test('new shares select all data, persist filters and fit on mobile', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/sharing/settings')
  await page.getByRole('button', { name: 'Create share', exact: true }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByLabel('Recipient / share name', { exact: true }).fill('Example recipient')
  await expect(dialog.locator('summary').filter({ hasText: 'Shared data' })).toContainText(
    'Torrents + details · Metadata · Debrid cache',
  )
  await openDisclosure(dialog, 'Shared data')
  for (const name of dataOptions)
    await expect(dialog.getByRole('switch', { name, exact: true })).toBeChecked()
  await dialog.getByRole('button', { name: 'Published fields', exact: true }).click()
  await page.getByRole('menuitemcheckbox', { name: 'Info hash', exact: true }).uncheck()
  await page.keyboard.press('Escape')
  await expect(
    dialog.getByRole('switch', { name: 'Debrid cache observations', exact: true }),
  ).toBeEnabled()
  await expect(
    dialog.getByRole('switch', { name: 'Debrid cache observations', exact: true }),
  ).toBeChecked()
  const debridServices = dialog.getByRole('button', { name: 'Debrid services', exact: true })
  await expect(debridServices).not.toHaveAccessibleDescription(/TorBox/)
  await debridServices.click()
  await page.getByRole('menuitemcheckbox', { name: 'TorBox', exact: true }).check()
  await page.keyboard.press('Escape')
  // Screen readers hear the selection with the name of the field.
  await expect(debridServices).toHaveAccessibleDescription(/TorBox/)
  await dialog.getByRole('button', { name: 'Published fields', exact: true }).click()
  await page.getByRole('menuitemcheckbox', { name: 'Info hash', exact: true }).check()
  await page.keyboard.press('Escape')
  // Resizing can bring a help icon under the pointer and open its dialog.
  await page.mouse.move(0, 0)
  for (const width of [320, 390, 1280]) {
    await page.setViewportSize({ width, height: 844 })
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
    expect(await dialog.evaluate((element) => element.scrollWidth <= element.clientWidth + 1)).toBe(
      true,
    )
    await dialog.evaluate((element) => {
      element.scrollTop = 0
    })
    if (process.env.QA_DIRECTORY)
      await page.screenshot({
        path: join(process.env.QA_DIRECTORY, `catalog-sharing-${width}.png`),
      })
  }
  await dialog.getByRole('button', { name: 'Create share', exact: true }).click()
  await page.getByRole('button', { name: 'I have saved the password', exact: true }).click()
  const saved = (await (await page.request.get('/api/shares')).json()).items
  expect(saved).toHaveLength(1)
  expect(saved[0].enabled).toBe(false)
  expect(saved[0].catalog_entities).toEqual({
    metadata: true,
    availability: true,
    availability_services: ['torbox'],
    identifiers: true,
    languages: true,
    technical: true,
    files: true,
  })
  await expect(
    page.getByText('Torrents + details · Metadata · Debrid cache (TorBox)', { exact: true }),
  ).toBeVisible()
  await page.getByRole('button', { name: 'Edit', exact: true }).click()
  await openDisclosure(dialog, 'Shared data')
  await expect(
    dialog.getByRole('switch', { name: 'Film and series information', exact: true }),
  ).toBeChecked()
  await expect(
    dialog.getByRole('switch', { name: 'Debrid cache observations', exact: true }),
  ).toBeChecked()
  await dialog.getByRole('button', { name: 'Published fields', exact: true }).click()
  await page.getByRole('menuitem', { name: 'All published fields', exact: true }).click()
  await expect(dialog.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()
  await dialog.getByRole('switch', { name: 'Audio and video information', exact: true }).uncheck()
  await expect(dialog.getByRole('button', { name: 'Save', exact: true })).toBeEnabled()
  await dialog.getByRole('switch', { name: 'Audio and video information', exact: true }).check()
  await expect(dialog.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()
})

test('new remote catalogs request all data and start disabled', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 844 })
  await page.goto('/remotes/settings')
  await page.getByRole('button', { name: 'Add remote catalog', exact: true }).first().click()
  const dialog = page.getByRole('dialog', { name: 'Add remote catalog', exact: true })
  await dialog.getByLabel('Local source identifier', { exact: true }).fill('example-remote')
  await dialog.getByLabel('Display name', { exact: true }).fill('Example remote')
  await dialog
    .getByLabel('HTTPS catalog URL', { exact: true })
    .fill('https://catalog.example/api/catalogs/example')
  await addRemotePassword(page, 'synthetic-sharing-password')
  await expect(dialog.locator('summary').filter({ hasText: 'Shared data' })).toContainText(
    'Torrents + details · Metadata · Debrid cache',
  )
  await openDisclosure(dialog, 'Shared data')
  for (const name of dataOptions)
    await expect(dialog.getByRole('switch', { name, exact: true })).toBeChecked()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  expect(await dialog.evaluate((element) => element.scrollWidth <= element.clientWidth + 1)).toBe(
    true,
  )
  await dialog.evaluate((element) => {
    element.scrollTop = 0
  })
  if (process.env.QA_DIRECTORY)
    await page.screenshot({ path: join(process.env.QA_DIRECTORY, 'catalog-reception-320.png') })
  await dialog.getByRole('button', { name: 'Create remote catalog', exact: true }).click()
  await expect(dialog).toBeHidden()
  const document = await (await page.request.get('/api/providers/example-remote')).json()
  expect(document.provider.enabled).toBe(false)
  expect(document.provider.catalog_entities).toEqual({
    metadata: true,
    availability: true,
    identifiers: true,
    languages: true,
    technical: true,
    files: true,
  })
  const card = page.getByRole('region', { name: 'Remote catalog Example remote', exact: true })
  await expect(card.getByText('Not synchronized yet', { exact: true })).toBeVisible()
  await card.getByRole('button', { name: 'Edit', exact: true }).click()
  const edit = page.getByRole('dialog', { name: 'Edit remote catalog', exact: true })
  await openDisclosure(edit, 'Shared data')
  await expect(
    edit.getByRole('switch', { name: 'Film and series information', exact: true }),
  ).toBeChecked()
  await expect(edit.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()
})

test('catalog detail settings links open the same leaf controls on both sides', async ({
  page,
}) => {
  for (const [route, entity, label] of [
    ['/sharing/settings', 'share', 'File information'],
    ['/remotes/settings', 'remote', 'Audio and subtitle languages'],
  ]) {
    const key = entity === 'share' ? 'files' : 'languages'
    await page.goto(`${route}?configure=new#setting=${entity}.${key}`)
    const editor = page.getByRole('dialog')
    await expect(editor.getByRole('switch', { name: label, exact: true })).toBeVisible()
    await expect(editor.getByRole('switch', { name: label, exact: true })).toBeFocused()
    await page.keyboard.press('Escape')
  }
})

test('cache-only shares and remote catalogs can omit torrent records and filter debrid services', async ({
  page,
}) => {
  await page.goto('/sharing/settings')
  await page.getByRole('button', { name: 'Create share', exact: true }).click()
  const shareDialog = page.getByRole('dialog')
  await shareDialog.getByLabel('Recipient / share name', { exact: true }).fill('Cache only share')
  await openDisclosure(shareDialog, 'Shared data')
  await shareDialog.getByRole('switch', { name: 'Torrent records', exact: true }).uncheck()
  await expect(
    shareDialog.getByRole('button', { name: 'Published fields', exact: true }),
  ).toHaveCount(0)
  await shareDialog.getByLabel('Film and series information', { exact: true }).uncheck()
  await shareDialog.getByLabel('Debrid cache observations', { exact: true }).uncheck()
  await expect(
    shareDialog.getByRole('button', { name: 'Create share', exact: true }),
  ).toBeDisabled()
  await shareDialog.getByRole('switch', { name: 'Debrid cache observations', exact: true }).check()
  await shareDialog.getByRole('button', { name: 'Debrid services', exact: true }).click()
  await page.getByRole('menuitemcheckbox', { name: 'AllDebrid', exact: true }).check()
  await page.keyboard.press('Escape')
  await shareDialog.getByRole('button', { name: 'Create share', exact: true }).click()
  await page.getByRole('button', { name: 'I have saved the password', exact: true }).click()
  const savedShares = (await (await page.request.get('/api/shares')).json()).items
  expect(savedShares[0].fields).toEqual([])
  expect(savedShares[0].catalog_entities).toEqual({
    torrents: false,
    availability: true,
    availability_services: ['alldebrid'],
  })
  await expect(page.getByText('Debrid cache (AllDebrid)', { exact: true })).toBeVisible()

  await page.goto('/remotes/settings')
  await page.getByRole('button', { name: 'Add remote catalog', exact: true }).first().click()
  const remoteDialog = page.getByRole('dialog', { name: 'Add remote catalog', exact: true })
  await remoteDialog.getByLabel('Local source identifier', { exact: true }).fill('cache-remote')
  await remoteDialog.getByLabel('Display name', { exact: true }).fill('Cache remote')
  await remoteDialog
    .getByLabel('HTTPS catalog URL', { exact: true })
    .fill('https://catalog.example/api/catalogs/cache')
  await addRemotePassword(page, 'synthetic-cache-password')
  await openDisclosure(remoteDialog, 'Shared data')
  await remoteDialog.getByRole('switch', { name: 'Torrent records', exact: true }).uncheck()
  await remoteDialog.getByLabel('Film and series information', { exact: true }).uncheck()
  await remoteDialog.getByRole('button', { name: 'Debrid services', exact: true }).click()
  await page.getByRole('menuitemcheckbox', { name: 'TorBox', exact: true }).check()
  await page.keyboard.press('Escape')
  await remoteDialog.getByRole('button', { name: 'Create remote catalog', exact: true }).click()
  await expect(remoteDialog).toBeHidden()
  const doc = await (await page.request.get('/api/providers/cache-remote')).json()
  expect(doc.provider.catalog_entities).toEqual({
    torrents: false,
    availability: true,
    availability_services: ['torbox'],
  })
})

test('editing basic torrent shares and remotes keeps omitted data options off', async ({
  page,
}) => {
  const session = await (await page.request.get('/api/session')).json()
  const headers = { 'X-CSRF-Token': session.csrf_token }
  const created = await page.request.post('/api/shares', {
    headers,
    data: { name: 'Existing share', scope: 'all', fields: ['title'] },
  })
  expect(created.status()).toBe(201)
  await page.goto('/remotes/settings')
  await page.getByRole('button', { name: 'Add remote catalog', exact: true }).first().click()
  const dialog = page.getByRole('dialog')
  await dialog.getByLabel('Local source identifier', { exact: true }).fill('basic-remote')
  await dialog.getByLabel('Display name', { exact: true }).fill('Existing remote')
  await dialog
    .getByLabel('HTTPS catalog URL', { exact: true })
    .fill('https://catalog.example/api/catalogs/basic')
  await addRemotePassword(page, 'synthetic-sharing-password')
  await openDisclosure(dialog, 'Shared data')
  for (const name of dataOptions.slice(1))
    await dialog.getByRole('switch', { name, exact: true }).uncheck()
  await dialog.getByRole('button', { name: 'Create remote catalog', exact: true }).click()
  await expect(dialog).toBeHidden()
  const document = await (await page.request.get('/api/providers/basic-remote')).json()
  expect(document.provider.catalog_entities).toBeUndefined()
  for (const path of ['/remotes/settings', '/sharing/settings']) {
    await page.goto(path)
    await page.getByRole('button', { name: 'Edit', exact: true }).click()
    await openDisclosure(dialog, 'Shared data')
    await expect(dialog.getByRole('switch', { name: 'Torrent records', exact: true })).toBeChecked()
    for (const name of dataOptions.slice(1))
      await expect(dialog.getByRole('switch', { name, exact: true })).not.toBeChecked()
    const cache = dialog.getByRole('switch', { name: 'Debrid cache observations', exact: true })
    await cache.check()
    await dialog.getByRole('button', { name: 'Debrid services', exact: true }).click()
    await page.getByRole('menuitemcheckbox', { name: 'TorBox', exact: true }).check()
    await page.keyboard.press('Escape')
    await cache.uncheck()
    await expect(dialog.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()
    await cache.check()
    await expect(dialog.getByRole('button', { name: 'Debrid services', exact: true })).toHaveText(
      'TorBox',
    )
    await cache.uncheck()
    await page.keyboard.press('Escape')
    await expect(dialog).toBeHidden()
  }
})
