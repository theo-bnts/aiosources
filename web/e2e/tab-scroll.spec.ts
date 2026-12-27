import type { Page } from '@playwright/test'
import { test, expect } from './fixtures'

// Below the page margin: focusing a tab that the top edge cuts would scroll it back into view.
const scrollOffset = 15

async function settleNavigation(page: Page) {
  await page.evaluate(
    () =>
      new Promise<void>((resolve) =>
        requestAnimationFrame(() => requestAnimationFrame(() => resolve())),
      ),
  )
}

async function retainDocumentHeight(page: Page) {
  // Isolate explicit navigation jumps from natural clamping on shorter panels.
  await page.locator('#main-content').evaluate((main) => {
    main.style.minHeight = '2200px'
  })
  await page.evaluate((y) => window.scrollTo(0, y), scrollOffset)
  await expect.poll(() => page.evaluate(() => window.scrollY)).toBe(scrollOffset)
}

test('horizontal tab bars have no vertical scroll range on desktop or mobile', async ({ page }) => {
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: 1100 })
    for (const path of [
      '/providers',
      '/metadata',
      '/debrid',
      '/addon',
      '/health',
      '/remotes',
      '/sharing',
    ]) {
      await page.goto(path)
      const tabs = page.getByRole('tablist').first()
      await expect(tabs).toBeVisible()
      const viewport = tabs.locator('..')
      const dimensions = await viewport.evaluate((element) => ({
        height: element.clientHeight,
        contentHeight: element.scrollHeight,
      }))
      expect(dimensions.contentHeight, `${path} at ${width}px`).toBe(dimensions.height)
      await viewport.evaluate((element) => {
        element.scrollTop = 10
      })
      expect(await viewport.evaluate((element) => element.scrollTop)).toBe(0)
      const last = tabs.getByRole('tab').last()
      await last.focus()
      await expect(last).toBeFocused()
      expect(await viewport.evaluate((element) => element.scrollTop)).toBe(0)
      await page.evaluate(() => document.fonts.ready)
      await expect
        .poll(() =>
          tabs.evaluate((element) => {
            const active = element.querySelector('[role="tab"][data-state="active"]')!
            const bar = element.closest('[data-slot="tabs-scroll"]')!.getBoundingClientRect()
            const tab = active.getBoundingClientRect()
            return tab.left >= bar.left - 1 && tab.right <= bar.right + 1
          }),
        )
        .toBe(true)
    }
  }
})

test('opening a secondary view directly reveals its active tab without scrolling the page', async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 844 })
  for (const path of [
    '/metadata/history',
    '/health/settings',
    '/remotes/settings',
    '/sharing/settings',
    '/runs/missing',
  ]) {
    await page.goto(path)
    const tabs = page.getByRole('tablist').first()
    await expect(tabs).toBeVisible()
    await page.evaluate(() => document.fonts.ready)
    await expect
      .poll(() =>
        tabs.evaluate((element) => {
          const active = element.querySelector('[role="tab"][data-state="active"]')!
          const bar = element.closest('[data-slot="tabs-scroll"]')!.getBoundingClientRect()
          const tab = active.getBoundingClientRect()
          return tab.left >= bar.left - 1 && tab.right <= bar.right + 1
        }),
      )
      .toBe(true)
    expect(await page.evaluate(() => window.scrollY)).toBe(0)
  }
})

test('a tab bar fades the side where more tabs can be reached', async ({ page }) => {
  await page.goto('/remotes/settings')
  const bar = page.locator('[data-slot="tabs-scroll"]').first()
  await expect(bar.getByRole('tab').first()).toBeVisible()
  await expect(bar).not.toHaveAttribute('data-more-right')
  await expect(bar).toHaveCSS('mask-image', 'none')
  await page.setViewportSize({ width: 320, height: 844 })
  await expect(bar).toHaveCSS('mask-image', /linear-gradient/)
  await bar.evaluate((element) => element.scrollTo({ left: 0, behavior: 'instant' }))
  await expect(bar).toHaveAttribute('data-more-right')
  await expect(bar).not.toHaveAttribute('data-more-left')
  await expect(bar).toHaveCSS('mask-image', /linear-gradient/)
  await bar.evaluate((element) => element.scrollTo({ left: 1000, behavior: 'instant' }))
  await expect(bar).toHaveAttribute('data-more-left')
  await expect(bar).not.toHaveAttribute('data-more-right')
})

