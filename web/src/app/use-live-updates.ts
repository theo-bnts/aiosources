import { QUERY_KEYS } from '@/lib/query-keys'
import { useEffect } from 'react'
import { queryClient, refreshLiveData, LIVE_REFRESH_INTERVAL } from '@/lib/api'
import { subscribeLiveEvents } from '@/lib/live-events'

export function useLiveUpdates(enabled = true) {
  useEffect(() => {
    if (!enabled) return
    let timer: number | undefined
    let nextRefresh = 0
    let pendingWhileHidden = false
    let pendingFullRefresh = false
    const pendingKinds = new Set<string>()
    const recordKind = (kind?: string) => {
      if (!kind) {
        pendingFullRefresh = true
        pendingKinds.clear()
      } else if (!pendingFullRefresh) {
        pendingKinds.add(kind)
      }
    }
    const runRefresh = () => {
      timer = undefined
      if (typeof document !== 'undefined' && document.visibilityState === 'hidden') {
        pendingWhileHidden = true
        return
      }
      pendingWhileHidden = false
      const kinds = pendingFullRefresh ? undefined : [...pendingKinds]
      pendingFullRefresh = false
      pendingKinds.clear()
      nextRefresh = performance.now() + LIVE_REFRESH_INTERVAL()
      void refreshLiveData(kinds)
    }
    const queueRefresh = (kind?: string) => {
      recordKind(kind)
      if (typeof document !== 'undefined' && document.visibilityState === 'hidden') {
        pendingWhileHidden = true
        return
      }
      if (timer === undefined)
        timer = window.setTimeout(runRefresh, Math.max(500, nextRefresh - performance.now()))
    }
    const onVisibilityChange = () => {
      if (document.visibilityState === 'visible' && pendingWhileHidden) {
        if (timer === undefined)
          timer = window.setTimeout(runRefresh, Math.max(500, nextRefresh - performance.now()))
      }
    }
    document.addEventListener('visibilitychange', onVisibilityChange)
    const unsubscribe = subscribeLiveEvents({
      onUpdate: queueRefresh,
      onError: () => {
        if (typeof document !== 'undefined' && document.visibilityState === 'hidden') {
          pendingWhileHidden = true
          pendingFullRefresh = true
          return
        }
        void queryClient.invalidateQueries(
          { queryKey: QUERY_KEYS.session },
          { cancelRefetch: false },
        )
      },
    })
    return () => {
      document.removeEventListener('visibilitychange', onVisibilityChange)
      unsubscribe()
      clearTimeout(timer)
    }
  }, [enabled])
}
