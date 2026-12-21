import { QUERY_KEYS } from '@/lib/query-keys'
import { useRef } from 'react'
import { useMutation } from '@tanstack/react-query'

import { api, queryClient, refreshData } from '@/lib/api'
import type { Run } from '@/lib/types'

export type RunAction = 'pause' | 'cancel' | 'resume' | 'discard-preparation'

export function useRunActions(id: string) {
  const actionsInFlight = useRef(new Map<string, Promise<Run>>())
  const actionSequence = useRef(0)
  const actionMutation = useMutation({
    mutationFn: async ({ runId, action }: { runId: string; action: RunAction; sequence: number }) =>
      api<Run>(`/runs/${encodeURIComponent(runId)}/${action}`, {
        method: 'POST',
      }),
    onSuccess: async (updated, { runId, sequence }) => {
      if (sequence === actionSequence.current) {
        // Discard pre-action polling responses before publishing the acknowledged state.
        await queryClient.cancelQueries({ queryKey: QUERY_KEYS.run(runId), exact: true })
        if (sequence === actionSequence.current) {
          queryClient.setQueryData(QUERY_KEYS.run(runId), updated)
        }
      }
      await refreshData()
    },
  })
  function runAction(action: RunAction) {
    const key = `${id}/${action}`
    const inFlight = actionsInFlight.current.get(key)
    if (inFlight) return inFlight
    const sequence = ++actionSequence.current
    const request = actionMutation
      .mutateAsync({ runId: id, action, sequence })
      .finally(() => actionsInFlight.current.delete(key))
    actionsInFlight.current.set(key, request)
    return request
  }
  const pendingAction =
    actionMutation.isPending && actionMutation.variables.runId === id
      ? actionMutation.variables.action
      : undefined
  const pauseError =
    actionMutation.variables?.runId === id && actionMutation.variables.action === 'pause'
      ? actionMutation.error
      : null
  return { runAction, pendingAction, pauseError }
}
