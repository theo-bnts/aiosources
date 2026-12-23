import test from 'node:test'
import assert from 'node:assert/strict'
import { subscribeLiveEvents } from '../src/lib/live-events.ts'
import {
  ALL_DATA_QUERY_KEYS,
  QUERY_KEYS,
  catalogQueryKey,
  liveInvalidationKeys,
} from '../src/lib/query-keys.ts'

class FakeEventSource {
  static CLOSED = 2
  static instances: FakeEventSource[] = []
  url: string
  readyState = 1
  closed = false
  onopen: (() => void) | null = null
  onerror: (() => void) | null = null
  listeners = new Map<string, Set<(event: Event) => void>>()

  constructor(url: string) {
    this.url = url
    FakeEventSource.instances.push(this)
  }
  addEventListener(type: string, fn: (event: Event) => void) {
    let set = this.listeners.get(type)
    if (!set) {
      set = new Set()
      this.listeners.set(type, set)
    }
    set.add(fn)
  }
  emit(type: 'open' | 'update' | 'error', data?: string) {
    if (this.closed) return
    if (type === 'open') this.onopen?.()
    else if (type === 'error') this.onerror?.()
    else this.listeners.get(type)?.forEach((fn) => fn({ data } as unknown as Event))
  }
  close() {
    this.closed = true
  }
}

class FakeBroadcastChannel {
  static channels = new Map<string, Set<FakeBroadcastChannel>>()
  name: string
  onmessage: ((event: MessageEvent) => void) | null = null
  closed = false

  constructor(name: string) {
    this.name = name
    let set = FakeBroadcastChannel.channels.get(name)
    if (!set) {
      set = new Set()
      FakeBroadcastChannel.channels.set(name, set)
    }
    set.add(this)
  }
  postMessage(data: unknown) {
    if (this.closed) throw new Error('closed')
    const set = FakeBroadcastChannel.channels.get(this.name)
    if (!set) return
    for (const peer of set) {
      if (peer !== this && !peer.closed) {
        peer.onmessage?.({ data } as MessageEvent)
      }
    }
  }
  close() {
    this.closed = true
    FakeBroadcastChannel.channels.get(this.name)?.delete(this)
  }
}

function createFakeLocks() {
  const queues = new Map<
    string,
    Array<{
      signal?: AbortSignal
      cb: () => Promise<void>
      resolve: () => void
      reject: (e: unknown) => void
    }>
  >()
  const active = new Set<string>()

  const pump = (name: string) => {
    if (active.has(name)) return
    const q = queues.get(name)
    while (q && q.length > 0) {
      const next = q.shift()!
      if (next.signal?.aborted) {
        next.reject(new DOMException('aborted', 'AbortError'))
        continue
      }
      active.add(name)
      Promise.resolve()
        .then(() => next.cb())
        .then(
          () => {
            active.delete(name)
            next.resolve()
            pump(name)
          },
          (err) => {
            active.delete(name)
            next.reject(err)
            pump(name)
          },
        )
      return
    }
  }

  return {
    request(name: string, options: { signal?: AbortSignal }, cb: () => Promise<void>) {
      return new Promise<void>((resolve, reject) => {
        if (options.signal?.aborted) {
          reject(new DOMException('aborted', 'AbortError'))
          return
        }
        let q = queues.get(name)
        if (!q) {
          q = []
          queues.set(name, q)
        }
        q.push({ signal: options.signal, cb, resolve, reject })
        options.signal?.addEventListener('abort', () => {
          const idx = q!.findIndex((item) => item.signal === options.signal)
          if (idx >= 0) {
            q!.splice(idx, 1)
            reject(new DOMException('aborted', 'AbortError'))
          }
        })
        pump(name)
      })
    },
  }
}

test('six tabs share a single EventSource and seamlessly elect a new leader on close', async () => {
  const originalES = globalThis.EventSource
  const originalBC = globalThis.BroadcastChannel
  const originalNavigator = Object.getOwnPropertyDescriptor(globalThis, 'navigator')

  FakeEventSource.instances = []
  FakeBroadcastChannel.channels.clear()

  globalThis.EventSource = FakeEventSource as unknown as typeof EventSource
  globalThis.BroadcastChannel = FakeBroadcastChannel as unknown as typeof BroadcastChannel
  Object.defineProperty(globalThis, 'navigator', {
    configurable: true,
    value: { locks: createFakeLocks() },
  })

  try {
    const updates = [0, 0, 0, 0, 0, 0]
    const errors = [0, 0, 0, 0, 0, 0]
    const unsubs = updates.map((_, i) =>
      subscribeLiveEvents({
        onUpdate: () => {
          updates[i]++
        },
        onError: () => {
          errors[i]++
        },
      }),
    )

    await new Promise((r) => setTimeout(r, 10))
    assert.equal(
      FakeEventSource.instances.length,
      1,
      'only one EventSource should open across 6 tabs',
    )

    FakeEventSource.instances[0].emit('update')
    assert.deepEqual(
      updates,
      [1, 1, 1, 1, 1, 1],
      'every tab should receive leader update broadcasts',
    )

    FakeEventSource.instances[0].emit('error')
    assert.deepEqual(errors, [1, 1, 1, 1, 1, 1], 'every tab should receive leader error broadcasts')

    // Closing the leader tab must close its EventSource and promote a follower.
    unsubs[0]()
    await new Promise((r) => setTimeout(r, 10))
    assert.equal(FakeEventSource.instances[0].closed, true)
    assert.equal(
      FakeEventSource.instances.length,
      2,
      'a waiting follower tab should take over leadership',
    )

    FakeEventSource.instances[1].emit('update')
    assert.deepEqual(updates, [1, 2, 2, 2, 2, 2])

    for (let i = 1; i < unsubs.length; i++) unsubs[i]()
    assert.equal(FakeEventSource.instances[1].closed, true)
  } finally {
    globalThis.EventSource = originalES
    globalThis.BroadcastChannel = originalBC
    if (originalNavigator) Object.defineProperty(globalThis, 'navigator', originalNavigator)
  }
})

