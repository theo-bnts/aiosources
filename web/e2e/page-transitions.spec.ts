import { test, expect } from './fixtures'

test('a placeholder waits before it shows and leaves with the answer', async ({ page }) => {
  await page.goto('/sources/remote-catalogs/statistics')
  let release = () => {}
  const held = new Promise<void>((resolve) => (release = resolve))
  await page.route('**/api/runs?*', async (route) => {
    await held
    await route.continue()
  })
  const recording = page.evaluate(async () => {
    const placeholder = () => document.querySelector('main [data-slot="skeleton"]')
    while (!placeholder()) await new Promise(requestAnimationFrame)
    const start = performance.now()
    while (Number(getComputedStyle(placeholder()!).opacity) === 0)
      await new Promise(requestAnimationFrame)
    return performance.now() - start
  })
  await page.getByRole('tab', { name: 'History', exact: true }).click()
  expect(await recording).toBeGreaterThan(280)
  const placeholder = page.locator('main [data-slot="skeleton"]')
  await expect(placeholder).not.toHaveCount(0)
  release()
  await expect(placeholder).toHaveCount(0)
  await expect(page.locator('main').getByText('No runs', { exact: false }).first()).toBeVisible()
})
