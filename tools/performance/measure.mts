import crypto from 'node:crypto'
import fs from 'node:fs/promises'
import { createRequire } from 'node:module'
import path from 'node:path'
import { performance } from 'node:perf_hooks'
import type * as Playwright from '@playwright/test'
import type * as Pg from 'pg'
import { applicationPages } from '../../web/e2e/application-pages.ts'

const require = createRequire(new URL('../../web/package.json', import.meta.url))
const { chromium, request } = require('@playwright/test') as typeof Playwright
const { Client } = require('pg') as typeof Pg

interface MeasurementRow {
  id: string
  budget_ms: number
  noise_ms?: number
  samples_ms: number[]
  contract?: string
  error?: string
}

interface DiagnosticEntry {
  case: string
  message?: string
  stack?: string
  loading?: number
  probes?: Array<Record<string, unknown>>
  pending?: Array<Record<string, unknown>>
}

interface WorkRow {
  id: number | string
  media_type: string
  imdb_id: string | null
  tmdb_id: number | string | null
  openlibrary_id: string | null
  title: string | null
}

interface SourceRow {
  provider_id: string
}

interface RunRow {
  id: number | string
}

interface OperationRow {
  id: number | string
  kind: string
  service: string
}

interface TorrentRow {
  occurrence_id: number | string
  title: string
  hash: string
}

interface RawRow {
  id: number | string
}

interface DiscoveredEntities {
  works: WorkRow[]
  sources: SourceRow[]
  runs: RunRow[]
  operations: OperationRow[]
  torrent: TorrentRow | undefined
  raw: RawRow | undefined
}

interface CredentialEntry {
  share: { id: string }
  password: string
}

interface StoredCredentials {
  stremio?: CredentialEntry
  torznab?: CredentialEntry
}

interface CatalogItem {
  id?: number | string
  type?: string
  occurrence_id?: number | string
  size?: number | null
}

interface ListBody {
  items: CatalogItem[]
  total: number
  limit?: number
}

interface DetailBody {
  id: number | string
  type?: string
  selection?: Record<string, string | number | boolean>
  record?: { id?: number | string }
}

interface StreamEntry {
  infoHash?: string
  fileIdx?: number
  behaviorHints?: { videoSize?: number }
}

const root = process.env.PERFORMANCE_WORKSPACE
const origin = process.env.PERFORMANCE_ORIGIN
const samples = Number(process.env.PERFORMANCE_SAMPLES || 5)
if (
  !root ||
  !origin ||
  !process.env.PERFORMANCE_DATABASE_URL ||
  process.env.CI ||
  !Number.isInteger(samples) ||
  samples < 3 ||
  samples > 20
)
  throw new Error('Local performance context required')
const output: MeasurementRow[] = []
const diagnostics: DiagnosticEntry[] = []
const digest = (value: unknown): string =>
  crypto.createHash('sha256').update(JSON.stringify(value)).digest('hex')
const finiteError = (error: unknown): string => {
  const message = error instanceof Error ? error.message : ''
  return /^(http_\d{3}|empty_result|wrong_result|readiness|browser_error|rendering_error|request_failed|missing_fixture|time_budget)$/.test(
    message,
  )
    ? message
    : 'operation_failed'
}

function timingNoise(id: string): number {
  if (!id.startsWith('browser.')) return 50
  // A lazy React route can commit one Suspense fallback later (about 300 ms)
  // on an otherwise identical navigation. Playwright actionability/frame waits
  // similarly vary by about 130 ms. Keep these measured presentation allowances
  // separate from the strict API/processing comparison and absolute deadlines.
  return /\.(?:section|stage)\.\d+$|\.(?:json|create)$/.test(id) ? 150 : 350
}