test('falls back cleanly to a direct EventSource when Web Locks are unavailable', () => {
  const originalES = globalThis.EventSource
  const originalNavigator = Object.getOwnPropertyDescriptor(globalThis, 'navigator')

  FakeEventSource.instances = []
  globalThis.EventSource = FakeEventSource as unknown as typeof EventSource
  Object.defineProperty(globalThis, 'navigator', { configurable: true, value: {} })

  try {
    const seen: Array<string | undefined> = []
    let errors = 0
    const unsub = subscribeLiveEvents({
      onUpdate: (kind) => {
        seen.push(kind)
      },
      onError: () => {
        errors++
      },
    })
    assert.equal(FakeEventSource.instances.length, 1)
    // Initial connection open must not trigger a redundant refetch storm.
    FakeEventSource.instances[0].emit('open')
    assert.deepEqual(seen, [])
    // Typed update forwards its kind for scoped invalidation.
    FakeEventSource.instances[0].emit('update', '{"kind":"run","id":"r-1"}')
    assert.deepEqual(seen, ['run'])
    // Reconnect after an error triggers a full catch-up update (undefined kind).
    FakeEventSource.instances[0].emit('error')
    assert.equal(errors, 1)
    FakeEventSource.instances[0].emit('open')
    assert.deepEqual(seen, ['run', undefined])
    unsub()
    assert.equal(FakeEventSource.instances[0].closed, true)
  } finally {
    globalThis.EventSource = originalES
    if (originalNavigator) Object.defineProperty(globalThis, 'navigator', originalNavigator)
  }
})

test('a stream refused by the server is opened again after a growing delay', (context) => {
  const originalES = globalThis.EventSource
  const originalNavigator = Object.getOwnPropertyDescriptor(globalThis, 'navigator')

  FakeEventSource.instances = []
  globalThis.EventSource = FakeEventSource as unknown as typeof EventSource
  Object.defineProperty(globalThis, 'navigator', { configurable: true, value: {} })
  context.mock.timers.enable({ apis: ['setTimeout'] })

  const refuse = () => {
    const source = FakeEventSource.instances.at(-1)!
    source.readyState = FakeEventSource.CLOSED
    source.emit('error')
  }
  try {
    let updates = 0
    const unsub = subscribeLiveEvents({ onUpdate: () => updates++, onError: () => {} })
    // The browser retries a network failure by itself.
    FakeEventSource.instances[0].emit('error')
    context.mock.timers.tick(60_000)
    assert.equal(FakeEventSource.instances.length, 1)

    refuse()
    context.mock.timers.tick(4_999)
    assert.equal(FakeEventSource.instances.length, 1)
    context.mock.timers.tick(1)
    assert.equal(FakeEventSource.instances.length, 2)
    refuse()
    context.mock.timers.tick(5_000)
    assert.equal(FakeEventSource.instances.length, 2)
    context.mock.timers.tick(5_000)
    assert.equal(FakeEventSource.instances.length, 3)

    // Coming back refreshes everything missed meanwhile and resets the delay.
    FakeEventSource.instances[2].emit('open')
    assert.equal(updates, 1)
    refuse()
    context.mock.timers.tick(5_000)
    assert.equal(FakeEventSource.instances.length, 4)

    refuse()
    unsub()
    context.mock.timers.tick(60_000)
    assert.equal(FakeEventSource.instances.length, 4)
  } finally {
    globalThis.EventSource = originalES
    if (originalNavigator) Object.defineProperty(globalThis, 'navigator', originalNavigator)
  }
})

test('liveInvalidationKeys maps share and public-access updates and falls back on reset', () => {
  assert.deepEqual(liveInvalidationKeys(['shares']), ['shares', 'settings-search-entities'])
  assert.deepEqual(liveInvalidationKeys(['public-access']), ['public-access'])
  assert.equal(liveInvalidationKeys(['reset']), ALL_DATA_QUERY_KEYS)
  assert.equal(liveInvalidationKeys(), ALL_DATA_QUERY_KEYS)
})

test('catalog keys isolate visitors, administrators and live refreshes', () => {
  const roots = new Set<string>(ALL_DATA_QUERY_KEYS)
  assert.equal(roots.size, ALL_DATA_QUERY_KEYS.length)
  for (const key of [
    QUERY_KEYS.session,
    QUERY_KEYS.publicCatalog,
    QUERY_KEYS.rawPage,
    QUERY_KEYS.publicConfig,
    QUERY_KEYS.trustedConfig,
  ]) {
    assert.equal(roots.has(key[0]), false)
  }
  for (const resource of ['search', 'title', 'releases', 'trending', 'torrents'] as const) {
    const admin = catalogQueryKey(null, resource, 'one')
    const visitor = catalogQueryKey({ scope: 'guest' }, resource, 'one')
    assert.ok(roots.has(String(admin[0])))
    assert.deepEqual(visitor, ['public-catalog', 'guest', resource, 'one'])
    assert.notDeepEqual(visitor, catalogQueryKey({ scope: 'trusted' }, resource, 'one'))
    assert.notDeepEqual(visitor, admin)
  }
})
