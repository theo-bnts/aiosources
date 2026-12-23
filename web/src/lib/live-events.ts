const CHANNEL_NAME = 'aiosources.live-events.v1'
const LOCK_NAME = 'aiosources.live-events.leader'
const REOPEN_DELAY = 5_000
const MAX_REOPEN_DELAY = 60_000

type LiveEventMessage = { type: 'update'; kind?: string } | { type: 'error' }

export interface LiveEventHandlers {
  onUpdate: (kind?: string) => void
  onError: () => void
}

type LockManagerLike = {
  request: (
    name: string,
    options: { signal?: AbortSignal },
    callback: () => Promise<void>,
  ) => Promise<void>
}

function getLockManager(): LockManagerLike | undefined {
  if (typeof navigator === 'undefined') return undefined
  const locks = (navigator as Navigator & { locks?: LockManagerLike }).locks
  return locks && typeof locks.request === 'function' ? locks : undefined
}

function parseNoticeKind(event: Event): string | undefined {
  const data = (event as MessageEvent<unknown>).data
  if (typeof data !== 'string' || !data) return undefined
  try {
    const parsed: unknown = JSON.parse(data)
    if (
      parsed &&
      typeof parsed === 'object' &&
      'kind' in parsed &&
      typeof (parsed as { kind?: unknown }).kind === 'string' &&
      (parsed as { kind: string }).kind !== ''
    ) {
      return (parsed as { kind: string }).kind
    }
  } catch {
    // Malformed payloads fall back to a full live refresh.
  }
  return undefined
}

/**
 * Shares a single EventSource('/api/events') across all open browser tabs on
 * the same origin using Web Locks + BroadcastChannel so opening 6+ tabs never
 * exhausts the browser's HTTP/1.1 per-origin connection limit.
 *
 * Initial SSE connection establishment does not trigger a spurious refetch of
 * queries that just mounted on page load; only server-pushed `update` events
 * and post-error reconnections notify subscribers.
 *
 * The browser reconnects by itself after a network failure only. Any other
 * answer (a proxy or a maintenance 502/503) ends the stream for good, so the
 * leader opens a new one after a growing delay.
 *
 * When the leader tab closes or reloads, the browser releases the lock
 * immediately and a waiting tab takes over seamlessly. Falls back to a direct
 * EventSource if Web Locks or BroadcastChannel are unavailable.
 */
export function subscribeLiveEvents(handlers: LiveEventHandlers): () => void {
  let closed = false
  let source: EventSource | null = null
  let disconnected = false
  let reopenDelay = REOPEN_DELAY
  let reopenTimer: ReturnType<typeof setTimeout> | undefined
  const abortController = typeof AbortController !== 'undefined' ? new AbortController() : null

  const openDirect = (broadcast?: (msg: LiveEventMessage) => void) => {
    if (closed || typeof EventSource === 'undefined') return
    const next = new EventSource('/api/events', { withCredentials: true })
    source = next
    const emitUpdate = (kind?: string) => {
      if (closed) return
      handlers.onUpdate(kind)
      broadcast?.(kind ? { type: 'update', kind } : { type: 'update' })
    }
    const emitError = () => {
      if (closed) return
      disconnected = true
      handlers.onError()
      broadcast?.({ type: 'error' })
    }
    next.onopen = () => {
      reopenDelay = REOPEN_DELAY
      if (closed || !disconnected) return
      disconnected = false
      emitUpdate()
    }
    next.addEventListener('update', (event) => {
      emitUpdate(parseNoticeKind(event))
    })
    next.onerror = () => {
      emitError()
      if (closed || next.readyState !== EventSource.CLOSED) return
      reopenTimer = setTimeout(() => openDirect(broadcast), reopenDelay)
      reopenDelay = Math.min(reopenDelay * 2, MAX_REOPEN_DELAY)
    }
  }
  const closeSource = () => {
    closed = true
    clearTimeout(reopenTimer)
    source?.close()
    source = null
  }

  const locks = getLockManager()
  const hasBroadcast = typeof BroadcastChannel !== 'undefined'

  if (!locks || !hasBroadcast) {
    openDirect()
    return closeSource
  }

  const channel = new BroadcastChannel(CHANNEL_NAME)
  const send = (message: LiveEventMessage) => {
    try {
      channel.postMessage(message)
    } catch {
      // Ignore posts after channel close during unload.
    }
  }
  channel.onmessage = (event: MessageEvent<LiveEventMessage>) => {
    if (closed) return
    if (event.data?.type === 'update') handlers.onUpdate(event.data.kind)
    else if (event.data?.type === 'error') handlers.onError()
  }

  let releaseLeader: (() => void) | null = null
  const leaderPromise = locks.request(
    LOCK_NAME,
    abortController ? { signal: abortController.signal } : {},
    () =>
      new Promise<void>((resolve) => {
        if (closed) {
          resolve()
          return
        }
        releaseLeader = resolve
        openDirect(send)
      }),
  )
  // Suppress expected AbortError when a waiting tab unmounts before becoming leader;
  // fall back to a direct EventSource if Web Locks is unavailable in this context.
  leaderPromise.catch((error: unknown) => {
    if (error instanceof Error && error.name === 'AbortError') return
    if (!closed && !source) openDirect()
  })

  return () => {
    closeSource()
    abortController?.abort()
    releaseLeader?.()
    releaseLeader = null
    channel.close()
  }
}
