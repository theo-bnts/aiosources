import { createContext, useCallback, useContext, useId, useLayoutEffect } from 'react'

export type UnsavedEntry = { label: string; scope: string | null; pending: boolean }

export type UnsavedGuard = {
  register: (id: string, entry: UnsavedEntry | null) => () => void
  discard: (scope: string | null, proceed: () => void) => void
}

export const GuardContext = createContext<UnsavedGuard | null>(null)
export const UnsavedChangesScope = createContext<string | null>(null)

export function useUnsavedChanges(
  dirty: boolean,
  label: string,
  pending = false,
  explicitScope?: string,
) {
  const guard = useContext(GuardContext)
  const inheritedScope = useContext(UnsavedChangesScope)
  const scope = explicitScope ?? inheritedScope
  const id = useId()
  useLayoutEffect(
    () => guard?.register(id, dirty || pending ? { label, scope, pending } : null),
    [guard, id, dirty, label, pending, scope],
  )
  // Successful saves may navigate before React commits the clean form state.
  // Release this form immediately only after its write has completed.
  return useCallback(() => {
    guard?.register(id, null)
  }, [guard, id])
}

export function useDiscardChanges(scope?: string | null) {
  const guard = useContext(GuardContext)
  const inherited = useContext(UnsavedChangesScope)
  const selected = scope === undefined ? inherited : scope
  return useCallback(
    (proceed: () => void) => {
      if (guard) guard.discard(selected, proceed)
      else proceed()
    },
    [guard, selected],
  )
}
