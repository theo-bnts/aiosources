import { readSource } from './source-fixture'
import { openDisclosure } from './disclosures'
import { test, expect, addRemotePassword } from './fixtures'

test('remote catalogs belong to Sources and use simple intervals with safe concurrent edits', async ({
  page,
  server,
}) => {
  await page.goto('/sharing/remotes?q=synthetic&state=disabled')
  await expect(page).toHaveURL(/\/sources\/remote-catalogs\/settings\?q=synthetic&state=disabled$/)
  await expect(page.getByRole('heading', { name: 'Remote catalogs', level: 1 })).toBeVisible()
  await expect(page.getByRole('tab', { name: 'Settings', exact: true })).toHaveAttribute(
    'aria-selected',
    'true',
  )
  await page.getByRole('button', { name: 'Add remote catalog', exact: true }).first().click()
  const dialog = page.getByRole('dialog')
  for (const label of ['Timing', 'Timezone', 'Cron expression', 'Page budget per tick']) {
    await expect(dialog.getByLabel(label, { exact: true })).toHaveCount(0)
  }
  await openDisclosure(dialog, 'Automatic synchronization')
  await expect(
    dialog.getByRole('switch', { name: 'Automatic synchronization', exact: true }),
  ).toBeChecked()
  await expect(
    dialog.getByLabel('Synchronization interval (minutes)', { exact: true }),
  ).toHaveValue('60')
  await expect(
    dialog.getByLabel('Synchronization interval (minutes)', { exact: true }),
  ).toHaveAttribute('placeholder', '60')
  await dialog.getByLabel('Display name', { exact: true }).fill('Unsaved remote')
  await page.keyboard.press('Escape')
  await page
    .getByRole('alertdialog')
    .getByRole('button', { name: 'Discard changes', exact: true })
    .click()
  expect((await (await page.request.get('/api/remotes')).json()).items).toEqual([])
  await page.getByRole('button', { name: 'Add remote catalog', exact: true }).first().click()
  await dialog.getByLabel('Local source identifier', { exact: true }).fill('interval-remote')
  await dialog.getByLabel('Display name', { exact: true }).fill('Synthetic interval remote')
  await dialog
    .getByLabel('HTTPS catalog URL', { exact: true })
    .fill('https://catalog.example/api/catalogs/synthetic')
  await addRemotePassword(page, 'synthetic-sharing-password')
  await dialog.getByRole('switch', { name: 'Connection enabled', exact: true }).uncheck()
  await openDisclosure(dialog, 'Automatic synchronization')
  await dialog.getByLabel('Synchronization interval (minutes)', { exact: true }).fill('45')
  await dialog.getByRole('button', { name: 'Create remote catalog', exact: true }).click()
  await expect(dialog).toBeHidden()
  const created = await readSource(page, 'interval-remote')
  expect(created.provider.catalog_sync).toEqual({ enabled: true, interval_minutes: 45 })
  expect(JSON.parse(created.json).schedule).toBeUndefined()
  await expect(page.getByText('Every 45 minutes', { exact: true })).toBeVisible()
  expect((await (await page.request.get('/api/schedules')).json()).items).toEqual([])
  await page.getByRole('link', { name: 'Shared catalogs', exact: true }).click()
  await expect(page).toHaveURL(/\/connections\/shared-catalogs\/statistics$/)
  await expect(page.getByRole('tab', { name: 'Statistics', exact: true })).toHaveAttribute(
    'aria-selected',
    'true',
  )
  await expect(
    page.getByRole('heading', { name: 'Shared catalogs', level: 2, exact: true }),
  ).toHaveCount(0)
  await page.getByRole('link', { name: 'Remote catalogs', exact: true }).click()
  await page.reload()
  await expect(page.getByRole('tab', { name: 'Statistics', exact: true })).toHaveAttribute(
    'aria-selected',
    'true',
  )
  await page.getByRole('tab', { name: 'Settings', exact: true }).click()
  await page.getByRole('button', { name: 'Edit', exact: true }).click()
  await dialog.getByLabel('Display name', { exact: true }).fill('Synthetic renamed remote')
  const session = await (await page.request.get('/api/session')).json()
  const concurrent = JSON.parse(created.json)
  concurrent.catalog_sync.interval_minutes = 90
  concurrent.page_size = 200
  const updated = await page.request.put('/api/providers/interval-remote', {
    headers: { 'X-CSRF-Token': session.csrf_token, Origin: server.origin },
    data: { json: JSON.stringify(concurrent), revision: created.revision },
  })
  expect(updated.status()).toBe(200)
  await dialog.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(dialog.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()
  await dialog.getByRole('button', { name: 'Reload and keep my changes', exact: true }).click()
  await expect(dialog.getByLabel('Display name', { exact: true })).toHaveValue(
    'Synthetic renamed remote',
  )
  await openDisclosure(dialog, 'Automatic synchronization')
  await expect(
    dialog.getByLabel('Synchronization interval (minutes)', { exact: true }),
  ).toHaveValue('90')
  await dialog.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(dialog).toBeHidden()
  const renamed = await readSource(page, 'interval-remote')
  expect(renamed.provider.name).toBe('Synthetic renamed remote')
  expect(renamed.provider.catalog_sync).toEqual({ enabled: true, interval_minutes: 90 })
  expect(renamed.provider.page_size).toBe(200)
  expect(renamed.provider.auth.secret_ref).toBe(created.provider.auth.secret_ref)
  expect(JSON.parse(renamed.json).schedule).toBeUndefined()
  await page.goto('/providers/settings')
  await expect(page.getByText('Synthetic renamed remote', { exact: true })).toHaveCount(0)
  await page.goto('/schedules')
  await expect(page.getByText('Synthetic renamed remote', { exact: true })).toHaveCount(0)
  // Expert bookmarks continue to work and preserve the dedicated interval.
  await page.goto('/providers/interval-remote')
  await expect(page.getByRole('tab', { name: 'Schedules', exact: true })).toHaveCount(0)
  await page.getByRole('tab', { name: /^Imports/ }).click()
  await expect(page.getByLabel('Timing', { exact: true })).toHaveCount(0)
  await page.getByLabel('Request interval', { exact: true }).selectOption('2s')
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await expect
    .poll(async () => (await readSource(page, 'interval-remote')).provider.request_interval)
    .toBe('2s')
  expect((await readSource(page, 'interval-remote')).provider.catalog_sync).toEqual(
    renamed.provider.catalog_sync,
  )
})

test('adding a remote catalog with a used ID never offers to overwrite the existing one', async ({
  page,
}) => {
  await page.goto('/sharing/remotes')
  const dialog = page.getByRole('dialog')
  const add = async (name: string, share: string) => {
    await page.getByRole('button', { name: 'Add remote catalog', exact: true }).first().click()
    await dialog.getByLabel('Local source identifier', { exact: true }).fill('shared-remote')
    await dialog.getByLabel('Display name', { exact: true }).fill(name)
    await dialog
      .getByLabel('HTTPS catalog URL', { exact: true })
      .fill(`https://catalog.example/api/catalogs/${share}`)
    await addRemotePassword(page, `synthetic-${share}-password`)
    await dialog.getByRole('switch', { name: 'Connection enabled', exact: true }).uncheck()
    await dialog.getByRole('button', { name: 'Create remote catalog', exact: true }).click()
  }
  await add('Synthetic first remote', 'first')
  await expect(dialog).toBeHidden()
  const existing = await readSource(page, 'shared-remote')
  await add('Synthetic second remote', 'second')
  await expect(dialog.getByRole('alert')).toContainText('A source already uses this ID.')
  await expect(
    dialog.getByRole('button', { name: 'Reload and keep my changes', exact: true }),
  ).toHaveCount(0)
  expect(await readSource(page, 'shared-remote')).toEqual(existing)
  await dialog.getByLabel('Local source identifier', { exact: true }).fill('second-remote')
  await dialog.getByRole('button', { name: 'Create remote catalog', exact: true }).click()
  await expect(dialog).toBeHidden()
  expect((await readSource(page, 'second-remote')).provider.name).toBe('Synthetic second remote')
  expect(await readSource(page, 'shared-remote')).toEqual(existing)
})

test('legacy remote schedules convert to intervals without changing credentials or manual activation', async ({
  page,
  server,
}) => {
  await page.goto('/sharing/remotes')
  await page.getByRole('button', { name: 'Add remote catalog', exact: true }).first().click()
  const dialog = page.getByRole('dialog')
  await dialog.getByLabel('Local source identifier', { exact: true }).fill('legacy-remote')
  await dialog.getByLabel('Display name', { exact: true }).fill('Synthetic legacy remote')
  await dialog
    .getByLabel('HTTPS catalog URL', { exact: true })
    .fill('https://catalog.example/api/catalogs/legacy')
  await addRemotePassword(page, 'synthetic-legacy-password')
  await dialog.getByRole('switch', { name: 'Connection enabled', exact: true }).uncheck()
  await dialog.getByRole('button', { name: 'Create remote catalog', exact: true }).click()
  await expect(dialog).toBeHidden()
  const initial = await readSource(page, 'legacy-remote')
  const legacy = JSON.parse(initial.json)
  delete legacy.catalog_sync
  legacy.schedule = {
    enabled: false,
    cron: '0 6 * * *',
    timezone: 'Europe/Paris',
    mode: 'full',
    max_pages: 4,
  }
  const session = await (await page.request.get('/api/session')).json()
  const update = await page.request.put('/api/providers/legacy-remote', {
    headers: { 'X-CSRF-Token': session.csrf_token, Origin: server.origin },
    data: { json: JSON.stringify(legacy), revision: initial.revision },
  })
  expect(update.status()).toBe(200)
  await page.reload()
  await page.getByRole('button', { name: 'Edit', exact: true }).click()
  await openDisclosure(dialog, 'Automatic synchronization')
  await expect(
    dialog.getByRole('switch', { name: 'Automatic synchronization', exact: true }),
  ).not.toBeChecked()
  await expect(
    dialog.getByLabel('Synchronization interval (minutes)', { exact: true }),
  ).toHaveValue('1440')
  await dialog.getByLabel('Display name', { exact: true }).fill('Converted remote')
  await dialog.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(dialog).toBeHidden()
  const saved = await readSource(page, 'legacy-remote')
  expect(saved.provider.catalog_sync).toEqual({ enabled: false, interval_minutes: 1440 })
  expect(JSON.parse(saved.json).schedule).toBeUndefined()
  expect(saved.provider.auth.secret_ref).toBe(initial.provider.auth.secret_ref)
  expect(saved.provider.enabled).toBe(false)
  expect((await (await page.request.get('/api/schedules')).json()).items).toEqual([])
})
