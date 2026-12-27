import type { Locator } from '@playwright/test'
import { test, expect } from './fixtures'

// Every frame of a tab bar, as seen on screen, until it stays still after a change.
function recordTabBar(bar: Locator) {
  return bar.evaluate(async (list) => {
    const view = list.parentElement!
    const box = (element: Element) => {
      const { left, width } = element.getBoundingClientRect()
      return { left: left - view.getBoundingClientRect().left, width }
    }
    const read = () => ({
      bar: box(view).width,
      highlight: box(list.querySelector('[data-slot="active-indicator"]')!),
      active: box(list.querySelector('[data-slot="tabs-trigger"][data-state="active"]')!),
      selected: list.querySelector('[data-state="active"]')!.textContent,
    })
    const frames = [read()]
    let still = 0
    while (still < 20) {
      await new Promise(requestAnimationFrame)
      const frame = read()
      const same = JSON.stringify(frame) === JSON.stringify(frames.at(-1))
      still = same && frame.selected !== frames[0].selected ? still + 1 : 0
      if (!same) frames.push(frame)
    }
    return frames
  })
}

for (const width of [1440, 320]) {
  test(`the highlight and the room for buttons change gradually at ${width}px`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 900 })
    await page.goto('/sources/remote-catalogs/statistics')
    const bar = page.getByRole('tablist', { name: 'Remote catalogs views', exact: true })
    const tab = (name: string) => bar.getByRole('tab', { name, exact: true })
    await expect(tab('Statistics')).toHaveAttribute('aria-selected', 'true')
    await page.evaluate(() => document.fonts.ready)

    for (const name of ['Settings', 'Statistics']) {
      const recording = recordTabBar(bar)
      await tab(name).click()
      const frames = await recording
      const first = frames[0]
      const last = frames.at(-1)!
      expect(last.selected).toBe(name)
      expect(Math.abs(last.highlight.left - last.active.left)).toBeLessThan(1)
      expect(Math.abs(last.highlight.width - last.active.width)).toBeLessThan(1)
      // The start of the active tab is visible, even when the bar is narrower than the tab.
      expect(last.active.left).toBeGreaterThan(-1)
      // The bar only shrinks for the button, or only grows without it, through several widths.
      const grows = name === 'Statistics' ? 1 : -1
      const steps = frames.slice(1).map((frame, index) => (frame.bar - frames[index].bar) * grows)
      expect((last.bar - first.bar) * grows).toBeGreaterThan(50)
      expect(Math.min(...steps)).toBeGreaterThan(-1)
      expect(steps.filter((step) => step > 1).length).toBeGreaterThan(3)
    }

    await page.emulateMedia({ reducedMotion: 'reduce' })
    const recording = recordTabBar(bar)
    await tab('History').click()
    expect((await recording).length).toBeLessThan(6)
  })
}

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
    const frame = () => new Promise<number>(requestAnimationFrame)
    // Only in History: the page before may still show a placeholder of its own.
    const placeholder = () =>
      document.querySelector('[role="tabpanel"][id$="/history"] [data-slot="skeleton"]')
    let start = await frame()
    while (!placeholder()) start = await frame()
    let shown = start
    while (Number(getComputedStyle(placeholder()!).opacity) === 0) shown = await frame()
    return shown - start
  })
  await page.getByRole('tab', { name: 'History', exact: true }).click()
  expect(await recording).toBeGreaterThan(280)
  const placeholder = page.locator('main [data-slot="skeleton"]')
  await expect(placeholder).not.toHaveCount(0)
  release()
  await expect(placeholder).toHaveCount(0)
  await expect(page.locator('main').getByText('No runs', { exact: false }).first()).toBeVisible()
})
