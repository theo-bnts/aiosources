import type { TorznabOptions } from '@/features/connections/lib/torznab-preferences'
import {
  ConnectionFilterFields,
  torznabMediaTypes,
  debridServices,
} from '@/features/connections/components/connection-filter-fields'
import { ResultLimits } from '@/components/result-controls'

export function TorznabFilters({
  value,
  onChange,
  sources,
  id = 'torznab',
}: {
  value: TorznabOptions
  onChange: (value: TorznabOptions) => void
  sources: { id: string; name: string }[]
  id?: string
}) {
  return (
    <>
      <ConnectionFilterFields
        id={id}
        media={value.media ?? []}
        mediaOptions={torznabMediaTypes}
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
      />
      <ResultLimits value={value} onChange={onChange} />
    </>
  )
}
