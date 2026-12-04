import { useEffect, useRef } from 'react'

export function useSessionExpired(onExpired?: () => void) {
  const handler = useRef(onExpired)
  handler.current = onExpired
  useEffect(() => {
    if (!handler.current) return
    const listener = () => handler.current?.()
    window.addEventListener('session-expired', listener)
    return () => window.removeEventListener('session-expired', listener)
  }, [])
}
