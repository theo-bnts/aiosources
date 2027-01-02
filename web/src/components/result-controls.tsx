import { useEffect, useId, useState } from 'react'
import { ArrowDownIcon, ArrowUpIcon } from '@phosphor-icons/react'
import { Button } from '@/components/ui/button'
import { Disclosure } from '@/components/ui/disclosure'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { runtimeFields } from '@/lib/contracts.generated'
import { sortFields, type ResultPreferences, type SortRule } from '@/lib/result-preferences'

export function ResultSorting({
  value = [],
  onChange,
  language = false,
  sources = true,
  seeders = false,
  defaultOrder = 'largest first',
}: {
  value?: SortRule[]
  onChange: (value: SortRule[]) => void
  language?: boolean
  sources?: boolean
  seeders?: boolean
  defaultOrder?: string
}) {
  const id = useId()
  const options = sortFields.filter(
    (field) =>
      (language || field.value !== 'language') &&
      (sources || field.value !== 'source') &&
      (seeders || field.value !== 'seeders'),
  )
  return (
    <Disclosure
      title="Sorting"
      help={`Rules apply from top to bottom. Descending puts cached results, preferred languages${seeders ? ', more seeders' : ''} and larger sizes first. Without custom rules: ${defaultOrder}.`}
    >
      <div className="space-y-4">
        {[0, 1, 2].map((index) => {
          const rule = value[index]
          return (
            <div key={index} className="field min-w-0">
              <Label htmlFor={`${id}-${index}`}>
                {index === 0 ? 'Sort by' : `Then by (${index + 1})`}
              </Label>
              <div className="flex min-w-0 items-center gap-2">
                <select
                  id={`${id}-${index}`}
                  className="native-select min-w-0 flex-1"
                  value={rule?.field ?? ''}
                  disabled={index > value.length}
                  onChange={(event) => {
                    const field = options.find((option) => option.value === event.target.value)
                    const next = [...value]
                    if (field) next[index] = { field: field.value, direction: field.direction }
                    else next.splice(index, 1)
                    onChange(next)
                  }}
                >
                  <option value="">None</option>
                  {options.map((field) => (
                    <option
                      key={field.value}
                      value={field.value}
                      disabled={value.some(
                        (other, at) =>
                          at !== index &&
                          (other.field === field.value ||
                            (['age', 'published'].includes(other.field) &&
                              ['age', 'published'].includes(field.value))),
                      )}
                    >
                      {field.label}
                    </option>
                  ))}
                </select>
                <Button
                  type="button"
                  variant="outline"
                  size="icon"
                  disabled={!rule}
                  aria-label={`${index === 0 ? 'Sort' : `Sort ${index + 1}`} direction: ${rule?.direction === 'asc' ? 'ascending' : 'descending'}`}
                  title={
                    rule?.direction === 'asc'
                      ? 'Ascending · click to reverse'
                      : 'Descending · click to reverse'
                  }
                  onClick={() =>
                    onChange(
                      value.map((item, at) =>
                        at === index
                          ? { ...item, direction: item.direction === 'asc' ? 'desc' : 'asc' }
                          : item,
                      ),
                    )
                  }
                >
                  {rule?.direction === 'asc' ? (
                    <ArrowUpIcon aria-hidden="true" />
                  ) : (
                    <ArrowDownIcon aria-hidden="true" />
                  )}
                </Button>
              </div>
            </div>
          )
        })}
      </div>
    </Disclosure>
  )
}

export function ResponseTimeout({
  value,
  onChange,
  stream = true,
  disabled = false,
  help,
}: {
  value?: number
  onChange: (value?: number) => void
  stream?: boolean
  disabled?: boolean
  help?: string
}) {
  const id = useId()
  const max = stream ? 60 : 600
  return (
    <div className="field min-w-0">
      <Label htmlFor={id} help={help}>
        {stream ? 'Stream response timeout (seconds)' : 'Response timeout (seconds)'}
      </Label>
      <Input
        id={id}
        type="number"
        min={0}
        max={max}
        step={1}
        placeholder="Instance default"
        disabled={disabled}
        value={value || ''}
        onChange={(event) => {
          const parsed = Number(event.target.value)
          onChange(
            parsed > 0 && Number.isFinite(parsed)
              ? Math.min(max, Math.max(1, Math.trunc(parsed)))
              : undefined,
          )
        }}
      />
    </div>
  )
}

// In a page of results every value starts a search: wait until the number is
// complete instead of searching at each digit.
export function ResponseTimeoutFilter({
  value,
  onChange,
}: {
  value?: number
  onChange: (value?: number) => void
}) {
  const [draft, setDraft] = useState(value)
  useEffect(() => setDraft(value), [value])
  const apply = () => {
    if (draft !== value) onChange(draft)
  }
  return (
    <div
      className="min-w-0"
      onBlur={apply}
      onKeyDown={(event) => {
        if (event.key !== 'Enter') return
        event.preventDefault()
        apply()
      }}
    >
      <ResponseTimeout value={draft} onChange={setDraft} />
    </div>
  )
}

