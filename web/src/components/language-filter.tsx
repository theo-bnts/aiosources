import { useId, useState } from 'react'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import {
  browserLanguage,
  languageChoices,
  normalizeLanguageMode,
  type LanguagePreferences,
} from '@/lib/language-preferences'

const languageNames = new Intl.DisplayNames(['en'], { type: 'language' })

export function LanguageFilter({
  value,
  onChange,
  layout = 'inline',
  sorting = false,
}: {
  value: LanguagePreferences
  onChange: (value: LanguagePreferences) => void
  layout?: 'inline' | 'stacked'
  sorting?: boolean
}) {
  const id = useId()
  const [lastMode, setLastMode] = useState<Exclude<LanguagePreferences['mode'], 'all'>>(
    value.mode === 'all' ? 'unknown' : value.mode,
  )
  const activeMode = value.mode === 'all' ? lastMode : value.mode
  const languages = languageChoices([value.language]).map((option) => option.value)
  if (layout === 'stacked') {
    return (
      <div className="space-y-4">
        <div className="switch-row">
          <Label htmlFor={`${id}-enabled`}>Filter languages</Label>
          <Switch
            id={`${id}-enabled`}
            checked={value.mode !== 'all'}
            onCheckedChange={(checked) => {
              if (!checked && value.mode !== 'all') setLastMode(value.mode)
              onChange({ ...value, mode: checked ? activeMode : 'all' })
            }}
          />
        </div>
        <div className="form-grid">
          <div className="field">
            <Label htmlFor={`${id}-language`}>Preferred language</Label>
            <select
              id={`${id}-language`}
              className="native-select w-full"
              value={value.language}
              disabled={value.mode === 'all' && !sorting}
              onChange={(e) => {
                const nextLanguage =
                  e.target.value === ''
                    ? ''
                    : (languages.find((code) => code === e.target.value) ?? '')
                onChange({ ...value, language: nextLanguage })
              }}
            >
              <option value="">Browser language ({languageNames.of(browserLanguage())})</option>
              {languages.map((code) => (
                <option key={code} value={code}>
                  {languageNames.of(code) || code}
                </option>
              ))}
            </select>
          </div>
          <div className="field">
            <Label htmlFor={`${id}-include`}>Include</Label>
            <select
              id={`${id}-include`}
              className="native-select w-full"
              disabled={value.mode === 'all'}
              value={activeMode}
              onChange={(e) => {
                const nextMode = normalizeLanguageMode(e.target.value)
                if (nextMode === 'all') return
                setLastMode(nextMode)
                onChange({ ...value, mode: nextMode })
              }}
            >
              <option value="preferred">Preferred only</option>
              <option value="multi">Preferred + MULTI</option>
              <option value="unknown">Preferred + MULTI + unknown</option>
            </select>
          </div>
        </div>
      </div>
    )
  }
  return (
    <div className="flex flex-wrap items-end gap-3">
      <label className="flex items-center gap-3 self-center text-sm">
        <Switch
          aria-label="Filter languages"
          checked={value.mode !== 'all'}
          onCheckedChange={(checked) => {
            if (!checked && value.mode !== 'all') setLastMode(value.mode)
            onChange({ ...value, mode: checked ? activeMode : 'all' })
          }}
        />
        Filter languages
      </label>
      <div className="field min-w-0 max-w-full">
        <Label htmlFor={`${id}-language`}>Preferred language</Label>
        <select
          id={`${id}-language`}
          className="native-select max-w-full"
          value={value.language}
          disabled={value.mode === 'all' && !sorting}
          onChange={(e) => {
            const nextLanguage =
              e.target.value === '' ? '' : (languages.find((code) => code === e.target.value) ?? '')
            onChange({ ...value, language: nextLanguage })
          }}
        >
          <option value="">Browser language ({languageNames.of(browserLanguage())})</option>
          {languages.map((code) => (
            <option key={code} value={code}>
              {languageNames.of(code) || code}
            </option>
          ))}
        </select>
      </div>
      <div className="field min-w-0 max-w-full">
        <Label htmlFor={`${id}-include`}>Include</Label>
        <select
          id={`${id}-include`}
          className="native-select max-w-full"
          disabled={value.mode === 'all'}
          value={activeMode}
          onChange={(e) => {
            const nextMode = normalizeLanguageMode(e.target.value)
            if (nextMode === 'all') return
            setLastMode(nextMode)
            onChange({ ...value, mode: nextMode })
          }}
        >
          <option value="preferred">Preferred only</option>
          <option value="multi">Preferred + MULTI</option>
          <option value="unknown">Preferred + MULTI + unknown</option>
        </select>
      </div>
    </div>
  )
}
