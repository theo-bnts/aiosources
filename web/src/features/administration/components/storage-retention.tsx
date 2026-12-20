import { QUERY_KEYS } from '@/lib/query-keys'
import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { api, isRevisionConflict } from '@/lib/api'
import { isWholeNumberString } from '@/lib/format'
import { useRevisionSave } from '@/lib/use-revision-mutation'
import { useUnsavedChanges } from '@/lib/unsaved-changes'
import { ErrorNotice, Loading } from '@/components/common'
import { RevisionFormFooter } from '@/components/revision-form-footer'
import { storageImpactHelp } from '@/features/administration/components/storage-indexes'
import { Disclosure } from '@/components/ui/disclosure'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'

const groups = [
  [
    'diagnostics',
    'Source diagnostics (days)',
    'high',
    'medium',
    'Processed records, responses, source events and completed run details. Checkpoints and preparation needed for unfinished imports remain protected.',
  ],
  [
    'changes',
    'Published changes (days)',
    'high',
    'medium',
    'Additions, edits, deletions and their retained field differences. Imported torrents and matching decisions are unaffected.',
  ],
  ['logs', 'Activity logs (days)', 'medium', 'low', undefined],
  [
    'operations',
    'Operation history (days)',
    'low',
    'low',
    'Finished metadata, identification and debrid operations, including saved download preparation follow-up. Active operations remain protected.',
  ],
  [
    'requests',
    'Stremio request history (days)',
    'low',
    'low',
    'Retained Stremio request results. This does not remove availability from the shared debrid cache.',
  ],
  [
    'sharing',
    'Catalog sharing changes (days)',
    'high',
    'medium',
    'The change journal used for synchronization. The current snapshot needed by active shares is retained; older readers restart with a full synchronization when their cursor expires.',
  ],
] as const
type Settings = {
  revision: number
  days: Record<string, number>
  request_limit: number
  request_results: boolean
}

