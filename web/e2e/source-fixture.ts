import type { Page } from '@playwright/test'
import type { ProviderDocument } from '../src/lib/types'
import { expect } from './fixtures'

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
