import {
  ArrowCounterClockwiseIcon,
  PencilSimpleIcon,
  PlusIcon,
  TrashIcon,
  XIcon,
} from '@phosphor-icons/react'
import { createContext, useContext, useEffect, useId, useState, type ReactNode } from 'react'

import {
  validateJSONValue,
  type ProviderJSON,
  type ProviderPath,
} from '@/features/sources/lib/provider-json'
import { Button } from '@/components/ui/button'
import { Disclosure } from '@/components/ui/disclosure'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { InfoTip } from '@/components/ui/info-tip'
import { CodeEditor } from '@/components/lazy-code-editor'

export interface SourceEditorContextValue {
  document: ProviderJSON
  savedDocument?: ProviderJSON
  readOnly: boolean
  change: (edit: (document: ProviderJSON) => void) => void
  reportDraft: (id: string, invalid: boolean) => void
}
export const SourceEditorContext = createContext<SourceEditorContextValue | null>(null)
export function useSourceEditor() {
  const value = useContext(SourceEditorContext)
  if (!value) throw new Error('Source controls require an editor context.')
  return value
}

interface FieldProps {
  path: ProviderPath
  label: string
  help?: ReactNode
}

export function TextField({
  path,
  label,
  help,
  placeholder,
  readOnly = false,
  action,
}: FieldProps & { placeholder?: string; readOnly?: boolean; action?: ReactNode }) {
  const { document, change } = useSourceEditor()
  const id = useId()
  const value = document.getIn(path)
  const mismatch = value !== undefined && typeof value !== 'string'
  const input = (
    <Input
      id={id}
      className={action ? 'min-w-0 flex-1' : undefined}
      value={typeof value === 'string' ? value : ''}
      placeholder={placeholder}
      readOnly={readOnly}
      aria-describedby={mismatch ? `${id}-help` : undefined}
      onChange={(event) => change((next) => next.setIn(path, event.target.value))}
    />
  )
  return (
    <div className="field min-w-0">
      <Label htmlFor={id} help={help}>
        {label}
      </Label>
      {action ? (
        <div className="flex min-w-0 flex-col gap-2 lg:flex-row">
          {input}
          {action}
        </div>
      ) : (
        input
      )}
      {mismatch && (
        <p id={`${id}-help`} className="notice notice-error notice-compact" role="alert">
          The current value is not text. Enter text to replace it, or repair it in JSON.
        </p>
      )}
    </div>
  )
}

export function SelectField({
  path,
  label,
  help,
  choices,
  required = false,
  fallback = required ? 'Choose a value' : 'Not set (use default)',
  labels = {},
  action,
}: FieldProps & {
  choices: readonly string[]
  required?: boolean
  fallback?: string
  labels?: Record<string, string>
  action?: ReactNode
}) {
  const { document, change } = useSourceEditor()
  const id = useId()
  const value = document.getIn(path)
  const current = typeof value === 'string' ? value : ''
  const select = (
    <select
      id={id}
      className={action ? 'native-select min-w-0 w-full lg:flex-1' : 'native-select w-full'}
      value={current}
      onChange={(event) =>
        change((next) =>
          event.target.value ? next.setIn(path, event.target.value) : next.deleteIn(path),
        )
      }
    >
      {(!required || !current) && (
        <option value="" disabled={required}>
          {fallback}
        </option>
      )}
      {current && !choices.includes(current) && (
        <option value={current}>{current} (current)</option>
      )}
      {choices.map((choice) => (
        <option key={choice} value={choice}>
          {labels[choice] ?? choice}
        </option>
      ))}
    </select>
  )
  return (
    <div className="field min-w-0">
      <Label htmlFor={id} help={help}>
        {label}
      </Label>
      {action ? (
        <div className="flex min-w-0 flex-col gap-2 lg:flex-row">
          {select}
          {action}
        </div>
      ) : (
        select
      )}
    </div>
  )
}

export function BooleanField({
  path,
  label,
  help,
  required = false,
  allowEnabled = true,
}: FieldProps & { required?: boolean; allowEnabled?: boolean }) {
  const { document, change } = useSourceEditor()
  const id = useId()
  const value = document.getIn(path)
  return (
    <div className="field">
      <div className="switch-row">
        <Label htmlFor={id} help={help}>
          {label}
        </Label>
        <Switch
          id={id}
          checked={value === true}
          disabled={!allowEnabled && value !== true}
          onCheckedChange={(enabled) => change((next) => next.setIn(path, enabled))}
        />
      </div>
      {!required && typeof value === 'boolean' && (
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="self-start"
          onClick={() => change((next) => next.deleteIn(path))}
        >
          <ArrowCounterClockwiseIcon aria-hidden="true" />
          Use default
        </Button>
      )}
    </div>
  )
}