export function StorageRetentionPanel() {
  const [open, setOpen] = useState(false)
  const [draft, setDraft] = useState<{ revision: number; values: Record<string, string> } | null>(
    null,
  )
  const queryKey = QUERY_KEYS.storageRetention
  const query = useQuery({
    queryKey,
    enabled: open,
    queryFn: ({ signal }) => api<Settings>('/settings/storage/retention', { signal }),
  })
  const historyQuery = useQuery({
    queryKey: [...QUERY_KEYS.runtimeSettings, 'history'],
    enabled: open,
    queryFn: ({ signal }) =>
      api<{ revision: number; values: Record<string, number> }>('/settings/runtime/history', {
        signal,
      }),
  })
  const defaultRetentionDays = String(historyQuery.data?.values?.days ?? 7)
  const values = draft?.values ?? {
    ...Object.fromEntries(
      Object.entries(query.data?.days ?? {}).map(([key, days]) => [
        key,
        days < 0 ? '' : String(days),
      ]),
    ),
    request_limit: String(query.data?.request_limit ?? 10000),
    request_results: String(query.data?.request_results ?? true),
  }
  function edit(key: string, value: string) {
    const saved = query.data
    const revision = draft?.revision ?? saved!.revision
    const nextValues = { ...values, [key]: value }
    if (
      saved &&
      revision === saved.revision &&
      nextValues.request_limit === String(saved.request_limit) &&
      nextValues.request_results === String(saved.request_results) &&
      groups.every(([k]) => nextValues[k] === (saved.days[k] === -1 ? '' : String(saved.days[k])))
    ) {
      setDraft(null)
    } else {
      setDraft({ revision, values: nextValues })
    }
    save.reset()
  }
  const save = useRevisionSave<Settings>({
    queryKey,
    path: '/settings/storage/retention',
    revisionOf: (value) => value.revision,
    onCommitted: () => setDraft(null),
  })
  const dirty =
    draft !== null &&
    (values.request_limit !== String(query.data?.request_limit) ||
      values.request_results !== String(query.data?.request_results) ||
      groups.some(
        ([key]) =>
          values[key] !== (query.data?.days[key] === -1 ? '' : String(query.data?.days[key])),
      ))
  const conflict = Boolean(
    draft !== null && isRevisionConflict(draft.revision, query.data?.revision, save.error),
  )
  const invalid =
    !isWholeNumberString(values.request_limit, 0, 1000000) ||
    groups.some(([key]) => values[key] !== '' && !isWholeNumberString(values[key], 0, 3650))
  useUnsavedChanges(dirty, 'retention overrides', save.isPending)
  return (
    <Disclosure
      title="Retention overrides"
      open={open}
      onOpenChange={setOpen}
      help={
        <>
          <p>
            Leave a field blank to use the default retention in History retention. Enter 0 to remove
            that history progressively during cleanup.
          </p>
          <p>
            Shortening retention permanently removes older history. Published torrents, metadata,
            manual matching and required recovery/synchronization evidence are preserved. PostgreSQL
            may keep freed space allocated for reuse.
          </p>
          <p>
            Storage and performance levels describe the relative impact of retaining more data.
            Cleanup frequency and batch size remain in History retention.
          </p>
        </>
      }
    >
      <ErrorNotice error={query.error} retry={() => void query.refetch()} />
      {query.isPending
        ? open && <Loading label="Loading retention overrides" />
        : query.data && (
            <form
              aria-label="Retention overrides"
              className="space-y-5"
              onSubmit={(event) => {
                event.preventDefault()
                if (draft && dirty && !conflict && !invalid)
                  save.mutate({
                    revision: draft.revision,
                    request_limit: Number(values.request_limit),
                    request_results: values.request_results === 'true',
                    days: Object.fromEntries(
                      groups.map(([key]) => [key, values[key] === '' ? -1 : Number(values[key])]),
                    ),
                  })
              }}
            >
              <div className="form-grid">
                {groups.map(([key, label, storage, performance, help]) => (
                  <div key={key} className="field">
                    <Label
                      htmlFor={`storage-retention-${key}`}
                      help={storageImpactHelp(help, storage, performance)}
                    >
                      {label}
                    </Label>
                    <Input
                      id={`storage-retention-${key}`}
                      type="number"
                      min={0}
                      max={3650}
                      step={1}
                      value={values[key] ?? ''}
                      placeholder={defaultRetentionDays}
                      disabled={save.isPending}
                      onChange={(event) => edit(key, event.target.value)}
                    />
                  </div>
                ))}
              </div>
              <div className="field">
                <Label
                  htmlFor="storage-request-limit"
                  help={storageImpactHelp(
                    'Maximum retained Stremio requests, in addition to their age limit. Use 0 for no count limit. Reductions are applied progressively; cumulative request statistics are retained.',
                    'high',
                    'medium',
                  )}
                >
                  Maximum retained Stremio requests
                </Label>
                <Input
                  id="storage-request-limit"
                  type="number"
                  min={0}
                  max={1000000}
                  step={1}
                  placeholder="10000"
                  value={values.request_limit}
                  disabled={save.isPending}
                  onChange={(event) => edit('request_limit', event.target.value)}
                />
              </div>
              <div className="switch-row items-start">
                <div className="min-w-0 space-y-1">
                  <Label
                    htmlFor="storage-request-results"
                    help={storageImpactHelp(
                      'Keep the returned result summaries in request details. Disabling this retains request counts, outcomes and provider calls, but omits new result lists. It does not change the results sent to Stremio or cached availability.',
                      'high',
                      'low',
                    )}
                  >
                    Stremio result details
                  </Label>
                </div>
                <Switch
                  id="storage-request-results"
                  checked={values.request_results === 'true'}
                  disabled={save.isPending}
                  onCheckedChange={(checked) => edit('request_results', String(checked))}
                />
              </div>
              <RevisionFormFooter
                conflict={conflict}
                conflictMessage="Retention overrides changed elsewhere."
                reloadLabel="Reload saved value"
                onReload={() => {
                  setDraft(null)
                  save.reset()
                }}
                error={save.error}
                dirty={dirty}
                invalid={invalid}
                invalidMessage="Enter whole numbers within the allowed ranges."
                saving={save.isPending}
                saved={save.isSuccess}
              />
            </form>
          )}
    </Disclosure>
  )
}
