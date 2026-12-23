import { openPublicAccessEditor, savePublicAccessEditor } from './disclosures'
import type { Page } from '@playwright/test'
import { test, expect } from './fixtures'

async function openAbout(page: Page) {
  const width = page.viewportSize()?.width ?? 1440
  const openNav = page.getByRole('button', { name: 'Open navigation', exact: true })
  if (width < 1024 && (await openNav.isVisible())) await openNav.click()
  const trigger = page.getByRole('button', { name: 'About AIOSources', exact: true })
  await expect(trigger).toHaveCount(1)
  await trigger.click()
  const dialog = page.locator('[role="dialog"]:not(#mobile-navigation)')
  const version = await page.locator('meta[name="application-version"]').getAttribute('content')
  expect(version).toBeTruthy()
  expect(version).not.toContain('__AIOSOURCES_VERSION__')
  await expect(
    dialog.getByRole('heading', { name: `AIOSources (${version})`, exact: true }),
  ).toBeVisible()
  const build = /^\d+\.\d+\.\d+\.([0-9a-f]{12})$/.exec(version ?? '')?.[1]
  const buildLink = dialog.getByRole('link', { name: build ?? 'dev', exact: true })
  if (build) {
    await expect(buildLink).toHaveAttribute(
      'href',
      `https://github.com/theo-bnts/aiosources/commit/${build}`,
    )
    await expect(buildLink).toHaveAttribute('target', '_blank')
    await expect(buildLink).toHaveAttribute('rel', 'noopener noreferrer')
  } else {
    await expect(buildLink).toHaveCount(0)
  }
  for (const [name, href] of [
    ['GitHub Source code and releases', 'https://github.com/theo-bnts/aiosources'],
    ['Discord Help in French only', 'https://discord.gg/BeWXEDsuQK'],
    ['Support AIOSources GitHub Sponsors', 'https://github.com/sponsors/theo-bnts'],
  ]) {
    const link = dialog.getByRole('link', { name, exact: true })
    await expect(link).toHaveAttribute('href', href)
    await expect(link).toHaveAttribute('target', '_blank')
    await expect(link).toHaveAttribute('rel', 'noopener noreferrer')
  }
  return dialog
}

