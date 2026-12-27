import type { Page } from '@playwright/test'
import { test, expect } from './fixtures'

test('navigation and page tabs remain coherent on every current and legacy route', async ({
  page,
}) => {
  test.setTimeout(150_000)
  const destinations = [
    // Canonical hierarchical URLs
    ['Sources', 'Torrents', '/sources/indexers/torrents/statistics'],
    ['Sources', 'Torrents', '/sources/indexers/torrents/settings'],
    ['Sources', 'Torrents', '/sources/indexers/torrents/settings/new'],
    ['Sources', 'Torrents', '/sources/indexers/torrents/history'],
    ['Sources', 'Torrents', '/sources/indexers/torrents/history/missing'],
    ['Sources', 'Torrents', '/sources/indexers/torrents/history/raw/999999'],
    ['Sources', 'Remote catalogs', '/sources/remote-catalogs/statistics'],
    ['Sources', 'Remote catalogs', '/sources/remote-catalogs/settings'],
    ['Sources', 'Remote catalogs', '/sources/remote-catalogs/history'],
    ['Sources', 'Remote catalogs', '/sources/remote-catalogs/history/missing'],
    ['Sources', 'Files', '/sources/files/statistics'],
    ['Sources', 'Files', '/sources/files/explorer'],
    ['Metadata', 'Videos', '/metadata/catalogs/videos/statistics'],
    ['Metadata', 'Videos', '/metadata/catalogs/videos/settings'],
    ['Metadata', 'Videos', '/metadata/catalogs/videos/history'],
    ['Metadata', 'Games', '/metadata/catalogs/games/statistics'],
    ['Metadata', 'Games', '/metadata/catalogs/games/settings'],
    ['Metadata', 'Games', '/metadata/catalogs/games/history'],
    ['Metadata', 'Software', '/metadata/catalogs/software/statistics'],
    ['Metadata', 'Software', '/metadata/catalogs/software/settings'],
    ['Metadata', 'Software', '/metadata/catalogs/software/history'],
    ['Metadata', 'Music', '/metadata/catalogs/music/statistics'],
    ['Metadata', 'Music', '/metadata/catalogs/music/settings'],
    ['Metadata', 'Music', '/metadata/catalogs/music/history'],
    ['Metadata', 'Books', '/metadata/catalogs/books/statistics'],
    ['Metadata', 'Books', '/metadata/catalogs/books/settings'],
    ['Metadata', 'Books', '/metadata/catalogs/books/history'],
    ['Metadata', 'Identification', '/metadata/identification/statistics'],
    ['Metadata', 'Identification', '/metadata/identification/results'],
    ['Metadata', 'Identification', '/metadata/identification/correspondences'],
    ['Metadata', 'Identification', '/metadata/identification/settings'],
    ['Metadata', 'Identification', '/metadata/identification/history'],
    ['Debrid', 'Debrid', '/debrid/statistics'],
    ['Debrid', 'Debrid', '/debrid/settings'],
    ['Debrid', 'Debrid', '/debrid/history'],
    ['Debrid', 'Debrid', '/debrid/history/missing'],
    ['Browse', 'Trending', '/browse/trending'],
    ['Browse', 'Search', '/browse/search'],
    ['Browse', 'Search', '/browse/search/torrents'],
    ['Browse', 'Search', '/browse/search/settings'],
    ['Browse', 'Search', '/browse/search/999999'],
    ['Connections', 'Torznab', '/connections/torznab'],
    ['Connections', 'Stremio', '/connections/stremio/statistics'],
    ['Connections', 'Stremio', '/connections/stremio/settings'],
    ['Connections', 'Stremio', '/connections/stremio/history'],
    ['Connections', 'Shared catalogs', '/connections/shared-catalogs/statistics'],
    ['Connections', 'Shared catalogs', '/connections/shared-catalogs/settings'],
    ['Connections', 'Alerts', '/connections/alerts/active'],
    ['Connections', 'Alerts', '/connections/alerts/settings'],
    ['Connections', 'Alerts', '/connections/alerts'],
    ['Connections', 'Alerts', '/alerts'],
    ['Administration', 'Secrets', '/administration/security/secrets'],
    ['Administration', 'Antivirus', '/administration/security/antivirus/statistics'],
    ['Administration', 'Antivirus', '/administration/security/antivirus/settings'],
    ['Administration', 'Antivirus', '/administration/security/antivirus'],
    ['Administration', 'Limits', '/administration/security/limits'],
    ['Administration', 'Active sessions', '/administration/security/active-sessions'],
    ['Administration', 'Incoming', '/administration/network/incoming'],
    ['Administration', 'Outgoing', '/administration/network/outgoing/proxies'],
    ['Administration', 'Outgoing', '/administration/network/outgoing/routing'],
    ['Administration', 'Users', '/administration/users'],
    ['Administration', 'Users', '/administration/users/trusted'],
    ['Administration', 'Users', '/administration/users/public'],
    ['Administration', 'Storage', '/administration/storage/statistics'],
    ['Administration', 'Storage', '/administration/storage/settings'],
    ['Administration', 'Logs', '/administration/logs'],
    // Legacy bookmark redirects
    ['Sources', 'Torrents', '/providers'],
    ['Sources', 'Torrents', '/providers/settings'],
    ['Sources', 'Torrents', '/schedules'],
    ['Sources', 'Torrents', '/settings'],
    ['Sources', 'Torrents', '/'],
    ['Sources', 'Torrents', '/import-settings'],
    ['Sources', 'Torrents', '/providers/new'],
    ['Sources', 'Torrents', '/runs'],
    ['Sources', 'Torrents', '/raw'],
    ['Sources', 'Torrents', '/raw/999999'],
    ['Sources', 'Torrents', '/runs/missing'],
    ['Sources', 'Files', '/torrents'],
    ['Sources', 'Files', '/files'],
    ['Sources', 'Files', '/files/results'],
    ['Sources', 'Files', '/sources/files/results'],
    ['Metadata', 'Videos', '/metadata'],
    ['Metadata', 'Videos', '/metadata/settings'],
    ['Metadata', 'Videos', '/metadata/videos'],
    ['Metadata', 'Videos', '/metadata/videos/settings'],
    ['Metadata', 'Videos', '/metadata/videos/history'],
    ['Metadata', 'Games', '/metadata/games'],
    ['Metadata', 'Games', '/metadata/games/settings'],
    ['Metadata', 'Games', '/metadata/games/history'],
    ['Metadata', 'Software', '/metadata/software'],
    ['Metadata', 'Software', '/metadata/software/settings'],
    ['Metadata', 'Software', '/metadata/software/history'],
    ['Metadata', 'Music', '/metadata/music'],
    ['Metadata', 'Music', '/metadata/music/settings'],
    ['Metadata', 'Music', '/metadata/music/history'],
    ['Metadata', 'Books', '/metadata/books'],
    ['Metadata', 'Books', '/metadata/books/settings'],
    ['Metadata', 'Books', '/metadata/books/history'],
    ['Metadata', 'Identification', '/metadata/identification'],
    ['Metadata', 'Identification', '/metadata/identification/matches'],
    ['Metadata', 'Videos', '/metadata/history'],
    ['Metadata', 'Videos', '/metadata/history/missing'],
    ['Debrid', 'Debrid', '/debrid'],
    ['Browse', 'Trending', '/trending'],
    ['Browse', 'Search', '/search'],
    ['Browse', 'Search', '/search/999999'],
    ['Connections', 'Stremio', '/addon'],
    ['Connections', 'Stremio', '/addon/settings'],
    ['Connections', 'Stremio', '/addon/history'],
    ['Connections', 'Shared catalogs', '/sharing'],
    ['Connections', 'Torznab', '/torznab'],
    ['Administration', 'Users', '/public-access'],
    ['Administration', 'Users', '/trusted-users'],
    ['Sources', 'Remote catalogs', '/sharing/remotes'],
    ['Sources', 'Remote catalogs', '/remotes'],
    ['Sources', 'Remote catalogs', '/remotes/settings'],
    ['Sources', 'Remote catalogs', '/remotes/history'],
    ['Sources', 'Remote catalogs', '/remotes/history/missing'],
    ['Connections', 'Shared catalogs', '/sharing/settings'],
    ['Administration', 'Incoming', '/network'],
    ['Administration', 'Limits', '/network/limits'],
    ['Administration', 'Outgoing', '/network/proxies'],
    ['Administration', 'Outgoing', '/network/routing'],
    ['Administration', 'Incoming', '/network/incoming'],
    ['Administration', 'Storage', '/health'],
    ['Administration', 'Secrets', '/security'],
    ['Administration', 'Secrets', '/secrets'],
    ['Administration', 'Secrets', '/security/secrets'],
    ['Administration', 'Limits', '/security/limits'],
    ['Administration', 'Active sessions', '/security/sessions'],
    ['Administration', 'Logs', '/logs'],
    ['Administration', 'Logs', '/notifications'],
    ['Administration', 'Logs', '/webhooks'],
  ]
  for (const [group, label, url] of destinations) {
    await page.goto(url)
    const navigation = page.getByRole('navigation', { name: 'Main navigation', exact: true })
    await expect(navigation.locator('a[aria-current="page"]')).toHaveText(label)
    await expect(
      navigation
        .locator('section')
        .filter({ has: page.getByRole('heading', { name: group, exact: true }) })
        .locator('a[aria-current="page"]'),
    ).toBeVisible()
    await expect(page.getByRole('heading', { name: label, exact: true, level: 1 })).toBeVisible()
    await expect(page.getByRole('heading', { level: 1 })).toHaveCount(1)
    await expect(page.getByRole('navigation', { name: 'Breadcrumb' })).toHaveCount(0)
    await expect(page.locator('#page-description')).toHaveCount(0)
    const layout = await page.evaluate(() => ({
      overflow: document.documentElement.scrollWidth - innerWidth,
      tabOverflow: [...document.querySelectorAll<HTMLElement>('[role="tablist"]')]
        .filter(
          (node) =>
            node.getClientRects().length > 0 &&
            node.getAttribute('aria-orientation') !== 'vertical',
        )
        .map((node) => node.scrollHeight - node.clientHeight),
    }))
    expect(layout.overflow, url).toBeLessThanOrEqual(0)
    for (const overflow of layout.tabOverflow) expect(overflow, url).toBeLessThanOrEqual(1)
  }
  await page.goto('/providers')
  const navigation = page.getByRole('navigation', { name: 'Main navigation', exact: true })
  await navigation.getByRole('button', { name: 'Catalogs', exact: true }).click()
  await expect(navigation.getByRole('heading')).toHaveText([
    'Sources',
    'Metadata',
    'Debrid',
    'Browse',
    'Connections',
    'Administration',
  ])
  await expect(navigation.getByRole('button')).toHaveText([
    'Indexers',
    'Catalogs',
    'Security',
    'Network',
  ])
  await expect(navigation.getByRole('link')).toHaveText([
    'Torrents',
    'Remote catalogs',
    'Files',
    'Videos',
    'Games',
    'Software',
    'Music',
    'Books',
    'Identification',
    'Debrid',
    'Trending',
    'Search',
    'Torznab',
    'Stremio',
    'Shared catalogs',
    'Alerts',
    'Users',
    'Storage',
    'Logs',
  ])
  for (const name of [
    'Overview',
    'Preferences',
    'Schedules',
    'History',
    'Secrets',
    'Backups',
    'Notifications',
    'External notifications',
  ])
    await expect(navigation.getByRole('link', { name, exact: true })).toHaveCount(0)
  await expect(page.getByRole('button', { name: /notification/i })).toHaveCount(0)
  await expect(
    page.getByRole('tablist', { name: 'Torrents views', exact: true }).getByRole('tab'),
  ).toHaveText(['Statistics', 'Settings', 'History'])
  await page.getByRole('tab', { name: 'History', exact: true }).click()
  await expect(page).toHaveURL(/\/sources\/indexers\/torrents\/history$/)
  await expect(page.getByRole('heading', { name: 'History', exact: true })).toHaveCount(0)
  await page.goto('/runs?provider=example&status=failed&offset=50&limit=25')
  await expect(page).toHaveURL(
    /\/sources\/indexers\/torrents\/history\?provider=example&status=failed&offset=50&limit=25$/,
  )
  await expect(page.getByRole('navigation', { name: 'History views', exact: true })).toHaveCount(0)
  await page.goto('/raw?provider=example&limit=25')
  await expect(page).toHaveURL(/\/sources\/indexers\/torrents\/history\?provider=example$/)
  await expect(page.getByLabel('Processing result', { exact: true })).toHaveCount(0)
  await navigation.getByRole('link', { name: 'Users', exact: true }).click()
  await expect(page).toHaveURL(/\/administration\/users$/)
  await expect(page.getByRole('tablist', { name: 'Users views', exact: true })).toHaveCount(0)
  await expect(page.getByRole('region', { name: 'Public access', exact: true })).toBeVisible()
  await page.goto('/administration/users/public')
  await expect(page).toHaveURL(/\/administration\/users$/)
  await page.goto('/administration/users/trusted')
  await expect(page).toHaveURL(/\/administration\/users$/)
})

