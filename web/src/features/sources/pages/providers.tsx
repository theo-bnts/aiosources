import {
  ArrowClockwiseIcon,
  BracketsCurlyIcon,
  CheckCircleIcon,
  DownloadSimpleIcon,
  FileArrowUpIcon,
  FilePlusIcon,
  FloppyDiskIcon,
  GitMergeIcon,
  MagnifyingGlassIcon,
  PencilSimpleIcon,
  PlayIcon,
  PlusIcon,
  TrashIcon,
  UploadSimpleIcon,
  XIcon,
} from '@phosphor-icons/react'
import { ImportLastRun } from '@/features/sources/components/import-last-run'
import { toggleProvider } from '@/features/sources/lib/provider-state'
import {
  ResultCount,
  ConfirmAction,
  Empty,
  ErrorNotice,
  Loading,
  PageHeader,
} from '@/components/common'
import { useNotification } from '@/lib/notifications'
import { useUnsavedChanges } from '@/lib/unsaved-changes'
import { useEffect, useMemo, useRef, useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { Link, useLocation, useNavigate, useParams } from 'react-router-dom'
import { routes } from '@/app/navigation/routes'
import { filesExplorerPath, sourceSettingsPath } from '@/app/navigation/source-navigation'
import { downloadBlob } from '@/lib/browser-download'
import { parseProviderJSON, rebaseProviderJSON } from '@/features/sources/lib/provider-json'

import { api, ApiError, queryClient, refreshData, COLLECTION_REFRESH_INTERVAL } from '@/lib/api'
import type {
  AdapterInfo,
  Items,
  ProviderDocument,
  ProviderSummary,
  ScheduleSummary,
  Validation,
} from '@/lib/types'
import { messageText } from '@/lib/format'
import { frequencyLabel } from '@/features/sources/lib/schedule-input'
import { Button } from '@/components/ui/button'
import { Spinner } from '@/components/ui/spinner'
import { Badge } from '@/components/ui/badge'
import { Switch } from '@/components/ui/switch'
import { InfoTip } from '@/components/ui/info-tip'
import {
  Table,
  TableHeader,
  TableRow,
  TableHead,
  TableBody,
  TableCell,
} from '@/components/ui/table'
import { CodeEditor } from '@/components/lazy-code-editor'
import { SourceEditor } from '@/features/sources/components/source-editor'
import { CollectDialog } from '@/features/sources/components/collect-dialog'
import { ListFilters, useListFilters } from '@/components/list-filters'
import { compareListNames } from '@/lib/list-view'
import { FormStatus } from '@/components/form-status'
import { SourceImportSettings } from '@/features/sources/components/source-import-settings'
import { useDetailBackLink, useListViewState } from '@/app/navigation/detail-navigation'

export function ProvidersPage() {
  const listState = useListViewState()
  const filters = useListFilters()
  const providers = useQuery({
    queryKey: ['providers'],
    queryFn: ({ signal }) => api<Items<ProviderSummary>>('/providers', { signal }),
  })
  const items = (providers.data?.items ?? [])
    .filter((source) => !source.remote_catalog)
    .sort(compareListNames)
  const schedules = useQuery({
    queryKey: ['schedules'],
    queryFn: ({ signal }) => api<Items<ScheduleSummary>>('/schedules', { signal }),
    refetchInterval: COLLECTION_REFRESH_INTERVAL,
  })
  const bySource = new Map((schedules.data?.items ?? []).map((item) => [item.provider_id, item]))
  const visible = items.filter(
    (source) =>
      filters.matchesItem(source.id, source.name, source.id, source.adapter) &&
      filters.matchesState(
        source.enabled ? 'enabled' : 'disabled',
        ...(!source.valid ? ['invalid'] : []),
      ),
  )
  const filtered = Boolean(filters.query || filters.selection || filters.state)
  const toggle = useMutation({
    mutationFn: toggleProvider,
    onSuccess: refreshData,
  })
  return (
    <div className="page">
      <PageHeader
        title="Sources"
        actions={
          <Button asChild>
            <Link to={routes.sources.indexers.torrents.newSource} state={listState}>
              <PlusIcon aria-hidden="true" />
              Add source
            </Link>
          </Button>
        }
      />
      <ErrorNotice
        error={toggle.error}
        retryLabel="Reload sources"
        retry={() => {
          void providers.refetch().then((result) => {
            if (!result.isError) toggle.reset()
          })
        }}
      />
      {providers.data && (items.length > 0 || filtered) && (
        <ListFilters
          filters={filters}
          entries={items}
          states={[
            { value: 'enabled', label: 'Enabled' },
            { value: 'disabled', label: 'Disabled' },
            { value: 'invalid', label: 'Needs fixing' },
          ]}
          count={visible.length}
          total={items.length}
        />
      )}
      {providers.data && !items.length && !filtered && <ResultCount total={0} label="sources" />}
      <ErrorNotice error={providers.error} retry={() => void providers.refetch()} />
      <ErrorNotice error={schedules.error} retry={() => void schedules.refetch()} />
      {providers.isPending ? (
        <Loading />
      ) : visible.length ? (
        <div className="grid items-stretch gap-4 xl:grid-cols-2">
          {visible.map((source) => (
            <SourceCard
              key={source.id}
              source={source}
              schedule={bySource.get(source.id)}
              listState={listState}
              scheduleUnavailable={schedules.isError}
              toggling={toggle.isPending}
              onToggle={() => toggle.mutate(source)}
            />
          ))}
        </div>
      ) : (
        !providers.isError && (
          <Empty
            title={filtered ? 'No sources match these filters' : 'No sources configured'}
            description={
              filtered
                ? 'Clear the filters to see your other sources.'
                : 'Add a source connection, check its settings, then preview the returned data before importing.'
            }
          />
        )
      )}
      <SourceImportSettings />
    </div>
  )
}

function SourceCard({
  source,
  schedule,
  listState,
  scheduleUnavailable,
  toggling,
  onToggle,
}: {
  source: ProviderSummary
  schedule?: ScheduleSummary
  listState: ReturnType<typeof useListViewState>
  scheduleUnavailable: boolean
  toggling: boolean
  onToggle: () => void
}) {
  const name = source.name || source.id
  const run = schedule?.last_run ?? source.last_run
  const active =
    schedule?.state === 'running' || run?.status === 'running' || run?.status === 'queued'
  const next =
    !active &&
    source.enabled &&
    source.valid &&
    schedule?.enabled &&
    (schedule.state === 'waiting' || schedule.state === 'paused') &&
    schedule.next_run_at
  // A skipped scheduler tick is normal while a collection owns this source.
  // Older clocks can retain that message after the active run has finished.
  const scheduleError =
    !active &&
    schedule?.last_error &&
    schedule.last_error !==
      'An active collection prevented this scheduled attempt; the next scheduled tick will retry'
      ? messageText(schedule.last_error)
      : ''
  const scheduleState =
    schedule?.state === 'blocked'
      ? 'Existing run needs review in History'
      : schedule?.state === 'invalid'
        ? 'Source needs review'
        : ''
  return (
    <section className="section-card flex h-full flex-col" aria-label={`Source ${name}`}>
      <div className="flex items-center justify-between gap-3">
        <h2 className="section-title min-w-0 flex-1 break-words">
          <Link className="data-link" to={sourceSettingsPath(source.id)} state={listState}>
            {name}
          </Link>
        </h2>
        <div className="flex shrink-0 items-center gap-3">
          {!source.valid && <Badge variant="warning">Needs fixing</Badge>}
          <Switch
            aria-label={`${source.enabled ? 'Disable' : 'Enable'} ${name}`}
            checked={source.enabled}
            disabled={!source.valid || toggling}
            onCheckedChange={onToggle}
          />
        </div>
      </div>
      <dl className="grid gap-4 text-sm md:grid-cols-2">
        <div>
          <dt className="text-muted-foreground">Schedule</dt>
          <dd className="mt-1">
            <Link
              className="data-link"
              to={`${sourceSettingsPath(source.id)}#schedules`}
              state={listState}
            >
              {schedule || scheduleUnavailable ? (
                <span>
                  {schedule
                    ? frequencyLabel(schedule.schedule.every, schedule.schedule.cron)
                    : 'Schedule unavailable'}
                </span>
              ) : (
                <Spinner label="Loading schedule" />
              )}
            </Link>
            {schedule &&
              !schedule.enabled &&
              (schedule.schedule.every || schedule.schedule.cron) && (
                <span className="ml-2 text-muted-foreground">Automatic imports disabled</span>
              )}
          </dd>
          {scheduleState && (
            <p className="notice notice-warning notice-compact mt-1.5">{scheduleState}</p>
          )}
          {scheduleError &&
            scheduleError !== scheduleState &&
            (!run ||
              !['failed', 'paused'].includes(run.status) ||
              scheduleError !== messageText(run.error || '')) && (
              <p className="notice notice-error notice-compact mt-1.5 break-words">
                {scheduleError}
              </p>
            )}
        </div>
        <ImportLastRun
          run={run}
          next={next || undefined}
          state={listState}
          hint={
            schedule?.state === 'paused' && !run?.error
              ? 'Budget reached · continues on the next tick'
              : undefined
          }
        />
      </dl>
      <div className="card-actions mt-auto">
        <CollectDialog
          providerId={source.id}
          trigger={
            <Button size="sm" disabled={!source.valid || !source.enabled || active}>
              <PlayIcon aria-hidden="true" />
              Run manual import
            </Button>
          }
        />
        <Button size="sm" variant="outline" asChild>
          <Link to={sourceSettingsPath(source.id)} state={listState}>
            <PencilSimpleIcon aria-hidden="true" />
            Edit
          </Link>
        </Button>
        <Button size="sm" variant="outline" asChild>
          <Link
            to={`${filesExplorerPath}?provider=${encodeURIComponent(source.id)}`}
            state={listState}
          >
            <MagnifyingGlassIcon aria-hidden="true" />
            View imported data
          </Link>
        </Button>
        <ConfirmAction
          title={`Delete source “${name}”?`}
          description="The source, imported torrents, import history and identifications will be permanently deleted. Stored secrets and shared metadata and debrid caches are kept. Access configured only for this source is revoked. This cannot be undone."
          label="Delete source"
          variant="destructive"
          trigger={
            <Button size="sm" variant="destructive" disabled={active}>
              <TrashIcon aria-hidden="true" />
              Delete
            </Button>
          }
          action={async () => {
            await api<void>(`/providers/${encodeURIComponent(source.id)}`, {
              method: 'DELETE',
              body: JSON.stringify({ revision: source.revision }),
            })
            await refreshData()
          }}
        />
      </div>
    </section>
  )
}

async function readSourceImport(file: File, limitKiB: number) {
  if (!file.name.toLowerCase().endsWith('.json'))
    throw new Error('Choose a .json source definition.')
  if (file.size > limitKiB * 1024) throw new Error(`The source definition exceeds ${limitKiB} KiB.`)
  let source: string
  try {
    source = new TextDecoder('utf-8', { fatal: true, ignoreBOM: true }).decode(
      await file.arrayBuffer(),
    )
  } catch {
    throw new Error('The source definition must be valid UTF-8.')
  }
  const parsed = parseProviderJSON(source)
  if (parsed.errors.length) throw new Error(`Import rejected. ${parsed.errors[0]}`)
  return source
}

export function ProviderEditor() {
  const { id } = useParams()
  const [template, setTemplate] = useState<AdapterInfo | null>(null)
  const [jsonDefinition, setJSONDefinition] = useState(false)
  const document = useQuery({
    queryKey: ['provider', id],
    queryFn: ({ signal }) =>
      api<ProviderDocument>(`/providers/${encodeURIComponent(id!)}`, { signal }),
    enabled: Boolean(id),
  })
  const adapters = useQuery({
    queryKey: ['adapters'],
    queryFn: ({ signal }) => api<Items<AdapterInfo>>('/adapters', { signal }),
    enabled: !id,
  })
  if (id)
    return (
      <div className="page">
        {document.isPending ? (
          <Loading />
        ) : !document.data ? (
          <>
            <PageHeader
              title="Source configuration"
              back={{ to: routes.sources.indexers.torrents.settings, label: 'All sources' }}
            />
            <ErrorNotice error={document.error} retry={() => void document.refetch()} />
          </>
        ) : (
          <>
            <ErrorNotice error={document.error} retry={() => void document.refetch()} />
            <ProviderForm key={id} document={document.data} sourceID={id} />
          </>
        )}
      </div>
    )
  if (jsonDefinition)
    return (
      <div className="page">
        <ProviderForm key="json" initialJSON="" />
      </div>
    )
  if (template)
    return (
      <div className="page">
        <ProviderForm key={`${template.type}:${template.profile ?? ''}`} template={template} />
      </div>
    )
  return (
    <div className="page">
      <PageHeader
        title="Add source"
        back={{ to: routes.sources.indexers.torrents.settings, label: 'All sources' }}
        actions={
          <Button variant="outline" onClick={() => setJSONDefinition(true)}>
            <BracketsCurlyIcon aria-hidden="true" />
            Use JSON
          </Button>
        }
      />
      <ErrorNotice error={adapters.error} retry={() => void adapters.refetch()} />
      {adapters.data && <ResultCount total={adapters.data.items?.length ?? 0} label="templates" />}
      {adapters.isPending ? (
        <Loading />
      ) : adapters.data?.items?.length ? (
        <div className="table-frame">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Source template</TableHead>
                <TableHead>Usage</TableHead>
                <TableHead>Template</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {adapters.data.items.map((adapter) => (
                <TableRow key={`${adapter.type}:${adapter.profile ?? ''}`}>
                  <TableCell>
                    <p className="font-medium">{adapter.name}</p>
                    <p className="mono mt-1 text-muted-foreground">{adapter.type}</p>
                  </TableCell>
                  <TableCell className="max-w-xl whitespace-normal text-muted-foreground">
                    {adapter.description}
                  </TableCell>
                  <TableCell>
                    <Button variant="outline" size="sm" onClick={() => setTemplate(adapter)}>
                      <FilePlusIcon aria-hidden="true" />
                      Use this template
                    </Button>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      ) : (
        !adapters.isError && (
          <Empty
            title="No source templates available"
            description="The server exposes no source templates. Check its configuration."
          />
        )
      )}
    </div>
  )
}

function ProviderForm({
  document,
  sourceID,
  template,
  initialJSON,
}: {
  document?: ProviderDocument
  sourceID?: string
  template?: AdapterInfo
  initialJSON?: string
}) {
  const navigate = useNavigate()
  const { state: navigationState, hash, key: navigationKey } = useLocation()
  const returnView = useDetailBackLink({
    to: routes.sources.indexers.torrents.settings,
    label: 'All sources',
  })!
  // A source deletion removes its run details too. Return only to surviving
  // list views, keeping their filters, rather than to an erased detail page.
  const survivingReturnPaths = [
    routes.sources.indexers.torrents.statistics,
    routes.sources.indexers.torrents.settings,
    routes.sources.indexers.torrents.history,
    routes.sources.remoteCatalogs.statistics,
    routes.sources.remoteCatalogs.settings,
    routes.sources.remoteCatalogs.history,
    routes.sources.files.statistics,
    routes.sources.files.explorer,
    '/sources/files/results',
    '/providers',
    '/providers/settings',
    '/runs',
    '/torrents',
    '/remotes',
  ]
  const returnPathname = returnView.to.split(/[?#]/, 1)[0] ?? ''
  const deletionTarget = survivingReturnPaths.includes(returnPathname)
    ? returnView.to
    : routes.sources.indexers.torrents.settings
  const [json, setJSON] = useState(document?.json ?? initialJSON ?? template?.template ?? '')
  const [savedJSON, setSavedJSON] = useState(document?.json ?? '')
  const [revision, setRevision] = useState(document?.revision ?? '')
  const [validation, setValidation] = useState<Validation | null>(null)
  const [validatedJSON, setValidatedJSON] = useState<string | null>(null)
  const [remote, setRemote] = useState<ProviderDocument | null>(null)
  const [mergeError, setMergeError] = useState('')
  const notify = useNotification()
  const [fieldDraft, setFieldDraft] = useState(false)
  const [importError, setImportError] = useState<Error | null>(null)
  const [pendingImport, setPendingImport] = useState<{ name: string; json: string } | null>(null)
  const [editorKey, setEditorKey] = useState(0)
  const fileInput = useRef<HTMLInputElement>(null)
  const parsed = useMemo(() => parseProviderJSON(json), [json])
  const [editorMode, setEditorMode] = useState<'visual' | 'json'>(() =>
    parsed.errors.length ? 'json' : 'visual',
  )
  const byteLength = useMemo(() => new TextEncoder().encode(json).length, [json])
  const limits = useQuery({
    queryKey: ['runtime-settings', 'payloads'],
    queryFn: ({ signal }) =>
      api<{ values: Record<string, number> }>('/settings/runtime/payloads', { signal }),
    refetchInterval: COLLECTION_REFRESH_INTERVAL,
  })
  const definitionLimit = limits.data?.values.source_kib ?? 128
  const locallyInvalid = parsed.errors.length > 0 || byteLength > definitionLimit * 1024
  const dirty = json !== savedJSON || fieldDraft
  const externallyChanged = Boolean(dirty && document && document.revision !== revision)
  const validate = useMutation({
    mutationFn: (source: string) =>
      api<Validation>('/providers/validate', {
        method: 'POST',
        body: JSON.stringify({ json: source }),
      }),
    onSuccess: (result, source) => {
      setValidation(result)
      setValidatedJSON(source)
      notify({
        message: result.valid
          ? 'Configuration is valid.'
          : 'The definition contains errors. Check the highlighted issues.',
        warning: !result.valid,
      })
    },
  })
  const save = useMutation({
    mutationFn: async (source: string) => {
      const result = await api<Validation>('/providers/validate', {
        method: 'POST',
        body: JSON.stringify({ json: source }),
      })
      setValidation(result)
      setValidatedJSON(source)
      if (!result.valid || !result.id)
        throw new ApiError(
          422,
          'The definition must be valid before it can be saved.',
          result.issues ?? [],
        )
      if (sourceID && result.id !== sourceID)
        throw new ApiError(
          422,
          `An existing source's ID cannot change. Keep "${sourceID}", or add a separate source with the new ID.`,
        )
      try {
        return await api<ProviderDocument>(
          `/providers/${encodeURIComponent(sourceID ?? result.id)}`,
          {
            method: 'PUT',
            body: JSON.stringify({ json: source, revision }),
          },
        )
      } catch (error) {
        if (!sourceID && error instanceof ApiError && error.status === 409)
          throw new ApiError(
            409,
            'A source already uses this ID. Choose a different ID, or open the existing source to edit it.',
          )
        throw error
      }
    },
    onSuccess: async (result) => {
      queryClient.setQueryData(['provider', result.provider.id], result)
      setJSON(result.json)
      setSavedJSON(result.json)
      setRevision(result.revision)
      setRemote(null)
      setPendingImport(null)
      notify('Configuration saved. No run was started.')
      await refreshData()
      markSaved()
      if (!sourceID || result.provider.id !== sourceID)
        navigate(sourceSettingsPath(result.provider.id), {
          replace: true,
          state: navigationState,
          // Mount the saved editor before the old form can accept another edit.
          flushSync: true,
        })
    },
  })
  useEffect(() => {
    if (
      document &&
      document.revision !== revision &&
      !dirty &&
      !(save.error instanceof ApiError && save.error.status === 409)
    ) {
      setJSON(document.json)
      setSavedJSON(document.json)
      setRevision(document.revision)
    }
  }, [document, revision, dirty, save.error])
  const markSaved = useUnsavedChanges(dirty, 'source configuration', save.isPending)
  const appliedResets = useRef(new Set<string>())
  useEffect(() => {
    if (!navigationState?.resetSourceEditor || appliedResets.current.has(navigationKey)) return
    appliedResets.current.add(navigationKey)
    // This navigation was confirmed by the shared discard dialog. Reset only its
    // unsaved editor state; future searches and Back retain ordinary drafts.
    setJSON(savedJSON || initialJSON || template?.template || '')
    setFieldDraft(false)
    setValidation(null)
    setRemote(null)
    setMergeError('')
    validate.reset()
    save.reset()
    setEditorKey((key) => key + 1)
  }, [navigationState, navigationKey])

  const loadRemote = useMutation({
    mutationFn: () =>
      api<ProviderDocument>(`/providers/${encodeURIComponent(sourceID ?? validation?.id ?? '')}`),
    onSuccess: async (current) => {
      if (sourceID) await queryClient.cancelQueries({ queryKey: ['provider', sourceID] })
      setRemote(current)
      setMergeError('')
      if (sourceID) queryClient.setQueryData(['provider', sourceID], current)
    },
  })
  const busy = validate.isPending || save.isPending
  const blocked = busy || locallyInvalid || fieldDraft
  const issues =
    validation && validatedJSON === json
      ? validation.issues
      : json === savedJSON
        ? document?.issues
        : undefined
  return (
    <>
      <PageHeader
        title={sourceID ? document?.provider.name || sourceID : 'Configure source'}
        back={{ to: routes.sources.indexers.torrents.settings, label: 'All sources' }}
        actions={
          <>
            <div className="inline-flex items-center gap-1.5">
              <Button
                variant="outline"
                disabled={blocked}
                loading={validate.isPending}
                onClick={() => validate.mutate(json)}
              >
                <CheckCircleIcon aria-hidden="true" />
                Check configuration
              </Button>
              <InfoTip label="Check configuration">
                Checks the definition without contacting the source. Save it, then use Preview to
                inspect returned data before publication. Saving also validates the definition.
              </InfoTip>
            </div>
            <Button
              disabled={blocked || !dirty}
              loading={save.isPending}
              onClick={() => save.mutate(json)}
            >
              <FloppyDiskIcon aria-hidden="true" />
              Save
            </Button>
          </>
        }
      />
      <ErrorNotice error={validate.error} scope="action" />
      <ErrorNotice error={save.error} />
      <ErrorNotice error={loadRemote.error} />
      <ErrorNotice error={importError} />
      {sourceID &&
        ((save.error instanceof ApiError && save.error.status === 409) || externallyChanged) && (
          <section className="notice notice-warning space-y-3" role="status">
            <h2 className="font-medium">Revision conflict</h2>
            <p>
              The server definition changed. Your edits are preserved. Load the current version,
              compare it, and merge your changes before trying again.
            </p>
            <Button
              variant="outline"
              size="sm"
              disabled={busy}
              loading={loadRemote.isPending}
              onClick={() => loadRemote.mutate()}
            >
              <ArrowClockwiseIcon aria-hidden="true" />
              Compare server version
            </Button>
          </section>
        )}
      {sourceID && remote && (
        <section className="space-y-3">
          {mergeError && (
            <p className="notice notice-error" role="alert">
              {mergeError}
            </p>
          )}
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex min-w-0 items-center gap-1.5">
              <h2 className="section-title">Current server version</h2>
              <InfoTip label="Current server version">
                Merge keeps independent server changes. Keeping your reviewed definition uses all
                values currently in your editor; compare and merge concurrent changes first.
              </InfoTip>
            </div>
            <span className="mono text-muted-foreground">{remote.revision.slice(0, 12)}</span>
          </div>
          <CodeEditor
            value={remote.json}
            label="Current server JSON version"
            height="280px"
            readOnly
          />
          <div className="card-actions">
            <Button
              variant="outline"
              disabled={busy || locallyInvalid || fieldDraft}
              onClick={() => {
                let merged
                try {
                  merged = rebaseProviderJSON(savedJSON, json, remote.json)
                } catch {
                  setMergeError(
                    'A source version contains invalid JSON. Compare the versions and repair your definition before choosing which edits to keep.',
                  )
                  return
                }
                if (merged.conflicts.length) {
                  setMergeError(
                    'Both versions changed the same setting. Compare the JSON and resolve that difference before merging again.',
                  )
                  return
                }
                setJSON(merged.json)
                setRevision(remote.revision)
                setSavedJSON(remote.json)
                setRemote(null)
                setMergeError('')
                save.reset()
                setValidation(null)
                notify(
                  'Server changes and your field edits are merged. Review the result before saving.',
                )
              }}
            >
              <GitMergeIcon aria-hidden="true" />
              Merge my field edits
            </Button>
            <Button
              variant="outline"
              disabled={busy || locallyInvalid || fieldDraft}
              onClick={() => {
                setRevision(remote.revision)
                setSavedJSON(remote.json)
                setRemote(null)
                setMergeError('')
                save.reset()
                notify(
                  'Revision updated. Your reviewed definition is preserved; check the merge before saving.',
                )
              }}
            >
              <PencilSimpleIcon aria-hidden="true" />
              Keep my edits on this revision
            </Button>
            <ConfirmAction
              title="Reload the server definition?"
              description="Your local edits will be discarded and replaced by the version shown above."
              label="Reload"
              variant="warning"
              trigger={
                <Button variant="warning" disabled={busy}>
                  <XIcon aria-hidden="true" />
                  Discard my edits
                </Button>
              }
              action={async () => {
                setJSON(remote.json)
                setSavedJSON(remote.json)
                setRevision(remote.revision)
                setValidation(null)
                setRemote(null)
                setFieldDraft(false)
                setEditorKey((key) => key + 1)
                save.reset()
              }}
            />
          </div>
        </section>
      )}
      {(dirty || save.isPending) && <FormStatus dirty={dirty} saving={save.isPending} />}
      {(editorMode === 'json' || parsed.errors.length > 0) && (
        <input
          ref={fileInput}
          type="file"
          accept=".json,application/json"
          className="sr-only"
          aria-label="Import a source JSON definition"
          onChange={async (event) => {
            const file = event.target.files?.[0]
            event.target.value = ''
            if (!file) return
            try {
              setPendingImport({
                name: file.name,
                json: await readSourceImport(file, definitionLimit),
              })
              setImportError(null)
            } catch (error) {
              setImportError(
                error instanceof Error ? error : new Error('Could not read the source definition.'),
              )
            }
          }}
        />
      )}
      {pendingImport && (
        <section className="notice notice-warning space-y-3" role="status">
          <h2 className="font-medium">Import {pendingImport.name}?</h2>
          <p>
            This replaces the editor content, not the saved source.{' '}
            {dirty ? 'Your current unsaved changes will be discarded. ' : ''}Review and save
            separately; no collection will start.
          </p>
          <div className="card-actions">
            <Button
              variant="warning"
              disabled={busy || fieldDraft}
              onClick={() => {
                setJSON(pendingImport.json)
                setPendingImport(null)
                setValidation(null)
                notify(
                  'JSON imported into the editor. Check the configuration and save when ready.',
                )
                setEditorKey((key) => key + 1)
                validate.reset()
                save.reset()
              }}
            >
              <FileArrowUpIcon aria-hidden="true" />
              Replace editor content
            </Button>
            <Button variant="ghost" onClick={() => setPendingImport(null)}>
              <XIcon aria-hidden="true" />
              Cancel import
            </Button>
          </div>
        </section>
      )}
      {byteLength > definitionLimit * 1024 && (
        <p className="notice notice-error" role="alert">
          The definition exceeds this instance's {definitionLimit} KiB limit. Reduce its size before
          saving.
        </p>
      )}
      <SourceEditor
        limitKiB={definitionLimit}
        key={editorKey}
        value={json}
        savedValue={savedJSON}
        onChange={(value) => {
          setJSON(value)
          if (mergeError) setMergeError('')
          if (
            save.error &&
            (!(save.error instanceof ApiError && save.error.status === 409) || !sourceID)
          ) {
            save.reset()
          }
        }}
        readOnly={busy}
        sourceID={sourceID}
        initialStage={hash === '#schedules' ? 'schedules' : undefined}
        onBlockedChange={setFieldDraft}
        mode={editorMode}
        onModeChange={setEditorMode}
        jsonActions={
          <>
            <Button
              variant="outline"
              disabled={busy || fieldDraft}
              onClick={() => fileInput.current?.click()}
            >
              <UploadSimpleIcon aria-hidden="true" />
              Import JSON
            </Button>
            <Button
              variant="outline"
              disabled={locallyInvalid || fieldDraft}
              onClick={() => {
                const blob = new Blob([json], { type: 'application/json;charset=utf-8' })
                const id = parsed.get('id')
                downloadBlob(
                  blob,
                  `${typeof id === 'string' && /^[a-zA-Z0-9_-]+$/.test(id) ? id : 'source-definition'}.json`,
                )
              }}
            >
              <DownloadSimpleIcon aria-hidden="true" />
              Export JSON
            </Button>
          </>
        }
      />
      {Boolean(issues?.length) && (
        <div role="alert" className="notice notice-error p-5">
          <ul className="list-disc space-y-2 pl-4" aria-label="Source validation issues">
            {issues?.map((issue, index) => (
              <li key={`${issue}-${index}`}>{issue}</li>
            ))}
          </ul>
        </div>
      )}
      {sourceID && (
        <footer className="flex flex-wrap items-center justify-between gap-4">
          <div className="ml-auto grid min-w-0 max-w-full justify-items-end gap-2">
            <div className="flex flex-wrap justify-end gap-2">
              <CollectDialog
                providerId={sourceID}
                remote={document?.provider.http.catalog === true}
                trigger={
                  <Button
                    disabled={
                      dirty ||
                      blocked ||
                      parsed.get('enabled') !== true ||
                      Boolean(document?.issues?.length)
                    }
                  >
                    <PlayIcon aria-hidden="true" />
                    Run manual import
                  </Button>
                }
              />
              <ConfirmAction
                title="Delete this source?"
                description="The source, imported torrents, import history and identifications will be permanently deleted. Stored secrets and shared metadata and debrid caches are kept. Access configured only for this source is revoked. This cannot be undone."
                label="Delete"
                variant="destructive"
                trigger={
                  <Button variant="destructive" disabled={busy}>
                    <TrashIcon aria-hidden="true" />
                    Delete source
                  </Button>
                }
                action={async () => {
                  await api<void>(`/providers/${encodeURIComponent(sourceID)}`, {
                    method: 'DELETE',
                    body: JSON.stringify({ revision }),
                  })
                  markSaved()
                  navigate(deletionTarget, { replace: true, flushSync: true })
                  await refreshData()
                }}
              />
            </div>
            {dirty && (
              <p
                role="status"
                className="notice notice-warning notice-compact w-full text-right break-words [contain:inline-size]"
              >
                Save your changes before starting a run.
              </p>
            )}
          </div>
        </footer>
      )}
    </>
  )
}
