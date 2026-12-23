import { saveSource, readSource, createSource } from './source-fixture'
import { test, expect } from './fixtures'

test('source schedules preserve daily times, exact custom expressions and bounded imports', async ({
  page,
  server,
}) => {
  await createSource(page, server.sourceURL, 'simple-schedule', {
    schedule: {
      enabled: false,
      every: '1h30m',
      full_every: '336h',
      timezone: 'Europe/Paris',
      mode: 'incremental',
      max_pages: 7,
      known_pages: 3,
    },
  })
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/providers/simple-schedule#schedules')
  await expect(page.getByRole('tab', { name: 'Schedules', exact: true })).toHaveAttribute(
    'aria-selected',
    'true',
  )
  await expect(page.getByLabel('Interval custom duration', { exact: true })).toHaveValue('1h30m')
  await page.getByLabel('Timing', { exact: true }).selectOption('daily')
  await page.getByLabel('Daily time', { exact: true }).fill('')
  const save = page.getByRole('button', { name: 'Save', exact: true })
  await expect(save).toBeDisabled()
  await page.getByLabel('Daily time', { exact: true }).fill('02:30')
  await expect(page.getByLabel('Timezone', { exact: true })).toHaveValue('Europe/Paris')
  await page.getByText('Collection policy', { exact: true }).click()
  await page.getByLabel('Page budget per tick', { exact: true }).fill('12')
  await saveSource(page, 'simple-schedule')
  let saved = (await readSource(page, 'simple-schedule')).provider.schedule
  expect(saved).toMatchObject({
    cron: '30 2 * * *',
    timezone: 'Europe/Paris',
    full_every: '336h',
    known_pages: 3,
    max_pages: 12,
    enabled: false,
  })
  expect(saved.every).toBeFalsy()
  await page.reload()
  await expect(page.getByLabel('Daily time', { exact: true })).toHaveValue('02:30')
  await page.getByLabel('Timing', { exact: true }).selectOption('cron')
  const custom = '  15  5 * * 1-5  '
  await page.getByLabel('Cron expression', { exact: true }).fill(custom)
  await saveSource(page, 'simple-schedule')
  await page.reload()
  await expect(page.getByLabel('Cron expression', { exact: true })).toHaveValue(custom)
  await page.getByText('Collection policy', { exact: true }).click()
  await page.getByLabel('Page budget per tick', { exact: true }).fill('13')
  await saveSource(page, 'simple-schedule')
  saved = (await readSource(page, 'simple-schedule')).provider.schedule
  expect(saved.cron).toBe(custom)
  expect(saved.max_pages).toBe(13)
  expect(saved.full_every).toBe('336h')
  await page.getByLabel('Timing', { exact: true }).selectOption('manual')
  await expect(page.getByRole('alert')).toContainText(
    'A periodic rebuild requires an automatic Update schedule',
  )
  await expect(save).toBeDisabled()
  page.once('dialog', (dialog) => void dialog.accept())
  await page.reload()
  expect((await readSource(page, 'simple-schedule')).provider.schedule).toEqual(saved)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
})

test('source schedule conflicts merge untouched controls while preserving local budget edits', async ({
  page,
  server,
}) => {
  await createSource(page, server.sourceURL, 'schedule-conflict', {
    schedule: {
      enabled: false,
      every: '1h30m',
      timezone: 'Europe/Paris',
      mode: 'incremental',
      max_pages: 7,
      known_pages: 3,
    },
  })
  const original = await readSource(page, 'schedule-conflict')
  await page.goto('/providers/schedule-conflict#schedules')
  await page.getByText('Collection policy', { exact: true }).click()
  await page.getByLabel('Page budget per tick', { exact: true }).fill('12')
  const session = await (await page.request.get('/api/session')).json()
  expect(
    (
      await page.request.put('/api/providers/schedule-conflict', {
        headers: { 'X-CSRF-Token': session.csrf_token, Origin: server.origin },
        data: {
          revision: original.revision,
          json: original.json
            .replace('Europe/Paris', 'America/New_York')
            .replace('"known_pages":3', '"known_pages":9'),
        },
      })
    ).status(),
  ).toBe(200)
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(page.getByText('Revision conflict', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: 'Compare server version', exact: true }).click()
  await page.getByRole('button', { name: 'Merge my field edits', exact: true }).click()
  await expect(page.getByLabel('Timezone', { exact: true })).toHaveValue('America/New_York')
  await expect(page.getByLabel('Known-page boundary', { exact: true })).toHaveValue('9')
  await expect(page.getByLabel('Page budget per tick', { exact: true })).toHaveValue('12')
  await saveSource(page, 'schedule-conflict')
  expect((await readSource(page, 'schedule-conflict')).provider.schedule).toMatchObject({
    timezone: 'America/New_York',
    known_pages: 9,
    max_pages: 12,
    every: '1h30m',
  })

  // An emptied timezone stays empty while another one is typed.
  const timezone = page.getByLabel('Timezone', { exact: true })
  await timezone.press('ControlOrMeta+a')
  await timezone.press('Backspace')
  await expect(timezone).toHaveValue('')
  await timezone.pressSequentially('Europe/Paris')
  await saveSource(page, 'schedule-conflict')
  const saved = await readSource(page, 'schedule-conflict')
  expect(saved.provider.schedule).toMatchObject({ timezone: 'Europe/Paris' })

  // Another saved definition replaces the timing chosen here.
  const definition = JSON.parse(saved.json)
  delete definition.schedule.every
  definition.schedule.cron = '15 */6 * * *'
  expect(
    (
      await page.request.put('/api/providers/schedule-conflict', {
        headers: { 'X-CSRF-Token': session.csrf_token, Origin: server.origin },
        data: { revision: saved.revision, json: JSON.stringify(definition) },
      })
    ).status(),
  ).toBe(200)
  await expect(page.getByLabel('Cron expression', { exact: true })).toHaveValue('15 */6 * * *')
  await expect(page.getByLabel('Timing', { exact: true })).toHaveValue('cron')

  // A key typed but not added blocks saving until it is added or cleared.
  await page.getByRole('tab', { name: 'Connection', exact: true }).click()
  await page.getByLabel('New key', { exact: true }).first().fill('category')
  await expect(page.getByText('Add this entry or clear the field before saving.')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Save', exact: true })).toBeDisabled()
  await page.getByRole('button', { name: 'Add entry', exact: true }).first().click()
  await expect(page.getByText('Add this entry or clear the field before saving.')).toHaveCount(0)
})
