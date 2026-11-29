import { useState, type ReactNode } from 'react'
import { Switch } from '@/components/ui/switch'
import { Disclosure } from '@/components/ui/disclosure'
import { InfoTip } from '@/components/ui/info-tip'
import { CatalogLanguageFilter } from '@/components/catalog-language-filter'
import type { Config } from '@/lib/aiosource-types'

type Selection = Pick<Config, 'openlibrary_relevant_only' | 'openlibrary_languages'>

export function BookImportFilters({
  value,
  onChange,
  busy,
  footer,
}: {
  value: Selection
  onChange: (patch: Partial<Selection>) => void
  busy: boolean
  footer?: ReactNode
}) {
  const [open, setOpen] = useState(false)
  return (
    <Disclosure
      title="Catalog filters"
      open={open}
      onOpenChange={setOpen}
      help="Only selected information is saved. Changing filters starts a new resumable import; entries outside the selection are removed after it finishes. Source records and video information are retained."
    >
      <div className="min-w-0 space-y-5">
        <div className="flex items-center gap-1.5">
          <label className="flex items-center gap-3 text-sm">
            <Switch
              aria-label="Relevant editions only"
              checked={value.openlibrary_relevant_only}
              disabled={busy}
              onCheckedChange={(checked) => onChange({ openlibrary_relevant_only: checked })}
            />
            Relevant editions only
          </label>
          <InfoTip label="Relevant editions only">
            Keep digital, audio and scanned editions, plus editions matching imported books.
            Availability is not guaranteed.
          </InfoTip>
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
      </div>
      {busy && (
        <p role="status" className="help">
          Wait for the current update or reset to finish before changing catalog filters.
        </p>
      )}
      {footer}
    </Disclosure>
  )
}
