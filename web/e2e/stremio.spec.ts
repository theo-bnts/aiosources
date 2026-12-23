import pg from 'pg'
import { test, expect, createStremioAccess } from './fixtures'

test('Stremio statistics and request details show actual results and preserve filtered history', async ({
  page,
  server,
}) => {
  const db = new pg.Client({ connectionString: server.databaseURL })
  await db.connect()
  try {
    await db.query(`INSERT INTO aiosources.stremio_requests(created_at,media_type,resource,duration_ms,outcome,matched,eligible,invalid_hash,wrong_episode,private_unavailable,file_unavailable,returned,truncated,results)
  VALUES(now(),'movie','imdb:tt1234567',21,'results',3,2,1,0,1,0,1,false,'[{"name":"Example result","provider":"example","source_id":"item","title":"Example Film","service":"alldebrid","cache":"cached","filename":"example.mp4","size":1024}]'),
  (now(),'series','imdb:tt2345678:1:4',18,'empty',0,0,0,0,0,0,0,false,'[]')`)
  } finally {
    await db.end()
  }
  await page.goto('/addon')
  await expect(
    page.getByRole('tablist', { name: 'Stremio views', exact: true }).getByRole('tab'),
  ).toHaveText(['Statistics', 'Settings', 'History'])
  await page.getByRole('link', { name: 'View requests without results', exact: true }).click()
  await expect(page).toHaveURL(/\/connections\/stremio\/history\?status=empty$/)
  await expect(page.getByRole('link', { name: 'imdb:tt2345678:1:4', exact: true })).toBeVisible()
  await page.goto('/connections/stremio/history?status=results&q=1234567')
  const history = page.url()
  await page.getByRole('link', { name: 'imdb:tt1234567', exact: true }).click()
  await expect(page.getByText('Example result', { exact: true })).toBeVisible()
  await expect(page.locator('main')).toContainText('Invalid or missing info hash')
  await expect(page.locator('[data-slot="badge"]', { hasText: /^Cached$/ })).toHaveAttribute(
    'data-variant',
    'success',
  )
  await page.reload()
  await page.getByRole('link', { name: 'Stremio history', exact: true }).click()
  await expect(page).toHaveURL(history)
  await page.setViewportSize({ width: 390, height: 844 })
  await page.getByRole('link', { name: 'imdb:tt1234567', exact: true }).click()
  await expect(page.getByText('Example result', { exact: true })).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
})

test('clipboard failure is recoverable and replacing the manifest clears old copy confirmation', async ({
  page,
}) => {
  const errors: Error[] = []
  page.on('pageerror', (error) => errors.push(error))
  await page.addInitScript(() => {
    const state = { fail: true, value: '' }
    Object.defineProperty(window, '__clipboardTest', { value: state })
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: {
        writeText: async (value: string) => {
          if (state.fail) throw new Error('Synthetic clipboard refusal')
          state.value = value
        },
      },
    })
  })
  await createStremioAccess(page)
  await page.goto('/addon/settings')
  const rotate = async () => {
    await page
      .getByRole('region', { name: 'Access Test installation', exact: true })
      .getByRole('button', { name: 'Replace installation key', exact: true })
      .click()
    await page
      .getByRole('alertdialog')
      .getByRole('button', { name: 'Replace installation key', exact: true })
      .click()
    await expect(page.getByLabel('Manifest URL', { exact: true })).toBeVisible()
  }
  await rotate()
  const copy = page.getByRole('button', { name: 'Copy manifest URL', exact: true })
  const manifestField = page.getByLabel('Manifest URL', { exact: true })
  await copy.click()
  await expect(page.getByRole('alert')).toHaveText(
    'Clipboard access is unavailable. Reveal the manifest URL and copy it manually.',
  )
  await expect(manifestField).toHaveAttribute('readonly', '')
  await page.evaluate(() => {
    ;(window as unknown as { __clipboardTest: { fail: boolean } }).__clipboardTest.fail = false
  })
  await copy.click()
  await expect(
    page.getByText('Copied to your clipboard. Keep it private.', { exact: true }),
  ).toBeVisible()
  expect(
    await page.evaluate(
      () => (window as unknown as { __clipboardTest: { value: string } }).__clipboardTest.value,
    ),
  ).toBe(await manifestField.inputValue())
  await page.getByRole('button', { name: 'I have saved the manifest URL', exact: true }).click()
  await rotate()
  await expect(
    page.getByText('Copied to your clipboard. Keep it private.', { exact: true }),
  ).toHaveCount(0)
  await expect(copy).toHaveText('Copy manifest URL')
  await copy.click()
  expect(
    await page.evaluate(
      () => (window as unknown as { __clipboardTest: { value: string } }).__clipboardTest.value,
    ),
  ).toBe(await manifestField.inputValue())
  expect(errors).toEqual([])
  await page.setViewportSize({ width: 390, height: 844 })
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
})
