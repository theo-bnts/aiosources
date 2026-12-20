import type { ReactNode } from 'react'
import type { CatalogEntities } from '@/features/connections/lib/catalog-types'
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
    'Media identifiers, categories, years, seasons and episodes. Your instance checks identification locally.',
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
  allowAvailability = true,
  publishedFields,
  allowed,
  collapsible = true,
}: {
  id: string
  value: CatalogEntities
  onChange: (value: CatalogEntities) => void
  receiving?: boolean
  allowAvailability?: boolean
  publishedFields?: ReactNode
  allowed?: CatalogEntities
  collapsible?: boolean
}) {
  const control = (
    key: keyof CatalogEntities,
    label: string,
    description: string,
    disabled = false,
  ) => (
    <div key={key} className="switch-row">
      <Label
        htmlFor={`${id}-${key}`}
        help={
          <>
            <p>{description}</p>
            {disabled && <p>Include Info hash in Published fields first.</p>}
          </>
        }
      >
        {label}
      </Label>
      <Switch
        id={`${id}-${key}`}
        checked={value[key] ?? false}
        disabled={disabled}
        onCheckedChange={(checked) => onChange({ ...value, [key]: checked })}
      />
    </div>
  )
  const sections = (
    <div className="divide-y divide-white/[0.06]">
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
        {publishedFields}
        <div className="space-y-2">
          {torrentOptions
            .filter(([key]) => !allowed || allowed[key])
            .map(([key, label, description]) => control(key, label, description))}
        </div>
      </section>
      {(!allowed || allowed.metadata) && (
        <section className="space-y-3 py-4 first:pt-0 last:pb-0">
          <h3 className="text-sm font-medium">Metadata</h3>
          {control(
            'metadata',
            'Film and series information',
            'Titles, translations, identifiers and season information. Duplicates use the same TMDB identity; identification and reviews stay local.',
          )}
        </section>
      )}
      {(!allowed || allowed.availability) && (
        <section className="space-y-3 py-4 first:pt-0 last:pb-0">
          <h3 className="text-sm font-medium">Debrid</h3>
          {control(
            'availability',
            'Debrid cache observations',
            'Recent, shareable cache checks and file information. Personal libraries are excluded. Observations expire normally and playback still uses your own account.',
            !allowAvailability,
          )}
        </section>
      )}
    </div>
  )
  if (!collapsible) return sections
  return (
    <Disclosure
      title="Shared data"
      help={
        receiving
          ? 'Choices apply when the owner permits them. Local metadata and fresh local cache checks take priority. Received metadata and cache observations are not forwarded.'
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
      <Label htmlFor={id}>Published fields</Label>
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

export function catalogEntitiesSummary(value?: CatalogEntities) {
  const details = torrentOptions.filter(([key]) => value?.[key]).length
  return [
    details ? 'Torrents + details' : 'Torrents',
    value?.metadata && 'Metadata',
    value?.availability && 'Debrid cache',
  ]
    .filter(Boolean)
    .join(' · ')
}
