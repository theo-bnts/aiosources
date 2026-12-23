import { test, expect, saveAntivirus, saveSettings } from './fixtures'
import { openDisclosure, openPublicAccessEditor } from './disclosures'

test('antivirus limits keep what is typed and refuse an empty field', async ({ page }) => {
  await page.goto('/administration/security/antivirus/settings')
  for (const [section, label, typed, invalid] of [
    ['Scan limits', 'Maximum file size (MB)', '200', '1200'],
    ['Request limits', 'Requests per minute', '3', '0'],
    ['Request limits', 'Daily request limit (UTC)', '300', ''],
  ]) {
    await openDisclosure(page, section)
    const form = page.getByRole('form', { name: section, exact: true })
    const field = form.getByLabel(label, { exact: true })
    const save = form.getByRole('button', { name: 'Save', exact: true })
    await field.fill('')
    await expect(field).toHaveValue('')
    await expect(save).toBeDisabled()
    await field.pressSequentially(typed)
    await expect(field).toHaveValue(typed)
    await saveSettings(form, '/api/settings/security/virustotal', 200)
    await field.fill(invalid)
    await expect(form.getByRole('alert')).toContainText('Enter a whole number between')
    await expect(save).toBeDisabled()
    await field.fill(typed)
    await expect(form.getByRole('alert')).toHaveCount(0)
  }
  const { settings } = await (await page.request.get('/api/settings/security/virustotal')).json()
  expect(settings).toMatchObject({ max_file_mib: 200, requests_per_minute: 3, daily_limit: 300 })
})

test('access cards and forms follow the antivirus switch', async ({ page }) => {
  await saveAntivirus(page, { enabled: false, allow_public: true })
  await page.goto('/administration/users')
  const card = page.getByRole('region', { name: 'Public access', exact: true })
  await expect(card).toContainText('Trending')
  await expect(card).not.toContainText('Antivirus')
  const editor = await openPublicAccessEditor(page)
  await openDisclosure(editor, 'Permissions')
  await expect(
    editor.getByRole('switch', { name: 'Allow antivirus scanning', exact: true }),
  ).toBeDisabled()
  await saveAntivirus(page, { enabled: true })
  await page.reload()
  await expect(card).toContainText('Antivirus')
})
