import { saveSource, addRemote, addSource } from './source-fixture'
import { openDisclosure } from './disclosures'
import { test, expect } from './fixtures'

test('navigation waits for an explicit save to finish without offering to discard pending writes', async ({
  page,
}) => {
  await page.goto('/import-settings')
  await openDisclosure(page, 'Concurrency')
  const workers = page.getByLabel('Simultaneous imports', { exact: true })
  await workers.fill('2')
  let release!: () => void
  const gate = new Promise<void>((resolve) => {
    release = resolve
  })
  await page.route('**/api/settings/collections', async (route) => {
    if (route.request().method() === 'PUT') await gate
    await route.fallback()
  })
  try {
    await page
      .getByRole('form', { name: 'Concurrency', exact: true })
      .getByRole('button', { name: 'Save', exact: true })
      .click()
    await page
      .getByRole('navigation', { name: 'Main navigation' })
      .getByRole('link', { name: 'Logs', exact: true })
      .click()
    const prompt = page.getByRole('alertdialog')
    await expect(prompt).toContainText('A save is still in progress')
    await expect(
      prompt.getByRole('button', { name: 'Discard changes', exact: true }),
    ).toBeDisabled()
    release()
    await expect(page.getByRole('heading', { name: 'Logs', exact: true })).toBeVisible()
    await expect(prompt).toHaveCount(0)
    expect(
      (await (await page.request.get('/api/settings/collections')).json()).settings.workers,
    ).toBe(2)
  } finally {
    release()
    // Keep the forwarding handler until context teardown; the gate is released.
  }
})

test('source configuration navigation preserves unsaved edits and saving releases the guard', async ({
  page,
  server,
}) => {
  // A slower render exposes edits landing in the outgoing creation form after
  // the URL changes but before the saved editor mounts. Do not hide that gap
  // by waiting for a different heading before making the next edit.
  const cdp = await page.context().newCDPSession(page)
  await cdp.send('Emulation.setCPUThrottlingRate', { rate: 8 })
  await page.goto('/providers/new')
  await page.getByRole('button', { name: 'Use JSON', exact: true }).click()
  await page.getByLabel('Import a source JSON definition', { exact: true }).setInputFiles({
    name: 'synthetic-navigation-source.json',
    mimeType: 'application/json',
    buffer: Buffer.from(
      JSON.stringify({
        version: 1,
        id: 'guard-source',
        name: 'Guard source',
        adapter: 'http_json',
        url: server.sourceURL,
        enabled: false,
      }),
    ),
  })
  await page.getByRole('button', { name: 'Replace editor content', exact: true }).click()
  await page.getByRole('button', { name: 'Visual stages', exact: true }).click()
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(page).toHaveURL(/\/sources\/indexers\/torrents\/settings\/guard-source$/)
  await expect(page.getByRole('alertdialog')).toHaveCount(0)
  await page.getByLabel('Display name', { exact: true }).fill('Unsaved source name')
  await page
    .getByRole('navigation', { name: 'Main navigation' })
    .getByRole('link', { name: 'Torrents', exact: true })
    .click()
  const prompt = page.getByRole('alertdialog')
  await expect(prompt).toContainText('source configuration')
  await prompt.getByRole('button', { name: 'Keep editing', exact: true }).click()
  await expect(page.getByLabel('Display name', { exact: true })).toHaveValue('Unsaved source name')
  const persisted = await (await page.request.get('/api/providers/guard-source')).json()
  expect(persisted.provider.name).toBe('Guard source')
  await saveSource(page, 'guard-source')
  await page
    .getByRole('navigation', { name: 'Main navigation' })
    .getByRole('link', { name: 'Torrents', exact: true })
    .click()
  await expect(page.getByRole('heading', { name: 'Torrents', exact: true, level: 1 })).toBeVisible()
  await expect(prompt).toHaveCount(0)
})

