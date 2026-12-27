import { test, expect } from './fixtures'

test('the menu highlight glides to the page that opens', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.goto('/sources/indexers/torrents/statistics')
  const menu = page.getByRole('navigation', { name: 'Main navigation', exact: true })
  const highlight = menu.locator('[data-slot="active-indicator"]')
  const current = menu.locator('[aria-current="page"]')
  const offset = async () => {
    const [from, to] = [(await highlight.boundingBox())!, (await current.boundingBox())!]
    return Math.max(
      ...(['x', 'y', 'width', 'height'] as const).map((side) => Math.abs(from[side] - to[side])),
    )
  }
  await expect.poll(offset).toBeLessThan(1)

  const recording = highlight.evaluate(async (element) => {
    const tops = [element.getBoundingClientRect().top]
    let still = 0
    while (still < 20) {
      await new Promise(requestAnimationFrame)
      const { top } = element.getBoundingClientRect()
      still = top === tops.at(-1) && tops.length > 1 ? still + 1 : 0
      if (top !== tops.at(-1)) tops.push(top)
    }
    return tops
  })
  await menu.getByRole('link', { name: 'Trending', exact: true }).click()
  await expect(current).toHaveText('Trending')
  const tops = await recording
  expect(tops.length).toBeGreaterThan(4)
  expect(tops).toEqual([...tops].sort((a, b) => a - b))
  await expect.poll(offset).toBeLessThan(1)

  // Opening a section above moves the highlight along with its page.
  await menu.getByRole('button', { name: 'Catalogs', exact: true }).click()
  await expect(menu.getByRole('link', { name: 'Videos', exact: true })).toBeVisible()
  await expect.poll(offset).toBeLessThan(1)
})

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
