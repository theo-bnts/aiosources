import type { ReactNode } from 'react'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { isWholeNumberString, number } from '@/lib/format'

// The number stays as typed until it is saved. An optional field accepts a
// blank value, whose meaning its placeholder shows.
export function WholeNumberField({
  id,
  label,
  help,
  min,
  max,
  value,
  placeholder,
  optional = false,
  disabled,
  onChange,
}: {
  id: string
  label: string
  help?: ReactNode
  min: number
  max: number
  value: string
  placeholder?: string
  optional?: boolean
  disabled: boolean
  onChange: (value: string) => void
}) {
  const invalid = !(optional && value === '') && !isWholeNumberString(value, min, max)
  return (
    <div className="field">
      <Label htmlFor={id} help={help}>
        {label}
      </Label>
      <Input
        id={id}
        type="number"
        min={min}
        max={max}
        step={1}
        required={!optional}
        placeholder={placeholder}
        value={value}
        disabled={disabled}
        aria-invalid={invalid}
        aria-describedby={invalid ? `${id}-help` : undefined}
        onChange={(event) => onChange(event.target.value)}
      />
      {invalid && (
        <p className="notice notice-error notice-compact" role="alert" id={`${id}-help`}>
          Enter a whole number between {number(min)} and {number(max)}
          {optional && ', or leave it blank'}.
        </p>
      )}
    </div>
  )
}
