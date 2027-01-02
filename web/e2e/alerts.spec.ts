import pg from 'pg'
import { openDisclosure } from './disclosures'
import { test, expect, mutationHeaders } from './fixtures'

test('alerts active view omits unconfigured channel banner and settings groups platforms alphabetically with Generic first', async ({
  page,
}) => {
  await page.goto('/connections/alerts/active')
  await expect(page.getByRole('heading', { name: 'Alerts', exact: true, level: 1 })).toBeVisible()
  await expect(page.getByText('No active release alerts', { exact: true })).toBeVisible()
  await expect(page.getByText('No notification channel configured yet')).toHaveCount(0)
  await expect(page.getByRole('link', { name: 'Search titles', exact: true })).toHaveAttribute(
    'href',
    '/browse/search?unavailable=true',
  )

  await page.getByRole('tab', { name: 'Settings', exact: true }).click()
  await expect(page).toHaveURL(/\/connections\/alerts\/settings$/)
  await page.getByRole('button', { name: 'Add channel', exact: true }).click()

  const dialog = page.getByRole('dialog', { name: 'Add notification channel', exact: true })
  const typeSelect = dialog.getByLabel('Type', { exact: true })
  await expect(typeSelect).toHaveValue('webhook')
  await expect(typeSelect.locator('optgroup')).toHaveCount(3)
  await expect(typeSelect.locator('optgroup').nth(0)).toHaveAttribute('label', 'Generic')
  await expect(typeSelect.locator('optgroup').nth(0).locator('option')).toHaveText([
    'Generic webhook',
  ])
  await expect(typeSelect.locator('optgroup').nth(1)).toHaveAttribute('label', 'Messaging')
  await expect(typeSelect.locator('optgroup').nth(1).locator('option')).toHaveText([
    'Discord',
    'Slack / Mattermost',
    'Telegram',
  ])
  await expect(typeSelect.locator('optgroup').nth(2)).toHaveAttribute('label', 'Push services')
  await expect(typeSelect.locator('optgroup').nth(2).locator('option')).toHaveText([
    'Gotify',
    'ntfy',
  ])
})

test('a release alert opened from a title is the own one of the person signed in and never overwrites a newer change', async ({
  page,
  server,
}) => {
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(`
      INSERT INTO aiosources.aio_works(media_type,tmdb_id,display_title,years) VALUES
        ('movie','101','Example Voyage','{2024}'),('tv','202','Example Voyage Series','{2025}');
      INSERT INTO aiosources.aio_titles(work_id,title,normalized)
        SELECT id,display_title,lower(display_title) FROM aiosources.aio_works;
      INSERT INTO aiosources.notification_channels(id,name,type) VALUES('alerts','Example channel','ntfy');
      INSERT INTO aiosources.trusted_users(id,email,password_hash) VALUES('reader','reader@mail.example','-');
      INSERT INTO aiosources.release_alerts(id,owner_type,owner_id,work_id,media_type,season,episode,channel_id,filters)
        SELECT 'reader-'||id,'trusted','reader',id,media_type,CASE WHEN media_type='tv' THEN 1 END,
          CASE WHEN media_type='tv' THEN 1 END,'alerts','{"min_size":3000000000}' FROM aiosources.aio_works;
      INSERT INTO aiosources.release_alerts(id,owner_type,work_id,media_type,season,episode,channel_id)
        SELECT 'series','admin',id,'tv',2,1,'alerts' FROM aiosources.aio_works WHERE media_type='tv'`)
  } finally {
    await db.end()
  }
  const alert = async (id: string) =>
    (await (await page.request.get('/api/alerts')).json()).items.find(
      (item: { id: string }) => item.id === id,
    )
  const readerAlerts = [await alert('reader-1'), await alert('reader-2')]
  const search = '/browse/search?q=Example%20Voyage&unavailable=true'
  const dialog = page.getByRole('dialog')
  const minimum = dialog.getByLabel('Minimum size', { exact: true })
  const maximum = dialog.getByLabel('Maximum size', { exact: true })
  const save = dialog.getByRole('button', { name: 'Save', exact: true })
  const poster = (name: string) =>
    page
      .locator('[data-slot="catalog-card"]')
      .filter({ has: page.getByText(name, { exact: true }) })

  // The movie is only followed by the other person: the administrator adds their own alert.
  await page.goto(search)
  await expect(poster('Example Voyage')).toContainText('No releases')
  await expect(poster('Example Voyage Series')).toContainText('Alert active')
  await poster('Example Voyage').click()
  await expect(dialog.getByRole('button', { name: 'Remove', exact: true })).toHaveCount(0)
  await openDisclosure(dialog, 'Release filters')
  await expect(minimum).toHaveValue('')
  await minimum.fill('2 GB')
  await dialog.getByRole('button', { name: 'Create alert', exact: true }).click()
  await expect(dialog).toBeHidden()
  await expect(poster('Example Voyage')).toContainText('Alert active')

  // Opening the series without choosing an episode shows the one already followed.
  await poster('Example Voyage Series').click()
  await expect(dialog.getByLabel('Season', { exact: true })).toHaveValue('2')
  await expect(dialog.getByLabel('Episode', { exact: true })).toHaveValue('1')
  await expect(save).toBeDisabled()
  await expect(dialog.getByRole('button', { name: 'Remove', exact: true })).toBeVisible()
  await dialog.getByLabel('Season', { exact: true }).fill('1')
  await expect(dialog.getByRole('button', { name: 'Create alert', exact: true })).toBeVisible()
  await expect(dialog.getByRole('button', { name: 'Remove', exact: true })).toHaveCount(0)

  // The list arrives after the window opened with empty fields.
  let release = () => {}
  const held = new Promise<void>((resolve) => (release = resolve))
  await page.route('**/api/alerts?*', async (route) => {
    if (route.request().method() === 'GET') await held
    await route.fallback()
  })
  await page.goto(search)
  await poster('Example Voyage').click()
  await expect(dialog.getByRole('button', { name: 'Create alert', exact: true })).toBeVisible()
  const listed = page.waitForResponse((response) => response.url().includes('/api/alerts?'))
  release()
  await listed
  await expect(poster('Example Voyage')).toContainText('Alert active')
  await dialog.getByRole('button', { name: 'Create alert', exact: true }).click()
  await expect(dialog.getByRole('alert')).toContainText('already active')
  await page.unroute('**/api/alerts?*')

  // Another window changes the alert while this one shows its previous filters.
  await page.clock.install()
  await page.goto(search)
  await expect(poster('Example Voyage')).toContainText('Alert active')
  await poster('Example Voyage').click()
  await openDisclosure(dialog, 'Release filters')
  await expect(minimum).toHaveValue('2 GB')
  const own = (await (await page.request.get('/api/alerts')).json()).items.find(
    (item: { owner_type: string; media_type: string }) =>
      item.owner_type === 'admin' && item.media_type === 'movie',
  )
  const changed = await page.request.put(`/api/alerts/${own.id}`, {
    headers: await mutationHeaders(page),
    data: {
      channel_id: 'alerts',
      filters: {
        providers: null,
        language: null,
        language_mode: null,
        min_size: 5_000_000_000,
        max_size: null,
        cached_only: null,
      },
      revision: own.revision,
    },
  })
  expect(changed.status()).toBe(200)
  const refreshed = page.waitForResponse((response) => response.url().includes('/api/alerts?'))
  await page.clock.runFor(30_001)
  await refreshed
  await expect(save).toBeDisabled()
  await maximum.fill('8 GB')
  const saved = page.waitForResponse((response) => response.request().method() === 'PUT')
  await save.click()
  expect((await saved).status()).toBe(409)
  expect((await alert(own.id)).filters).toEqual({ min_size: 5_000_000_000 })

  // Reloading adopts the other change and keeps what was typed here.
  await expect(dialog).toContainText('This alert changed elsewhere.')
  await expect(save).toBeDisabled()
  await dialog.getByRole('button', { name: 'Reload and keep my changes', exact: true }).click()
  await expect(minimum).toHaveValue('5 GB')
  await expect(maximum).toHaveValue('8 GB')
  await save.click()
  await expect(dialog).toBeHidden()
  expect((await alert(own.id)).filters).toEqual({
    min_size: 5_000_000_000,
    max_size: 8_000_000_000,
  })
  expect([await alert('reader-1'), await alert('reader-2')]).toEqual(readerAlerts)
})

