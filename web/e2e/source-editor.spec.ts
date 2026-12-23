import { openDisclosure } from './disclosures'
import type { Page } from '@playwright/test'
import { findNodeAtLocation, parseTree } from 'jsonc-parser'
import type { ProviderDocument } from '../src/lib/types'
import { test, expect } from './fixtures'
import { readSource, saveSource, createSource } from './source-fixture'

const hugeInteger = '900719925474099312345678901234567890'
const longDecimal = '0.123456789012345678901234567890123456789'
const exponent = '1.230000000000000000000000000000001e+123'
const editedDecimal = '0.987654321098765432109876543210987654321'

function sourceJSON(id: string, url: string) {
  // Deliberately write numeric tokens as text: JSON.stringify on JS numbers would
  // destroy the exact representation before the browser ever sees this fixture.
  return `{
  "version": 1,
  "id": "${id}",
  "name": "Synthetic editor source",
  "adapter": "http_json",
  "url": "${url}",
  "enabled": false,
  "http": {
    "method": "POST",
    "query": {
      "huge": ${hugeInteger},
      "decimal": ${longDecimal},
      "exponent": ${exponent}
    },
    "body": {"nested": [${hugeInteger}, ${longDecimal}, ${exponent}]}
  }
}\n`
}

async function importSource(page: Page, json: string) {
  await page.goto('/providers/new')
  await expect(page.getByRole('button', { name: 'Import JSON', exact: true })).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Export JSON', exact: true })).toHaveCount(0)
  await page.getByRole('button', { name: 'Use JSON', exact: true }).click()
  await expect(page.getByRole('button', { name: 'JSON', exact: true })).toHaveAttribute(
    'aria-pressed',
    'true',
  )
  await expect(page.getByRole('button', { name: 'Import JSON', exact: true })).toBeVisible()
  await page.getByLabel('Import a source JSON definition', { exact: true }).setInputFiles({
    name: 'synthetic-source.json',
    mimeType: 'application/json',
    buffer: Buffer.from(json),
  })
  await page.getByRole('button', { name: 'Replace editor content', exact: true }).click()
  await expect(page.getByRole('button', { name: 'JSON', exact: true })).toHaveAttribute(
    'aria-pressed',
    'true',
  )
  await expect(page.getByRole('button', { name: 'Export JSON', exact: true })).toBeEnabled()
  await page.getByRole('button', { name: 'Visual stages', exact: true }).click()
  await expect(page.getByRole('button', { name: 'Import JSON', exact: true })).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Export JSON', exact: true })).toHaveCount(0)
  await expect(page.getByLabel('Display name', { exact: true })).toHaveValue(
    'Synthetic editor source',
  )
  await expect(page.getByRole('switch', { name: 'Source enabled', exact: true })).not.toBeChecked()
}

async function exportSource(page: Page): Promise<string> {
  const visual =
    (await page
      .getByRole('button', { name: 'Visual stages', exact: true })
      .getAttribute('aria-pressed')) === 'true'
  await page.getByRole('button', { name: 'JSON', exact: true }).click()
  const downloaded = page.waitForEvent('download')
  await page.getByRole('button', { name: 'Export JSON', exact: true }).click()
  const download = await downloaded
  try {
    const stream = await download.createReadStream()
    if (!stream) throw new Error('The source export did not produce a readable download.')
    const chunks: Buffer[] = []
    for await (const chunk of stream) chunks.push(Buffer.from(chunk))
    return Buffer.concat(chunks).toString('utf8')
  } finally {
    await download.delete()
    if (visual) await page.getByRole('button', { name: 'Visual stages', exact: true }).click()
  }
}

async function pasteJSON(page: Page, label: string, text: string) {
  const editor = page.getByRole('textbox', { name: label, exact: true })
  await editor.click()
  await editor.press('ControlOrMeta+A')
  await page.evaluate((value) => navigator.clipboard.writeText(value), text)
  await editor.press('ControlOrMeta+V')
}