test('switching page tabs keeps scroll position and keyboard focus while menu navigation resets', async ({
  page,
}) => {
  await page.goto('/administration/storage/settings')
  await retainDocumentHeight(page)
  const statistics = page.getByRole('tab', { name: 'Statistics', exact: true })
  await statistics.click()
  await expect(page).toHaveURL(/\/administration\/storage\/statistics$/)
  await settleNavigation(page)
  await expect.poll(() => page.evaluate(() => window.scrollY)).toBe(scrollOffset)
  await expect(statistics).toBeFocused()
  await page.keyboard.press('ArrowRight')
  await expect(page).toHaveURL(/\/administration\/storage\/settings$/)
  await settleNavigation(page)
  await expect.poll(() => page.evaluate(() => window.scrollY)).toBe(scrollOffset)
  await expect(page.getByRole('tab', { name: 'Settings', exact: true })).toBeFocused()
  const catalogMenu = page
    .getByRole('navigation', { name: 'Main navigation', exact: true })
    .getByRole('button', { name: 'Catalogs', exact: true })
  if ((await catalogMenu.getAttribute('aria-expanded')) !== 'true') await catalogMenu.click()
  await page
    .getByRole('navigation', { name: 'Main navigation', exact: true })
    .getByRole('link', { name: 'Videos', exact: true })
    .click()
  await expect(page).toHaveURL(/\/metadata\/catalogs\/videos\/statistics$/)
  await settleNavigation(page)
  await expect.poll(() => page.evaluate(() => window.scrollY)).toBe(0)
  await expect(page.locator('#main-content')).toBeFocused()
})

test('history tabs keep scroll and their selected view', async ({ page }) => {
  for (const [url, tab, target] of [
    ['/metadata/catalogs/videos/statistics', 'History', /\/metadata\/catalogs\/videos\/history$/],
    ['/connections/stremio/statistics', 'History', /\/connections\/stremio\/history$/],
    ['/debrid/statistics', 'History', /\/debrid\/history$/],
    ['/sources/indexers/torrents/statistics', 'History', /\/sources\/indexers\/torrents\/history$/],
  ] as const) {
    await page.goto(url)
    await retainDocumentHeight(page)
    const trigger = page.getByRole('tab', { name: tab, exact: true })
    await trigger.click()
    await expect(page).toHaveURL(target)
    await settleNavigation(page)
    await expect.poll(() => page.evaluate(() => window.scrollY)).toBe(scrollOffset)
    await expect(trigger).toBeFocused()
    await expect(trigger).toHaveAttribute('aria-selected', 'true')
  }
})