test('unsaved forms survive navigation, browser Back and reload until explicitly discarded', async ({
  page,
  server,
}) => {
  await page.goto('/logs')
  const menu = page.getByRole('navigation', { name: 'Main navigation' })
  await menu.getByRole('button', { name: 'Indexers', exact: true }).click()
  await menu.getByRole('link', { name: 'Torrents', exact: true }).click()
  const prompt = page.getByRole('alertdialog')
  const beforeSettings = await page.evaluate(() => history.state.idx)
  await page.getByRole('tab', { name: 'Settings', exact: true }).click()
  await expect.poll(() => page.evaluate(() => history.state.idx)).toBe(beforeSettings + 1)
  await openDisclosure(page, 'Concurrency')
  const workers = page.getByLabel('Simultaneous imports', { exact: true })
  await workers.fill('7')
  await page.evaluate(() => history.back())
  await expect(prompt).toContainText('import execution settings')
  await expect(prompt.getByRole('button', { name: 'Keep editing', exact: true })).toBeFocused()
  await prompt.getByRole('button', { name: 'Keep editing' }).click()
  await expect(workers).toHaveValue('7')
  const persisted = await (await page.request.get('/api/settings/collections')).json()
  expect(persisted.settings.workers).not.toBe(7)
  const native = page.waitForEvent('dialog')
  const reloading = page.reload({ timeout: 5000 }).catch(() => {})
  const dialog = await native
  expect(dialog.type()).toBe('beforeunload')
  await dialog.dismiss()
  await reloading
  await expect(workers).toHaveValue('7')
  await page.getByRole('button', { name: 'Sign out', exact: true }).click()
  await expect(prompt).toContainText('import execution settings')
  await prompt.getByRole('button', { name: 'Keep editing', exact: true }).click()
  await expect(prompt).toHaveCount(0)
  await expect(workers).toHaveValue('7')
  await page
    .getByRole('navigation', { name: 'Main navigation' })
    .getByRole('link', { name: 'Logs', exact: true })
    .click()
  await prompt.getByRole('button', { name: 'Discard changes', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Logs', exact: true })).toBeVisible()
  await page
    .getByRole('navigation', { name: 'Main navigation' })
    .getByRole('link', { name: 'Torrents', exact: true })
    .click()
  await page.getByRole('tab', { name: 'Settings', exact: true }).click()
  await openDisclosure(page, 'Concurrency')
  await expect(workers).toHaveValue(String(persisted.settings.workers))
  // Each import execution group is its own sibling disclosure with its own Save.
  await expect(page.locator('main details details')).toHaveCount(0)
  await openDisclosure(page, 'Quota handling')
  const retries = page.getByLabel('Automatic retries after HTTP 429', { exact: true })
  await retries.fill('11')
  await expect(retries).toBeVisible()
  await expect(retries).toHaveAttribute('aria-invalid', 'true')
  await expect(
    page
      .getByRole('form', { name: 'Quota handling', exact: true })
      .getByRole('button', { name: 'Save', exact: true }),
  ).toBeDisabled()
  await retries.fill(String(persisted.settings.max_quota_retries))
  expect((await (await page.request.get('/api/settings/collections')).json()).settings).toEqual(
    persisted.settings,
  )
  expect(server.sourceRequests()).toBe(0)
})

test('closing an edited secret asks before discarding and never stores plaintext in the browser', async ({
  page,
}) => {
  await page.goto('/debrid/settings')
  await page.getByRole('button', { name: 'Add AllDebrid key', exact: true }).click()
  const editor = page.getByRole('dialog')
  await editor.getByLabel('AllDebrid API key', { exact: true }).fill('synthetic-unsaved-key')
  await editor.getByRole('button', { name: 'Close', exact: true }).click()
  const prompt = page.getByRole('alertdialog')
  await expect(prompt).toContainText('new secret')
  await prompt.getByRole('button', { name: 'Keep editing' }).click()
  await expect(editor.getByLabel('AllDebrid API key', { exact: true })).toHaveValue(
    'synthetic-unsaved-key',
  )
  await editor.getByRole('button', { name: 'Close', exact: true }).click()
  await prompt.getByRole('button', { name: 'Discard changes', exact: true }).click()
  await expect(editor).toHaveCount(0)
  const secrets = await (await page.request.get('/api/secrets')).json()
  expect(secrets.items).toEqual([])
  const storage = await page.evaluate(() =>
    JSON.stringify({ local: { ...localStorage }, session: { ...sessionStorage } }),
  )
  expect(storage).not.toContain('synthetic-unsaved-key')
  await page.getByRole('button', { name: 'Add AllDebrid key', exact: true }).click()
  await expect(editor.getByLabel('AllDebrid API key', { exact: true })).toHaveValue('')
  await editor.getByRole('button', { name: 'Close', exact: true }).click()
  await expect(prompt).toHaveCount(0)
})

test('save feedback distinguishes reverted controls from committed changes', async ({ page }) => {
  const writes: string[] = []
  page.on('request', (request) => {
    if (request.method() === 'PUT') writes.push(new URL(request.url()).pathname)
  })
  await page.goto('/metadata/videos/settings')
  const configuration = page.getByRole('form', { name: 'Videos automatic updates', exact: true })
  await openDisclosure(page, 'Automatic updates')
  const interval = configuration.getByLabel('Information update interval (minutes)', {
    exact: true,
  })
  const original = await interval.inputValue()
  const changed = original === '30' ? '45' : '30'
  const save = configuration.getByRole('button', { name: 'Save', exact: true })
  await expect(configuration.getByRole('status')).toHaveText('No unsaved changes')
  await interval.fill(changed)
  await expect(configuration.getByRole('status')).toHaveText('Unsaved changes')
  await interval.fill(original)
  await expect(save).toBeDisabled()
  await expect(configuration.getByRole('status')).toHaveText('No unsaved changes')
  expect(writes).toEqual([])
  await interval.fill(changed)
  await save.click()
  await expect(configuration.getByRole('status')).toHaveText('Changes saved.')
  await page.reload()
  await openDisclosure(page, 'Automatic updates')
  await expect(interval).toHaveValue(changed)
  expect(writes).toEqual(['/api/aiosources/config'])

  await page.goto('/import-settings')
  await openDisclosure(page, 'Concurrency')
  const advanced = page.getByRole('form', { name: 'Concurrency', exact: true })
  const workers = advanced.getByLabel('Simultaneous imports', { exact: true })
  const originalWorkers = await workers.inputValue()
  await workers.fill(originalWorkers === '7' ? '6' : '7')
  await expect(advanced.getByRole('button', { name: 'Discard changes', exact: true })).toHaveCount(
    0,
  )
  await workers.fill(originalWorkers)
  await expect(workers).toHaveValue(originalWorkers)
  await expect(advanced.getByRole('status')).toHaveText('No unsaved changes')
})

test('source, schedule and remote editors disable no-op saves and clear reverted drafts', async ({
  page,
  server,
}) => {
  const original = await addSource(page, server.origin, server.sourceURL, 'beta', 'Beta local')
  await page.goto('/providers/beta')
  const save = page.getByRole('button', { name: 'Save', exact: true })
  await expect(save).toBeDisabled()
  const name = page.getByLabel('Display name', { exact: true })
  await name.fill('Unsaved name')
  await expect(save).toBeEnabled()
  await name.fill('Beta local')
  await expect(save).toBeDisabled()
  await page.getByRole('tab', { name: 'Schedules', exact: true }).click()
  await expect(save).toBeDisabled()
  await openDisclosure(page, 'Collection policy')
  const budget = page.getByLabel('Page budget per tick', { exact: true })
  await budget.fill('12')
  await expect(save).toBeEnabled()
  await budget.fill('0')
  await expect(save).toBeDisabled()
  await expect(page.getByRole('alertdialog')).toHaveCount(0)
  expect((await (await page.request.get('/api/providers/beta')).json()).revision).toBe(
    original.revision,
  )
  await addRemote(page)
  const remote = await (await page.request.get('/api/providers/remote')).json()
  await page.getByRole('button', { name: 'Edit', exact: true }).click()
  const dialog = page.getByRole('dialog')
  const remoteSave = dialog.getByRole('button', { name: 'Save', exact: true })
  await expect(remoteSave).toBeDisabled()
  const remoteName = dialog.getByLabel('Display name', { exact: true })
  await remoteName.fill('Unsaved remote')
  await expect(remoteSave).toBeEnabled()
  await remoteName.fill('Remote example')
  await expect(remoteSave).toBeDisabled()
  await openDisclosure(dialog, 'Automatic synchronization')
  const interval = dialog.getByLabel('Synchronization interval (minutes)', { exact: true })
  await interval.fill('120')
  await expect(remoteSave).toBeEnabled()
  await interval.fill('60')
  await expect(remoteSave).toBeDisabled()
  const automatic = dialog.getByRole('switch', { name: 'Automatic synchronization', exact: true })
  await automatic.uncheck()
  await expect(remoteSave).toBeEnabled()
  await automatic.check()
  await expect(remoteSave).toBeDisabled()
  await expect(dialog.getByRole('status')).toHaveText('No unsaved changes')
  await page.keyboard.press('Escape')
  await expect(dialog).toBeHidden()
  expect((await (await page.request.get('/api/providers/remote')).json()).revision).toBe(
    remote.revision,
  )
})

test('sharing forms use common draft feedback and do not write reverted edits', async ({
  page,
  server,
}) => {
  const session = await (await page.request.get('/api/session')).json()
  const authorization = { 'X-CSRF-Token': session.csrf_token, Origin: server.origin }
  const source = await page.request.put('/api/providers/example', {
    headers: authorization,
    data: {
      revision: '',
      json: JSON.stringify({
        version: 1,
        id: 'example',
        name: 'Example source',
        enabled: false,
        adapter: 'http_json',
        url: server.sourceURL,
      }),
    },
  })
  expect(source.status()).toBe(200)
  const shared = await page.request.post('/api/shares', {
    headers: authorization,
    data: {
      name: 'Example share',
      scope: 'selected',
      source_ids: ['example'],
      fields: ['title'],
      enabled: false,
      expires_at: null,
      requests_per_minute: 120,
      max_concurrent_downloads: 2,
    },
  })
  expect(shared.status()).toBe(201)
  let writes = 0
  page.on('request', (request) => {
    if (request.method() === 'PUT' && /^\/api\/shares\//.test(new URL(request.url()).pathname))
      writes++
  })
  const dialog = page.getByRole('dialog')
  await page.goto('/sharing/settings')
  await page.getByRole('button', { name: 'Edit', exact: true }).click()
  const shareSave = dialog.getByRole('button', { name: 'Save', exact: true })
  await expect(shareSave).toBeDisabled()
  await dialog.getByLabel('Recipient / share name', { exact: true }).fill('Changed share')
  await expect(shareSave).toBeEnabled()
  await dialog.getByLabel('Recipient / share name', { exact: true }).fill('Example share')
  await expect(shareSave).toBeDisabled()
  await expect(dialog.getByRole('status')).toHaveText('No unsaved changes')
  await page.keyboard.press('Escape')
  await expect(dialog).toBeHidden()
  expect(writes).toBe(0)
  await page.goto('/secrets')
  await expect(page.getByText('Using references in JSON', { exact: true })).toHaveCount(0)
  await page
    .locator('.page-heading')
    .getByRole('button', { name: 'Create secret', exact: true })
    .click()
  await expect(dialog.getByRole('status')).toHaveText('No unsaved changes')
  const generatedReference = await dialog.getByLabel('Reference name', { exact: true }).inputValue()
  expect(generatedReference).toMatch(/^secret_[a-f0-9]{32}$/)
  await dialog.getByLabel('Reference name', { exact: true }).fill('example')
  await expect(dialog.getByRole('status')).toHaveText('Unsaved changes')
  await dialog.getByLabel('Reference name', { exact: true }).fill('my tracker key')
  expect(
    await dialog
      .getByLabel('Reference name', { exact: true })
      .evaluate((input) => (input as HTMLInputElement).validity.patternMismatch),
  ).toBe(true)
  await dialog.getByLabel('Reference name', { exact: true }).fill(generatedReference)
  await expect(dialog.getByRole('status')).toHaveText('No unsaved changes')
  await page.keyboard.press('Escape')
  await expect(dialog).toBeHidden()
})