// Invalid drafts are retained locally and block save/navigation until repaired or discarded.
// Valid fragments are spliced into the AST without converting numeric tokens to JS numbers.
export function JSONField({
  path,
  label,
  help,
  integer = false,
  multiline = false,
  required = typeof path[path.length - 1] === 'number',
  placeholder,
  action,
}: FieldProps & {
  integer?: boolean
  multiline?: boolean
  required?: boolean
  placeholder?: string
  action?: ReactNode
}) {
  const { document, change, reportDraft, readOnly } = useSourceEditor()
  const id = useId()
  const raw = document.rawIn(path)
  const [draft, setDraft] = useState(raw)
  const [error, setError] = useState('')
  useEffect(() => {
    setDraft(raw)
    setError('')
    reportDraft(id, false)
  }, [raw, id, reportDraft])
  useEffect(() => () => reportDraft(id, false), [id, reportDraft])
  function update(value: string) {
    setDraft(value)
    if (!value.trim() && !required) {
      change((next) => next.deleteIn(path))
      setError('')
      reportDraft(id, false)
      return
    }
    const invalid =
      validateJSONValue(value)[0] ||
      (integer && !/^-?(0|[1-9]\d*)$/.test(value.trim())
        ? 'Enter a whole number without quotes.'
        : '')
    setError(invalid)
    reportDraft(id, Boolean(invalid))
    if (!invalid) change((next) => next.setRawIn(path, value))
  }
  const singleLineInput = (
    <Input
      id={id}
      className={action ? 'min-w-0 flex-1 font-mono text-xs' : 'font-mono text-xs'}
      inputMode={integer ? 'numeric' : undefined}
      placeholder={placeholder}
      value={draft}
      aria-invalid={Boolean(error)}
      aria-describedby={error ? `${id}-help` : undefined}
      onChange={(event) => update(event.target.value)}
    />
  )
  return (
    <div className="field min-w-0">
      <Label htmlFor={multiline ? undefined : id} help={help}>
        {label}
      </Label>
      {multiline ? (
        <CodeEditor
          value={draft}
          onChange={update}
          label={label}
          height="150px"
          readOnly={readOnly}
          placeholder={placeholder}
          ariaInvalid={Boolean(error)}
          ariaDescribedBy={error ? `${id}-help` : undefined}
        />
      ) : action ? (
        <div className="flex min-w-0 flex-col gap-2 lg:flex-row">
          {singleLineInput}
          {action}
        </div>
      ) : (
        singleLineInput
      )}
      {error ? (
        <div
          id={`${id}-help`}
          className="notice notice-error notice-compact space-y-2"
          role="alert"
        >
          <p>{error} This draft has not been applied; save is blocked.</p>
          <Button
            variant="warning"
            size="sm"
            onClick={() => {
              setDraft(raw)
              setError('')
              reportDraft(id, false)
            }}
          >
            <XIcon aria-hidden="true" />
            Discard field draft
          </Button>
        </div>
      ) : null}
    </div>
  )
}

export function FieldGrid({ children }: { children: ReactNode }) {
  return <div className="form-grid">{children}</div>
}

export function FieldSection({
  title,
  description,
  children,
}: {
  title: string
  description?: string
  children: ReactNode
}) {
  return (
    <section
      data-settings-section={title}
      className="space-y-5 border-t border-border pt-6 first-of-type:border-0 first-of-type:pt-0"
    >
      <div className="flex items-center gap-1.5">
        <h3 className="font-medium">{title}</h3>
        {description && <InfoTip label={title}>{description}</InfoTip>}
      </div>
      {children}
    </section>
  )
}

export function OptionalSection({
  title,
  description,
  children,
  configuredPaths = [],
}: {
  title: string
  description?: string
  children: ReactNode
  configuredPaths?: ProviderPath[]
}) {
  const { document } = useSourceEditor()
  const configured = configuredPaths.some((path) => {
    const raw = document.rawIn(path)
    return raw !== '' && !['null', '{}', '[]'].includes(raw)
  })
  return (
    <Disclosure
      data-settings-section={title}
      help={description}
      helpLabel={title}
      title={
        <span className="flex flex-wrap items-center justify-between gap-2">
          <span>{title}</span>
          {configured && (
            <span className="text-xs font-normal text-muted-foreground">Configured</span>
          )}
        </span>
      }
    >
      {children}
    </Disclosure>
  )
}

