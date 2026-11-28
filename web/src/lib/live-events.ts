const CHANNEL_NAME = 'aiosources.live-events.v1'
const LOCK_NAME = 'aiosources.live-events.leader'

type LiveEventMessage = { type: 'update' } | { type: 'error' }

export interface LiveEventHandlers {
  onUpdate: () => void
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

/**
 * Shares a single EventSource('/api/events') across all open browser tabs on
 * the same origin using Web Locks + BroadcastChannel so opening 6+ tabs never
 * exhausts the browser's HTTP/1.1 per-origin connection limit.
 *
 * When the leader tab closes or reloads, the browser releases the lock
 * immediately and a waiting tab takes over seamlessly. Falls back to a direct
 * EventSource if Web Locks or BroadcastChannel are unavailable.
 */
export function subscribeLiveEvents(handlers: LiveEventHandlers): () => void {
  let closed = false
  let source: EventSource | null = null
  const abortController = typeof AbortController !== 'undefined' ? new AbortController() : null

  const openDirect = (broadcast?: (msg: LiveEventMessage) => void) => {
    if (closed || typeof EventSource === 'undefined') return
    const next = new EventSource('/api/events', { withCredentials: true })
    source = next
    const emitUpdate = () => {
      if (closed) return
      handlers.onUpdate()
      broadcast?.({ type: 'update' })
    }
    const emitError = () => {
      if (closed) return
      handlers.onError()
      broadcast?.({ type: 'error' })
    }
    next.onopen = emitUpdate
    next.addEventListener('update', emitUpdate)
    next.onerror = emitError
  }

  const locks = getLockManager()
  const hasBroadcast = typeof BroadcastChannel !== 'undefined'

  if (!locks || !hasBroadcast) {
    openDirect()
    return () => {
      closed = true
      source?.close()
      source = null
    }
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
    if (event.data?.type === 'update') handlers.onUpdate()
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
  // Suppress expected AbortError when a waiting tab unmounts before becoming leader.
  leaderPromise.catch(() => {})

  return () => {
    closed = true
    abortController?.abort()
    source?.close()
    source = null
    releaseLeader?.()
    releaseLeader = null
    channel.close()
  }
}
