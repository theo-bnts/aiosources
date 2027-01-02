import { readSource, createSource } from './source-fixture'
import { openDisclosure } from './disclosures'
import type { Page } from '@playwright/test'
import { test, expect, saveSettings } from './fixtures'

async function configuration(page: Page) {
  const response = await page.request.get('/api/aiosources')
  expect(response.status()).toBe(200)
  return (await response.json()).config
}

async function storeCredential(page: Page, button: string, label: string, value: string) {
  await page.getByRole('button', { name: button, exact: true }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByLabel(label, { exact: true }).fill(value)
  await dialog.getByRole('button', { name: 'Store and select', exact: true }).click()
  await expect(dialog).toBeHidden()
}

test('inline credentials stay encrypted, retry one owned reference and require an explicit configuration save', async ({
  page,
}) => {
  await page.goto('/debrid/settings')
  const original = await configuration(page)
  const form = page.getByRole('form', { name: 'Debrid configuration', exact: true })
  await openDisclosure(page, 'Cache availability')
  await page
    .getByLabel('Cached and maximum uncached validity (minutes)', { exact: true })
    .fill('1500')
  await storeCredential(page, 'Add AllDebrid key', 'AllDebrid API key', 'synthetic-ad-key')
  const ad = await page.getByLabel('AllDebrid API key', { exact: true }).inputValue()
  expect(ad).toMatch(/^alldebrid_api_key_[a-f0-9]{32}$/)
  await expect(
    page.getByRole('button', { name: 'Replace AllDebrid key', exact: true }),
  ).toBeEnabled()
  expect(await configuration(page)).toEqual(original)
  await expect(
    page.getByLabel('Cached and maximum uncached validity (minutes)', { exact: true }),
  ).toHaveValue('1500')
  // The server commits the secret, but its response is lost. Retrying must use
  // the same fresh reference, without saving the parent form or creating orphans.
  let loseResponse = true
  await page.route('**/api/secrets/torbox_*', async (route) => {
    if (route.request().method() === 'PUT' && loseResponse) {
      loseResponse = false
      expect((await route.fetch()).status()).toBe(204)
      await route.abort('failed')
    } else await route.continue()
  })
  await page.getByRole('button', { name: 'Add TorBox key', exact: true }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByLabel('TorBox API key', { exact: true }).fill('synthetic-tb-key')
  await dialog.getByRole('button', { name: 'Store and select', exact: true }).click()
  await expect(page.locator('[data-connection-notice]')).toContainText('The server is unreachable.')
  await expect(dialog.getByRole('alert')).toHaveCount(0)
  const entriesBeforeRetry = await (await page.request.get('/api/secrets')).json()
  expect(entriesBeforeRetry.items).toHaveLength(2)
  await dialog.getByRole('button', { name: 'Store and select', exact: true }).click()
  await expect(dialog).toBeHidden()
  await expect(page.getByRole('button', { name: 'Replace TorBox key', exact: true })).toBeEnabled()
  expect((await (await page.request.get('/api/secrets')).json()).items).toHaveLength(2)
  expect(await configuration(page)).toEqual(original)
  await saveSettings(form, '/api/aiosources/config')
  const saved = await configuration(page)
  expect(saved.alldebrid_secret).toBe(ad)
  expect(saved.torbox_secret).toMatch(/^torbox_api_key_[a-f0-9]{32}$/)
  expect(saved.cache_minutes).toBe(original.cache_minutes)
  const availability = page.getByRole('form', { name: 'Cache availability', exact: true })
  await saveSettings(availability, '/api/aiosources/config')
  expect((await configuration(page)).cache_minutes).toBe(1500)
  expect(JSON.stringify(await (await page.request.get('/api/secrets')).json())).not.toContain(
    'synthetic-',
  )
  await page.goto('/metadata/videos/settings')
  // A synthetic credential must never initiate a real TMDB download.
  await page.getByLabel('Automatically update film & series information', { exact: true }).uncheck()
  await openDisclosure(page, 'Manual actions')
  await storeCredential(page, 'Add TMDB token', 'TMDB read access token', 'synthetic-tmdb-token')
  await expect(
    page.getByRole('button', { name: 'Update film & series information', exact: true }),
  ).toBeDisabled()
  expect((await configuration(page)).tmdb_secret).toBe('')
  const metadata = page.getByRole('form', { name: 'Videos configuration', exact: true })
  await saveSettings(metadata, '/api/aiosources/config')
  expect((await configuration(page)).tmdb_secret).toMatch(/^tmdb_api_token_[a-f0-9]{32}$/)
  await expect(
    page.getByRole('button', { name: 'Update film & series information', exact: true }),
  ).toBeEnabled()
  await expect(page.getByRole('button', { name: 'Replace TMDB token', exact: true })).toBeEnabled()
  await page.getByLabel('TMDB read access token', { exact: true }).selectOption('')
  await expect(page.getByRole('button', { name: 'Add TMDB token', exact: true })).toBeEnabled()
  await page.getByRole('button', { name: 'Add TMDB token', exact: true }).click()
  await page
    .getByRole('dialog')
    .getByLabel('TMDB read access token', { exact: true })
    .fill('synthetic-cancelled-value')
  await page.getByRole('dialog').getByRole('button', { name: 'Close', exact: true }).click()
  await page
    .getByRole('alertdialog')
    .getByRole('button', { name: 'Discard changes', exact: true })
    .click()
  await page.getByRole('button', { name: 'Add TMDB token', exact: true }).click()
  await expect(
    page.getByRole('dialog').getByLabel('TMDB read access token', { exact: true }),
  ).toHaveValue('')
  await page.keyboard.press('Escape')
  await expect(page.getByRole('dialog')).toBeHidden()
  expect((await (await page.request.get('/api/secrets')).json()).items).toHaveLength(3)
  await page
    .getByLabel('TMDB read access token', { exact: true })
    .selectOption((await configuration(page)).tmdb_secret)
  await expect(page.getByRole('button', { name: 'Replace TMDB token', exact: true })).toBeEnabled()
})

test('full announce URLs added inline keep playback and debrid drafts independent on mobile', async ({
  page,
  server,
}) => {
  await createSource(page, server.sourceURL, 'inline-private')
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/debrid/settings')
  const original = await configuration(page)
  await openDisclosure(page, 'Cache availability')
  await page
    .getByLabel('Cached and maximum uncached validity (minutes)', { exact: true })
    .fill('1500')
  await storeCredential(
    page,
    'Add announce URL',
    'Complete announce URL',
    'https://tracker.example/synthetic%2Fkey/announce?source=one&passkey=synthetic-middle&format=json',
  )
  const reference = await page.getByLabel('Announce URL secret', { exact: true }).inputValue()
  expect((await configuration(page)).revision).toBe(original.revision)
  const playback = page.getByRole('form', { name: 'Announce URLs', exact: true })
  await saveSettings(playback, '/api/aiosources/config')
  const saved = await configuration(page)
  expect(saved.trackers['inline-private'].announce_secret).toBe(reference)
  expect(saved.cache_minutes).toBe(original.cache_minutes)
  await expect(
    page.getByLabel('Cached and maximum uncached validity (minutes)', { exact: true }),
  ).toHaveValue('1500')
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
})

test('source credentials are added inline without saving their surrounding editor', async ({
  page,
  server,
}) => {
  await createSource(page, server.sourceURL, 'inline-auth')
  const original = await readSource(page, 'inline-auth')
  await page.getByRole('tab', { name: /^Connection/ }).click()
  await page.getByLabel('Authentication type', { exact: true }).selectOption('bearer')
  await storeCredential(page, 'Add secret', 'Credential value', 'synthetic-source-token')
  const storedNotice = page.getByText(
    'Stored securely and selected. The selection applies when this configuration is saved. The entry remains in Secrets if you discard these changes.',
    { exact: true },
  )
  await expect(storedNotice).toBeVisible()
  const reference = await page.getByLabel('Secret reference', { exact: true }).inputValue()
  expect((await readSource(page, 'inline-auth')).revision).toBe(original.revision)
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await expect
    .poll(async () => (await readSource(page, 'inline-auth')).provider.auth.secret_ref)
    .toBe(reference)
  await expect(storedNotice).toHaveCount(0)
  expect(JSON.stringify(await (await page.request.get('/api/secrets')).json())).not.toContain(
    'synthetic-',
  )
})