function MapRow({
  path,
  name,
  strings,
  excludeKeys = [],
  keyPlaceholder = 'Parameter or field name',
  valuePlaceholder,
}: {
  path: ProviderPath
  name: string
  strings: boolean
  excludeKeys?: readonly string[]
  keyPlaceholder?: string
  valuePlaceholder?: string
}) {
  const { document, change, reportDraft } = useSourceEditor()
  const [key, setKey] = useState(name)
  const id = useId()
  const [error, setError] = useState('')
  useEffect(() => () => reportDraft(id, false), [id, reportDraft])
  return (
    <div className="grid min-w-0 items-start gap-3 rounded-2xl bg-black/25 p-3 sm:grid-cols-[minmax(0,0.8fr)_minmax(0,1fr)_auto]">
      <div className="field min-w-0">
        <Label htmlFor={id}>Key</Label>
        <Input
          id={id}
          className="font-mono text-xs"
          placeholder={keyPlaceholder}
          value={key}
          onChange={(event) => {
            setKey(event.target.value)
            setError('')
            reportDraft(id, event.target.value !== name)
          }}
        />
        {key !== name && (
          <Button
            size="sm"
            variant="outline"
            onClick={() => {
              if (!key || document.keysIn(path).includes(key) || excludeKeys.includes(key)) {
                setError('Enter a nonempty, unique key.')
                return
              }
              change((next) => {
                next.setRawIn([...path, key], next.rawIn([...path, name]))
                next.deleteIn([...path, name])
              })
              reportDraft(id, false)
            }}
          >
            <PencilSimpleIcon aria-hidden="true" />
            Rename key
          </Button>
        )}
        {key !== name && (
          <Button
            size="sm"
            variant="warning"
            onClick={() => {
              setKey(name)
              setError('')
              reportDraft(id, false)
            }}
          >
            <XIcon aria-hidden="true" />
            Discard rename
          </Button>
        )}
        {error && (
          <p className="notice notice-error notice-compact" role="alert">
            {error}
          </p>
        )}
      </div>
      {strings ? (
        <TextField
          path={[...path, name]}
          label={`Value for ${name}`}
          placeholder={valuePlaceholder ?? 'e.g. value'}
        />
      ) : (
        <JSONField
          path={[...path, name]}
          label={`JSON value for ${name}`}
          placeholder={valuePlaceholder ?? '"text", 123, true'}
          help={'Use JSON: "text", 123, true, null, arrays or objects.'}
          required
        />
      )}
      <Button
        variant="warning"
        size="icon-sm"
        className="sm:mt-7"
        aria-label={`Remove ${name}`}
        onClick={() => change((next) => next.deleteIn([...path, name]))}
      >
        <TrashIcon aria-hidden="true" />
      </Button>
    </div>
  )
}

// A name typed but not added yet would be lost by saving: it blocks the form
// until it is added or cleared, like every other unfinished field.
export function PendingEntry({ id, value }: { id: string; value: string }) {
  const { reportDraft } = useSourceEditor()
  const pending = value !== ''
  useEffect(() => {
    reportDraft(id, pending)
    return () => reportDraft(id, false)
  }, [id, pending, reportDraft])
  return pending ? (
    <p className="notice notice-warning notice-compact" role="status">
      Add this entry or clear the field before saving.
    </p>
  ) : null
}