test('Torznab XML compatibility and scheduled retries round-trip through visual controls', async ({
  page,
  server,
}) => {
  const id = 'synthetic-torznab-options'
  await importSource(
    page,
    JSON.stringify({
      version: 1,
      id,
      name: 'Synthetic editor source',
      adapter: 'torznab',
      url: server.sourceURL,
      enabled: false,
      schedule: { enabled: false, every: '1h' },
    }),
  )
  await page.getByRole('tab', { name: 'Imports', exact: true }).click()
  await openDisclosure(page, 'Adapter options')
  const xml = page.getByRole('switch', {
    name: 'Replace invalid XML control characters',
    exact: true,
  })
  await expect(xml).not.toBeChecked()
  await xml.check()
  await page.getByRole('tab', { name: 'Schedules', exact: true }).click()
  await openDisclosure(page, 'Collection policy')
  const retry = page.getByRole('switch', { name: 'Retry failed scheduled imports', exact: true })
  await expect(retry).not.toBeChecked()
  await retry.check()
  await saveSource(page, id)
  const saved = JSON.parse((await readSource(page, id)).json)
  expect(saved.options.replace_invalid_xml_controls).toBe(true)
  expect(saved.schedule.retry_failed).toBe(true)
  expect(saved.schedule.enabled).toBe(false)
  await page.reload()
  await page.getByRole('tab', { name: 'Imports', exact: true }).click()
  await openDisclosure(page, 'Adapter options')
  await expect(xml).toBeChecked()
  await xml.uncheck()
  await page.getByRole('tab', { name: 'Schedules', exact: true }).click()
  await openDisclosure(page, 'Collection policy')
  await expect(retry).toBeChecked()
  await retry.uncheck()
  await saveSource(page, id)
  const disabled = JSON.parse((await readSource(page, id)).json)
  expect(disabled.options?.replace_invalid_xml_controls).toBeFalsy()
  expect(disabled.schedule.retry_failed).toBeFalsy()
})

test('source actions stay aligned when the unsaved run hint appears on desktop and mobile', async ({
  page,
  server,
}, testInfo) => {
  await importSource(page, sourceJSON('footer-example', server.sourceURL))
  await saveSource(page, 'footer-example')
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: 1000 })
    const name = page.getByLabel('Display name', { exact: true })
    const buttons = [
      page.getByRole('button', { name: 'Run manual import', exact: true }),
      page.getByRole('button', { name: 'Delete source', exact: true }),
    ]
    await page.evaluate(() => document.fonts.ready)
    for (const font of ['', 'Arial', 'monospace']) {
      await page.locator('main footer').evaluate((element, family) => {
        element.style.fontFamily = family
        element.getBoundingClientRect()
      }, font)
      await page.evaluate(() => document.fonts.ready)
      const before = await Promise.all(buttons.map((button) => button.boundingBox()))
      await name.fill('Changed example name')
      await expect(
        page.getByText('Save your changes before starting a run.', { exact: true }),
      ).toBeVisible()
      for (let i = 0; i < buttons.length; i++) {
        const after = await buttons[i].boundingBox()
        expect(before[i]).not.toBeNull()
        expect(after).not.toBeNull()
        expect(
          Math.abs(before[i]!.x - after!.x),
          `${width}px, ${font || 'application font'}, action ${i}: ${JSON.stringify({ before: before[i], after })}`,
        ).toBeLessThanOrEqual(1)
      }
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
        true,
      )
      if (width === 390)
        await page.screenshot({
          path: testInfo.outputPath('source-actions-mobile.png'),
          fullPage: true,
        })
      await name.fill('Synthetic editor source')
      await expect(
        page.getByText('Save your changes before starting a run.', { exact: true }),
      ).toHaveCount(0)
    }
  }
})