async function measure<T>(
  id: string,
  budget: number,
  action: () => Promise<T>,
  contract: (value: T) => unknown = () => 'ok',
  count = samples,
  prepare?: () => Promise<void>,
): Promise<void> {
  const values: number[] = []
  let expected: string | undefined
  try {
    // Warm-up is separate from the measured repetitions and still validates data.
    for (let i = -1; i < count; i++) {
      if (prepare) await prepare()
      const started = performance.now()
      const value = await action()
      const elapsed = performance.now() - started
      const current = digest(contract(value))
      if (expected !== undefined && current !== expected) throw new Error('wrong_result')
      expected = current
      if (i >= 0) values.push(Math.round(elapsed * 1000) / 1000)
      if (i >= 0 && elapsed > budget) throw new Error('time_budget')
    }
    output.push({
      id,
      budget_ms: budget,
      noise_ms: timingNoise(id),
      samples_ms: values,
      contract: expected,
    })
  } catch (error: unknown) {
    diagnostics.push({
      case: id,
      message: String(error),
      stack: error instanceof Error ? error.stack : undefined,
    })
    output.push({
      id,
      budget_ms: budget,
      samples_ms: values.length ? values : [budget],
      error: finiteError(error),
    })
  }
  const error = output.at(-1)?.error
  console.log(JSON.stringify({ case: id, passed: !error, ...(error ? { error } : {}) }))
  // Do not spend minutes opening children of an unavailable parent page.
  // The finally block retains the original diagnostic and partial coverage;
  // an incomplete run can never replace the complete reference.
  if (error) throw new Error(error)
}

function listContract(body: ListBody): {
  has_items: boolean
  paginated: boolean
} {
  if (!Array.isArray(body?.items) || !Number.isInteger(body.total) || body.total < 0)
    throw new Error('wrong_result')
  if (body.total > 0 && body.items.length === 0) throw new Error('empty_result')
  return {
    has_items: body.items.length > 0,
    paginated: typeof body.limit === 'number',
  }
}

function searchContract(wanted: number | string) {
  return (body: ListBody) => {
    listContract(body)
    if (!body.items.some((item) => String(item.id) === String(wanted)))
      throw new Error('empty_result')
    return {
      total: body.total,
      items: body.items.map((item) => [item.id, item.type]),
    }
  }
}

async function discover(workspaceRoot: string): Promise<DiscoveredEntities> {
  const db = new Client({
    connectionString: process.env.PERFORMANCE_DATABASE_URL,
    statement_timeout: 30_000,
  })
  db.on('error', () => {})
  try {
    await db.connect()
    const works = (
      await db.query<WorkRow>(`WITH ids AS MATERIALIZED(SELECT DISTINCT work_id FROM aiosources.aio_matches WHERE status='matched' AND work_id IS NOT NULL)
      SELECT DISTINCT ON(w.media_type) w.id,w.media_type,w.imdb_id,w.tmdb_id,w.openlibrary_id,
      COALESCE(NULLIF(w.display_title,''),w.book_data->>'title',t.title) AS title
      FROM ids JOIN aiosources.aio_works w ON w.id=ids.work_id
      LEFT JOIN LATERAL(SELECT title FROM aiosources.aio_titles WHERE work_id=w.id ORDER BY title LIMIT 1)t ON true
      WHERE NOT w.adult ORDER BY w.media_type,w.id`)
    ).rows
    const result: DiscoveredEntities = {
      works,
      sources: (
        await db.query<SourceRow>(
          `SELECT DISTINCT provider_id FROM aiosources.runs WHERE config->>'id'<>'' ORDER BY provider_id`,
        )
      ).rows,
      runs: (
        await db.query<RunRow>(`SELECT id FROM aiosources.runs ORDER BY pages DESC,id LIMIT 2`)
      ).rows,
      operations: (
        await db.query<OperationRow>(
          `SELECT DISTINCT ON(kind,service) id,kind,service FROM aiosources.operation_runs ORDER BY kind,service,created_at DESC`,
        )
      ).rows,
      torrent: (
        await db.query<TorrentRow>(
          `SELECT occurrence_id,fields->>'title' AS title,fields->>'info_hash' AS hash FROM aiosources.torrents WHERE length(fields->>'title') BETWEEN 2 AND 500 ORDER BY provider_id,source_id LIMIT 1`,
        )
      ).rows[0],
      raw: (
        await db.query<RawRow>(`SELECT id FROM aiosources.raw_records ORDER BY id DESC LIMIT 1`)
      ).rows[0],
    }
    await fs.writeFile(path.join(workspaceRoot, 'entities-private.json'), JSON.stringify(result), {
      mode: 0o600,
    })
    return result
  } finally {
    await db.end()
  }
}

