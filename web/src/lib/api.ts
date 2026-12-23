import { downloadBlob } from './browser-download.ts'
import { refreshInterval } from './browser-preferences.ts'
import { parseNDJSONChunk } from './ndjson.ts'
import { QUERY_KEYS, ALL_DATA_QUERY_KEYS, liveInvalidationKeys } from './query-keys.ts'
import { QueryClient } from '@tanstack/react-query'

export class ApiError extends Error {
  status: number
  details: string[]
  code?: string
  retryAfter?: number
  constructor(
    status: number,
    message: string,
    details: string[] = [],
    code?: string,
    retryAfter?: number,
  ) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.details = details
    this.code = code
    this.retryAfter = retryAfter
  }
}

// Transport failures are distinct from invalid responses and validation errors.
// The console shares service failures in its notification area; field and
// conflict errors remain beside the form that needs attention.
export class ConnectionError extends ApiError {
  constructor(message: string) {
    super(0, message)
    this.name = 'ConnectionError'
  }
}

let csrfToken: string | undefined
export function setCSRF(token?: string) {
  csrfToken = token
}

export function expireSession() {
  setCSRF()
  window.dispatchEvent(new Event('session-expired'))
}

export function retryRead(count: number, error: unknown) {
  if (count >= 1 || (error instanceof Error && error.name === 'AbortError')) return false
  return (
    !(error instanceof ApiError) ||
    error.status === 0 ||
    error.status === 408 ||
    error.status === 429 ||
    error.status >= 500
  )
}

export function retryReadDelay(attempt: number, error: unknown): number {
  if (error instanceof ApiError && error.retryAfter !== undefined) {
    return Math.min(error.retryAfter * 1000, 60_000)
  }
  return Math.min(1000 * 2 ** attempt, 30_000)
}

export const AUTO_REFRESH_INTERVAL = () => refreshInterval('ordinary')
export const LIVE_REFRESH_INTERVAL = () => refreshInterval('live')
export const COLLECTION_REFRESH_INTERVAL = () => refreshInterval('statistics')

export const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 15_000,
      refetchInterval: AUTO_REFRESH_INTERVAL,
      refetchOnWindowFocus: true,
      retry: retryRead,
      retryDelay: retryReadDelay,
    },
    mutations: { retry: false },
  },
})

// Provider credentials and request timeouts can also produce 401 responses.
// Confirm cookie expiry once for concurrent requests before changing the shell.
let sessionCheck: Promise<void> | undefined
function checkSessionExpiry() {
  if (sessionCheck) return sessionCheck
  const previous = queryClient.getQueryData(QUERY_KEYS.session)
  const previousCSRF = csrfToken
  sessionCheck = (async () => {
    try {
      const response = await fetch('/api/session', {
        credentials: 'same-origin',
        cache: 'no-store',
        signal: AbortSignal.timeout(5000),
      })
      if (!response.ok) return
      const value: unknown = await response.json()
      if (
        value &&
        typeof value === 'object' &&
        'authenticated' in value &&
        value.authenticated === false &&
        queryClient.getQueryData(QUERY_KEYS.session) === previous &&
        csrfToken === previousCSRF
      ) {
        expireSession()
      }
    } catch {
      /* An unavailable session store is not an expired session. */
    }
  })().finally(() => {
    sessionCheck = undefined
  })
  return sessionCheck
}

function assertApiPath(path: string) {
  if (!path.startsWith('/') || path.startsWith('//')) {
    throw new ApiError(0, 'Invalid API request path.')
  }
}

function parseErrorPayload(value: unknown): {
  error?: string
  details?: string[]
  code?: string
} {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {}
  const fields = value as Record<string, unknown>
  return {
    error: typeof fields.error === 'string' ? fields.error : undefined,
    code: typeof fields.code === 'string' ? fields.code : undefined,
    details: Array.isArray(fields.details)
      ? fields.details.filter((item): item is string => typeof item === 'string')
      : [],
  }
}

function parseRetryAfter(header: string | null): number | undefined {
  const trimmed = header?.trim()
  if (!trimmed) return undefined
  if (/^\d+$/.test(trimmed)) {
    const seconds = Number(trimmed)
    return Number.isFinite(seconds) && seconds >= 0 ? seconds : undefined
  }
  const parsed = Date.parse(trimmed)
  if (!Number.isFinite(parsed)) return undefined
  return Math.max(0, Math.ceil((parsed - Date.now()) / 1000))
}

function buildApiError(
  path: string,
  status: number,
  payload: { error?: string; details?: string[]; code?: string },
  retryAfter?: number,
): ApiError {
  if (
    status === 401 &&
    path !== '/login' &&
    path !== '/trusted/login' &&
    !path.startsWith('/public/')
  ) {
    void checkSessionExpiry()
  }
  if (status === 403 && !path.startsWith('/public/')) {
    void queryClient.invalidateQueries({ queryKey: QUERY_KEYS.session })
  }
  const fallback =
    status === 403
      ? path.startsWith('/public/')
        ? 'Access to this resource is not allowed.'
        : 'The security session must be refreshed. Try again after refreshing.'
      : `The request failed (HTTP ${status}).`
  return new ApiError(
    status,
    payload.error || fallback,
    payload.details ?? [],
    payload.code,
    retryAfter,
  )
}