test('JSON import, visual edits, export and save preserve exact numeric lexemes', async ({
  page,
  server,
}) => {
  const id = 'precision-source'
  const initial = sourceJSON(id, server.sourceURL)
  await importSource(page, initial)
  expect(await exportSource(page)).toBe(initial)
  await expect(page.locator('[data-settings-editor="source"]')).not.toContainText(
    /\b0[1-6]\s*\/\s*0[56]\b/,
  )

  await page.getByLabel('Display name', { exact: true }).fill('Precision preserved')
  await page.getByRole('tab', { name: /^Connection/ }).click()
  await expect(page.locator('[data-settings-editor="source"]')).not.toContainText(
    /\b0[1-6]\s*\/\s*0[56]\b/,
  )
  await expect(page.getByLabel('JSON value for huge', { exact: true })).toHaveValue(hugeInteger)
  await expect(page.getByLabel('JSON value for exponent', { exact: true })).toHaveValue(exponent)
  await page.getByLabel('JSON value for decimal', { exact: true }).fill(editedDecimal)
  await page.getByRole('tab', { name: /^Source fields/ }).click()
  await page.getByRole('tab', { name: /^Connection/ }).click()
  await expect(page.getByLabel('JSON value for decimal', { exact: true })).toHaveValue(
    editedDecimal,
  )

  const exported = await exportSource(page)
  const tree = parseTree(exported)!
  const tokens: [Array<string | number>, string][] = [
    [['http', 'query', 'huge'], hugeInteger],
    [['http', 'query', 'decimal'], editedDecimal],
    [['http', 'query', 'exponent'], exponent],
    [['http', 'body', 'nested', 0], hugeInteger],
    [['http', 'body', 'nested', 1], longDecimal],
    [['http', 'body', 'nested', 2], exponent],
  ]
  for (const [path, token] of tokens) {
    const node = findNodeAtLocation(tree, path)!
    expect(node?.type, `Exported number at ${path.join('.')}`).toBe('number')
    expect(exported.slice(node.offset, node.offset + node.length)).toBe(token)
  }
  const metadata = JSON.parse(exported)
  expect(metadata.name).toBe('Precision preserved')
  expect(metadata.enabled).toBe(false)
  expect(metadata.schedule).toBeUndefined()

  const saved = await saveSource(page, id)
  expect(saved?.json).toBe(exported)
  expect((await readSource(page, id)).json).toBe(exported)
  // Reload from the real provider file/API, not the editor's previous React state.
  await page.reload()
  await expect(page.getByLabel('Display name', { exact: true })).toHaveValue('Precision preserved')
  await expect(page.locator('[data-settings-editor="source"]')).not.toContainText(
    /\b0[1-6]\s*\/\s*0[56]\b/,
  )
  expect(await exportSource(page)).toBe(exported)
  await page.getByRole('tab', { name: /^Connection/ }).click()
  await expect(page.locator('[data-settings-editor="source"]')).not.toContainText(
    /\b0[1-6]\s*\/\s*0[56]\b/,
  )
  await expect(page.getByLabel('JSON value for huge', { exact: true })).toHaveValue(hugeInteger)
  await expect(page.getByLabel('JSON value for decimal', { exact: true })).toHaveValue(
    editedDecimal,
  )
  await expect(page.getByLabel('JSON value for exponent', { exact: true })).toHaveValue(exponent)
})

test('a stale revision retains the local draft until explicit comparison and resolution', async ({
  page,
  server,
}) => {
  const id = 'conflict-source'
  await importSource(page, sourceJSON(id, server.sourceURL))
  await saveSource(page, id)
  const original = await readSource(page, id)
  await page.getByLabel('Display name', { exact: true }).fill('My unsaved local draft')
  const localDraft = await exportSource(page)

  // Simulate another ordinary authenticated writer, with the same API and CSRF
  // requirements as the UI. There are no direct database writes or bypass routes.
  const sessionResponse = await page.request.get('/api/session')
  expect(sessionResponse.status()).toBe(200)
  const session = await sessionResponse.json()
  expect(session.authenticated).toBe(true)
  const remoteJSON = original.json.replace('Synthetic editor source', 'Updated by another writer')
  const update = await page.request.put(`/api/providers/${id}`, {
    headers: { 'X-CSRF-Token': session.csrf_token, Origin: server.origin },
    data: { json: remoteJSON, revision: original.revision },
  })
  expect(update.status()).toBe(200)
  const remote = (await update.json()) as ProviderDocument
  expect(remote.revision).not.toBe(original.revision)

  await saveSource(page, id, 409)
  await expect(page.getByRole('heading', { name: 'Revision conflict', exact: true })).toBeVisible()
  await expect(page.getByLabel('Display name', { exact: true })).toHaveValue(
    'My unsaved local draft',
  )
  expect(await exportSource(page)).toBe(localDraft)
  expect((await readSource(page, id)).json).toBe(remoteJSON)

  await page.getByRole('button', { name: 'Compare server version', exact: true }).click()
  await expect(page.getByLabel('Current server JSON version', { exact: true })).toContainText(
    'Updated by another writer',
  )
  expect(await exportSource(page)).toBe(localDraft)
  // Merely looking at the server copy must not rebase or overwrite it.
  await saveSource(page, id, 409)
  expect((await readSource(page, id)).revision).toBe(remote.revision)
  await page.getByRole('button', { name: 'Keep my edits on this revision', exact: true }).click()
  await expect(page.getByLabel('Display name', { exact: true })).toHaveValue(
    'My unsaved local draft',
  )
  const resolved = await saveSource(page, id)
  expect(resolved?.json).toBe(localDraft)
  expect(resolved?.revision).not.toBe(remote.revision)
  await page.reload()
  await expect(page.getByLabel('Display name', { exact: true })).toHaveValue(
    'My unsaved local draft',
  )
  expect((await readSource(page, id)).json).toBe(localDraft)
})