let browser: Playwright.Browser | undefined
let api: Playwright.APIRequestContext | undefined
try {
  const entities = await discover(root)
  const apiClient = await request.newContext({
    baseURL: origin,
    timeout: 12_000,
    extraHTTPHeaders: { Origin: origin },
  })
  api = apiClient
  let login: Playwright.APIResponse
  try {
    login = await apiClient.post('/api/login', {
      data: { password: process.env.PERFORMANCE_ADMIN_PASSWORD },
    })
  } catch {
    throw new Error('Private benchmark sign-in failed')
  }
  if (login.status() !== 200) throw new Error('Private benchmark sign-in failed')
  const session = (await (await apiClient.get('/api/session')).json()) as {
    csrf_token: string
  }
  const headers = { 'X-CSRF-Token': session.csrf_token }
  const get = async <T = Record<string, unknown>,>(
    route: string,
    extra: Parameters<Playwright.APIRequestContext['get']>[1] = {},
  ): Promise<T> => {
    const response = await apiClient.get(route, { timeout: 12_000, ...extra })
    if (response.status() !== 200) throw new Error('http_' + response.status())
    return (await response.json()) as T
  }
  const q = (text: string | number): string => encodeURIComponent(text)
  const selections = new Map<number | string, DetailBody['selection']>()
  // Connection credentials remain private inside the disposable workspace.
  const credentialsPath = path.join(root, 'connections-private.json')
  let credentials: StoredCredentials
  try {
    credentials = JSON.parse(await fs.readFile(credentialsPath, 'utf8')) as StoredCredentials
  } catch {
    credentials = {}
  }
  for (const [kind, endpoint] of [
    ['stremio', '/api/stremio/connections'],
    ['torznab', '/api/torznab/endpoints'],
  ] as const) {
    if (!credentials[kind]) {
      const response = await apiClient.post(endpoint, {
        headers,
        data: {
          name: 'Local performance fixture',
          scope: 'all',
          enabled: true,
          requests_per_minute: 0,
          max_concurrent_downloads: 0,
          ...(kind === 'stremio'
            ? {
                stream_preferences: {
                  services: ['direct'],
                  skip_cache_check: true,
                },
              }
            : {}),
        },
      })
      if (response.status() !== 201) throw new Error('Could not prepare local access')
      credentials[kind] = (await response.json()) as CredentialEntry
    }
  }
  const stremio = credentials.stremio
  const torznab = credentials.torznab
  if (!stremio || !torznab) throw new Error('Could not prepare local access')
  await fs.writeFile(credentialsPath, JSON.stringify(credentials), {
    mode: 0o600,
  })
  const stremioToken = 's1.' + stremio.share.id + '.' + stremio.password
  // Seed the connection's history before comparing read-only directory paths.
  await get(`/stremio/${stremioToken}/manifest.json`)
  const apiCases: ReadonlyArray<readonly [string, string]> = [
    ['sources.definitions', '/api/providers'],
    ['sources.statistics', '/api/source-torrent-stats'],
    ['sources.execution', '/api/settings/collections'],
    ['sources.history', '/api/runs?source_kind=source'],
    ['remotes.history', '/api/runs?source_kind=remote'],
    ['torrents.list', '/api/torrents'],
    ['videos.books.information', '/api/aiosources/information'],
    ['metadata.controls', '/api/aiosources/controls'],
    ['identification.list', '/api/aiosources/matches'],
    ['identification.statistics', '/api/aiosources'],
    ['identification.matched', '/api/aiosources/matches?status=matched'],
    ['identification.pending', '/api/aiosources/matches?status=pending'],
    ['metadata.history', '/api/operations?group=metadata'],
    ['debrid.statistics', '/api/debrid/statistics'],
    ['debrid.history', '/api/operations?group=debrid'],
    ['stremio.statistics', '/api/stremio/statistics'],
    ['stremio.history', '/api/stremio/requests'],
    ['stremio.accesses', '/api/stremio/connections'],
    ['torznab.accesses', '/api/torznab/endpoints'],
    ['sharing.accesses', '/api/shares'],
    ['security.secrets', '/api/secrets'],
    ['security.limits', '/api/settings/runtime/security'],
    ['security.sessions', '/api/security/sessions'],
    ['network.settings', '/api/settings/network'],
    ['public.settings', '/api/public-access'],
    ['storage.statistics', '/api/system-health'],
    ['storage.data', '/api/settings/storage'],
    ['storage.indexes', '/api/settings/storage/indexes'],
    ['storage.retention', '/api/settings/storage/retention'],
    ['runtime.settings', '/api/settings/runtime/history'],
    ['logs.list', '/api/logs'],
  ]
  for (const [id, route] of apiCases) {
    await measure(
      'api.' + id,
      id === 'identification.matched'
        ? 15_000
        : ['sources.statistics', 'identification.statistics'].includes(id)
          ? 10_000
          : 5000,
      () =>
        get<Record<string, unknown>>(route, {
          timeout: id === 'identification.matched' ? 20_000 : 12_000,
        }),
      (body) =>
        typeof body?.total === 'number'
          ? listContract(body as unknown as ListBody)
          : { keys: Object.keys(body).sort() },
    )
  }
  for (const type of ['movie', 'tv', 'book'] as const) {
    const work = entities.works.find((item) => item.media_type === type)
    if (!work?.title) {
      output.push({
        id: 'api.search.' + type,
        budget_ms: 5000,
        samples_ms: [0],
        error: 'missing_fixture',
      })
      continue
    }
    const types = type === 'book' ? 'book,ebook,audiobook' : type
    const query = work.title.slice(0, 500)
    const fragment = query.split(/[\s.:-]+/).sort((a, b) => b.length - a.length)[0] ?? query
    for (const [kind, text] of [
      ['title', query],
      ['fragment', fragment],
    ] as const)
      await measure(
        `api.search.${type}.${kind}`,
        5000,
        () => get<ListBody>(`/api/catalog/search?q=${q(text)}&type=${types}`),
        (body) => {
          listContract(body)
          if (!body.items.length) throw new Error('empty_result')
          return {
            total: body.total,
            items: body.items.map((item) => [item.id, item.type]),
          }
        },
      )
    const identifier = work.openlibrary_id || work.imdb_id || work.tmdb_id
    if (identifier)
      await measure(
        `api.search.${type}.identifier`,
        5000,
        () => get<ListBody>(`/api/catalog/search?q=${q(identifier)}&type=${types}`),
        searchContract(work.id),
      )
    const detail = await get<DetailBody>('/api/catalog/' + work.id)
    selections.set(work.id, detail.selection)
    await measure(
      `api.search.${type}.detail`,
      5000,
      () => get<DetailBody>('/api/catalog/' + work.id),
      (body) => {
        if (String(body.id) !== String(work.id)) throw new Error('wrong_result')
        return [body.id, body.type]
      },
    )
    const selection =
      type === 'tv'
        ? '?' +
          new URLSearchParams(
            Object.entries(detail.selection ?? {}).map(([k, v]) => [k, String(v)]),
          )
        : ''
    await measure(
      `api.search.${type}.releases`,
      5000,
      () => get<ListBody>(`/api/catalog/${work.id}/releases${selection}`),
      (body) => {
        listContract(body)
        if (!body.items.length) throw new Error('empty_result')
        return body.items.map((item) => [item.occurrence_id, item.size])
      },
    )
  }
  if (entities.torrent) {
    const title = entities.torrent.title
    await measure(
      'api.search.direct',
      5000,
      () => get<ListBody>('/api/catalog/torrents?q=' + q(title)),
      (body) => {
        listContract(body)
        if (!body.items.length) throw new Error('empty_result')
        return body.items.map((item) => [item.occurrence_id, item.size])
      },
    )
    await measure(
      'api.torrents.query',
      5000,
      () => get<ListBody>('/api/torrents?q=' + q(title)),
      (body) => {
        listContract(body)
        if (!body.items.length) throw new Error('empty_result')
        return body.items.map((item) => item.occurrence_id)
      },
    )
    await measure(
      'api.identification.query',
      5000,
      () => get<ListBody>('/api/aiosources/matches?q=' + q(title)),
      (body) => {
        listContract(body)
        if (!body.items.length) throw new Error('empty_result')
        return body.items.map((item) => item.occurrence_id ?? item.id)
      },
    )
  }
  if (entities.raw) {
    const rawId = entities.raw.id
    await measure(
      'api.sources.record_detail',
      5000,
      () => get<DetailBody>('/api/raw/' + rawId),
      (body) => {
        if (String(body.id) !== String(rawId) && String(body.record?.id) !== String(rawId))
          throw new Error('wrong_result')
        return 'record'
      },
    )
  }
  for (const [index, run] of entities.runs.entries()) {
    for (const suffix of ['', '/events', '/changes'])
      await measure(
        `api.sources.run${index}.${suffix.slice(1) || 'detail'}`,
        5000,
        () => get<Record<string, unknown>>(`/api/runs/${q(run.id)}${suffix}`),
        (body) =>
          typeof body.total === 'number'
            ? listContract(body as unknown as ListBody)
            : { keys: Object.keys(body).sort() },
      )
    await measure(
      `api.sources.run${index}.records`,
      5000,
      () => get<ListBody>('/api/raw?run=' + q(run.id)),
      listContract,
    )
  }
  for (const [index, operation] of entities.operations.entries())
    for (const suffix of ['', '/events'])
      await measure(
        `api.operations.${index}.${suffix.slice(1) || 'detail'}`,
        5000,
        () => get<Record<string, unknown>>('/api/operations/' + q(operation.id) + suffix),
        (body) =>
          typeof body.total === 'number'
            ? listContract(body as unknown as ListBody)
            : { keys: Object.keys(body).sort() },
      )

  await measure(
    'api.stremio.manifest',
    3000,
    () => get<{ id: string; resources: unknown }>(`/stremio/${stremioToken}/manifest.json`),
    (body) => ({ id: body.id, resources: body.resources }),
  )
  for (const work of entities.works.filter(
    (item) => item.media_type === 'movie' || item.media_type === 'tv',
  )) {
    let id = work.imdb_id || 'tmdb:' + work.tmdb_id
    const type = work.media_type === 'tv' ? 'series' : 'movie'
    if (type === 'series') {
      const selection = selections.get(work.id)
      if (!Number.isInteger(selection?.season) || !Number.isInteger(selection?.episode))
        throw new Error('missing_fixture')
      id += ':' + selection?.season + ':' + selection?.episode
    }
    await measure(
      'api.stremio.' + work.media_type,
      5000,
      () =>
        get<{ streams: StreamEntry[] }>(`/stremio/${stremioToken}/stream/${type}/${q(id)}.json`),
      (body) => {
        if (!Array.isArray(body.streams)) throw new Error('wrong_result')
        return body.streams.map((stream) => [
          stream.infoHash,
          stream.fileIdx,
          stream.behaviorHints?.videoSize,
        ])
      },
    )
  }
  const endpoint = '/torznab/' + torznab.share.id + '/api'
  for (const mode of ['caps', 'search', 'movie', 'tvsearch', 'book']) {
    await measure(
      'api.torznab.' + mode,
      ['movie', 'tvsearch', 'book'].includes(mode) ? 20_000 : 5000,
      async () => {
        const response = await apiClient.get(endpoint, {
          params: { apikey: torznab.password, t: mode, limit: 50 },
          timeout: 25_000,
        })
        if (response.status() !== 200) throw new Error('http_' + response.status())
        const text = await response.text()
        if (!(mode === 'caps' ? /<caps[\s>]/.test(text) : text.includes('<rss')))
          throw new Error('wrong_result')
        return { items: (text.match(/<item>/g) ?? []).length }
      },
      (value) => value,
    )
  }

  const publicAccess = await get<Record<string, boolean>>('/api/public-access')
  if (
    !['enabled', 'search_enabled', 'stremio_enabled', 'torznab_enabled', 'catalog_enabled'].every(
      (key) => publicAccess[key],
    )
  )
    throw new Error('The isolated public interface fixture is incomplete')
  await measure(
    'api.public.configuration',
    3000,
    () => get<Record<string, boolean>>('/api/public/config'),
    (body) => ({
      enabled: body.enabled,
      search: body.search_enabled,
      stremio: body.stremio_enabled,
      torznab: body.torznab_enabled,
      sharing: body.catalog_enabled,
    }),
  )

  const storageState = await apiClient.storageState()
  const browserInstance = await chromium.launch({ headless: true })
  browser = browserInstance
  for (const width of [390, 1440]) {
    let context: Playwright.BrowserContext | undefined
    let page: Playwright.Page | undefined
    const contextOptions: Playwright.BrowserContextOptions = {
      baseURL: origin,
      storageState,
      viewport: { width, height: 1100 },
      locale: 'en-US',
      timezoneId: 'UTC',
      serviceWorkers: 'block',
      acceptDownloads: false,
    }
    let pending = new Set<Playwright.Request>()
    let changed = 0
    let requestFailure = false
    let pageFailure = false
    let badResponse = false
    const currentPage = (): Playwright.Page => {
      if (!page) throw new Error('browser_error')
      return page
    }
    async function resetPage(): Promise<void> {
      // Isolate each document navigation, then keep its optional controls in
      // the final document's context. Repeated full reloads in one intercepted
      // Chromium context can queue fetches before they ever reach the server.
      await context?.close()
      pending = new Set()
      requestFailure = pageFailure = badResponse = false
      const nextContext = await browserInstance.newContext(contextOptions)
      context = nextContext
      await nextContext.route('**/*', (route) => {
        const url = new URL(route.request().url())
        return url.origin === origin || ['data:', 'blob:'].includes(url.protocol)
          ? route.continue()
          : route.abort('blockedbyclient')
      })
      const nextPage = await nextContext.newPage()
      page = nextPage
      nextPage.on('pageerror', () => {
        pageFailure = true
      })
      nextPage.on('request', (r) => {
        if (
          r.url().startsWith(origin + '/api/') &&
          r.resourceType() !== 'eventsource' &&
          new URL(r.url()).pathname !== '/api/events'
        ) {
          pending.add(r)
          changed = performance.now()
        }
      })
      nextPage.on('requestfinished', (r) => {
        if (pending.delete(r)) changed = performance.now()
      })
      nextPage.on('requestfailed', (r) => {
        if (pending.delete(r)) {
          changed = performance.now()
          if (!r.failure()?.errorText.includes('ERR_ABORTED')) requestFailure = true
        }
      })
      nextPage.on('response', (response) => {
        // Ignore replies from the document that a navigation just replaced.
        if (pending.has(response.request()) && response.status() >= 400) badResponse = true
      })
    }
    async function ready(): Promise<void> {
      const activePage = currentPage()
      const until = performance.now() + 12_000
      for (;;) {
        if (pageFailure) throw new Error('browser_error')
        if (requestFailure) throw new Error('request_failed')
        if (badResponse) throw new Error('rendering_error')
        const loading = await activePage
          .locator('main [data-slot="skeleton"]:visible,main [aria-busy="true"]:visible')
          .count()
        if (!loading && pending.size === 0 && performance.now() - changed > 100) break
        if (performance.now() > until) {
          // Probe through a separate HTTP client: queued browser requests and
          // a slow backend require different diagnoses. Retain no response body.
          const probes: Array<Record<string, unknown>> = []
          for (const req of [...pending].slice(0, 3)) {
            if (req.method() !== 'GET') continue
            const reqPath = new URL(req.url()).pathname
            const started = performance.now()
            try {
              const response = await apiClient.get(reqPath, {
                timeout: 2000,
                maxRedirects: 0,
              })
              probes.push({
                path: reqPath,
                status: response.status(),
                elapsed_ms: Math.round(performance.now() - started),
              })
            } catch {
              probes.push({ path: reqPath, error: 'probe_timeout' })
            }
          }
          diagnostics.push({
            case: 'browser.readiness',
            loading,
            probes,
            pending: [...pending].map((r) => ({
              path: new URL(r.url()).pathname,
              type: r.resourceType(),
              timing: r.timing(),
            })),
          })
          throw new Error('readiness')
        }
        await activePage.waitForTimeout(30)
      }
      if ((await activePage.getByRole('heading', { level: 1, includeHidden: true }).count()) !== 1)
        throw new Error('rendering_error')
      if (!(await activePage.evaluate(() => document.documentElement.scrollWidth <= innerWidth)))
        throw new Error('rendering_error')
      await activePage.evaluate(() => document.fonts.ready)
    }
    async function navigate(route: string): Promise<void> {
      const activePage = currentPage()
      pending.clear()
      requestFailure = pageFailure = badResponse = false
      changed = performance.now()
      await activePage.goto(route, {
        waitUntil: 'domcontentloaded',
        timeout: 15_000,
      })
      await ready()
    }
    let nextDetail = 0
    async function sections(scope: Playwright.Locator, id: string): Promise<void> {
      let count = 0
      const unvisited = scope.locator('details:visible:not([data-perf-visited])')
      while (await unvisited.count()) {
        if (count >= 100) throw new Error('rendering_error')
        // Locators are live. Marking a section removes it from the unvisited
        // set, so keep a stable selector for every repetition of this case.
        const key = String(nextDetail++)
        await unvisited
          .first()
          .evaluate((node, attrKey) => node.setAttribute('data-perf-visited', attrKey), key)
        const detail = scope.locator(`details[data-perf-visited="${key}"]`)
        const summary = detail.locator(':scope > summary')
        await measure(
          `${id}.section.${count++}`,
          1500,
          async () => {
            if ((await detail.getAttribute('open')) !== null)
              await summary.click({ position: { x: 8, y: 12 } })
            await summary.click({ position: { x: 8, y: 12 } })
            await ready()
            if ((await detail.getAttribute('open')) === null) throw new Error('rendering_error')
          },
          () => 'open',
          3,
        )
      }
    }
    const pages: Array<readonly [string, string]> = [
      ...applicationPages,
      ...entities.works.map(
        (work) => ['search.detail.' + work.media_type, '/browse/search/' + work.id] as const,
      ),
      ...entities.runs.map(
        (run, index) =>
          ['sources.run.' + index, '/sources/indexers/torrents/history/' + q(run.id)] as const,
      ),
      ...entities.sources.map(
        (source, index) =>
          [
            'sources.editor.' + index,
            '/sources/indexers/torrents/settings/' + q(source.provider_id),
          ] as const,
      ),
    ]
    for (const [id, route] of pages) {
      await measure(
        `browser.${width}.${id}`,
        [
          'sources.statistics',
          'files.statistics',
          'identification.statistics',
          'identification.results',
        ].includes(id)
          ? 10_000
          : 5000,
        async () => {
          await navigate(route)
          return {
            heading: await currentPage().getByRole('heading', { level: 1 }).textContent(),
          }
        },
        () => 'ready',
        samples,
        resetPage,
      )
      await sections(currentPage().locator('main'), `browser.${width}.${id}`)
      if (id.startsWith('sources.editor.')) {
        const tabs = currentPage()
          .getByRole('tablist', {
            name: 'Source configuration stages',
            exact: true,
          })
          .getByRole('tab')
        for (let index = 0; index < (await tabs.count()); index++) {
          await measure(
            `browser.${width}.${id}.stage.${index}`,
            1500,
            async () => {
              await tabs.nth(index).click()
              await ready()
              if ((await tabs.nth(index).getAttribute('aria-selected')) !== 'true')
                throw new Error('rendering_error')
            },
            () => 'ready',
            3,
          )
          await sections(
            currentPage().getByRole('tabpanel'),
            `browser.${width}.${id}.stage.${index}`,
          )
        }
        await measure(
          `browser.${width}.${id}.json`,
          1500,
          async () => {
            const activePage = currentPage()
            await activePage.getByRole('button', { name: 'JSON', exact: true }).click()
            await ready()
            await activePage.getByRole('button', { name: 'Visual stages', exact: true }).click()
            await ready()
          },
          () => 'ready',
          3,
        )
      }
    }
    for (const [id, route, button] of [
      ['stremio.create', '/connections/stremio/settings', 'Create access'],
      ['torznab.create', '/connections/torznab', 'Create access'],
      ['sharing.create', '/connections/shared-catalogs/settings', 'Create share'],
      ['remotes.create', '/sources/remote-catalogs/settings', 'Add remote catalog'],
      ['network.create', '/administration/network/outgoing/proxies', 'Add proxy'],
      ['security.create', '/administration/security/secrets', 'Create secret'],
    ] as const) {
      await resetPage()
      await navigate(route)
      const activePage = currentPage()
      await measure(
        `browser.${width}.${id}`,
        1500,
        async () => {
          await activePage.getByRole('button', { name: button, exact: true }).click()
          try {
            await activePage.locator('[data-slot="dialog-content"][role="dialog"]').waitFor()
            await ready()
          } finally {
            await activePage.keyboard.press('Escape')
            await activePage
              .locator('[data-slot="dialog-content"][role="dialog"]')
              .waitFor({ state: 'hidden' })
          }
        },
        () => 'ready',
        3,
      )
      await activePage.getByRole('button', { name: button, exact: true }).click()
      await activePage.locator('[data-slot="dialog-content"][role="dialog"]').waitFor()
      await sections(
        activePage.locator('[data-slot="dialog-content"][role="dialog"]'),
        `browser.${width}.${id}`,
      )
      await activePage.keyboard.press('Escape')
    }
    await context?.close()
    for (const [id, route] of [
      ['stremio', '/public/connections/stremio'],
      ['torznab', '/public/connections/torznab'],
      ['sharing', '/public/connections/shared-catalogs'],
      ['search', '/public/browse/search'],
    ] as const) {
      const visitor = await browserInstance.newContext({
        baseURL: origin,
        viewport: { width, height: 1100 },
        locale: 'en-US',
        serviceWorkers: 'block',
      })
      await visitor.route('**/*', (routeObj) =>
        new URL(routeObj.request().url()).origin === origin
          ? routeObj.continue()
          : routeObj.abort('blockedbyclient'),
      )
      const publicPage = await visitor.newPage()
      let publicPageFailure = false
      let publicRequestFailure = false
      let publicBadResponse = false
      publicPage.on('pageerror', () => {
        publicPageFailure = true
      })
      publicPage.on('requestfailed', () => {
        publicRequestFailure = true
      })
      publicPage.on('response', (response) => {
        if (response.status() >= 400) publicBadResponse = true
      })
      await measure(
        `browser.${width}.public.${id}`,
        4000,
        async () => {
          publicPageFailure = publicRequestFailure = publicBadResponse = false
          await publicPage.goto(route, { waitUntil: 'networkidle' })
          if (publicPageFailure || publicRequestFailure || publicBadResponse)
            throw new Error('rendering_error')
          if ((await publicPage.getByRole('heading', { level: 1 }).count()) !== 1)
            throw new Error('rendering_error')
          if (
            !(await publicPage.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
          )
            throw new Error('rendering_error')
        },
        () => 'ready',
        3,
      )
      await visitor.close()
    }
  }
} catch (error: unknown) {
  diagnostics.push({
    case: 'suite.setup',
    message: String(error),
    stack: error instanceof Error ? error.stack : undefined,
  })
  output.push({
    id: 'suite.setup',
    budget_ms: 1,
    samples_ms: [0],
    error: 'operation_failed',
  })
  process.exitCode = 1
} finally {
  await browser?.close()
  await api?.dispose()
  await fs.writeFile(path.join(root, 'measurements-private.json'), JSON.stringify(output), {
    mode: 0o600,
  })
  await fs.writeFile(path.join(root, 'diagnostics-private.json'), JSON.stringify(diagnostics), {
    mode: 0o600,
  })
}