test('source stage keyboard navigation keeps position and page tabs protect unsaved edits once', async ({
  page,
  server,
}) => {
  await page.setViewportSize({ width: 1440, height: 600 })
  await page.goto('/providers/new')
  await expect(
    page.getByRole('heading', { name: 'Add source', exact: true, level: 2 }),
  ).toBeVisible()
  await page.getByRole('button', { name: 'Use JSON', exact: true }).click()
  await page.getByLabel('Import a source JSON definition', { exact: true }).setInputFiles({
    name: 'synthetic-tab-navigation.json',
    mimeType: 'application/json',
    buffer: Buffer.from(
      JSON.stringify({
        version: 1,
        id: 'tab-guard-source',
        name: 'Tab guard source',
        adapter: 'http_json',
        url: server.sourceURL,
        enabled: false,
      }),
    ),
  })
  await page.getByRole('button', { name: 'Replace editor content', exact: true }).click()
  await page.getByRole('button', { name: 'Visual stages', exact: true }).click()
  await retainDocumentHeight(page)
  const identity = page.getByRole('tab', { name: 'Identity', exact: true })
  await identity.focus()
  await page.keyboard.press('End')
  await settleNavigation(page)
  await expect(page.getByRole('tab', { name: 'Schedules', exact: true })).toBeFocused()
  await expect.poll(() => page.evaluate(() => window.scrollY)).toBe(scrollOffset)
  await expect(page.getByRole('heading', { name: 'Schedules', exact: true })).toHaveCount(0)
  await page.keyboard.press('Home')
  await expect(identity).toBeFocused()
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(page).toHaveURL(/\/sources\/indexers\/torrents\/settings\/tab-guard-source$/)
  await page.getByLabel('Display name', { exact: true }).fill('Unsaved tab draft')
  const history = page.getByRole('tab', { name: 'History', exact: true })
  await history.click()
  const prompt = page.getByRole('alertdialog')
  await expect(prompt).toContainText('source configuration')
  await prompt.getByRole('button', { name: 'Keep editing', exact: true }).click()
  await expect(page.getByLabel('Display name', { exact: true })).toHaveValue('Unsaved tab draft')
  await history.click()
  await prompt.getByRole('button', { name: 'Discard changes', exact: true }).click()
  await expect(page).toHaveURL(/\/sources\/indexers\/torrents\/history$/)
  await expect(prompt).toHaveCount(0)
  const persisted = await (await page.request.get('/api/providers/tab-guard-source')).json()
  expect(persisted.provider.name).toBe('Tab guard source')
})

test('catalog pages use the same statistics and settings navigation as other sections', async ({
  page,
}) => {
  for (const [base, title, labels] of [
    ['/connections/shared-catalogs', 'Shared catalogs', ['Statistics', 'Settings']],
    ['/sources/remote-catalogs', 'Remote catalogs', ['Statistics', 'Settings', 'History']],
  ] as const) {
    await page.goto(`${base}/statistics`)
    const tabs = page.getByRole('tablist', { name: `${title} views`, exact: true })
    await expect(tabs.getByRole('tab')).toHaveText([...labels])
    await expect(tabs.getByRole('tab', { name: 'Statistics', exact: true })).toHaveAttribute(
      'aria-selected',
      'true',
    )
    await tabs.getByRole('tab', { name: 'Settings', exact: true }).click()
    await expect(page).toHaveURL(new RegExp(base + '/settings$'))
    await expect(page.getByRole('heading', { name: 'Settings', exact: true })).toHaveCount(0)
  }
  await page.goto('/sharing/remotes')
  await expect(page).toHaveURL(/\/sources\/remote-catalogs\/settings$/)
  await expect(page.getByRole('tab', { name: 'Settings', exact: true })).toHaveAttribute(
    'aria-selected',
    'true',
  )
})

test('source stages use a full-width single row and leave room for a visible horizontal scrollbar', async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/providers/new')
  await page
    .getByRole('row')
    .filter({ has: page.getByText('HTML', { exact: true }) })
    .getByRole('button', { name: 'Use this template', exact: true })
    .click()
  await page.addStyleTag({
    content: '[data-slot="tabs-scroll"]::-webkit-scrollbar { height: 16px; width: 16px; }',
  })
  const tabs = page.getByRole('tablist', { name: 'Source configuration stages', exact: true })
  const viewport = tabs.locator('..')
  await expect(tabs).toHaveAttribute('aria-orientation', 'horizontal')
  const boxes = await tabs.getByRole('tab').evaluateAll((tabs) =>
    tabs.map((tab) => ({
      top: tab.getBoundingClientRect().top,
      height: tab.getBoundingClientRect().height,
    })),
  )
  expect(new Set(boxes.map((box) => box.top)).size).toBe(1)
  for (const box of boxes) expect(box.height).toBeGreaterThanOrEqual(38)
  const dimensions = await viewport.evaluate((element) => ({
    height: element.clientHeight,
    contentHeight: element.scrollHeight,
    width: element.clientWidth,
    contentWidth: element.scrollWidth,
  }))
  expect(dimensions.contentWidth).toBeGreaterThan(dimensions.width)
  expect(dimensions.contentHeight).toBe(dimensions.height)
  const last = tabs.getByRole('tab').last()
  await last.click()
  await expect(last).toHaveAttribute('aria-selected', 'true')
  await expect.poll(() => viewport.evaluate((element) => element.scrollLeft)).toBeGreaterThan(0)
  await viewport.evaluate((element) => {
    element.scrollTop = 10
  })
  expect(await viewport.evaluate((element) => element.scrollTop)).toBe(0)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
})