test('invalid raw and structured drafts block saving and stage changes without discarding input', async ({
  page,
  server,
}) => {
  const id = 'invalid-draft-source'
  await importSource(page, sourceJSON(id, server.sourceURL))
  await saveSource(page, id)
  const original = await readSource(page, id)
  await page.getByRole('button', { name: 'JSON', exact: true }).click()
  const rawDraft = '{"version":'
  await pasteJSON(page, 'Source JSON definition', rawDraft)
  await expect(
    page.getByRole('textbox', { name: 'Source JSON definition', exact: true }),
  ).toHaveText(rawDraft)
  await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()
  await expect(
    page.getByRole('button', { name: 'Check configuration', exact: true }),
  ).toBeDisabled()
  await expect(page.getByRole('button', { name: 'Export JSON', exact: true })).toBeDisabled()
  await expect(page.getByRole('button', { name: 'Visual stages', exact: true })).toBeDisabled()
  await page.getByRole('textbox', { name: 'Source JSON definition', exact: true }).press('Tab')
  await expect(
    page.getByRole('textbox', { name: 'Source JSON definition', exact: true }),
  ).toHaveText(rawDraft)
  expect((await readSource(page, id)).revision).toBe(original.revision)

  await pasteJSON(page, 'Source JSON definition', original.json)
  await page.getByRole('button', { name: 'Visual stages', exact: true }).click()
  await page.getByRole('tab', { name: /^Connection/ }).click()
  const fieldDraft = '{"pending":'
  await pasteJSON(page, 'Request body · JSON', fieldDraft)
  const body = page.getByRole('textbox', { name: 'Request body · JSON', exact: true })
  await expect(body).toHaveText(fieldDraft)
  for (const name of ['Save', 'Check configuration', 'JSON', 'Visual stages']) {
    await expect(page.getByRole('button', { name, exact: true })).toBeDisabled()
  }
  await expect(page.getByRole('button', { name: 'Export JSON', exact: true })).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Import JSON', exact: true })).toHaveCount(0)
  for (const name of [/^Identity/, /^Pagination/, /^Source fields/, /^Imports/]) {
    await expect(page.getByRole('tab', { name })).toBeDisabled()
  }
  const connection = page.getByRole('tab', { name: /^Connection/ })
  await connection.press('ArrowRight')
  await expect(connection).toHaveAttribute('aria-selected', 'true')
  await expect(body).toHaveText(fieldDraft)
  expect((await readSource(page, id)).json).toBe(original.json)

  await page.getByRole('button', { name: 'Discard field draft', exact: true }).click()
  expect(await exportSource(page)).toBe(original.json)
  await expect(page.getByRole('tab', { name: /^Source fields/ })).toBeEnabled()

  // Repairing, as well as explicitly discarding, must release the navigation/save
  // guard and preserve the newly entered exact number through a stage unmount.
  await pasteJSON(page, 'Request body · JSON', fieldDraft)
  const repairedBody = `{"new_precision": ${hugeInteger}}`
  await pasteJSON(page, 'Request body · JSON', repairedBody)
  await page.getByRole('tab', { name: /^Source fields/ }).click()
  await page.getByRole('tab', { name: /^Connection/ }).click()
  await expect(body).toHaveText(repairedBody)
  const repaired = await exportSource(page)
  await saveSource(page, id)
  expect((await readSource(page, id)).json).toBe(repaired)
  expect(repaired).toContain(hugeInteger)
})