async function checkedResponse(path: string, init: RequestInit = {}) {
  assertApiPath(path)
  const method = (init.method ?? 'GET').toUpperCase()
  const headers = new Headers(init.headers)
  if (init.body && !headers.has('Content-Type')) headers.set('Content-Type', 'application/json')
  if (!['GET', 'HEAD'].includes(method) && csrfToken) headers.set('X-CSRF-Token', csrfToken)
  let response: Response
  try {
    response = await fetch(`/api${path}`, { ...init, credentials: 'same-origin', headers })
  } catch (error) {
    if (error instanceof Error && error.name === 'AbortError') throw error
    throw new ConnectionError('The server is unreachable. Check your connection and try again.')
  }
  if (!response.ok) {
    let payload: { error?: string; details?: string[]; code?: string } = {}
    try {
      payload = parseErrorPayload(await response.json())
    } catch (error) {
      if (error instanceof Error && error.name === 'AbortError') throw error
      /* A proxy may return a non-JSON error. */
    }
    throw buildApiError(
      path,
      response.status,
      payload,
      parseRetryAfter(response.headers.get('Retry-After')),
    )
  }
  return response
}

export async function api<T>(
  path: string,
  init?: RequestInit,
  decode?: (text: string) => T,
): Promise<T> {
  const response = await checkedResponse(path, init)
  if (response.status === 204) return undefined as T
  const text = await readBody(() => response.text())
  if (decode) return decode(text)
  try {
    return JSON.parse(text) as T
  } catch {
    throw new ApiError(0, 'The server returned an invalid response. Try refreshing the page.')
  }
}

export async function apiStreamNDJSON<T>(
  path: string,
  init: RequestInit,
  onMessage: (value: T) => void,
): Promise<void> {
  const response = await checkedResponse(path, init)
  const emitLines = (lines: string[]) => {
    for (const line of lines) {
      let parsed: T
      try {
        parsed = JSON.parse(line) as T
      } catch {
        continue
      }
      onMessage(parsed)
    }
  }
  if (!response.body) {
    const text = await readBody(() => response.text())
    const { lines, remainder } = parseNDJSONChunk('', text)
    emitLines(lines)
    if (remainder.trim()) emitLines([remainder.trim()])
    return
  }
  const reader = response.body.getReader()
  const decoder = new TextDecoder()
  let buffer = ''
  try {
    for (;;) {
      const { value, done } = await readBody(() => reader.read())
      if (done) break
      const chunk = decoder.decode(value, { stream: true })
      const parsed = parseNDJSONChunk(buffer, chunk)
      buffer = parsed.remainder
      emitLines(parsed.lines)
    }
    const tail = decoder.decode()
    const parsed = parseNDJSONChunk(buffer, tail)
    emitLines(parsed.lines)
    if (parsed.remainder.trim()) emitLines([parsed.remainder.trim()])
  } finally {
    reader.releaseLock()
  }
}

async function readBody<T>(read: () => Promise<T>): Promise<T> {
  try {
    return await read()
  } catch (error) {
    if (error instanceof Error && error.name === 'AbortError') throw error
    throw new ConnectionError(
      'The server response was interrupted. Check your connection and try again.',
    )
  }
}

export async function rawPage(id: string, signal?: AbortSignal) {
  const response = await checkedResponse(`/pages/${encodeURIComponent(id)}/download`, { signal })
  const bytes = await readBody(() => response.arrayBuffer())
  return {
    text: new TextDecoder().decode(bytes),
    byteLength: bytes.byteLength,
    contentType: response.headers.get('Content-Type') ?? '',
  }
}

export function uploadBinary<T>(
  path: string,
  file: Blob,
  options: {
    headers?: Record<string, string>
    onProgress?: (loaded: number, total: number) => void
    signal?: AbortSignal
  } = {},
): Promise<T> {
  try {
    assertApiPath(path)
  } catch (error) {
    return Promise.reject(error)
  }
  return new Promise<T>((resolve, reject) => {
    const xhr = new XMLHttpRequest()
    const abort = () => xhr.abort()
    if (options.signal?.aborted) {
      reject(new DOMException('Aborted', 'AbortError'))
      return
    }
    options.signal?.addEventListener('abort', abort, { once: true })
    const cleanup = () => options.signal?.removeEventListener('abort', abort)

    xhr.open('POST', `/api${path}`, true)
    xhr.withCredentials = true
    xhr.setRequestHeader('Content-Type', 'application/octet-stream')
    if (csrfToken) xhr.setRequestHeader('X-CSRF-Token', csrfToken)
    if (options.headers) {
      for (const [key, value] of Object.entries(options.headers)) {
        xhr.setRequestHeader(key, value)
      }
    }
    xhr.upload.onprogress = (event) => {
      if (event.lengthComputable) options.onProgress?.(event.loaded, event.total)
    }
    xhr.onabort = () => {
      cleanup()
      reject(new DOMException('Aborted', 'AbortError'))
    }
    xhr.onerror = () => {
      cleanup()
      reject(new ConnectionError('The server is unreachable. Check your connection and try again.'))
    }
    xhr.onload = () => {
      cleanup()
      const status = xhr.status
      const text = xhr.responseText ?? ''
      if (status < 200 || status >= 300) {
        let payload: { error?: string; details?: string[]; code?: string } = {}
        try {
          payload = parseErrorPayload(JSON.parse(text))
        } catch {
          /* A proxy may return a non-JSON error. */
        }
        reject(
          buildApiError(
            path,
            status,
            payload,
            parseRetryAfter(xhr.getResponseHeader('Retry-After')),
          ),
        )
        return
      }
      if (status === 204) {
        resolve(undefined as T)
        return
      }
      try {
        resolve(JSON.parse(text) as T)
      } catch {
        reject(new ApiError(0, 'The server returned an invalid response. Try refreshing the page.'))
      }
    }
    xhr.send(file)
  })
}