test('credits use bundled assets and licenses without changing the current view or source drafts', async ({
  page,
}) => {
  await page.goto('/sources/indexers/torrents/settings/new')
  await page.getByRole('button', { name: 'Use this template', exact: true }).first().click()
  const name = page.getByRole('textbox', { name: 'Display name', exact: true })
  await name.fill('Example Library')
  const address = page.url()

  for (const width of [1440, 390, 320]) {
    await page.setViewportSize({ width, height: 950 })
    const credits = await openAbout(page)
    await expect(credits).toContainText('Film and series information and posters: TMDB.')
    await expect(credits).toContainText(
      'This product uses the TMDB API but is not endorsed or certified by TMDB.',
    )
    await expect(credits).toContainText(
      'This product uses the NVD API but is not endorsed or certified by the NVD.',
    )
    const logo = credits.getByRole('img', { name: 'TMDB', exact: true })
    await expect(logo).toHaveAttribute('src', '/tmdb.svg')
    await expect(logo).toBeVisible()
    expect(await logo.evaluate((node) => (node as HTMLImageElement).naturalWidth)).toBeGreaterThan(
      0,
    )
    await expect(
      credits.getByRole('link', { name: 'Software licenses and notices' }),
    ).toHaveAttribute('href', '/THIRD-PARTY-NOTICES.txt')
    await expect(credits).not.toContainText('Built on')
    expect(await credits.evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(
      true,
    )
    if (process.env.QA_DIRECTORY)
      await page.screenshot({
        path: `${process.env.QA_DIRECTORY}/about-${width}.png`,
        animations: 'disabled',
      })
    await credits.getByRole('button', { name: 'Close', exact: true }).click()
    await expect(
      page.getByRole('button', {
        name: width < 1024 ? 'Open navigation' : 'About AIOSources',
        exact: true,
      }),
    ).toBeFocused()
    await expect(page.getByRole('alertdialog')).toHaveCount(0)
    await expect(name).toHaveValue('Example Library')
    expect(page.url()).toBe(address)
  }

  const notices = await page.request.get('/THIRD-PARTY-NOTICES.txt')
  expect(notices.status()).toBe(200)
  expect(notices.headers()['content-type']).toContain('text/plain')
  const text = await notices.text()
  for (const required of [
    'https://github.com/moodiness/ingest',
    'Copyright (c) 2026 moodiness and contributors',
    'Copyright (c) 2026 Théo Bontemps',
    'Go standard library',
    '@fontsource-variable/geist',
    'SIL OPEN FONT LICENSE',
    '@phosphor-icons/react',
    'react 19.',
    'Apache License',
    'PostgreSQL Global Development Group',
    'OpenSSL (libcrypto, libssl)',
    'CA certificate bundle',
    'Mozilla Public License',
  ]) {
    expect(text).toContain(required)
  }
})

test('one About entry stays in the same place on public, sign-in and administrator pages', async ({
  page,
  server,
  browser,
}) => {
  test.setTimeout(90_000)
  const context = await browser.newContext({ baseURL: server.origin })
  const visitor = await context.newPage()
  let externalRequests = 0
  await context.route('**/*', async (route) => {
    const url = new URL(route.request().url())
    if (url.origin === server.origin) return route.continue()
    externalRequests++
    return route.abort('blockedbyclient')
  })
  async function position(target: Page) {
    const width = target.viewportSize()?.width ?? 1440
    const openNav = target.getByRole('button', { name: 'Open navigation', exact: true })
    const inDrawer = width < 1024 && (await openNav.isVisible())
    if (inDrawer) await openNav.click()
    const trigger = target.getByRole('button', { name: 'About AIOSources', exact: true })
    await expect(trigger).toHaveCount(1)
    await expect(trigger).toBeVisible()
    await target.evaluate(() => document.fonts.ready)
    // Wait for stable geometry. Hover/focus color transitions can be cancelled
    // normally and must not reject the position check through Animation.finished.
    await trigger.scrollIntoViewIfNeeded()
    const bounds = await trigger.boundingBox()
    const preferences = await target
      .getByRole('button', { name: 'Interface preferences', exact: true })
      .boundingBox()
    expect(await trigger.innerText()).toBe('')
    expect(Math.abs(bounds!.width - preferences!.width)).toBeLessThanOrEqual(1)
    expect(Math.abs(bounds!.height - preferences!.height)).toBeLessThanOrEqual(1)
    await expect(target.locator('header').getByRole('status')).toHaveCount(0)
    const search = target.getByRole('button', { name: 'Search settings', exact: true })
    if (await search.isVisible()) {
      const searchBounds = await search.boundingBox()
      expect(searchBounds!.y + searchBounds!.height).toBeLessThanOrEqual(bounds!.y - 4)
    }
    if (inDrawer) {
      await target.keyboard.press('Escape')
      await expect(target.getByRole('dialog')).toHaveCount(0)
    }
    return bounds
  }
  async function checkAtSamePosition(
    target: Page,
    expected?: Awaited<ReturnType<typeof position>>,
  ) {
    const actual = await position(target)
    if (expected) {
      expect(Math.abs(actual!.x - expected.x)).toBeLessThanOrEqual(1)
      expect(Math.abs(actual!.y - expected.y)).toBeLessThanOrEqual(1)
      expect(Math.abs(actual!.width - expected.width)).toBeLessThanOrEqual(1)
      expect(Math.abs(actual!.height - expected.height)).toBeLessThanOrEqual(1)
    }
    const width = target.viewportSize()?.width ?? 1440
    const usesDrawer =
      width < 1024 &&
      (await target.getByRole('button', { name: 'Open navigation', exact: true }).isVisible())
    const address = target.url()
    const aboutButton = target.locator('aside button[aria-label="About AIOSources"]')
    await openAbout(target)
    if (!usesDrawer) await expect(aboutButton).toHaveAttribute('data-active', 'true')
    await target.keyboard.press('Escape')
    await expect(target.getByRole('dialog')).toHaveCount(0)
    if (!usesDrawer) await expect(aboutButton).not.toHaveAttribute('data-active', 'true')
    await expect(
      target.getByRole('button', {
        name: usesDrawer ? 'Open navigation' : 'About AIOSources',
        exact: true,
      }),
    ).toBeFocused()
    if (!usesDrawer) {
      const prefs = target.locator('aside button[aria-label="Interface preferences"]')
      await prefs.click()
      await expect(prefs).toHaveAttribute('data-active', 'true')
      await target.keyboard.press('Escape')
      await expect(target.getByRole('dialog')).toHaveCount(0)
      await expect(prefs).not.toHaveAttribute('data-active', 'true')
      await expect(prefs).toBeFocused()
    }
    expect(target.url()).toBe(address)
    expect(await target.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
      true,
    )
  }
  try {
    for (const width of [1440, 390]) {
      await page.setViewportSize({ width, height: 950 })
      await visitor.setViewportSize({ width, height: 950 })
      const anchor = await position(page)
      await visitor.goto('/')
      const password = visitor.getByLabel('Password', { exact: true })
      await expect(password).toBeVisible()
      await password.fill('synthetic-form-draft')
      if (width >= 1024) {
        await expect(
          visitor
            .getByRole('navigation', { name: 'Main navigation', exact: true })
            .getByRole('link'),
        ).toHaveCount(0)
        const loginButton = visitor.getByRole('link', { name: 'Sign in', exact: true })
        await expect(loginButton).toHaveAttribute('aria-current', 'page')
        await expect(loginButton).toHaveAttribute('data-active', 'true')
      }
      await checkAtSamePosition(visitor, anchor)
      await expect(password).toHaveValue('synthetic-form-draft')
    }

    await page.goto('/administration/users/public')
    const access = await openPublicAccessEditor(page)
    await access.locator('summary').getByText('Permissions', { exact: true }).click()
    await access.getByLabel('Enable public access', { exact: true }).check()
    await savePublicAccessEditor(access)

    for (const width of [1440, 390]) {
      await page.setViewportSize({ width, height: 950 })
      await visitor.setViewportSize({ width, height: 950 })
      const anchor = await position(page)
      await checkAtSamePosition(page, anchor)
      await visitor.goto('/public/debrid')
      await expect(
        visitor.getByRole('heading', { name: 'Debrid settings', exact: true }),
      ).toBeVisible()
      const key = visitor.getByLabel('TorBox API key', { exact: true })
      await key.fill('synthetic-form-draft')
      await checkAtSamePosition(visitor, anchor)
      await expect(key).toHaveValue('synthetic-form-draft')
      expect((await context.request.get('/api/providers')).status()).toBe(401)

      if (width < 1024)
        await visitor.getByRole('button', { name: 'Open navigation', exact: true }).click()
      await visitor.getByRole('link', { name: 'Sign in', exact: true }).click()
      const guard = visitor.getByRole('alertdialog', { name: 'Unsaved changes', exact: true })
      await expect(guard).toBeVisible()
      await guard.getByRole('button', { name: 'Discard changes', exact: true }).click()
      await visitor.getByRole('tab', { name: 'Administrator', exact: true }).click()
      await expect(visitor.getByLabel('Administrator password', { exact: true })).toBeVisible()
      await checkAtSamePosition(visitor, anchor)

      await page.goto('/public/connections/stremio')
      await expect(
        page.getByRole('heading', { name: 'Connect your debrid services', exact: true }),
      ).toBeVisible()
      await expect(
        page.getByRole('heading', { name: 'Create installation link', exact: true }),
      ).toHaveCount(0)
      await checkAtSamePosition(page, anchor)
      if (width < 1024)
        await page.getByRole('button', { name: 'Open navigation', exact: true }).click()
      await expect(page.getByRole('link', { name: 'Administration', exact: true })).toBeVisible()
      await page.getByRole('link', { name: 'Administration', exact: true }).click()
      await expect(
        page.getByRole('heading', { name: 'Torrents', exact: true, level: 1 }),
      ).toBeVisible()
      await checkAtSamePosition(page, anchor)
    }
    expect(externalRequests, 'About must not load external resources').toBe(0)
  } finally {
    await context.close()
  }
})
