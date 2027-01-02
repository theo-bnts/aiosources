import type { Page } from '@playwright/test'
import { openDisclosure } from './disclosures'
import { test, expect, mutationHeaders } from './fixtures'

const keep = 'Reload and keep my changes'

async function put(page: Page, path: string, data: unknown, status = 200) {
  const response = await page.request.put(path, { headers: await mutationHeaders(page), data })
  expect(response.status()).toBe(status)
}

test('a value changed elsewhere always says what reloading does to the draft', async ({ page }) => {
  // Discard: the saved values replace the draft, and the button says so.
  await page.goto('/administration/storage/settings')
  await openDisclosure(page, 'Retention overrides')
  const form = page.getByRole('form', { name: 'Retention overrides', exact: true })
  const requests = form.getByLabel('Maximum retained Stremio requests', { exact: true })
  await requests.fill('4321')
  const retention = await (await page.request.get('/api/settings/storage/retention')).json()
  await put(page, '/api/settings/storage/retention', { ...retention, request_limit: 1234 })
  await form.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(form).toContainText(
    'Retention overrides changed elsewhere. Reloading replaces your changes with the saved version.',
  )
  await expect(form).not.toContainText('The state has changed')
  await form.getByRole('button', { name: 'Discard changes and reload', exact: true }).click()
  await expect(requests).toHaveValue('1234')

  // Keep: only the fields left untouched adopt the other change.
  const headers = await mutationHeaders(page)
  const created = await page.request.post('/api/trusted-users', {
    headers,
    data: {
      email: 'reader@mail.example',
      password: 'synthetic reader password',
      enabled: false,
      search_enabled: true,
      stremio_enabled: true,
    },
  })
  expect(created.status()).toBe(201)
  const user = await created.json()
  await page.goto('/administration/users')
  await page
    .locator('.section-card', { hasText: 'reader@mail.example' })
    .getByRole('button', { name: 'Edit', exact: true })
    .click()
  const account = page.getByRole('dialog', { name: 'Edit trusted user', exact: true })
  await account.getByLabel('Email', { exact: true }).fill('renamed@mail.example')
  await put(page, `/api/trusted-users/${user.id}`, { ...user, search_enabled: false })
  await account.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(account).toContainText('This account changed elsewhere.')
  await account.getByRole('button', { name: keep, exact: true }).click()
  await account.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(account).toBeHidden()
  const { items } = await (await page.request.get('/api/trusted-users')).json()
  expect(items).toHaveLength(1)
  expect(items[0]).toMatchObject({
    email: 'renamed@mail.example',
    search_enabled: false,
    stremio_enabled: true,
  })

  // An address already in use is not a conflict to reload.
  await page.getByRole('button', { name: 'Add user', exact: true }).click()
  const added = page.getByRole('dialog', { name: 'Add trusted user', exact: true })
  await added.getByLabel('Email', { exact: true }).fill('renamed@mail.example')
  await added.getByLabel('Password', { exact: true }).fill('synthetic second password')
  await added.getByRole('button', { name: 'Create user', exact: true }).click()
  await expect(added.getByRole('alert')).toContainText('already uses this email address')
  await expect(added.getByRole('button', { name: keep, exact: true })).toHaveCount(0)
})

test('a notification channel changed elsewhere can be saved after reloading', async ({ page }) => {
  const channel = {
    name: 'Example channel',
    type: 'ntfy',
    enabled: true,
    is_default: false,
    config: {
      username: null,
      server_url: 'https://ntfy.example',
      topic: 'example',
      priority: null,
      chat_id: null,
      thread_id: null,
      header_name: null,
    },
    secret_ref: '',
    header_secret_ref: '',
  }
  const created = await page.request.post('/api/notifications/channels', {
    headers: await mutationHeaders(page),
    data: channel,
  })
  expect(created.status()).toBe(201)
  const { id, revision } = await created.json()
  await page.goto('/connections/alerts/settings')
  await page.getByRole('button', { name: 'Edit', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: 'Edit notification channel', exact: true })
  await dialog.getByLabel('Name', { exact: true }).fill('Renamed channel')
  await put(page, `/api/notifications/channels/${id}`, {
    ...channel,
    allow_trusted: true,
    revision,
  })
  await dialog.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(dialog).toContainText('This channel changed elsewhere.')
  await dialog.getByRole('button', { name: keep, exact: true }).click()
  await expect(dialog.getByLabel('Name', { exact: true })).toHaveValue('Renamed channel')
  await dialog.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(dialog).toBeHidden()
  const { items } = await (await page.request.get('/api/notifications/channels')).json()
  expect(items[0]).toMatchObject({ name: 'Renamed channel', allow_trusted: true })
})

test('saving filters while an update starts explains the wait without announcing a conflict', async ({
  page,
}) => {
  let release = () => {}
  const held = new Promise<void>((resolve) => (release = resolve))
  await page.route('**/api/aiosources/config', async (route) => {
    await held
    await route.fulfill({
      status: 409,
      json: {
        error: 'An operation is already queued or running. Wait for it to finish.',
        code: 'busy',
      },
    })
  })
  await page.goto('/metadata/catalogs/books/settings')
  const form = page.getByRole('form', { name: 'Books catalog filters', exact: true })
  await openDisclosure(form, 'Catalog filters')
  await form.getByRole('switch').first().click()
  const save = form.getByRole('button', { name: 'Save', exact: true })
  await save.click()
  await expect(save).toHaveAttribute('aria-busy', 'true')
  await expect(form.getByRole('switch').first()).toBeDisabled()
  await expect(form).not.toContainText('Wait for the current update or reset')
  release()
  await expect(form).toContainText('An operation is already queued or running.')
  await expect(form).not.toContainText('changed elsewhere')
  await expect(save).toBeEnabled()
})

test('public access reviews a competing revision while preserving the local choice', async ({
  page,
  server,
}) => {
  const session = await (await page.request.get('/api/session')).json()
  const headers = { 'X-CSRF-Token': session.csrf_token, Origin: server.origin }
  await page.goto('/public-access')
  const form = page.getByRole('dialog', { name: 'Edit public access', exact: true })
  await page
    .getByRole('region', { name: 'Public access', exact: true })
    .getByRole('button', { name: 'Edit', exact: true })
    .click()
  await expect(form).toBeVisible()
  await form.locator('summary').getByText('Permissions', { exact: true }).click()
  const choice = form.getByLabel('Enable public access', { exact: true })
  await choice.check()
  const initial = await (await page.request.get('/api/public-access')).json()
  const refresh = page.waitForResponse(async (response) => {
    if (!response.url().endsWith('/api/public-access') || response.request().method() !== 'GET')
      return false
    return (await response.json()).revision > initial.revision
  })
  expect(
    (
      await page.request.put('/api/public-access', {
        headers,
        data: { ...initial, enabled: false },
      })
    ).status(),
  ).toBe(204)
  await refresh
  const reload = form.getByRole('button', { name: 'Reload and keep my changes', exact: true })
  await expect(reload).toBeVisible()
  await expect(choice).toBeChecked()
  await expect(form.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()
  await reload.click()
  await expect(reload).toHaveCount(0)
  await expect(choice).toBeChecked()
  await form.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(form).toBeHidden()
  expect((await (await page.request.get('/api/public-access')).json()).enabled).toBe(true)
})
