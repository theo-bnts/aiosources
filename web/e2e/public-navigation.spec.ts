import { test, expect } from './fixtures'
import { openPublicAccessEditor, savePublicAccessEditor } from './disclosures'

test('public navigation only offers enabled connections and follows policy changes', async ({
  page,
  server,
  browser,
}) => {
  test.setTimeout(90_000)
  await page.goto('/public-access')
  const updatePermissions = async (
    action: (dialog: Awaited<ReturnType<typeof openPublicAccessEditor>>) => Promise<void>,
  ) => {
    const dialog = await openPublicAccessEditor(page)
    await dialog.locator('summary').getByText('Permissions', { exact: true }).click()
    await action(dialog)
    await savePublicAccessEditor(dialog)
  }
  await updatePermissions(async (access) => {
    await access.getByLabel('Enable public access', { exact: true }).check()
    await access.getByLabel('Allow Trending', { exact: true }).uncheck()
    await access.getByLabel('Allow Torznab connections', { exact: true }).uncheck()
    await access.getByLabel('Allow shared catalogs', { exact: true }).uncheck()
    await access.getByLabel('Allow Search', { exact: true }).check()
    await access.getByLabel('Allow Stremio connections', { exact: true }).uncheck()
  })
  const context = await browser.newContext({ baseURL: server.origin })
  const visitor = await context.newPage()
  const nav = visitor.getByRole('navigation', { name: 'Main navigation' })
  try {
    await visitor.goto('/public/torznab')
    await expect(visitor).toHaveURL(/\/public\/browse\/search$/)
    const browse = nav.getByRole('button', { name: 'Browse', exact: true })
    await expect(browse).toBeVisible()
    await expect(browse).toHaveAttribute('aria-expanded', 'true')
    await expect(nav.getByRole('link', { name: 'Trending', exact: true })).toHaveCount(0)
    await expect(nav.getByRole('link', { name: 'Search', exact: true })).toBeVisible()
    await expect(nav.getByRole('link')).toHaveText(['Debrid', 'Search'])
    await expect(nav.getByRole('link', { name: 'Stremio', exact: true })).toHaveCount(0)
    await expect(nav.getByRole('link', { name: 'Torznab', exact: true })).toHaveCount(0)
    await expect(nav.getByRole('button', { name: 'Connections', exact: true })).toHaveCount(0)
    await expect(
      visitor.getByText('The administrator has not enabled this connection.'),
    ).toHaveCount(0)
    await expect(visitor.getByRole('link', { name: 'Configure Debrid', exact: true })).toBeVisible()
    await updatePermissions(async (access) => {
      await access.getByLabel('Allow Trending', { exact: true }).check()
    })
    await expect(nav.getByRole('link')).toHaveText(['Debrid', 'Trending', 'Search'])
    await browse.click()
    await expect(browse).toHaveAttribute('aria-expanded', 'false')
    await browse.click()
    await expect(browse).toHaveAttribute('aria-expanded', 'true')
    await updatePermissions(async (access) => {
      await access.getByLabel('Allow Stremio connections', { exact: true }).check()
    })
    await expect(nav.getByRole('link', { name: 'Stremio', exact: true })).toBeVisible()
    await expect(nav.getByRole('link', { name: 'Torznab', exact: true })).toHaveCount(0)
    const connections = nav.getByRole('button', { name: 'Connections', exact: true })
    await expect(connections).toHaveAttribute('aria-expanded', 'true')
    await connections.click()
    await expect(connections).toHaveAttribute('aria-expanded', 'false')
    await connections.click()
    await expect(connections).toHaveAttribute('aria-expanded', 'true')
    await updatePermissions(async (access) => {
      await access.getByLabel('Allow Torznab connections', { exact: true }).check()
    })
    await expect(nav.getByRole('link', { name: 'Torznab', exact: true })).toBeVisible()
    await expect(nav.getByRole('link', { name: /^(Torznab|Stremio)$/ })).toHaveText([
      'Torznab',
      'Stremio',
    ])
    await nav.getByRole('link', { name: 'Torznab', exact: true }).click()
    await expect(
      visitor.getByRole('button', { name: 'Create connection link', exact: true }),
    ).toBeVisible()
    await updatePermissions(async (access) => {
      await access.getByLabel('Allow Stremio connections', { exact: true }).uncheck()
    })
    await expect(nav.getByRole('link', { name: 'Stremio', exact: true })).toHaveCount(0)
    await expect(connections).toBeVisible()
    await expect(nav.getByRole('link', { name: 'Torznab', exact: true })).toBeVisible()
    await updatePermissions(async (access) => {
      await access.getByLabel('Allow Torznab connections', { exact: true }).uncheck()
    })
    await expect(visitor).toHaveURL(/\/public\/browse\/trending$/)
    await expect(connections).toHaveCount(0)
    await expect(visitor.getByRole('link', { name: 'Configure Debrid', exact: true })).toBeVisible()
    await visitor.setViewportSize({ width: 390, height: 844 })
    expect(await visitor.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
      true,
    )
    await updatePermissions(async (access) => {
      await access.getByLabel('Allow Search', { exact: true }).uncheck()
    })
    await expect(visitor).toHaveURL(/\/public\/browse\/trending$/)
    await updatePermissions(async (access) => {
      await access.getByLabel('Allow Trending', { exact: true }).uncheck()
    })
    await expect(visitor.getByRole('tab', { name: 'Trusted user', exact: true })).toBeVisible()
    await expect(visitor.getByRole('link', { name: 'Configure Debrid', exact: true })).toHaveCount(
      0,
    )
  } finally {
    await context.close()
  }
})