test('blank numeric rows stay editable without deleting or shifting sibling values', async ({
  page,
  server,
}) => {
  const id = 'blank-rows-source'
  const initial = sourceJSON(id, server.sourceURL).replace(
    '"enabled": false,',
    '"enabled": false,\n  "search": {"categories": [2000, 5000]},',
  )
  await importSource(page, initial)
  await saveSource(page, id)
  await page.getByRole('tab', { name: /^Connection/ }).click()
  await openDisclosure(page, 'Headers & search')
  await page.getByLabel('Category 1', { exact: true }).fill('')
  await expect(page.getByLabel('Category 1', { exact: true })).toHaveValue('')
  await expect(page.getByLabel('Category 2', { exact: true })).toHaveValue('5000')
  await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()
  await page.getByLabel('Category 1', { exact: true }).fill('3000')
  await page.getByLabel('JSON value for huge', { exact: true }).fill('')
  await expect(page.getByLabel('JSON value for huge', { exact: true })).toHaveValue('')
  await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()
  await page.getByLabel('JSON value for huge', { exact: true }).fill(hugeInteger)
  const saved = await saveSource(page, id)
  expect(JSON.parse(saved!.json).search.categories).toEqual([3000, 5000])
  const node = findNodeAtLocation(parseTree(saved!.json)!, ['http', 'query', 'huge'])!
  expect(saved!.json.slice(node.offset, node.offset + node.length)).toBe(hugeInteger)
})

test('creating an existing ID cannot adopt its revision and overwrite the existing source', async ({
  page,
  server,
}) => {
  const id = 'duplicate-create-source'
  const initial = sourceJSON(id, server.sourceURL)
  await importSource(page, initial)
  await saveSource(page, id)
  const original = await readSource(page, id)
  await importSource(page, initial)
  await page.getByLabel('Display name', { exact: true }).fill('A separate source')
  await saveSource(page, id, 409)
  await expect(
    page.getByRole('button', { name: 'Compare server version', exact: true }),
  ).toHaveCount(0)
  await expect(
    page.getByRole('button', { name: 'Keep my edits on this revision', exact: true }),
  ).toHaveCount(0)
  expect(await readSource(page, id)).toEqual(original)
  const newID = 'duplicate-create-repaired'
  await page.getByLabel('Source identifier', { exact: true }).fill(newID)
  await saveSource(page, newID)
  expect(JSON.parse((await readSource(page, newID)).json).name).toBe('A separate source')
  expect(await readSource(page, id)).toEqual(original)
})

test('a refused or abandoned import leaves no trace and the source type cannot be emptied', async ({
  page,
  server,
}) => {
  await importSource(page, sourceJSON('import-example', server.sourceURL))
  await saveSource(page, 'import-example')
  const type = page.getByLabel('Source type', { exact: true })
  await expect(type).toHaveValue('http_json')
  await expect(type.locator('option')).toHaveText(['Torznab', 'HTML website', 'JSON'])
  await expect(
    page.getByRole('button', { name: 'Run manual import', exact: true }).first(),
  ).toBeDisabled()
  await page.getByRole('button', { name: 'About Run manual import', exact: true }).click()
  await expect(page.getByText('Enable this source first.', { exact: true })).toBeVisible()
  await page.keyboard.press('Escape')

  await page.getByLabel('Display name', { exact: true }).fill('Changed example name')
  await page.getByRole('button', { name: 'JSON', exact: true }).click()
  const file = (json: string) => ({
    name: 'synthetic-source.json',
    mimeType: 'application/json',
    buffer: Buffer.from(json),
  })
  const input = page.getByLabel('Import a source JSON definition', { exact: true })
  await input.setInputFiles(file('\ufeff' + sourceJSON('import-example', server.sourceURL)))
  await expect(page.getByRole('heading', { name: 'Import synthetic-source.json?' })).toBeVisible()
  await input.setInputFiles(file('{"name": Example}'))
  const refused = page.getByText('Import rejected. Unexpected text at line 1, column 10.')
  await expect(refused).toBeVisible()
  // Discarding an unfinished field from the settings search also forgets the import.
  await page.getByRole('button', { name: 'Visual stages', exact: true }).click()
  await page.getByRole('tab', { name: 'Schedules', exact: true }).click()
  await openDisclosure(page, 'Collection policy')
  await page.getByLabel('Page budget per tick', { exact: true }).fill('broken')
  await page.keyboard.press('Control+k')
  await page.getByRole('combobox', { name: 'Find a setting' }).fill('source request timeout')
  await page.getByRole('option').first().click()
  await page
    .getByRole('dialog', { name: 'Choose source', exact: true })
    .getByRole('option', { name: /Synthetic editor source/ })
    .click()
  await page.getByRole('button', { name: 'Discard changes', exact: true }).click()
  await expect(page.getByLabel('Request timeout', { exact: true })).toBeVisible()
  await expect(refused).toHaveCount(0)
  await expect(page.getByRole('heading', { name: 'Import synthetic-source.json?' })).toHaveCount(0)
})

