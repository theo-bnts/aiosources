import { useEffect, useRef } from 'react'

export function useRequestController() {
  const request = useRef<AbortController | null>(null)
  useEffect(() => () => request.current?.abort(), [])
  return request
}
