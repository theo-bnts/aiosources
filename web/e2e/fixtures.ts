import {
  test as base,
  expect,
  type Browser,
  type BrowserContext,
  type Page,
  type Locator,
} from '@playwright/test'
import type { SharePassword } from '../src/features/connections/lib/catalog-types'
import { startServer, type TestServer } from './server'

export const test = base.extend<{
  server: TestServer
  collectionSource: boolean
  publicOrigin?: string
}>({
  collectionSource: [false, { option: true }],
  publicOrigin: [undefined, { option: true }],
  server: [
    async ({ collectionSource, publicOrigin }, use) => {
      const server = await startServer({ collectionSource, publicOrigin })
      try {
        await use(server)
      } finally {
        await server.close()
      }
    },
    // Keep data, login rate limits and background state independent per test.
    { timeout: 90_000 },
  ],
  baseURL: async ({ server }, use) => {
    await use(server.origin)
  },
  page: async ({ page, server, collectionSource, browserName, publicOrigin }, use) => {
    let externalRequests = 0
    if (browserName === 'chromium')
      await page.context().grantPermissions(['clipboard-read', 'clipboard-write'], {
        origin: server.origin,
      })
    // All application requests reach the embedded Go server and its isolated database.
    await page.context().route('**/*', async (route) => {
      const url = new URL(route.request().url())
      if (url.origin === server.origin || ['blob:', 'data:'].includes(url.protocol)) {
        await route.continue()
      } else {
        externalRequests++
        await route.abort('blockedbyclient')
      }
    })
    if (publicOrigin) await forwardOrigin(page.context(), server.origin, publicOrigin)
    try {
      await page.goto('/providers/settings')
      await page.getByRole('tab', { name: 'Administrator', exact: true }).click()
      await page.getByLabel('Administrator password', { exact: true }).fill(server.password)
      await page.getByRole('button', { name: 'Sign in', exact: true }).click()
      await expect(
        page.getByRole('heading', { name: 'Torrents', exact: true, level: 1 }),
      ).toBeVisible()
    } catch {
      // Playwright action errors can include fill arguments. Do not let a login
      // failure publish the temporary administrator password in a reporter.
      throw new Error('Could not sign in to the isolated backend through the ordinary login form.')
    }
    try {
      await use(page)
    } finally {
      expect(externalRequests, 'The editor must not request external resources').toBe(0)
      if (!collectionSource) {
        expect(server.sourceRequests(), 'Save and validation must never contact the source').toBe(0)
        const response = await page.request.get('/api/runs')
        expect(response.status()).toBe(200)
        expect(
          (await response.json()).items,
          'Disabled, unscheduled source edits must not enqueue runs',
        ).toEqual([])
      }
    }
  },
})

const publicOrigin = 'https://catalog.example'
export const httpsTest = test.extend({ publicOrigin })

// Model HTTPS termination at the reverse proxy. Keep transport on the isolated loopback server.
async function forwardOrigin(context: BrowserContext, local: string, origin: string) {
  await context.route(local + '/api/**', async (route) => {
    if (route.request().method() === 'GET') return route.fallback()
    const headers = await route.request().allHeaders()
    if (headers.origin !== local) return route.fallback()
    const response = await route.fetch({ headers: { ...headers, origin }, maxRedirects: 0 })
    await route.fulfill({ response })
  })
}

export async function catalogVisitor(browser: Browser, server: TestServer) {
  const context = await browser.newContext({ baseURL: server.origin })
  await forwardOrigin(context, server.origin, publicOrigin)
  return context
}

export { expect } from '@playwright/test'

export function statisticValue(scope: Page | Locator, label: RegExp) {
  return scope.locator('dt', { hasText: label }).locator('..').locator('dd')
}

export async function mutationHeaders(page: Page) {
  const session = await (await page.request.get('/api/session')).json()
  return { Origin: new URL(page.url()).origin, 'X-CSRF-Token': session.csrf_token }
}

export async function saveSettings(form: Locator | Page, endpoint: string, expectedStatus = 204) {
  const save = form.getByRole('button', { name: 'Save', exact: true })
  // The button is already disabled while the write is still in flight.
  const page = 'page' in form ? form.page() : form
  const [saved] = await Promise.all([
    page.waitForResponse(
      (response) =>
        new URL(response.url()).pathname === endpoint && response.request().method() === 'PUT',
    ),
    save.click(),
  ])
  expect(saved.status()).toBe(expectedStatus)
  await expect(save).not.toHaveAttribute('aria-busy', 'true')
  await expect(save).toBeDisabled()
  return saved
}

export async function saveAntivirus(page: Page, change: Record<string, unknown>) {
  const session = await (await page.request.get('/api/session')).json()
  const path = '/api/settings/security/virustotal'
  const { settings } = await (await page.request.get(path)).json()
  const response = await page.request.put(path, {
    headers: { 'X-CSRF-Token': session.csrf_token },
    data: { ...settings, ...change },
  })
  expect(response.status()).toBe(200)
}

export async function createStremioAccess(page: Page, name = 'Test installation') {
  const session = await (await page.request.get('/api/session')).json()
  const response = await page.request.post('/api/stremio/connections', {
    headers: { 'X-CSRF-Token': session.csrf_token },
    data: { name, scope: 'all', enabled: true, stream_preferences: { mode: 'all', language: '' } },
  })
  if (response.status() !== 201) throw new Error('Could not create an isolated Stremio access.')
  const credential: SharePassword = await response.json()
  const manifestURL = new URL(
    `${credential.share.url}.${credential.password}/manifest.json`,
    page.url(),
  ).toString()
  return { ...credential, manifestURL, manifestPath: new URL(manifestURL).pathname }
}

export async function selectMultiple(scope: Page | Locator, label: string, values: string[]) {
  const page = 'page' in scope ? scope.page() : scope
  const control = scope.getByRole('button', { name: label, exact: true })
  await control.click()
  await page.getByRole('menuitem', { name: /^All(?: |$)/ }).click()
  values = values.filter(Boolean)
  if (!values.length) return
  await control.click()
  for (const value of values)
    await page.locator(`[role="menuitemcheckbox"][data-value=${JSON.stringify(value)}]`).check()
  await page.keyboard.press('Escape')
}

export async function createVisitorCatalog(page: Page) {
  await page.getByRole('button', { name: 'Create connection link', exact: true }).click()
  const endpoint = new URL(await page.getByLabel('Catalog URL', { exact: true }).inputValue())
  expect(endpoint.origin).toBe(publicOrigin)
  const password = await page.getByLabel('Sharing password', { exact: true }).inputValue()
  // Reuse the same link after policy changes, requesting everything a new remote would.
  return async () => {
    const response = await page.request.get(endpoint.pathname, {
      headers: {
        Authorization: `Bearer ${password}`,
        'X-AIOSources-Catalog-Entities': 'metadata,availability',
        'X-AIOSources-Catalog-Details': 'identifiers,languages,technical,files',
      },
    })
    expect(response.status()).toBe(200)
    return response.json()
  }
}

export async function addRemotePassword(page: Page, value: string) {
  await page.getByRole('button', { name: 'Add sharing password', exact: true }).click()
  const secret = page.getByRole('dialog', { name: 'Add sharing password', exact: true })
  await secret.getByLabel('Sharing password', { exact: true }).fill(value)
  await secret.getByRole('button', { name: 'Store and select', exact: true }).click()
  await expect(secret).toBeHidden()
}