test('adaptive authentication, pagination and adapter controls retain hidden values and exact JSON', async ({
  page,
  server,
}) => {
  const originalJSON = await createSource(
    page,
    server.sourceURL,
    'adaptive-source',
    {
      schedule: { enabled: false, every: '1h30m', timezone: 'Europe/Paris', max_pages: 7 },
      auth: {
        type: 'basic',
        username_ref: 'user_ref',
        password_ref: 'password_ref',
        secret_ref: 'token_ref',
        in: 'header',
        name: 'X-Key',
      },
      http: { method: 'POST', body: { untouched: 'body' }, query: { untouched: 'query' } },
      pagination: {
        type: 'page',
        page_param: 'p',
        offset_param: 'offset',
        cursor_param: 'cursor',
        size_param: 'size',
      },
    },
    false,
  )
  const original = { json: originalJSON }
  await page.getByRole('tab', { name: /^Connection/ }).click()
  await expect(page.getByLabel('Username reference', { exact: true })).toBeVisible()
  await expect(page.getByLabel('Secret reference', { exact: true })).toBeHidden()
  await page.getByLabel('Authentication type', { exact: true }).selectOption('api_key')
  await expect(page.getByLabel('Secret reference', { exact: true })).toHaveValue('token_ref')
  await expect(page.getByLabel('Credential parameter name', { exact: true })).toHaveValue('X-Key')
  await expect(page.getByLabel('Password reference', { exact: true })).toBeHidden()
  await page.getByRole('tab', { name: /^Pagination/ }).click()
  await expect(page.getByLabel('Page parameter', { exact: true })).toBeVisible()
  await expect(page.getByLabel('Cursor parameter', { exact: true })).toBeHidden()
  await page.getByLabel('Pagination type', { exact: true }).selectOption('cursor')
  await expect(page.getByLabel('Cursor parameter', { exact: true })).toHaveValue('cursor')
  await page.getByRole('tab', { name: /^Identity/ }).click()
  await page.getByLabel('Source type', { exact: true }).selectOption('torznab')
  await page.getByRole('tab', { name: /^Source fields/ }).click()
  await page.getByRole('button', { name: 'About Native identity', exact: true }).click()
  await expect(
    page.getByRole('dialog', { name: 'About Native identity', exact: true }),
  ).toContainText('Torznab reads torrent fields')
  await page.keyboard.press('Escape')
  await page.getByRole('tab', { name: /^Identity/ }).click()
  await page.getByLabel('Source type', { exact: true }).selectOption('json')
  await page.getByRole('tab', { name: /^Connection/ }).click()
  await page.getByLabel('Authentication type', { exact: true }).selectOption('basic')
  await page.getByRole('tab', { name: /^Pagination/ }).click()
  await page.getByLabel('Pagination type', { exact: true }).selectOption('page')
  await page.getByRole('button', { name: 'JSON', exact: true }).click()
  const download = page.waitForEvent('download')
  await page.getByRole('button', { name: 'Export JSON', exact: true }).click()
  const exported = await download
  const stream = await exported.createReadStream()
  expect(stream).not.toBeNull()
  const chunks = []
  for await (const chunk of stream!) chunks.push(Buffer.from(chunk))
  await exported.delete()
  expect(Buffer.concat(chunks).toString('utf8')).toBe(
    original.json.replace(/("adapter"\s*:\s*)"http_json"/, '$1"json"'),
  )
  await page.getByRole('button', { name: 'Visual stages', exact: true }).click()
  await page.getByRole('tab', { name: /^Imports/ }).click()
  for (const label of ['Timing', 'Daily time', 'Schedule enabled', 'Scheduled collection mode']) {
    await expect(page.getByLabel(label, { exact: true })).toHaveCount(0)
  }
  await page.getByLabel('Request interval', { exact: true }).selectOption('2s')
  await page.getByRole('button', { name: 'JSON', exact: true }).click()
  const settingsDownload = page.waitForEvent('download')
  await page.getByRole('button', { name: 'Export JSON', exact: true }).click()
  const settings = await settingsDownload
  const settingsStream = await settings.createReadStream()
  const settingsChunks = []
  for await (const chunk of settingsStream!) settingsChunks.push(Buffer.from(chunk))
  await settings.delete()
  const edited = JSON.parse(Buffer.concat(settingsChunks).toString('utf8'))
  expect(edited.schedule).toEqual(JSON.parse(original.json).schedule)
  expect(edited.request_interval).toBe('2s')
  expect(edited.http).toEqual(JSON.parse(original.json).http)
})