test('menu sections stay open between pages and fold again on reload or in a new tab', async ({
  page,
}) => {
  const expectOpen = async (view: Page, sections: Record<string, boolean>) => {
    const menu = view.getByRole('navigation', { name: 'Main navigation', exact: true })
    for (const [name, open] of Object.entries(sections))
      await expect(menu.getByRole('button', { name, exact: true })).toHaveAttribute(
        'aria-expanded',
        String(open),
      )
  }
  await page.goto('/metadata/catalogs/videos/statistics')
  await expectOpen(page, { Indexers: false, Catalogs: true, Security: false, Network: false })
  const menu = page.getByRole('navigation', { name: 'Main navigation', exact: true })
  await menu.getByRole('button', { name: 'Network', exact: true }).click()
  await menu.getByRole('link', { name: 'Trending', exact: true }).click()
  await expect(page).toHaveURL(/\/browse\/trending$/)
  await expectOpen(page, { Indexers: false, Catalogs: true, Security: false, Network: true })

  const newTab = await page.context().newPage()
  await newTab.goto('/browse/trending')
  await page.reload()
  for (const view of [page, newTab])
    await expectOpen(view, { Indexers: false, Catalogs: false, Security: false, Network: false })
})

test('mobile navigation and horizontal page tabs retain their current section', async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/addon')
  const header = page.locator('[data-app-header]')
  const collapsedHeaderBox = (await header.boundingBox())!
  const logo = header.getByText('AIOSources', { exact: true })
  const collapsedLogoBox = (await logo.boundingBox())!
  // Logo and app name sit on the left with the expand chevron on the right, staying anchored when unfolded.
  expect(collapsedLogoBox.x).toBeLessThan(collapsedHeaderBox.x + collapsedHeaderBox.width / 3)
  const chevron = header.locator('button[aria-controls="mobile-navigation-panel"] > svg')
  const collapsedChevronBox = (await chevron.boundingBox())!
  expect(collapsedChevronBox.x).toBeGreaterThan(
    collapsedHeaderBox.x + (collapsedHeaderBox.width * 2) / 3,
  )
  await logo.click()
  await expect(page.getByRole('dialog', { name: 'Main navigation', exact: true })).toBeVisible()
  const expandedHeaderBox = (await header.boundingBox())!
  const expandedLogoBox = (await logo.boundingBox())!
  expect(Math.abs(expandedHeaderBox.width - collapsedHeaderBox.width)).toBeLessThanOrEqual(0.5)
  expect(Math.abs(expandedLogoBox.x - collapsedLogoBox.x)).toBeLessThanOrEqual(0.5)
  expect(Math.abs(expandedLogoBox.y - collapsedLogoBox.y)).toBeLessThanOrEqual(0.5)
  expect(Math.abs(expandedLogoBox.width - collapsedLogoBox.width)).toBeLessThanOrEqual(0.5)
  expect(Math.abs(expandedLogoBox.height - collapsedLogoBox.height)).toBeLessThanOrEqual(0.5)
  // The header chevron aligns along the right edge with the section chevrons below it.
  const nav = page.getByRole('navigation', { name: 'Main navigation', exact: true })
  const sectionChevron = nav
    .getByRole('button', { name: 'Indexers', exact: true })
    .locator('svg')
    .last()
  await expect
    .poll(async () => {
      const [headerChevronBox, sectionChevronBox, navScrollbar] = await Promise.all([
        chevron.boundingBox(),
        sectionChevron.boundingBox(),
        nav.evaluate((element) => element.getBoundingClientRect().width - element.clientWidth),
      ])
      if (!headerChevronBox || !sectionChevronBox) return Number.POSITIVE_INFINITY
      return Math.abs(
        headerChevronBox.x +
          headerChevronBox.width -
          (sectionChevronBox.x + sectionChevronBox.width + navScrollbar),
      )
    })
    .toBeLessThanOrEqual(0.5)
  // Clicking the anchored logo folds the menu back up.
  await logo.click()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  // Opening via the header button and clicking beside the menu also folds it back up.
  await page.getByRole('button', { name: 'Open navigation', exact: true }).click()
  await expect(page.getByRole('dialog', { name: 'Main navigation', exact: true })).toBeVisible()
  await page.mouse.click(350, 400)
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await page.getByRole('button', { name: 'Open navigation', exact: true }).click()
  let navigation = page.getByRole('navigation', { name: 'Main navigation', exact: true })
  await navigation.getByRole('button', { name: 'Indexers', exact: true }).click()
  await expect(navigation.getByRole('button', { name: 'Indexers', exact: true })).toHaveAttribute(
    'aria-expanded',
    'true',
  )
  await navigation.getByRole('button', { name: 'Catalogs', exact: true }).click()
  await navigation.getByRole('link', { name: 'Videos', exact: true }).click()
  await expect(page.getByRole('dialog')).toBeHidden()
  await page.getByRole('tab', { name: 'History', exact: true }).click()
  await page.reload()
  await expect(page.getByRole('tab', { name: 'History', exact: true })).toHaveAttribute(
    'aria-selected',
    'true',
  )
  await expect(page.getByRole('heading', { name: 'Videos', exact: true, level: 1 })).toBeVisible()
  await page.getByRole('button', { name: 'Open navigation', exact: true }).click()
  navigation = page.getByRole('navigation', { name: 'Main navigation', exact: true })
  await expect(navigation.getByRole('button', { name: 'Indexers', exact: true })).toHaveAttribute(
    'aria-expanded',
    'false',
  )
  await navigation.getByRole('link', { name: 'Storage', exact: true }).click()
  await expect(page.getByRole('dialog')).toBeHidden()
  const storageTabs = page.getByRole('tablist', { name: 'Storage views', exact: true })
  await expect(storageTabs.getByRole('tab', { name: 'Statistics', exact: true })).toHaveAttribute(
    'aria-selected',
    'true',
  )
  await expect(page.getByRole('heading', { name: 'Storage', exact: true, level: 1 })).toBeVisible()
  await storageTabs.getByRole('tab', { name: 'Settings', exact: true }).click()
  await expect(page.getByText('Torrent data', { exact: true })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Stored data', exact: true })).toHaveCount(0)
  await expect(page.getByRole('heading', { name: 'Storage', exact: true, level: 1 })).toBeVisible()
  await expect(
    page.getByRole('button', { name: 'Reset all source data', exact: true }),
  ).toBeHidden()
  await page.getByRole('button', { name: 'Open navigation', exact: true }).click()
  navigation = page.getByRole('navigation', { name: 'Main navigation', exact: true })
  await navigation.getByRole('button', { name: 'Security', exact: true }).click()
  await navigation.getByRole('link', { name: 'Secrets', exact: true }).click()
  await expect(page.getByRole('dialog')).toBeHidden()
  await expect(page.getByRole('tablist', { name: 'Security views', exact: true })).toHaveCount(0)
  const createSecret = page.getByRole('button', { name: 'Create secret', exact: true })
  await expect(createSecret).toBeVisible()
  await expect(page.getByRole('region', { name: 'Active sessions', exact: true })).toHaveCount(0)
  await page.getByRole('button', { name: 'Open navigation', exact: true }).click()
  await page
    .getByRole('navigation', { name: 'Main navigation', exact: true })
    .getByRole('link', { name: 'Active sessions', exact: true })
    .click()
  await expect(page.getByText('This session', { exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Revoke others', exact: true })).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Sign out', exact: true })).toBeVisible()
  await expect(
    page.getByRole('heading', { name: 'Active sessions', exact: true, level: 1 }),
  ).toBeVisible()
  await expect(page.getByText('Security audit', { exact: true })).toHaveCount(0)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
})

