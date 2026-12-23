import { importSettings } from '@/lib/contracts.generated'
import { ImportFilters, type ImportFilterProps } from './import-filters'
import { Switch } from '@/components/ui/switch'
import { MultiSelect } from '@/components/ui/multi-select'
import { Label } from '@/components/ui/label'
import { CatalogLanguageFilter } from '@/features/metadata/components/import-language-filter'
import type { Config } from '@/features/metadata/lib/types'

type Selection = Pick<
  Config,
  | 'musicbrainz_official_only'
  | 'musicbrainz_exclude_spoken'
  | 'musicbrainz_include_covers'
  | 'musicbrainz_types'
  | 'musicbrainz_languages'
>

const musicReleaseTypeOptions = [
  { value: 'album', label: 'Albums' },
  { value: 'ep', label: 'EPs' },
  { value: 'single', label: 'Singles' },
  { value: 'broadcast', label: 'Broadcasts' },
  { value: 'other', label: 'Other release types' },
]

export function MusicImportFilters({
  value,
  onChange,
  busy,
  saving,
  footer,
}: ImportFilterProps<Selection>) {
  const types = value.musicbrainz_types.length
    ? value.musicbrainz_types
    : [...importSettings.musicTypes]
  return (
    <ImportFilters
      busy={busy}
      saving={saving}
      footer={footer}
      help="Only selected release groups are kept in the local catalog."
    >
      <div className="switch-row">
        <Label
          htmlFor="musicbrainz_official_only"
          help="Keep release groups that have at least one official release. Excludes bootleg-only, promotional-only and pseudo-release entries."
        >
          Official releases only
        </Label>
        <Switch
          id="musicbrainz_official_only"
          checked={value.musicbrainz_official_only}
          disabled={busy}
          onCheckedChange={(checked) => onChange({ musicbrainz_official_only: checked })}
        />
      </div>
      <div className="switch-row">
        <Label
          htmlFor="musicbrainz_exclude_spoken"
          help="Skip MusicBrainz Audiobook, Audio drama and Spokenword entries so audiobooks remain handled by the Books catalog (Open Library)."
        >
          Exclude audiobooks and spoken word
        </Label>
        <Switch
          id="musicbrainz_exclude_spoken"
          checked={value.musicbrainz_exclude_spoken}
          disabled={busy}
          onCheckedChange={(checked) => onChange({ musicbrainz_exclude_spoken: checked })}
        />
      </div>
      <div className="switch-row">
        <Label
          htmlFor="musicbrainz_include_covers"
          help="Imports the lightweight Cover Art Archive metadata dump, licensed under CC BY-NC-SA 3.0 for non-commercial use (only front-cover presence flags are stored; cover images themselves are never downloaded to disk and stay remote)."
        >
          Import Cover Art Archive index
        </Label>
        <Switch
          id="musicbrainz_include_covers"
          checked={value.musicbrainz_include_covers}
          disabled={busy}
          onCheckedChange={(checked) => onChange({ musicbrainz_include_covers: checked })}
        />
      </div>
      <div className="field">
        <Label
          htmlFor="musicbrainz_types"
          help="Release groups without a type count as Other release types."
        >
          Release types
        </Label>
        <MultiSelect
          id="musicbrainz_types"
          label="Release types"
          allLabel="Albums, EPs and Singles"
          value={types}
          disabled={busy}
          options={musicReleaseTypeOptions}
          onChange={(selected) =>
            onChange({
              musicbrainz_types: selected.length ? selected : [...importSettings.musicTypes],
            })
          }
        />
      </div>
      <CatalogLanguageFilter
        id="musicbrainz_languages"
        switchLabel="Filter by release language"
        fieldLabel="Release languages"
        fieldHelp="A release group needs one release in the selected languages. Instrumental music and unknown languages are excluded when language filtering is enabled."
        value={value.musicbrainz_languages}
        disabled={busy}
        onChange={(musicbrainz_languages) => onChange({ musicbrainz_languages })}
      />
    </ImportFilters>
  )
}