test('source setup keeps essentials visible and advanced configuration lossless', async ({
  page,
  server,
}) => {
  await page.goto('/providers/new')
  const source = {
    version: 1,
    id: 'example-options',
    name: 'Example options',
    adapter: 'torznab',
    enabled: false,
    url: server.sourceURL,
    page_size: 100,
    auth: { type: 'none' },
    options: {
      search_mode: 'tvsearch',
      category_scope: 'each',
      id_source: 'link',
      id_pattern: '/items/([0-9]+)',
    },
    search: { categories: [5000] },
    output: { fields: ['title', 'info_hash'] },
  }
  await page.getByRole('button', { name: 'Use JSON', exact: true }).click()
  await page.getByLabel('Import a source JSON definition', { exact: true }).setInputFiles({
    name: 'example-source.json',
    mimeType: 'application/json',
    buffer: Buffer.from(JSON.stringify(source)),
  })
  await page.getByRole('button', { name: 'Replace editor content', exact: true }).click()
  await page.getByRole('button', { name: 'Visual stages', exact: true }).click()
  await page.getByRole('tab', { name: /^Connection/ }).click()
  await expect(page.getByLabel('Search mode', { exact: true })).toHaveValue('tvsearch')
  await expect(page.getByLabel('Category requests', { exact: true })).toHaveValue('each')
  await expect(page.getByLabel('Normalized catalog', { exact: true })).toBeHidden()
  await page.getByRole('tab', { name: /^Pagination/ }).click()
  await expect(page.getByLabel('Page size', { exact: true })).toHaveValue('100')
  await page.getByRole('tab', { name: /^Source fields/ }).click()
  await expect(page.getByLabel('Native ID pattern', { exact: true })).toBeHidden()
  await openDisclosure(page, 'Native identity')
  await expect(page.getByLabel('Native ID pattern', { exact: true })).toHaveValue('/items/([0-9]+)')
  await page.getByLabel('Native ID pattern', { exact: true }).fill('/entries/([0-9]+)')
  await page.getByRole('button', { name: 'JSON', exact: true }).click()
  const downloading = page.waitForEvent('download')
  await page.getByRole('button', { name: 'Export JSON', exact: true }).click()
  const download = await downloading
  try {
    const stream = await download.createReadStream()
    const chunks: Buffer[] = []
    for await (const chunk of stream!) chunks.push(Buffer.from(chunk))
    const exported = JSON.parse(Buffer.concat(chunks).toString())
    expect(exported.options.id_pattern).toBe('/entries/([0-9]+)')
    expect(exported.options.search_mode).toBe('tvsearch')
    expect(exported.output).toEqual(source.output)
  } finally {
    await download.delete()
  }
  expect(server.sourceRequests()).toBe(0)
})
