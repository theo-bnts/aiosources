import type { Page } from '@playwright/test'
import type { ProviderDocument } from '../src/lib/types'
import { expect, addRemotePassword } from './fixtures'

export async function saveSource(
  page: Page,
  id: string,
  status = 200,
): Promise<ProviderDocument | undefined> {
  const save = page.getByRole('button', { name: 'Save', exact: true })
  // Save is already disabled during validation, before the write even starts.
  const response = page.waitForResponse(
    (value) =>
      value.request().method() === 'PUT' &&
      new URL(value.url()).pathname === `/api/providers/${id}`,
  )
  await save.click()
  const saved = await response
  expect(saved.status()).toBe(status)
  if (status !== 200) return
  await expect(page).toHaveURL(
    (url) => url.pathname === `/sources/indexers/torrents/settings/${id}`,
  )
  await expect(save).not.toHaveAttribute('aria-busy', 'true')
  await expect(save).toBeDisabled()
  return saved.json()
}

export async function readSource(page: Page, id: string): Promise<ProviderDocument> {
  const response = await page.request.get(`/api/providers/${id}`)
  expect(response.status()).toBe(200)
  return response.json()
}

// Imports a definition through the editor, as a person would.
export async function createSource(
  page: Page,
  url: string,
  id: string,
  extra: Record<string, unknown> = {},
  save = true,
) {
  await page.goto('/providers/new')
  await page.getByRole('button', { name: 'Use JSON', exact: true }).click()
  await page.getByLabel('Import a source JSON definition', { exact: true }).setInputFiles({
    name: 'synthetic-usability-source.json',
    mimeType: 'application/json',
    buffer: Buffer.from(
      JSON.stringify({
        version: 1,
        id,
        name: 'Synthetic usability source',
        adapter: 'http_json',
        url,
        enabled: false,
        ...extra,
      }),
    ),
  })
  await page.getByRole('button', { name: 'Replace editor content', exact: true }).click()
  await page.getByRole('button', { name: 'Visual stages', exact: true }).click()
  if (save) await saveSource(page, id)
  return JSON.stringify({
    version: 1,
    id,
    name: 'Synthetic usability source',
    adapter: 'http_json',
    url,
    enabled: false,
    ...extra,
  })
}

export async function headers(page: Page, origin: string) {
  const session = await (await page.request.get('/api/session')).json()
  return { 'X-CSRF-Token': session.csrf_token, Origin: origin }
}

// Creates a source through the API, without opening the editor.
export async function addSource(
  page: Page,
  origin: string,
  sourceURL: string,
  id: string,
  name: string,
  enabled = false,
) {
  const response = await page.request.put(`/api/providers/${id}`, {
    headers: await headers(page, origin),
    data: {
      revision: '',
      json: JSON.stringify({
        version: 1,
        id,
        name,
        enabled,
        adapter: 'http_json',
        url: sourceURL,
        ...(id === 'beta'
          ? { schedule: { enabled: true, every: '2h', mode: 'incremental', max_pages: 0 } }
          : {}),
      }),
    },
  })
  expect(response.status()).toBe(200)
  return response.json()
}

export async function addRemote(page: Page) {
  await page.goto('/remotes/settings')
  await page.getByRole('button', { name: 'Add remote catalog', exact: true }).first().click()
  const dialog = page.getByRole('dialog')
  await dialog.getByLabel('Local source identifier', { exact: true }).fill('remote')
  await dialog.getByLabel('Display name', { exact: true }).fill('Remote example')
  await dialog
    .getByLabel('HTTPS catalog URL', { exact: true })
    .fill('https://catalog.example/api/catalogs/example')
  await addRemotePassword(page, 'synthetic-not-used-password')
  await dialog.getByRole('switch', { name: 'Connection enabled', exact: true }).uncheck()
  await dialog.getByRole('button', { name: 'Create remote catalog', exact: true }).click()
  await expect(dialog).toBeHidden()
}
