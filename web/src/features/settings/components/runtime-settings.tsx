import { QUERY_KEYS } from '@/lib/query-keys'
import { useState } from 'react'
import {
  runtimeSections,
  type RuntimeField,
  type RuntimeSection,
} from '@/features/settings/lib/runtime-settings-definitions'
import { useQuery } from '@tanstack/react-query'
import { api, isRevisionConflict } from '@/lib/api'
import { isWholeNumberString } from '@/lib/format'
import { useRevisionSave } from '@/lib/use-revision-mutation'
import { useUnsavedChanges } from '@/lib/unsaved-changes'
import { ErrorNotice, Loading } from '@/components/common'
import { RevisionFormFooter } from '@/components/revision-form-footer'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Disclosure } from '@/components/ui/disclosure'

type Settings = { revision: number; values: Record<string, number>; automatic_workers?: number }
type Draft = { base: Settings; values: Record<string, string> }

export function RuntimeSettingsPanel({
  section,
  scopeHelp,
}: {
  section: RuntimeSection
  scopeHelp?: string
}) {
  const definition = runtimeSections[section]
  const [open, setOpen] = useState(false)
  const [draft, setDraft] = useState<Draft | null>(null)
  const queryKey = [...QUERY_KEYS.runtimeSettings, section]
  const path = `/settings/runtime/${section}`
  const query = useQuery({
    queryKey,
    enabled: open,
    queryFn: ({ signal }) => api<Settings>(path, { signal }),
  })
  const save = useRevisionSave<Settings>({
    queryKey,
    path,
    revisionOf: (value) => value.revision,
    onCommitted: () => setDraft(null),
  })
  const values =
    draft?.values ??
    Object.fromEntries(
      Object.entries(query.data?.values ?? {}).map(([key, value]) => [key, String(value)]),
    )
  const dirty =
    draft !== null &&
    Object.entries(draft.values).some(([key, value]) => value !== String(draft.base.values[key]))
  const conflict = Boolean(
    draft !== null && isRevisionConflict(draft.base.revision, query.data?.revision, save.error),
  )
  const relationshipIssue =
    section === 'source_retries' && Number(values.initial_seconds) > Number(values.maximum_seconds)
      ? 'The maximum retry delay must cover the initial delay.'
      : section === 'identification' &&
          Number(values.transaction_batch) > Number(values.queue_batch)
        ? 'The saved batch cannot exceed the queued batch.'
        : section === 'metadata' && Number(values.publication_batch) > Number(values.queue_batch)
          ? 'The saved batch cannot exceed the fetched batch.'
          : section === 'metadata_retries' &&
              (Number(values.sync_retry_seconds) > Number(values.sync_retry_max_seconds) ||
                Number(values.detail_retry_seconds) > Number(values.detail_retry_max_seconds))
            ? 'Each maximum retry delay must cover its initial delay.'
            : section === 'debrid_retries' &&
                Number(values.delay_minutes) > Number(values.maximum_hours) * 60
              ? 'The maximum retry delay must cover the initial delay.'
              : (section === 'security' || section === 'trusted_security') &&
                  (Number(values.login_per_minute) > Number(values.login_global_per_minute) ||
                    Number(values.login_account_per_minute ?? 0) >
                      Number(values.login_global_per_minute))
                ? section === 'security'
                  ? 'Total sign-in capacity must cover the per-address limit.'
                  : 'Total sign-in capacity must cover the per-address and per-account limits.'
                : undefined
  const invalid =
    Boolean(relationshipIssue) ||
    definition.fields.some(([key, , min, max]) => !isWholeNumberString(values[key], min, max))
  useUnsavedChanges(dirty, definition.title.toLowerCase(), save.isPending)
  return (
    <Disclosure
      id={`runtime-${section}`}
      title={definition.title}
      open={open}
      onOpenChange={setOpen}
      help={
        <>
          <p>{scopeHelp ? `${definition.help} ${scopeHelp}` : definition.help}</p>
          {section === 'identification' && query.data?.automatic_workers !== undefined && (
            <p>Automatic currently uses {query.data.automatic_workers} workers on this process.</p>
          )}
        </>
      }
    >
      <ErrorNotice error={query.error} retry={() => void query.refetch()} />
      {query.isPending
        ? open && <Loading label={`Loading ${definition.title.toLowerCase()}`} />
        : query.data && (
            <form
              className="space-y-5"
              aria-label={definition.title}
              onSubmit={(event) => {
                event.preventDefault()
                if (draft && dirty && !invalid && !conflict)
                  save.mutate({
                    revision: draft.base.revision,
                    values: Object.fromEntries(
                      Object.entries(draft.values).map(([key, value]) => [key, Number(value)]),
                    ),
                  })
              }}
            >
              <div className="form-grid">
                {(definition.fields as readonly RuntimeField[]).map(
                  ([key, label, min, max, defaultValue, fieldHelp]) => {
                    const id = `runtime-${section}-${key}`
                    const fieldInvalid = !isWholeNumberString(values[key], min, max)
                    const workerHelp =
                      section === 'identification' &&
                      key === 'workers' &&
                      query.data?.automatic_workers !== undefined ? (
                        <>
                          <p>{fieldHelp}</p>
                          <p>
                            Automatic currently uses {query.data.automatic_workers} workers on this
                            process.
                          </p>
                        </>
                      ) : (
                        fieldHelp
                      )
                    return (
                      <div className="field" key={key}>
                        <Label htmlFor={id} help={workerHelp}>
                          {label}
                        </Label>
                        <Input
                          id={id}
                          name={key}
                          type="number"
                          min={min}
                          max={max}
                          step={1}
                          required
                          placeholder={String(defaultValue)}
                          value={values[key] ?? ''}
                          disabled={save.isPending}
                          aria-invalid={fieldInvalid}
                          aria-describedby={fieldInvalid ? `${id}-help` : undefined}
                          onChange={(event) => {
                            const saved = query.data!
                            const base = draft?.base ?? saved
                            const nextValues = { ...values, [key]: event.target.value }
                            if (
                              base.revision === saved.revision &&
                              Object.entries(nextValues).every(
                                ([k, v]) => v === String(saved.values[k]),
                              )
                            ) {
                              setDraft(null)
                            } else {
                              setDraft({ base, values: nextValues })
                            }
                            save.reset()
                          }}
                        />
                        {fieldInvalid && (
                          <p
                            className="notice notice-error notice-compact"
                            role="alert"
                            id={`${id}-help`}
                          >
                            Enter a whole number between {min} and {max}.
                          </p>
                        )}
                      </div>
                    )
                  },
                )}
              </div>
              <RevisionFormFooter
                conflict={conflict}
                conflictMessage="These settings changed elsewhere. Load the saved values before editing again."
                reloadLabel="Use saved values"
                onReload={() => {
                  setDraft(null)
                  save.reset()
                }}
                error={save.error}
                hideErrorOnConflict
                dirty={dirty}
                invalid={invalid}
                invalidMessage={relationshipIssue ?? 'Enter values within the indicated ranges.'}
                saving={save.isPending}
                saved={save.isSuccess}
              />
            </form>
          )}
    </Disclosure>
  )
}