async function dispatchHorizontalSwipe(
  page: Page,
  startX: number,
  endX: number,
  startY = 300,
  endY = 305,
) {
  const panel = page.locator('[data-slot="tabs-content"][data-state="active"]').first()
  await panel.evaluate(
    (element, { startX, endX, startY, endY }) => {
      const makeTouch = (x: number, y: number) =>
        new Touch({
          identifier: 1,
          target: element,
          clientX: x,
          clientY: y,
          pageX: x,
          pageY: y,
        })
      const first = makeTouch(startX, startY)
      const last = makeTouch(endX, endY)
      element.dispatchEvent(
        new TouchEvent('touchstart', {
          bubbles: true,
          cancelable: true,
          touches: [first],
          targetTouches: [first],
          changedTouches: [first],
        }),
      )
      element.dispatchEvent(
        new TouchEvent('touchend', {
          bubbles: true,
          cancelable: true,
          touches: [],
          targetTouches: [],
          changedTouches: [last],
        }),
      )
    },
    { startX, endX, startY, endY },
  )
}

test('desktop disables horizontal tab swipe and mouse-drag scrolling', async ({ page }) => {
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: 844 })
    await page.goto('/debrid/statistics')
    await expect(page.getByRole('tab', { name: 'Statistics', exact: true })).toHaveAttribute(
      'aria-selected',
      'true',
    )
    await dispatchHorizontalSwipe(page, 300, 120)
    await expect(page).toHaveURL(/\/debrid\/statistics$/)
    await expect(page.getByRole('tab', { name: 'Statistics', exact: true })).toHaveAttribute(
      'aria-selected',
      'true',
    )
  }
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/providers/new')
  await page
    .getByRole('row')
    .filter({ has: page.getByText('HTML', { exact: true }) })
    .getByRole('button', { name: 'Use this template', exact: true })
    .click()
  const scroller = page.locator('[data-slot="tabs-scroll"]').last()
  const box = (await scroller.boundingBox())!
  // Start on a fully visible tab: pressing one that the edge cuts scrolls it into view.
  await scroller.getByRole('tab', { name: 'Pagination', exact: true }).hover()
  await page.mouse.down()
  await page.mouse.move(box.x + 20, box.y + box.height / 2, { steps: 6 })
  await expect(scroller).not.toHaveAttribute('data-dragging', 'true')
  expect(await scroller.evaluate((element) => element.scrollLeft)).toBe(0)
  await page.mouse.up()
})

test.describe('mobile touch tab swipe', () => {
  test.use({ hasTouch: true, isMobile: true, viewport: { width: 390, height: 844 } })

  test('horizontal tabs switch on touch swipe on mobile', async ({ page }) => {
    await page.goto('/debrid/statistics')
    await expect(page.getByRole('tab', { name: 'Statistics', exact: true })).toHaveAttribute(
      'aria-selected',
      'true',
    )
    // Swipe left moves to Settings, then History; swipe right moves back to Settings.
    await dispatchHorizontalSwipe(page, 300, 120)
    await expect(page).toHaveURL(/\/debrid\/settings$/)
    await dispatchHorizontalSwipe(page, 300, 120)
    await expect(page).toHaveURL(/\/debrid\/history$/)
    await dispatchHorizontalSwipe(page, 120, 300)
    await expect(page).toHaveURL(/\/debrid\/settings$/)
    // Vertical scroll gesture must not switch tabs.
    await dispatchHorizontalSwipe(page, 200, 170, 400, 180)
    await expect(page).toHaveURL(/\/debrid\/settings$/)
  })
})