test('the browser title tells pages, tabs and records apart', async ({ page }) => {
  for (const name of ['Videos', 'Games']) {
    await page.goto(`/metadata/catalogs/${name.toLowerCase()}/statistics`)
    await expect(page).toHaveTitle(`Statistics · ${name} · AIOSources`)
  }
  await page.getByRole('tab', { name: 'History', exact: true }).click()
  await expect(page).toHaveTitle('History · Games · AIOSources')
  await page.goto('/sources/indexers/torrents/history/missing')
  await expect(page).toHaveTitle('Run details · History · Torrents · AIOSources')
  await page.goto('/administration/users')
  await expect(page).toHaveTitle('Users · AIOSources')
})

test('a page that fails to load keeps the menu and the other pages usable', async ({ page }) => {
  await page.route('**/assets/incoming-network-*.js', (route) => route.fulfill({ status: 404 }))
  await page.goto('/administration/network')
  await expect(page.getByText('Unable to open this page', { exact: true })).toBeVisible()
  const navigation = page.getByRole('navigation', { name: 'Main navigation', exact: true })
  await navigation.getByRole('link', { name: 'Users', exact: true }).click()
  await expect(page).toHaveURL(/\/administration\/users$/)
  await expect(page.getByText('Unable to open this page', { exact: true })).toHaveCount(0)
  await expect(page.getByRole('heading', { name: 'Users', exact: true, level: 1 })).toBeAttached()
})

test('global history details redirect without requesting a global diagnostic scan', async ({
  page,
}) => {
  const rawRequests: string[] = []
  page.on('request', (r) => {
    if (new URL(r.url()).pathname === '/api/raw') rawRequests.push(r.url())
  })
  await page.goto('/raw?status=error')
  await expect(page).toHaveURL(/\/sources\/indexers\/torrents\/history$/)
  await expect(page.getByRole('navigation', { name: 'History views', exact: true })).toHaveCount(0)
  expect(rawRequests).toEqual([])
  expect((await page.request.get('/api/raw')).status()).toBe(400)
})
