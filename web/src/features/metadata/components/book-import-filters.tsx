import { ImportFilters, type ImportFilterProps } from './import-filters'
import { Switch } from '@/components/ui/switch'
import { Label } from '@/components/ui/label'
import { CatalogLanguageFilter } from '@/components/catalog-language-filter'
import type { Config } from '@/features/metadata/lib/types'

type Selection = Pick<Config, 'openlibrary_relevant_only' | 'openlibrary_languages'>

export function BookImportFilters({ value, onChange, busy, footer }: ImportFilterProps<Selection>) {
  return (
    <ImportFilters
      busy={busy}
      footer={footer}
      help="Only selected information is saved. Changing filters starts a new resumable import; entries outside the selection are removed after it finishes. Source records and video information are retained."
    >
      <div className="switch-row">
        <Label
          htmlFor="openlibrary_relevant_only"
          help="Keep digital, audio and scanned editions, plus editions matching imported books. Availability is not guaranteed."
        >
          Relevant editions only
        </Label>
        <Switch
          id="openlibrary_relevant_only"
          checked={value.openlibrary_relevant_only}
          disabled={busy}
          onCheckedChange={(checked) => onChange({ openlibrary_relevant_only: checked })}
        />
      </div>
      <CatalogLanguageFilter
        id="openlibrary_languages"
        switchAriaLabel="Filter book languages"
        switchLabel="Filter by language"
        fieldLabel="Edition languages"
        fieldHelp="A book needs one edition matching the enabled filters. Translations count. Unknown languages are excluded when language filtering is enabled."
        value={value.openlibrary_languages}
        disabled={busy}
        onChange={(openlibrary_languages) => onChange({ openlibrary_languages })}
      />
    </ImportFilters>
  )
}
