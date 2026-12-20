import { useMemo } from 'react'
import { useProviders } from '@/lib/use-shared-queries'

// Display names can change; IDs remain the keys in routes, filters and requests.
// A saved name keeps historical runs and results readable after source removal.
export function sourceName(names: ReadonlyMap<string, string>, id?: string, savedName?: string) {
  return (id && names.get(id)?.trim()) || savedName?.trim() || id || 'Unknown source'
}

export function useSourceDirectory(
  enabled = true,
  overrideSources?: readonly { id: string; name: string }[],
) {
  const sources = useProviders(enabled && !overrideSources)
  return useMemo(() => {
    const items = overrideSources ?? sources.data?.items ?? []
    const names = new Map(items.map((source) => [source.id, source.name]))
    return {
      names,
      sourceName: (id?: string, savedName?: string) => sourceName(names, id, savedName),
    }
  }, [overrideSources, sources.data])
}

export function useSourceNames(
  enabled = true,
  overrideSources?: readonly { id: string; name: string }[],
) {
  return useSourceDirectory(enabled, overrideSources).sourceName
}
