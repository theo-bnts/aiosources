import { useCallback } from 'react'
import { useLocation, useSearchParams, type SetURLSearchParams } from 'react-router-dom'

// Updating a detail tab or its filters must keep the originating list view.
// The state contains only the list's existing path and public search parameters.
export function useViewSearchParams() {
  const [search, setSearch] = useSearchParams()
  const { state } = useLocation()
  const update = useCallback<SetURLSearchParams>(
    (next, options) => {
      const focused = options?.flushSync ? document.activeElement : null
      let selection: readonly [number, number] | undefined
      try {
        if (
          (focused instanceof HTMLInputElement || focused instanceof HTMLTextAreaElement) &&
          focused.selectionStart !== null
        ) {
          selection = [focused.selectionStart, focused.selectionEnd ?? focused.selectionStart]
        }
      } catch {
        selection = undefined
      }
      setSearch(next, { state, ...options })
      // Applied query values can replace their fields. Keep keyboard users in
      // the same control without stealing focus from an explicitly opened view.
      if (
        focused instanceof HTMLElement &&
        focused.id &&
        !focused.isConnected &&
        document.activeElement === document.body
      ) {
        const replacement = document.getElementById(focused.id)
        if (replacement?.tagName === focused.tagName) {
          replacement.focus({ preventScroll: true })
          if (
            selection &&
            (replacement instanceof HTMLInputElement || replacement instanceof HTMLTextAreaElement)
          ) {
            try {
              replacement.setSelectionRange(...selection)
            } catch {
              /* Non-text inputs do not support selection ranges. */
            }
          }
        }
      }
    },
    [setSearch, state],
  )
  return [search, update] as const
}
