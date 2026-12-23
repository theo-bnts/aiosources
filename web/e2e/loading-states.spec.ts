import { test, expect } from './fixtures'

test('source and remote statistics distinguish pending counts from unavailable counts', async ({
  page,
  server,
}) => {
  const session = await (await page.request.get('/api/session')).json()
  const headers = { Origin: server.origin, 'X-CSRF-Token': session.csrf_token }
  expect(
    (
      await page.request.put('/api/secrets/remote-password', {
        headers,
        data: { value: 'synthetic-sharing-password', revision: 0 },
      })
    ).status(),
  ).toBe(204)
  expect(
    (
      await page.request.put('/api/providers/remote-copy', {
        headers,
        data: {
          revision: '',
          json: JSON.stringify({
            version: 1,
            id: 'remote-copy',
            name: 'Remote copy',
            adapter: 'http_json',
            enabled: false,
            url: 'https://catalog.example/api/catalogs/shared',
            auth: { type: 'bearer', secret_ref: 'remote-password' },
            http: { catalog: true, method: 'GET', items_path: '/items' },
            pagination: {
              type: 'cursor',
              in: 'query',
              cursor_param: 'cursor',
              size_param: 'limit',
              next_path: '/next_cursor',
              start: 0,
            },
            mapping: { id: '/id', fields: {} },
            catalog_sync: { enabled: false, interval_minutes: 60 },
          }),
        },
      })
    ).status(),
  ).toBe(200)

  // A remote-only instance must also finish loading native source totals, with
  // imported counts resolving ahead of identification breakdown.
  for (const path of ['/providers', '/remotes']) {
    let releaseFiles!: () => void
    const pendingFiles = new Promise<void>((resolve) => {
      releaseFiles = resolve
    })
    let releaseStats!: () => void
    const pendingStats = new Promise<void>((resolve) => {
      releaseStats = resolve
    })
    await page.route('**/api/files/statistics', async (route) => {
      await pendingFiles
      await route.continue()
    })
    await page.route('**/api/source-torrent-stats', async (route) => {
      await pendingStats
      await route.continue()
    })
    try {
      await page.goto(path)
      const totals = page.locator('main dl').first()
      await expect(totals.getByRole('status', { name: 'Loading counts…' })).toHaveCount(2)
      await expect(page.locator('main').getByText('Not available', { exact: true })).toHaveCount(0)
      await expect(totals.locator('dd[aria-busy="true"]')).toHaveCount(2)
      releaseFiles()
      await expect(totals.locator('dd').first()).toHaveText('0')
      await expect(totals.locator('dd[aria-busy="true"]')).toHaveCount(1)
      await expect(totals.getByRole('status', { name: 'Loading counts…' })).toHaveCount(1)
      releaseStats()
      await expect(totals.getByRole('status', { name: 'Loading counts…' })).toHaveCount(0)
      await expect(totals.locator('dd').first()).toHaveText('0')
      await expect(totals.locator('dd').nth(1)).toHaveText('0')
    } finally {
      releaseFiles()
      releaseStats()
      await page.unroute('**/api/files/statistics')
      await page.unroute('**/api/source-torrent-stats')
    }
  }
})

test('Security opens Secrets directly without requesting a removed statistics dashboard', async ({
  page,
}) => {
  const requested: string[] = []
  page.on('request', (request) => {
    const path = new URL(request.url()).pathname
    if (['/api/security', '/api/security/sessions'].includes(path)) requested.push(path)
  })
  await page.goto('/security')
  await expect(page).toHaveURL(/\/administration\/security\/secrets$/)
  await expect(page.getByRole('heading', { name: 'Secrets', exact: true })).toBeVisible()
  await expect(page.getByText('Stored secrets', { exact: true })).toHaveCount(0)
  expect(requested).toEqual([])
})

test('a failed statistic becomes unavailable instead of loading indefinitely', async ({ page }) => {
  let release!: () => void
  const pending = new Promise<void>((resolve) => {
    release = resolve
  })
  await page.route('**/api/files/statistics', (route) =>
    route.fulfill({
      status: 503,
      contentType: 'application/json',
      body: JSON.stringify({ error: 'Temporary file count failure' }),
    }),
  )
  await page.route('**/api/source-torrent-stats', async (route) => {
    await pending
    await route.fulfill({
      status: 503,
      contentType: 'application/json',
      body: JSON.stringify({ error: 'Temporary service failure' }),
    })
  })
  try {
    await page.goto('/providers')
    const imported = page.locator('main dl').first().locator('dd').first()
    await expect(imported.getByRole('status', { name: 'Loading counts…' })).toBeVisible()
    await expect(imported).toHaveText('')
    release()
    await expect(imported).toHaveText('Not available')
    await expect(imported).toHaveAttribute('aria-busy', 'false')
    await expect(page.locator('main dl').nth(1).locator('dd').first()).toHaveText('0')
  } finally {
    release()
    await page.unroute('**/api/files/statistics')
    await page.unroute('**/api/source-torrent-stats')
  }
})

