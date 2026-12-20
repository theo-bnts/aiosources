import { useCallback } from 'react'
import { useViewSearchParams } from '@/app/navigation/detail-navigation'

export function useURLFilters(options: { offsetKey?: string; preventScrollReset?: boolean } = {}) {
  const { offsetKey = 'offset', preventScrollReset = false } = options
  const [search, setSearch] = useViewSearchParams()

  const setFilter = useCallback(
    (key: string, value: string) => {
      const next = new URLSearchParams(search)
      if (value) next.set(key, value)
      else next.delete(key)
      if (key !== offsetKey) next.delete(offsetKey)
      setSearch(next, { flushSync: true, preventScrollReset })
    },
    [search, setSearch, offsetKey, preventScrollReset],
  )

  const patchFilters = useCallback(
    (patch: Record<string, string | undefined>) => {
      const next = new URLSearchParams(search)
      if (!(offsetKey in patch)) next.delete(offsetKey)
      for (const [key, value] of Object.entries(patch)) {
        if (value) next.set(key, value)
        else next.delete(key)
      }
      setSearch(next, { flushSync: true, preventScrollReset })
    },
    [search, setSearch, offsetKey, preventScrollReset],
  )

  return { search, setSearch, setFilter, patchFilters }
}
