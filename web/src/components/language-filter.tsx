import { useId, useState } from 'react'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import {
  browserLanguage,
  languageChoices,
  languageDisplayName,
  normalizeLanguageMode,
  type LanguagePreferences,
} from '@/lib/language-preferences'

export function LanguageFilter({
  value,
  onChange,
  sorting = false,
}: {
  value: LanguagePreferences
  onChange: (value: LanguagePreferences) => void
  sorting?: boolean
}) {
  const id = useId()
  const [lastMode, setLastMode] = useState<Exclude<LanguagePreferences['mode'], 'all'>>(
    value.mode === 'all' ? 'unknown' : value.mode,
  )
  const activeMode = value.mode === 'all' ? lastMode : value.mode
  const languages = languageChoices([value.language])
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
            onChange={(e) => onChange({ ...value, language: e.target.value })}
          >
            <option value="">Browser language ({languageDisplayName(browserLanguage())})</option>
            {languages.map((option) => (
              <option key={option.value} value={option.value}>
                {option.label}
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
