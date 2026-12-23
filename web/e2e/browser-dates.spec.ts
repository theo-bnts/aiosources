import { test, expect, selectMultiple } from './fixtures'

test.describe('browser local dates', () => {
  test.use({ timezoneId: 'Europe/Paris' })

  test('log filters retain unchanged instants and compare different UTC offsets chronologically', async ({
    page,
  }) => {
    const from = '2026-10-25T02:15:10.123+02:00'
    const to = '2026-10-25T01:30:10.456Z'
    const filter = new URLSearchParams({ from, to })
    await page.goto(`/logs?${filter}`)
    await expect(page.getByLabel('From (browser local time)', { exact: true })).toHaveValue(
      '2026-10-25T02:15',
    )
    await expect(page.getByLabel('To (browser local time)', { exact: true })).toHaveValue(
      '2026-10-25T02:30',
    )
    await selectMultiple(page, 'Source or service', ['service:tmdb'])
    const applied = page.waitForResponse((response) => {
      const url = new URL(response.url())
      return url.pathname === '/api/logs' && url.searchParams.get('service') === 'tmdb'
    })
    await page.getByRole('button', { name: 'Apply filters', exact: true }).click()
    expect((await applied).ok()).toBe(true)
    await expect(page).toHaveURL(
      (url) =>
        url.searchParams.get('from') === from &&
        url.searchParams.get('to') === to &&
        url.searchParams.get('service') === 'tmdb',
    )
    await page.getByLabel('From (browser local time)', { exact: true }).fill('2026-10-25T04:00')
    await expect(page.getByLabel('From (browser local time)', { exact: true })).toHaveValue(
      '2026-10-25T04:00',
    )
    await page.getByRole('button', { name: 'Apply filters', exact: true }).click()
    await expect(page.getByRole('alert')).toContainText(
      'The start time must be before the end time.',
    )
    expect(new URL(page.url()).searchParams.get('from')).toBe(from)
  })

  test('an unrelated share edit retains expiration precision during a repeated daylight-saving hour', async ({
    page,
    server,
  }) => {
    const session = await (await page.request.get('/api/session')).json()
    const expires = '2026-10-25T01:30:10.123Z'
    const created = await page.request.post('/api/shares', {
      headers: { 'X-CSRF-Token': session.csrf_token, Origin: server.origin },
      data: {
        name: 'Expiration fixture',
        enabled: false,
        scope: 'all',
        source_ids: [],
        fields: ['title'],
        expires_at: expires,
        requests_per_minute: 120,
        max_concurrent_downloads: 2,
      },
    })
    expect(created.status()).toBe(201)
    await page.goto('/sharing/settings')
    await page.getByRole('button', { name: 'Edit', exact: true }).click()
    const editor = page.getByRole('dialog')
    await expect(editor.getByLabel('Expires at (browser local time)', { exact: true })).toHaveValue(
      '2026-10-25T02:30:10',
    )
    const other = await page.context().newPage()
    await other.goto('/providers/settings')
    await other.getByRole('button', { name: 'Interface preferences', exact: true }).click()
    await other
      .getByRole('dialog', { name: 'Interface preferences' })
      .getByLabel('Time zone', { exact: true })
      .selectOption('utc')
    await other.close()
    await expect(editor.getByLabel('Expires at (UTC)', { exact: true })).toHaveValue(
      '2026-10-25T01:30:10',
    )
    await editor.getByLabel('Recipient / share name', { exact: true }).fill('Expiration renamed')
    await editor.getByRole('button', { name: 'Save', exact: true }).click()
    await expect(editor).toHaveCount(0)
    const shares = await (await page.request.get('/api/shares')).json()
    expect(shares.items).toHaveLength(1)
    expect(Date.parse(shares.items[0].expires_at)).toBe(Date.parse(expires))
  })
})
