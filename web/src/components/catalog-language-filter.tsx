import { useState } from 'react'
import { Switch } from '@/components/ui/switch'
import { MultiSelect } from '@/components/ui/multi-select'
import { Label } from '@/components/ui/label'
import { browserLanguage, languageChoices } from '@/lib/language-preferences'

export function CatalogLanguageFilter({
  id,
  switchAriaLabel,
  switchLabel,
  fieldLabel,
  fieldHelp,
  value,
  disabled,
  onChange,
}: {
  id: string
  switchAriaLabel: string
  switchLabel: string
  fieldLabel: string
  fieldHelp: string
  value: string[]
  disabled: boolean
  onChange: (languages: string[]) => void
}) {
  const browser = browserLanguage()
  const [remembered, setRemembered] = useState<string[]>(() => (value.length ? value : [browser]))
  const options = languageChoices(value)
    .sort((a, b) => Number(b.value === browser) - Number(a.value === browser))
    .map((option) => ({
      ...option,
      label: option.value === browser ? `Browser language (${option.label})` : option.label,
    }))
  return (
    <div className="space-y-4">
      <div className="switch-row">
        <Label htmlFor={`${id}-enabled`}>{switchLabel}</Label>
        <Switch
          id={`${id}-enabled`}
          aria-label={switchAriaLabel}
          checked={value.length > 0}
          disabled={disabled}
          onCheckedChange={(checked) => {
            if (!checked && value.length > 0) setRemembered(value)
            onChange(checked ? (remembered.length ? remembered : [browser]) : [])
          }}
        />
      </div>
      <div className="field">
        <Label htmlFor={id} help={fieldHelp}>
          {fieldLabel}
        </Label>
        <MultiSelect
          id={id}
          label={fieldLabel}
          allLabel="All languages"
          value={value}
          disabled={disabled || !value.length}
          options={options}
          onChange={(selected) => {
            if (selected.length > 0) setRemembered(selected)
            onChange(selected)
          }}
        />
      </div>
    </div>
  )
}