// Native query forms keep a scalar sort in their URL. Present the same neutral
// field names and direction control without introducing a second query format.
export function QuerySorting({
  value,
  onChange,
  options,
}: {
  value: string
  onChange: (value: string) => void
  options: { label: string; asc: string; desc: string }[]
}) {
  const id = useId()
  const selected =
    options.find((option) => option.asc === value || option.desc === value) ?? options[0]
  const ascending = selected.asc === value
  return (
    <Disclosure title="Sorting">
      <div className="field min-w-0">
        <Label htmlFor={id}>Sort by</Label>
        <div className="flex min-w-0 items-center gap-2">
          <select
            id={id}
            className="native-select min-w-0 flex-1"
            value={selected.desc}
            onChange={(event) => onChange(event.target.value)}
          >
            {options.map((option) => (
              <option key={option.desc} value={option.desc}>
                {option.label}
              </option>
            ))}
          </select>
          <Button
            type="button"
            variant="outline"
            size="icon"
            aria-label={`Sort direction: ${ascending ? 'ascending' : 'descending'}`}
            title={ascending ? 'Ascending · click to reverse' : 'Descending · click to reverse'}
            onClick={() => onChange(ascending ? selected.desc : selected.asc)}
          >
            {ascending ? <ArrowUpIcon aria-hidden="true" /> : <ArrowDownIcon aria-hidden="true" />}
          </Button>
        </div>
      </div>
    </Disclosure>
  )
}

export function ResultLimits<
  T extends ResultPreferences & { cached_only?: boolean; extra_checks?: number },
>({
  value,
  onChange,
  cache = false,
  localOnly = false,
}: {
  value: T
  onChange: (value: T) => void
  cache?: boolean
  localOnly?: boolean
}) {
  const id = useId()
  return (
    <div className="form-grid">
      <div className="field min-w-0">
        <Label
          htmlFor={`${id}-results`}
          help={
            value.cached_only
              ? 'Not used with Cached results only. The value is kept for later.'
              : cache
                ? 'Limits returned results and candidates for new cache checks.'
                : 'Limits apply across all pages.'
          }
        >
          Maximum results
        </Label>
        <Input
          id={`${id}-results`}
          type="number"
          min={0}
          max={10000}
          step={1}
          placeholder="No limit"
          disabled={value.cached_only}
          value={value.max_results || ''}
          onChange={(event) =>
            onChange({ ...value, max_results: Number(event.target.value) || undefined })
          }
        />
      </div>
      <div className="field min-w-0">
        <Label
          htmlFor={`${id}-cached`}
          help={
            localOnly
              ? 'Only saved checks are used. A number set here limits the list with Cached results only.'
              : cache
                ? 'New checks stop once this many cached results are known; the others stay Cache unverified. A number set here also limits the list with Cached results only. Leave empty to use the instance default, which never limits the list.'
                : 'The cached limit applies only with Cached results only.'
          }
        >
          {cache ? 'Cached results target' : 'Maximum cached results'}
        </Label>
        <Input
          id={`${id}-cached`}
          type="number"
          min={0}
          max={10000}
          step={1}
          placeholder={cache && !localOnly ? 'Instance default' : 'No limit'}
          disabled={(!cache || localOnly) && !value.cached_only}
          value={value.max_cached || ''}
          onChange={(event) =>
            onChange({ ...value, max_cached: Number(event.target.value) || undefined })
          }
        />
      </div>
      {cache && (
        <div className="field min-w-0">
          <Label
            htmlFor={`${id}-extra`}
            help="Releases each debrid service still checks in the background after the response. This answer does not change, but later requests know more cached results. Use 0 to stop at the response. Leave empty to use the instance default."
          >
            Extra checks after the response
          </Label>
          <Input
            id={`${id}-extra`}
            type="number"
            min={0}
            max={runtimeFields.stremio.extra_checks[1]}
            step={1}
            placeholder="Instance default"
            disabled={localOnly}
            value={value.extra_checks ?? ''}
            onChange={(event) =>
              onChange({
                ...value,
                extra_checks: event.target.value === '' ? undefined : Number(event.target.value),
              })
            }
          />
        </div>
      )}
      <ResponseTimeout
        value={value.response_seconds}
        onChange={(response_seconds) => onChange({ ...value, response_seconds })}
        stream={cache}
        disabled={localOnly}
        help={
          localOnly
            ? 'The availability timeout is kept for later. The instance request deadline still applies.'
            : cache
              ? 'Limits availability checks, within the instance request deadline.'
              : 'Can shorten the instance request deadline for this connection.'
        }
      />
    </div>
  )
}
