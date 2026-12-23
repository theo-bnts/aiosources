import type { ReactNode } from 'react'
import {
  catalogEntitiesSummary,
  catalogIncludesTorrents,
  hasAnyCatalogEntity,
  shareableDebridServices,
  type CatalogEntities,
} from '@/features/connections/lib/catalog-types'
import { catalogFieldLabel } from '@/features/connections/lib/catalog-display'
import { Disclosure } from '@/components/ui/disclosure'
import { InfoTip } from '@/components/ui/info-tip'
import { Label } from '@/components/ui/label'
import { MultiSelect } from '@/components/ui/multi-select'
import { Switch } from '@/components/ui/switch'

const torrentOptions = [
  [
    'identifiers',
    'Identifiers and episodes',
    'Media, book and music identifiers, authors, artists, categories, years, seasons and episodes. Your instance checks identification locally.',
  ],
  [
    'languages',
    'Audio and subtitle languages',
    'Language labels only. Subtitle links are excluded.',
  ],
  [
    'technical',
    'Audio and video information',
    'Quality, codecs, HDR, audio channels, editions, duration and bitrate.',
  ],
  [
    'files',
    'File information',
    'Source file names, relative folders, sizes and torrent file positions. Download links and provider identifiers are excluded.',
  ],
] as const

export function CatalogDataControls({
  id,
  value,
  onChange,
  receiving = false,
  publishedFields,
  allowed,
  collapsible = true,
}: {
  id: string
  value: CatalogEntities
  onChange: (value: CatalogEntities) => void
  receiving?: boolean
  publishedFields?: ReactNode
  allowed?: CatalogEntities
  collapsible?: boolean
}) {
  const torrentsEnabled = catalogIncludesTorrents(value)
  const allowTorrents = !allowed || catalogIncludesTorrents(allowed)
  const serviceIDs = allowed?.availability_services
  const allowedServices = serviceIDs?.length
    ? shareableDebridServices.filter((service) => serviceIDs.includes(service.id))
    : shareableDebridServices
  // Keep nested choices while editing. Normalization drops inactive data before saving.
  const control = (
    key: 'identifiers' | 'languages' | 'technical' | 'files' | 'metadata' | 'availability',
    label: string,
    description: string,
  ) => (
    <div key={key} className="switch-row">
      <Label htmlFor={`${id}-${key}`} help={description}>
        {label}
      </Label>
      <Switch
        id={`${id}-${key}`}
        checked={value[key] ?? false}
        onCheckedChange={(checked) => onChange({ ...value, [key]: checked })}
      />
    </div>
  )
  const sections = (
    <div className="divide-y divide-white/[0.06]">
      {!hasAnyCatalogEntity(value) && (
        <p role="alert" className="notice notice-warning notice-compact mb-4">
          Select at least one data type to {receiving ? 'receive' : 'share'}.
        </p>
      )}
      {allowTorrents && (
        <section className="space-y-3 py-4 first:pt-0 last:pb-0">
          <div className="flex items-center gap-1.5">
            <h3 className="text-sm font-medium">Torrents</h3>
            <InfoTip label="Torrents">
              {receiving && <p>The owner chooses which basic torrent fields are available.</p>}
              <p>
                {receiving
                  ? 'Changing these choices refreshes the local torrent copy at the next sync. It does not contact the original sources.'
                  : 'Only selected source facts are included. Keys, announce URLs, source definitions and raw payloads are excluded.'}
              </p>
            </InfoTip>
          </div>
          <div className="switch-row">
            <Label
              htmlFor={`${id}-torrents`}
              help={
                receiving
                  ? 'Import torrent records into this remote catalog source.'
                  : 'Include the selected fields and details for each torrent. Metadata and debrid cache are separate options when available.'
              }
            >
              Torrent records
            </Label>
            <Switch
              id={`${id}-torrents`}
              checked={torrentsEnabled}
              onCheckedChange={(checked) =>
                onChange({ ...value, torrents: checked ? undefined : false })
              }
            />
          </div>
          {torrentsEnabled && (
            <>
              {publishedFields}
              <div className="space-y-2">
                {torrentOptions
                  .filter(([key]) => !allowed || allowed[key])
                  .map(([key, label, description]) => control(key, label, description))}
              </div>
            </>
          )}
        </section>
      )}
      {(!allowed || allowed.metadata) && (
        <section className="space-y-3 py-4 first:pt-0 last:pb-0">
          <h3 className="text-sm font-medium">Metadata</h3>
          {control(
            'metadata',
            'Film and series information',
            'Titles, translations, identifiers and season information. Records with the same TMDB ID are merged. Identification and reviews stay local.',
          )}
        </section>
      )}
      {(!allowed || allowed.availability) && (
        <section className="space-y-3 py-4 first:pt-0 last:pb-0">
          <h3 className="text-sm font-medium">Debrid</h3>
          {control(
            'availability',
            'Debrid cache observations',
            `Cache checks can include hashes, file paths and sizes. ${
              receiving || allowed
                ? 'Without torrent records, the receiver only uses hashes it already knows.'
                : 'With all sources selected and torrent records off, this can include hashes outside your catalog.'
            } Personal libraries and playback links are excluded.`,
          )}
          {value.availability && (
            <div className="field">
              <Label htmlFor={`${id}-availability-services`}>Debrid services</Label>
              <MultiSelect
                id={`${id}-availability-services`}
                label="Debrid services"
                allLabel="All services"
                value={value.availability_services ?? []}
                options={allowedServices.map((service) => ({
                  value: service.id,
                  label: service.name,
                }))}
                onChange={(services) =>
                  onChange({
                    ...value,
                    availability_services: services.length ? services : serviceIDs,
                  })
                }
              />
            </div>
          )}
        </section>
      )}
    </div>
  )
  if (!collapsible) return sections
  return (
    <Disclosure
      data-settings-section="Shared data"
      helpLabel="Shared data"
      title={
        allowed ? (
          'Shared data'
        ) : (
          <span className="flex flex-wrap items-center gap-x-3 gap-y-1">
            <span>Shared data</span>
            <span className="text-xs font-normal text-muted-foreground">
              {catalogEntitiesSummary(value)}
            </span>
          </span>
        )
      }
      help={
        receiving
          ? 'Only data selected on both instances is received. Choose at least one type the owner shares. Local metadata and fresh cache checks take priority. Received metadata and cache observations are not forwarded.'
          : undefined
      }
    >
      {sections}
    </Disclosure>
  )
}

export function CatalogPublishedFields({
  id,
  value,
  fields,
  onChange,
}: {
  id: string
  value: string[]
  fields: string[]
  onChange: (value: string[]) => void
}) {
  return (
    <div className="field">
      <Label
        htmlFor={id}
        help={
          fields.includes('info_hash')
            ? 'Include Info hash to match debrid cache observations to imported torrent records.'
            : undefined
        }
      >
        Published fields
      </Label>
      <MultiSelect
        id={id}
        label="Published fields"
        allLabel="All published fields"
        value={value}
        options={fields.map((field) => ({ value: field, label: catalogFieldLabel(field) }))}
        onChange={(selection) =>
          onChange(selection.length ? fields.filter((field) => selection.includes(field)) : fields)
        }
      />
    </div>
  )
}