export async function downloadBytes(path: string, filename: string) {
  const response = await checkedResponse(path)
  const bytes = await readBody(() => response.arrayBuffer())
  downloadBlob(new Blob([bytes], { type: 'application/octet-stream' }), filename)
}

export function params(values: Record<string, string | number | undefined>) {
  const query = new URLSearchParams()
  for (const [key, value] of Object.entries(values))
    if (value !== undefined && value !== '') query.set(key, String(value))
  return query.toString()
}

async function invalidateData(cancelRefetch: boolean, kinds?: Iterable<string>) {
  const keys = cancelRefetch ? ALL_DATA_QUERY_KEYS : liveInvalidationKeys(kinds)
  await Promise.all(
    keys.map((key) =>
      queryClient.invalidateQueries(
        {
          queryKey: [key],
          predicate: (query) => {
            // An open identification review holds explicit conflict-resolution state
            // keyed by source fingerprint; live background events must not silently
            // replace it before the administrator chooses to load the latest data.
            if (!cancelRefetch && key === QUERY_KEYS.identificationReview[0]) return false
            const heavy =
              key === QUERY_KEYS.sourceTorrentStats[0] ||
              key === QUERY_KEYS.debridStatistics[0] ||
              key === QUERY_KEYS.catalogTrending[0] ||
              key === QUERY_KEYS.catalogSearch[0] ||
              key === QUERY_KEYS.catalogTitle[0] ||
              key === QUERY_KEYS.catalogReleases[0] ||
              key === QUERY_KEYS.catalogTorrents[0] ||
              (key === QUERY_KEYS.aiosources[0] &&
                (query.queryKey.length === 1 ||
                  query.queryKey[1] === QUERY_KEYS.aiosourcesInformation[1] ||
                  query.queryKey[1] === QUERY_KEYS.aiosourcesIdentification[1]))
            // Progress events must not turn a slower statistics or catalog read into a
            // five-second scan.
            // Explicit writes still refresh immediately; settings and controls stay live.
            return (
              cancelRefetch ||
              !heavy ||
              Date.now() - Math.max(query.state.dataUpdatedAt, query.state.errorUpdatedAt) >=
                COLLECTION_REFRESH_INTERVAL()
            )
          },
        },
        { cancelRefetch },
      ),
    ),
  )
}

// A completed write must supersede reads that started before that write.
export function refreshData() {
  return invalidateData(true)
}

// Repeated live events must let an in-flight read finish, including slow statistics.
export function refreshLiveData(kinds?: Iterable<string>) {
  return invalidateData(false, kinds)
}

// A 409 with its own code says something else than a value saved elsewhere,
// such as an operation in progress or an email address already in use.
export function isConflictError(error: unknown) {
  return error instanceof ApiError && error.status === 409 && !error.code
}

export function isRevisionConflict(
  baseRevision: number | undefined,
  currentRevision: number | undefined,
  error: unknown,
): boolean {
  return (
    (baseRevision !== undefined &&
      currentRevision !== undefined &&
      baseRevision !== currentRevision) ||
    isConflictError(error)
  )
}

export async function commitRevisionQueryData<T extends { revision: number }>(
  queryKey: readonly unknown[],
  next: T,
): Promise<T>
export async function commitRevisionQueryData<T>(
  queryKey: readonly unknown[],
  next: T,
  revisionOf: (value: T) => number,
): Promise<T>
export async function commitRevisionQueryData<T>(
  queryKey: readonly unknown[],
  next: T,
  revisionOf?: (value: T) => number,
): Promise<T> {
  const readRevision = revisionOf ?? ((value: T) => (value as { revision: number }).revision)
  await queryClient.cancelQueries({ queryKey })
  let committed = next
  queryClient.setQueryData<T>(queryKey, (current) => {
    committed = current && readRevision(current) > readRevision(next) ? current : next
    return committed
  })
  return committed
}