export function MapField({
  path,
  label,
  help,
  strings = false,
  suggestions = [],
  excludeKeys = [],
  keyPlaceholder = 'Parameter or field name',
  valuePlaceholder,
}: FieldProps & {
  strings?: boolean
  suggestions?: readonly string[]
  excludeKeys?: readonly string[]
  keyPlaceholder?: string
  valuePlaceholder?: string
}) {
  const { document, change } = useSourceEditor()
  const [key, setKey] = useState('')
  const [error, setError] = useState('')
  const id = useId()
  const allKeys = document.keysIn(path)
  const keys = allKeys.filter((key) => !excludeKeys.includes(key))
  const kind = document.kindIn(path)
  return (
    <div className="min-w-0 space-y-3">
      <div className="flex items-center gap-1.5">
        <h4 className="text-sm font-medium">{label}</h4>
        {help && <InfoTip label={label}>{help}</InfoTip>}
      </div>
      {kind && kind !== 'object' && kind !== 'null' ? (
        <>
          <p className="notice notice-error notice-compact" role="alert">
            This value is not an object. Repair it here or in the full JSON definition.
          </p>
          <JSONField path={path} label={`${label} JSON`} placeholder='{"key": "value"}' multiline />
        </>
      ) : (
        <>
          {keys.map((name) => (
            <MapRow
              key={name}
              path={path}
              name={name}
              strings={strings}
              excludeKeys={excludeKeys}
              keyPlaceholder={keyPlaceholder}
              valuePlaceholder={valuePlaceholder}
            />
          ))}
          {!keys.length && <p className="help">No entries configured.</p>}
          <div className="flex flex-wrap items-end gap-2">
            <div className="field min-w-0 flex-1">
              <Label htmlFor={id}>New key</Label>
              <Input
                id={id}
                value={key}
                onChange={(event) => {
                  setKey(event.target.value)
                  setError('')
                }}
                placeholder={keyPlaceholder}
                list={suggestions.length ? `${id}-suggestions` : undefined}
              />
              {suggestions.length > 0 && (
                <datalist id={`${id}-suggestions`}>
                  {suggestions
                    .filter((value) => !keys.includes(value))
                    .map((value) => (
                      <option key={value} value={value} />
                    ))}
                </datalist>
              )}
            </div>
            <Button
              variant="outline"
              size="sm"
              disabled={!key}
              onClick={() => {
                if (allKeys.includes(key) || excludeKeys.includes(key)) {
                  setError('That key is already configured.')
                  return
                }
                change((next) => next.setIn([...path, key], ''))
                setKey('')
              }}
            >
              <PlusIcon aria-hidden="true" />
              Add entry
            </Button>
          </div>
          <PendingEntry id={id} value={key} />
          {error && (
            <p className="notice notice-error notice-compact" role="alert">
              {error}
            </p>
          )}
        </>
      )}
    </div>
  )
}

export function ArrayField({
  path,
  label,
  help,
  initial,
  children,
}: FieldProps & { initial: unknown; children: (path: ProviderPath, index: number) => ReactNode }) {
  const { document, change } = useSourceEditor()
  const [version, setVersion] = useState(0)
  const count = document.lengthIn(path)
  const kind = document.kindIn(path)
  return (
    <div className="space-y-4">
      <div className="flex items-center gap-1.5">
        <h4 className="text-sm font-medium">{label}</h4>
        {help && <InfoTip label={label}>{help}</InfoTip>}
      </div>
      {kind && kind !== 'array' && kind !== 'null' ? (
        <>
          <p className="notice notice-error notice-compact" role="alert">
            This value is not an array. Repair it here or in the full JSON definition.
          </p>
          <JSONField path={path} label={`${label} JSON`} placeholder="[]" multiline />
        </>
      ) : (
        <>
          {Array.from({ length: count }, (_, index) => (
            <div className="space-y-4 border-l-2 border-border pl-4" key={`${version}:${index}`}>
              <div className="flex items-center justify-between gap-3">
                <span className="mono text-muted-foreground">
                  {label} · {index + 1}
                </span>
                <Button
                  variant="warning"
                  size="icon-sm"
                  aria-label={`Remove ${label} ${index + 1}`}
                  onClick={() => {
                    setVersion((current) => current + 1)
                    change((next) => next.deleteIn([...path, index]))
                  }}
                >
                  <TrashIcon aria-hidden="true" />
                </Button>
              </div>
              {children([...path, index], index)}
            </div>
          ))}
          {!count && <p className="help">No entries configured.</p>}
          <Button
            variant="outline"
            size="sm"
            onClick={() => change((next) => next.setIn([...path, count], initial))}
          >
            <PlusIcon aria-hidden="true" />
            Add {label.toLowerCase()}
          </Button>
        </>
      )}
    </div>
  )
}

export function StringArrayField({ placeholder, ...props }: FieldProps & { placeholder?: string }) {
  return (
    <ArrayField {...props} initial="">
      {(path, index) => (
        <TextField path={path} label={`${props.label} ${index + 1}`} placeholder={placeholder} />
      )}
    </ArrayField>
  )
}
