import type { TorznabOptions } from '@/features/connections/lib/torznab-preferences'
import {
  ConnectionFilterFields,
  torznabMediaTypes,
  debridServices,
} from '@/features/connections/components/connection-filter-fields'
import { ResultLimits } from '@/components/result-controls'

export type { TorznabOptions } from '@/features/connections/lib/torznab-preferences'
export function TorznabFilters({
  value,
  onChange,
  sources,
  mediaTypes,
  showSources = false,
  id = 'torznab',
}: {
  value: TorznabOptions
  onChange: (value: TorznabOptions) => void
  sources: { id: string; name: string }[]
  id?: string
  mediaTypes?: string[]
  showSources?: boolean
}) {
  return (
    <>
      <ConnectionFilterFields
        id={id}
        media={value.media ?? []}
        mediaOptions={torznabMediaTypes.filter(
          (type) => !mediaTypes?.length || mediaTypes.includes(type.value),
        )}
        onMediaChange={(media) => onChange({ ...value, media })}
        sources={sources}
        sourceIDs={value.sources ?? []}
        onSourcesChange={(sources) => onChange({ ...value, sources })}
        services={debridServices}
        serviceHelp="Services select the local availability cache. Configure downloads in your client."
        serviceIDs={value.services ?? []}
        onServicesChange={(services) => onChange({ ...value, services })}
        cachedOnly={value.cached_only ?? false}
        onCachedChange={(cached_only) => onChange({ ...value, cached_only })}
        showSources={showSources}
      />
      <ResultLimits value={value} onChange={onChange} />
    </>
  )
}