test('a trusted user without instance debrid accounts can only turn off cached results', async ({
  page,
  server,
  browser,
}) => {
  await page.goto('/administration/users')
  const reader = { email: 'reader@mail.example', password: 'synthetic reader password' }
  const created = await page.request.post('/api/trusted-users', {
    headers: await mutationHeaders(page),
    data: { ...reader, enabled: true, alerts_enabled: true, use_instance_debrid: false },
  })
  expect(created.status()).toBe(201)
  const user = await created.json()
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(`
        INSERT INTO aiosources.aio_works(media_type,tmdb_id,display_title,years)
          VALUES('movie','101','Example Voyage','{2024}');
        INSERT INTO aiosources.notification_channels(id,name,type,allow_trusted)
          VALUES('alerts','Example channel','ntfy',true)`)
    await db.query(
      `INSERT INTO aiosources.release_alerts(id,owner_type,owner_id,work_id,media_type,channel_id,filters)
          SELECT 'reader','trusted',$1,id,media_type,'alerts','{"cached_only":true}' FROM aiosources.aio_works`,
      [user.id],
    )
  } finally {
    await db.end()
  }
  const context = await browser.newContext({ baseURL: server.origin })
  try {
    const login = await context.request.post('/api/trusted/login', {
      headers: { Origin: server.origin },
      data: reader,
    })
    expect(login.ok()).toBe(true)
    const visitor = await context.newPage()
    await visitor.goto('/trusted/connections/alerts')
    const dialog = visitor.getByRole('dialog')
    const cached = dialog.getByRole('switch', { name: 'Cached results only', exact: true })
    const card = visitor.locator('[data-slot="catalog-card"]')
    await card.click()
    await expect(dialog.getByRole('status')).toContainText('This alert is paused')
    await openDisclosure(dialog, 'Release filters')
    await cached.uncheck()
    await expect(dialog.getByRole('status')).toHaveCount(0)
    await dialog.getByRole('button', { name: 'Save', exact: true }).click()
    await expect(dialog).toBeHidden()
    await card.click()
    await openDisclosure(dialog, 'Release filters')
    await expect(dialog.getByLabel('Minimum size', { exact: true })).toBeVisible()
    await expect(cached).toHaveCount(0)
  } finally {
    await context.close()
  }
})
