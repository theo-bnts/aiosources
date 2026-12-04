import { useLayoutEffect, useRef } from 'react'

export function useDialogFocusRestore(onCloseAutoFocus?: (event: Event) => void) {
  const previousFocus = useRef<HTMLElement | null>(null)
  useLayoutEffect(() => {
    if (document.activeElement instanceof HTMLElement && document.activeElement !== document.body) {
      previousFocus.current = document.activeElement
    }
  }, [])
  return (event: Event) => {
    onCloseAutoFocus?.(event)
    queueMicrotask(() => {
      if (
        (document.activeElement === document.body || document.activeElement === null) &&
        previousFocus.current?.isConnected
      ) {
        previousFocus.current.focus({ preventScroll: true })
      }
    })
  }
}
