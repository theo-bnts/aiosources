import { test, expect } from './fixtures'

const secondLibrary = 'Second' + 'Library'.repeat(24)

test('public debrid removal discards a pending replacement without clearing other fields and updates connections', async ({
  page,
  server,
  browser,
}) => {
  const session = await (await page.request.get('/api/session')).json()
  const settings = await (await page.request.get('/api/public-access')).json()
  expect(
    (
      await page.request.put('/api/public-access', {
        headers: { 'X-CSRF-Token': session.csrf_token, Origin: server.origin },
        data: {
          ...settings,
          enabled: true,
          stremio_enabled: true,
          search_enabled: true,
          torznab_enabled: true,
        },
      })
    ).status(),
  ).toBe(204)
  const context = await browser.newContext({ viewport: page.viewportSize() })
  const visitor = await context.newPage()
  const original = 'synthetic-encrypted-browser-configuration-original-012345'
  await context.addInitScript((credential) => {
    localStorage.setItem(
      'aiosources.public.credentials',
      JSON.stringify({
        credential,
        services: ['alldebrid', 'torbox'],
        announces: ['private-one', 'private-two'],
      }),
    )
  }, original)
  let writes = 0
  await context.route('**/*', async (route) => {
    const url = new URL(route.request().url())
    if (url.origin !== server.origin) return route.abort('blockedbyclient')
    if (url.pathname === '/api/public/config')
      return route.fulfill({
        json: {
          enabled: true,
          stremio_enabled: true,
          search_enabled: true,
          torznab_enabled: true,
          providers: [
            { id: 'alldebrid', name: 'AllDebrid' },
            { id: 'torbox', name: 'TorBox' },
          ],
          sources: [
            { id: 'private-one', name: 'First library' },
            { id: 'private-two', name: secondLibrary },
          ],
          private_sources: [
            { id: 'private-one', name: 'First library' },
            { id: 'private-two', name: secondLibrary },
          ],
        },
      })
    if (url.pathname === '/api/public/credentials') {
      const body = route.request().postDataJSON()
      writes++
      if (writes === 1) {
        expect(body.credential).toBe(original)
        expect(body.services).toEqual({ torbox: 'synthetic-retained-torbox-replacement' })
        expect(body.remove_services).toEqual(['alldebrid'])
        expect(body.announces).toBeUndefined()
        expect(body.remove_announces).toBeUndefined()
        return route.fulfill({
          json: {
            credential: original + '-services',
            services: ['torbox'],
            announces: ['private-one', 'private-two'],
            manifest_url: '',
          },
        })
      }
      expect(body.credential).toBe(original + '-services')
      expect(body.services).toEqual({})
      expect(body.remove_services).toBeUndefined()
      expect(body.announces).toEqual({
        'private-two': 'https://announce.example/second-replacement/announce',
      })
      expect(body.remove_announces).toEqual(['private-one'])
      return route.fulfill({
        json: {
          credential: original + '-updated',
          services: ['torbox'],
          announces: ['private-two'],
          manifest_url: '',
        },
      })
    }
    if (url.pathname === '/api/public/install') {
      expect(route.request().postDataJSON().credential).toBe(original + '-updated')
      return route.fulfill({
        json: {
          credential: original + '-updated',
          services: ['torbox'],
          announces: ['private-two'],
          manifest_url: `${server.origin}/public/stremio/synthetic-installation/manifest.json`,
        },
      })
    }
    if (url.pathname === '/api/public/torznab/install') {
      expect(route.request().postDataJSON().credential).toBe(original + '-updated')
      return route.fulfill({
        json: {
          credential: original + '-updated',
          services: ['torbox'],
          announces: ['private-two'],
          url: `${server.origin}/public/torznab/api`,
          api_key: 'synthetic-encrypted-connection-key',
        },
      })
    }
    return route.continue()
  })
  try {
    await visitor.goto('/public/debrid')
    const removedKey = visitor.getByLabel('AllDebrid API key', { exact: true })
    const retainedKey = visitor.getByLabel('TorBox API key', { exact: true })
    await removedKey.fill('synthetic-discarded-alldebrid-replacement')
    await retainedKey.fill('synthetic-retained-torbox-replacement')
    await visitor.getByRole('button', { name: 'Reveal TorBox API key', exact: true }).click()
    await expect(retainedKey).toHaveAttribute('type', 'text')
    await expect(removedKey).toHaveAttribute('type', 'password')
    await visitor.getByRole('button', { name: 'Hide TorBox API key', exact: true }).click()
    await visitor.getByRole('button', { name: 'Reveal AllDebrid API key', exact: true }).click()
    await visitor
      .locator('.field')
      .filter({ has: removedKey })
      .getByRole('button', { name: 'Remove key', exact: true })
      .click()
    await expect(removedKey).toHaveValue('')
    await expect(removedKey).toHaveAttribute('type', 'password')
    await expect(removedKey).toBeFocused()
    await expect(retainedKey).toHaveValue('synthetic-retained-torbox-replacement')
    const removedAnnounce = visitor.getByLabel('First library announce URL', { exact: true })
    const retainedAnnounce = visitor.getByLabel(`${secondLibrary} announce URL`, { exact: true })
    expect(
      await visitor
        .locator('label[for="public-announce-private-two"]')
        .evaluate((element) => element.scrollWidth <= element.clientWidth),
    ).toBe(true)
    await removedAnnounce.fill('https://announce.example/discarded-replacement/announce')
    await retainedAnnounce.fill('https://announce.example/second-replacement/announce')
    await visitor
      .getByRole('button', { name: `Reveal ${secondLibrary} announce URL`, exact: true })
      .click()
    await expect(retainedAnnounce).toHaveAttribute('type', 'text')
    await expect(removedAnnounce).toHaveAttribute('type', 'password')
    await visitor
      .getByRole('button', { name: `Hide ${secondLibrary} announce URL`, exact: true })
      .click()
    await visitor
      .getByRole('button', { name: 'Reveal First library announce URL', exact: true })
      .click()
    await visitor
      .locator('.field')
      .filter({ has: removedAnnounce })
      .getByRole('button', { name: 'Remove announce', exact: true })
      .click()
    await expect(removedAnnounce).toHaveValue('')
    await expect(removedAnnounce).toHaveAttribute('type', 'password')
    await expect(removedAnnounce).toBeFocused()
    await expect(retainedAnnounce).toHaveValue(
      'https://announce.example/second-replacement/announce',
    )
    const debridForm = visitor.getByRole('form', { name: 'Debrid configuration', exact: true })
    const playbackForm = visitor.getByRole('form', { name: 'Private source playback', exact: true })
    await debridForm.getByRole('button', { name: 'Save', exact: true }).click()
    await expect.poll(() => writes).toBe(1)
    // Saving debrid keys preserves both the staged announce removal and pending replacement.
    await expect(retainedAnnounce).toHaveValue(
      'https://announce.example/second-replacement/announce',
    )
    await expect(
      playbackForm.getByText('Save your changes to remove these saved announces.', { exact: true }),
    ).toBeVisible()
    await playbackForm.getByRole('button', { name: 'Save', exact: true }).click()
    await expect.poll(() => writes).toBe(2)

    const nav = visitor.getByRole('navigation', { name: 'Main navigation' })
    await nav.getByRole('link', { name: 'Stremio', exact: true }).click()
    await visitor.getByRole('button', { name: 'Create installation link', exact: true }).click()
    const manifest = visitor.getByLabel('Manifest URL', { exact: true })
    await expect(manifest).toHaveAttribute('type', 'password')
    await expect(manifest).toHaveValue(
      `${server.origin}/public/stremio/synthetic-installation/manifest.json`,
    )
    await visitor.getByRole('button', { name: 'Reveal manifest URL', exact: true }).click()
    await expect(manifest).toHaveAttribute('type', 'text')

    await nav.getByRole('link', { name: 'Torznab', exact: true }).click()
    await visitor.getByRole('button', { name: 'Create connection link', exact: true }).click()
    const key = visitor.getByLabel('API key', { exact: true })
    await expect(key).toHaveAttribute('type', 'password')
    await visitor.getByRole('button', { name: 'Reveal API key', exact: true }).click()
    await expect(key).toHaveAttribute('type', 'text')
    await visitor.locator('summary', { hasText: /^Full endpoint URL$/ }).click()
    const endpoint = visitor.getByLabel('Endpoint URL', { exact: true })
    await expect(endpoint).toHaveAttribute('type', 'password')
    await visitor.getByRole('button', { name: 'Reveal endpoint URL', exact: true }).click()
    await expect(endpoint).toHaveAttribute('type', 'text')
    expect(new URL(await endpoint.inputValue()).searchParams.get('apikey')).toBe(
      'synthetic-encrypted-connection-key',
    )
    expect(await visitor.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
      true,
    )
  } finally {
    await context.close()
  }
})
