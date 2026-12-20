import { SourceFilter } from '@/features/sources/components/source-filter'
import { MultiSelect, type MultiSelectOption } from '@/components/ui/multi-select'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import type { ReactNode } from 'react'

export { stremioMediaTypes, torznabMediaTypes } from '@/features/connections/lib/connection-options'
export { debridServices } from '@/features/debrid/lib/providers'

export function MediaTypeFilter({
  id,
  value,
  options,
  onChange,
}: {
  id: string
  value: string[]
  options: MultiSelectOption[]
  onChange: (value: string[]) => void
}) {
  return (
    <div className="field">
      <Label htmlFor={id}>Media types</Label>
      <MultiSelect
        id={id}
        label="Media types"
        allLabel="All media"
        value={value}
        options={options}
        selectGroups
        onChange={onChange}
      />
    </div>
  )
}

export function ConnectionFilterFields({
  id,
  media,
  mediaOptions,
  onMediaChange,
  sources,
  sourceIDs,
  onSourcesChange,
  services,
  serviceIDs,
  onServicesChange,
  cachedOnly,
  onCachedChange,
  showSources = false,
  serviceHelp,
}: {
  id: string
  media: string[]
  mediaOptions: MultiSelectOption[]
  onMediaChange: (value: string[]) => void
  sources: { id: string; name: string }[]
  sourceIDs: string[]
  onSourcesChange: (value: string[]) => void
  services: { id: string; name: string }[]
  serviceIDs: string[]
  onServicesChange: (value: string[]) => void
  cachedOnly: boolean
  onCachedChange: (value: boolean) => void
  showSources?: boolean
  serviceHelp?: ReactNode
}) {
  return (
    <div className="space-y-4">
      <div className="form-grid">
        <MediaTypeFilter
          id={`${id}-media`}
          value={media}
          options={mediaOptions}
          onChange={onMediaChange}
        />
        {(showSources || sources.length > 0) && (
          <SourceFilter
            id={`${id}-sources`}
            value={sourceIDs}
            sources={sources}
            onChange={onSourcesChange}
          />
        )}
        {services.length > 0 && (
          <div className="field">
            <Label htmlFor={`${id}-services`} help={serviceHelp}>
              Services
            </Label>
            <MultiSelect
              id={`${id}-services`}
              label="Services"
              allLabel="All services"
              value={serviceIDs}
              options={services.map((service) => ({ value: service.id, label: service.name }))}
              onChange={onServicesChange}
            />
          </div>
        )}
      </div>
      <div className="switch-row">
        <Label htmlFor={`${id}-cached`}>Cached results only</Label>
        <Switch id={`${id}-cached`} checked={cachedOnly} onCheckedChange={onCachedChange} />
      </div>
    </div>
  )
}