test('identification shows live correspondence and schedule while coverage waits, and retries only coverage', async ({
  page,
}) => {
  const requests: string[] = []
  page.on('request', (request) => {
    const path = new URL(request.url()).pathname
    if (path.startsWith('/api/aiosources')) requests.push(path)
  })
  let release!: () => void
  const pending = new Promise<void>((resolve) => {
    release = resolve
  })
  let fail = true
  const path = '/api/aiosources/identification/coverage'
  await page.route(`**${path}`, async (route) => {
    await pending
    if (fail)
      await route.fulfill({ status: 503, json: { error: 'Coverage temporarily unavailable' } })
    else await route.continue()
  })
  try {
    await page.goto('/metadata/identification/statistics')
    const coverage = page.getByRole('region', { name: 'Identification coverage' })
    const groups = page.getByRole('link', { name: 'View groups', exact: true })
    await expect(groups).toHaveText('0')
    await expect(page.getByText('No completed identification')).toBeVisible()
    await expect(coverage.locator('dd[aria-busy="true"] svg')).toHaveCount(4)
    await expect(coverage.locator('dd')).toHaveText(['', '', '', ''])
    await expect(coverage.getByRole('link')).toHaveCount(0)
    await expect(page.getByRole('progressbar', { name: 'Linked torrents' })).toHaveCount(0)
    release()
    await expect(coverage.locator('dd').first()).toHaveText('Not available')
    await expect(groups).toHaveText('0')
    fail = false
    await page.getByRole('button', { name: 'Try again' }).click()
    await expect(coverage.locator('dd')).toHaveText(['0', '0', '0', '0'])
    expect(requests.filter((request) => request !== path)).toEqual([
      '/api/aiosources/identification',
    ])
  } finally {
    release()
  }
})

test('video schedule and pending information remain visible while catalog totals load', async ({
  page,
}) => {
  let release!: () => void
  const pending = new Promise<void>((resolve) => {
    release = resolve
  })
  await page.route('**/api/aiosources/information/videos', async (route) => {
    await pending
    await route.continue()
  })
  try {
    await page.goto('/metadata/catalogs/videos/statistics')
    const overview = page.getByRole('region', { name: 'Catalog overview' })
    await expect(page.getByRole('region', { name: 'Synchronization & schedule' })).toBeVisible()
    await expect(overview.getByRole('link', { name: 'View information pending' })).toHaveText('0')
    await expect(overview.getByRole('status', { name: 'Loading catalog entries' })).toBeVisible()
    await expect(overview.locator('dd').first()).toHaveText('')
    release()
    await expect(overview.locator('dd').first()).toHaveText('0')
  } finally {
    release()
  }
})

test('files only requests published counts and does not announce an empty catalog while pending', async ({
  page,
}) => {
  const requests: string[] = []
  page.on('request', (request) => {
    const path = new URL(request.url()).pathname
    if (['/api/files/statistics', '/api/source-torrent-stats', '/api/aiosources'].includes(path))
      requests.push(path)
  })
  let release!: () => void
  const pending = new Promise<void>((resolve) => {
    release = resolve
  })
  await page.route('**/api/files/statistics', async (route) => {
    await pending
    await route.continue()
  })
  try {
    await page.goto('/sources/files/statistics')
    await expect(page.getByRole('status', { name: 'Loading imported files' })).toBeVisible()
    await expect(page.getByRole('status', { name: 'Loading file origins' })).toBeVisible()
    await expect(page.getByText('No imported files')).toHaveCount(0)
    await expect(page.getByText('No file origins to display yet.')).toHaveCount(0)
    release()
    await expect(page.getByText('No imported files')).toBeVisible()
    expect(requests).toEqual(['/api/files/statistics'])
  } finally {
    release()
  }
})

test('catalog statistics request only their own information endpoint and show spinners until ready', async ({
  page,
}) => {
  for (const [kind, path, region] of [
    ['games', '/metadata/catalogs/games/statistics', 'Catalog overview'],
    ['software', '/metadata/catalogs/software/statistics', 'Catalog overview'],
    ['music', '/metadata/catalogs/music/statistics', 'Catalog overview'],
    ['books', '/metadata/catalogs/books/statistics', 'Catalog overview'],
  ] as const) {
    const requests: string[] = []
    const onRequest = (request: { url(): string }) => {
      const p = new URL(request.url()).pathname
      if (p.startsWith('/api/aiosources')) requests.push(p)
    }
    page.on('request', onRequest)
    let release!: () => void
    const pending = new Promise<void>((resolve) => {
      release = resolve
    })
    const expectedPath = `/api/aiosources/information/${kind}`
    await page.route(`**${expectedPath}`, async (route) => {
      await pending
      await route.continue()
    })
    try {
      await page.goto(path)
      await expect(page.getByRole('region', { name: region })).toBeVisible()
      await expect(page.getByRole('region', { name: 'Synchronization & schedule' })).toBeVisible()
      await expect(page.locator('main dd[aria-busy="true"] svg').first()).toBeVisible()
      await expect(page.getByRole('status', { name: 'Loading statistics' })).toHaveCount(0)
      release()
      await expect(page.locator('main dd[aria-busy="true"]')).toHaveCount(0)
      const schedule = page.getByRole('region', { name: 'Synchronization & schedule' })
      await expect(schedule.getByRole('link', { name: 'View update history' })).toHaveText(
        'Update idle',
      )
      await expect(schedule.locator('dt').first()).toHaveText('Synchronization')
      await expect(schedule.locator('dt').last()).toHaveText('Next automatic update')
      expect(requests).toEqual([expectedPath])
    } finally {
      release()
      page.off('request', onRequest)
      await page.unroute(`**${expectedPath}`)
    }
  }
})

test('debrid statistics load controls and availability counts in parallel with immediate cards', async ({
  page,
}) => {
  let releaseStats!: () => void
  const pendingStats = new Promise<void>((resolve) => {
    releaseStats = resolve
  })
  await page.route('**/api/debrid/statistics', async (route) => {
    await pendingStats
    await route.continue()
  })
  try {
    await page.goto('/debrid/statistics')
    const cacheRegion = page.getByRole('region', { name: 'Reusable cache' })
    const accountRegion = page.getByRole('region', { name: 'Instance accounts' })
    await expect(cacheRegion.getByRole('status', { name: 'Loading cache statistics' })).toHaveCount(
      2,
    )
    await expect(accountRegion.locator('dd').first()).toHaveText(/^0/)
    await expect(accountRegion.locator('dd[aria-busy="true"]')).toHaveCount(1)
    releaseStats()
    await expect(cacheRegion.locator('dd')).toHaveText(['0', '0'])
    await expect(accountRegion.locator('dd').nth(1)).toHaveText('0')
  } finally {
    releaseStats()
    await page.unroute('**/api/debrid/statistics')
  }
})

test('remaining connection, security and storage statistics render cards with spinners while loading', async ({
  page,
}) => {
  for (const [path, endpoint, region, loadingLabel] of [
    [
      '/connections/stremio/statistics',
      '/api/stremio/statistics',
      'Request outcomes',
      'Loading request statistics',
    ],
    [
      '/connections/shared-catalogs/statistics',
      '/api/shares',
      'Share status',
      'Loading share statistics',
    ],
    [
      '/administration/security/antivirus/statistics',
      '/api/settings/security/virustotal',
      'Overview',
      'Loading antivirus statistics',
    ],
    [
      '/administration/storage/statistics',
      '/api/system-health',
      '',
      'Loading database measurements',
    ],
  ] as const) {
    let release!: () => void
    const pending = new Promise<void>((resolve) => {
      release = resolve
    })
    await page.route(`**${endpoint}`, async (route) => {
      await pending
      await route.continue().catch(() => undefined)
    })
    try {
      await page.goto(path)
      if (region) {
        await expect(page.getByRole('region', { name: region }), path).toBeVisible()
      } else {
        await expect(page.getByRole('heading', { name: 'PostgreSQL database' }), path).toBeVisible()
        await expect(
          page.getByRole('heading', { name: 'Where storage is used' }),
          path,
        ).toBeVisible()
      }
      await expect(page.getByRole('status', { name: loadingLabel }).first(), path).toBeVisible()
      await expect(page.locator('[data-slot="skeleton"]'), path).toHaveCount(0)
      await expect(
        page.getByRole('status', { name: 'Loading data', exact: true }),
        path,
      ).toHaveCount(0)
      await expect(
        page.getByRole('status', { name: 'Loading statistics', exact: true }),
        path,
      ).toHaveCount(0)
      release()
      await expect(page.getByRole('status', { name: loadingLabel }), path).toHaveCount(0)
    } finally {
      release()
      await page.unroute(`**${endpoint}`)
    }
  }
})
