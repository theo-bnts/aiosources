import {
  ArrowClockwiseIcon,
  CloudArrowDownIcon,
  FloppyDiskIcon,
  GearSixIcon,
  MagnifyingGlassIcon,
  PencilSimpleIcon,
  PlayIcon,
  PlusIcon,
  TrashIcon,
} from '@phosphor-icons/react'
import { ImportLastRun } from '@/components/import-last-run'
import { CatalogDataControls, catalogEntitiesSummary } from '@/components/catalog-data-controls'
import { useSettingsEditor } from '@/lib/settings-navigation'
import { toggleProvider } from '@/lib/provider-state'
import { SecretPicker } from '@/components/secret-picker'
import { ProgressMeter, SegmentedBar, TooltipMetric } from '@/components/charts'
import { StatisticGroup, StatisticItem } from '@/components/statistic'
import { chartColors, groupTopSegments } from '@/lib/charts'
import { useNotification } from '@/lib/notifications'
import { useUnsavedChanges } from '@/lib/unsaved-changes'
import { useMemo, useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { Link, useNavigate } from 'react-router-dom'

import {
  api,
  params,
  ApiError,
  ConnectionError,
  refreshData,
  AUTO_REFRESH_INTERVAL,
} from '@/lib/api'
import type { RemoteCatalog } from '@/lib/catalog-types'
import type { Items, ProviderDocument, Validation } from '@/lib/types'
import { mergeRemoteDraft, remoteDraft, remoteJSON, validateRemoteURL } from '@/lib/remote-config'
import type { RemoteDraft } from '@/lib/remote-config'
import { messageText, number, percentage, useDate } from '@/lib/format'
import { useListViewState } from '@/lib/detail-navigation'
import { routes } from '@/lib/routes'
import { filesExplorerPath } from '@/lib/source-navigation'
import { ListFilters, useListFilters } from '@/components/list-filters'
import { compareListNames } from '@/lib/list-view'
import { FormStatus } from '@/components/form-status'
import { CollectDialog } from '@/components/collect-dialog'
import {
  IdentificationLegend,
  SourceTorrentStats,
  useSourceTorrentStats,
} from '@/components/source-torrent-stats'
import { Button } from '@/components/ui/button'
import { Disclosure } from '@/components/ui/disclosure'
import { PageActions } from '@/components/page-actions'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Badge } from '@/components/ui/badge'
import { Switch } from '@/components/ui/switch'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogFooter,
} from '@/components/ui/dialog'
import { ConfirmAction, Empty, ErrorNotice, Loading, ResultCount } from '@/components/common'

function safeConfigurationError(error: unknown) {
  if (error instanceof ConnectionError) return error
  if (!(error instanceof ApiError))
    return new Error(
      'The remote configuration could not be saved. Your draft is preserved; check the settings and try again.',
    )
  if (error.status === 409)
    return new ApiError(409, 'The source changed on the server. Your draft has been preserved.')
  if (error.status === 422 || error.status === 400)
    return new ApiError(
      error.status,
      'The remote definition was rejected. Check its HTTPS URL and vault reference.',
    )
  if (error.status === 401 || error.status === 403)
    return new ApiError(error.status, 'Your security session needs to be refreshed before saving.')
  return new ApiError(
    error.status,
    'The server could not confirm the save. Your draft is preserved. Reload the current source before retrying.',
  )
}

function useRemotes() {
  return useQuery({
    queryKey: ['remotes'],
    queryFn: ({ signal }) => api<Items<RemoteCatalog>>('/remotes', { signal }),
    refetchInterval: AUTO_REFRESH_INTERVAL,
  })
}

export function RemoteStatisticsPage() {
  const navigate = useNavigate()
  const [activeCardStatus, setActiveCardStatus] = useState<string | null>(null)
  const remotes = useRemotes()
  const filters = useListFilters()
  const date = useDate()
  const items = useMemo(
    () => [...(remotes.data?.items ?? [])].sort(compareListNames),
    [remotes.data],
  )
  const visible = items.filter((remote) => matchesRemoteFilters(remote, filters))
  const filtered = Boolean(filters.query || filters.selection || filters.state)
  const counts = useSourceTorrentStats(true)
  const totals = items.reduce(
    (total, remote) => {
      const count = counts.bySource.get(remote.id)
      total.imported += count?.imported ?? 0
      total.awaiting_import += count?.pending_import?.torrents ?? 0
      return total
    },
    { imported: 0, awaiting_import: 0 },
  )
  const distribution = useMemo(() => {
    const entries = items
      .map((remote) => ({
        id: remote.id,
        label: remote.name || remote.id,
        value: counts.bySource.get(remote.id)?.imported ?? 0,
      }))
      .filter((entry) => entry.value > 0)
    return {
      count: entries.length,
      ...groupTopSegments(entries, { maxItems: 7, otherLabel: 'Other catalogs' }),
    }
  }, [items, counts.bySource])
  const enabledCount = items.filter((item) => item.enabled).length
  const syncedCount = items.filter((item) => item.has_checkpoint).length
  return (
    <div className="page">
      <ErrorNotice error={remotes.error} retry={() => void remotes.refetch()} />
      <ErrorNotice error={counts.error} retry={() => void counts.refetch()} />
      {remotes.isPending ? (
        <Loading />
      ) : (
        remotes.data && (
          <>
            <div className="grid gap-4 lg:grid-cols-2">
              <StatisticGroup
                title="Imported data"
                columns={2}
                footer={
                  distribution.count >= 2 && totals.imported > 0 ? (
                    <div className="space-y-2">
                      <p className="text-[11px] text-muted-foreground">Catalog share</p>
                      <SegmentedBar
                        size="lg"
                        tooltipSide="bottom"
                        label="Imported torrents across remote catalogs"
                        total={totals.imported}
                        segments={distribution.segments.map((segment) => {
                          const target = segment.source
                            ? `${filesExplorerPath}?${params({ provider: segment.source.id })}`
                            : undefined
                          return {
                            id: segment.id,
                            label: segment.label,
                            inlineLabel: segment.source ? segment.label : 'Other catalogs',
                            value: segment.value,
                            color: segment.color,
                            detail: `of ${number(totals.imported)} remote torrents`,
                            onClick: target ? () => navigate(target) : undefined,
                            overflowChildren: segment.groupedItems?.map((entry) => ({
                              id: entry.id,
                              label: entry.label,
                              value: entry.value,
                              color: chartColors.neutral,
                              detail: `of ${number(totals.imported)} remote torrents`,
                              onClick: () =>
                                navigate(`${filesExplorerPath}?${params({ provider: entry.id })}`),
                            })),
                          }
                        })}
                      />
                    </div>
                  ) : undefined
                }
              >
                <StatisticItem
                  label="Imported torrents"
                  value={counts.data || !items.length ? totals.imported : 'Not available'}
                  loadingLabel={
                    items.length > 0 && counts.isPending ? 'Loading counts…' : undefined
                  }
                />
                <StatisticItem
                  label="Awaiting completion"
                  value={counts.data || !items.length ? totals.awaiting_import : 'Not available'}
                  loadingLabel={
                    items.length > 0 && counts.isPending ? 'Loading counts…' : undefined
                  }
                  to={routes.sources.remoteCatalogs.history}
                />
              </StatisticGroup>
              <StatisticGroup title="Catalogs" columns={2}>
                <StatisticItem
                  label="Enabled"
                  value={enabledCount}
                  tooltip={
                    items.length > 0 ? (
                      <TooltipMetric
                        color={chartColors.positive}
                        label="Enabled catalogs"
                        value={`${number(enabledCount)} / ${number(items.length)}`}
                        share={percentage(enabledCount, items.length)}
                      />
                    ) : undefined
                  }
                  footer={
                    items.length > 0 ? (
                      <ProgressMeter
                        size="xs"
                        label="Enabled remote catalogs"
                        value={enabledCount}
                        total={items.length}
                        color={chartColors.positive}
                      />
                    ) : undefined
                  }
                />
                <StatisticItem
                  label="Synced"
                  value={syncedCount}
                  tooltip={
                    items.length > 0 ? (
                      <TooltipMetric
                        color={chartColors.accent}
                        label="Synced catalogs"
                        value={`${number(syncedCount)} / ${number(items.length)}`}
                        share={percentage(syncedCount, items.length)}
                      />
                    ) : undefined
                  }
                  footer={
                    items.length > 0 ? (
                      <ProgressMeter
                        size="xs"
                        label="Synced remote catalogs"
                        value={syncedCount}
                        total={items.length}
                        color={chartColors.accent}
                      />
                    ) : undefined
                  }
                />
              </StatisticGroup>
            </div>
            {items.length > 0 || filtered ? (
              <ListFilters
                kind="remote"
                filters={filters}
                entries={items}
                states={remoteStates}
                count={visible.length}
                total={items.length}
              />
            ) : (
              <ResultCount total={0} label="remote catalogs" />
            )}
            {visible.length ? (
              <div className="space-y-3">
                {visible.some((remote) => (counts.bySource.get(remote.id)?.imported ?? 0) > 0) && (
                  <IdentificationLegend
                    activeStatus={activeCardStatus}
                    onActiveChange={setActiveCardStatus}
                  />
                )}
                <div className="grid items-stretch gap-4 md:grid-cols-2 xl:grid-cols-3">
                  {visible.map((remote) => (
                    <section
                      key={remote.id}
                      className="statistic-card flex h-full flex-col gap-3"
                      aria-label={`Remote catalog ${remote.name || remote.id}`}
                    >
                      <h2 className="section-title">{remote.name || remote.id}</h2>
                      <SourceTorrentStats
                        source={remote.name || remote.id}
                        counts={counts.bySource.get(remote.id)}
                        unavailable={counts.isError}
                        totals={totals}
                        remote
                        activeStatus={activeCardStatus}
                        onActiveStatusChange={setActiveCardStatus}
                      />
                      <p className="help mt-auto">
                        Last successful sync:{' '}
                        {remote.last_synced_at ? date(remote.last_synced_at) : 'Never completed'}
                      </p>
                    </section>
                  ))}
                </div>
              </div>
            ) : (
              !remotes.isError && (
                <Empty
                  icon={filtered ? MagnifyingGlassIcon : CloudArrowDownIcon}
                  title={filtered ? 'No remote catalogs match these filters' : 'No remote catalogs'}
                  description={
                    filtered
                      ? 'Clear the filters to see your other remote catalogs.'
                      : 'Add a catalog in Settings to import a shared library.'
                  }
                  action={
                    !filtered ? (
                      <Button asChild variant="outline">
                        <Link to={routes.sources.remoteCatalogs.settings}>
                          <GearSixIcon aria-hidden="true" />
                          Open Settings
                        </Link>
                      </Button>
                    ) : undefined
                  }
                />
              )
            )}
          </>
        )
      )}
    </div>
  )
}

const remoteStates = [
  { value: 'enabled', label: 'Enabled' },
  { value: 'disabled', label: 'Disabled' },
  { value: 'invalid', label: 'Needs fixing' },
]

function matchesRemoteFilters(remote: RemoteCatalog, filters: ReturnType<typeof useListFilters>) {
  return (
    filters.matchesItem(remote.id, remote.name, remote.id) &&
    filters.matchesState(
      remote.enabled ? 'enabled' : 'disabled',
      ...(!remote.valid ? ['invalid'] : []),
    )
  )
}

export default function RemotesPage() {
  const listState = useListViewState()
  const filters = useListFilters()
  const [editing, setEditing] = useState<RemoteCatalog | 'new' | null>(null)
  const [saving, setSaving] = useState(false)
  const notify = useNotification()
  const remotes = useRemotes()
  useSettingsEditor(
    'remote',
    remotes.data ? (remotes.data.items ?? []) : undefined,
    (remote) => setEditing(remote),
    () => setEditing(null),
    editing === 'new' ? 'new' : (editing?.id ?? null),
  )
  const items = [...(remotes.data?.items ?? [])].sort(compareListNames)
  const visible = items.filter((remote) => matchesRemoteFilters(remote, filters))
  const filtered = Boolean(filters.query || filters.selection || filters.state)
  const toggle = useMutation({ mutationFn: toggleProvider, onSuccess: refreshData })
  return (
    <div className="page">
      <PageActions>
        <Button onClick={() => setEditing('new')}>
          <PlusIcon aria-hidden="true" />
          Add remote catalog
        </Button>
      </PageActions>
      {remotes.data && (items.length > 0 || filtered) && (
        <ListFilters
          kind="remote"
          filters={filters}
          entries={items}
          states={remoteStates}
          count={visible.length}
          total={items.length}
        />
      )}
      {remotes.data && !items.length && !filtered && (
        <ResultCount total={0} label="remote catalogs" />
      )}
      <ErrorNotice
        error={toggle.error}
        retry={() => {
          void remotes.refetch().then(() => toggle.reset())
        }}
      />
      <ErrorNotice error={remotes.error} retry={() => void remotes.refetch()} />
      {remotes.isPending ? (
        <Loading />
      ) : visible.length ? (
        <div className="space-y-4">
          {visible.map((remote) => {
            const active =
              remote.last_run?.status === 'queued' ||
              remote.last_run?.status === 'running' ||
              remote.last_run?.status === 'paused'
            return (
              <section
                key={remote.id}
                className="section-card"
                aria-label={`Remote catalog ${remote.name || remote.id}`}
              >
                <div className="flex items-center justify-between gap-3">
                  <div className="min-w-0 flex-1">
                    <h2 className="section-title break-words">{remote.name || remote.id}</h2>
                    <p className="mono mt-1 break-all text-muted-foreground">{remote.url}</p>
                  </div>
                  <div className="flex shrink-0 items-center gap-3">
                    {!remote.valid && <Badge variant="warning">Needs fixing</Badge>}
                    <Switch
                      checked={remote.enabled}
                      aria-label={`${remote.enabled ? 'Disable' : 'Enable'} ${remote.name || remote.id}`}
                      disabled={toggle.isPending || (!remote.enabled && !remote.valid)}
                      onCheckedChange={() => toggle.mutate(remote)}
                    />
                  </div>
                </div>
                <dl className="grid gap-4 text-sm md:grid-cols-2">
                  <div>
                    <dt className="text-muted-foreground">Schedule</dt>
                    <dd className="mt-1">
                      {remote.sync.enabled
                        ? `Every ${remote.sync.interval_minutes} minutes`
                        : 'Manual only'}
                    </dd>
                    {remote.sync_error &&
                      (!remote.last_run ||
                        !['failed', 'paused'].includes(remote.last_run.status) ||
                        messageText(remote.sync_error) !==
                          messageText(remote.last_run.error || '')) && (
                        <p className="notice notice-error notice-compact mt-1.5 break-words">
                          {messageText(remote.sync_error)}
                        </p>
                      )}
                  </div>
                  <ImportLastRun
                    run={remote.last_run}
                    remote
                    state={listState}
                    next={
                      remote.enabled &&
                      remote.valid &&
                      remote.sync.enabled &&
                      ['waiting', 'paused'].includes(remote.sync_state) &&
                      !['queued', 'running'].includes(remote.last_run?.status ?? '')
                        ? remote.next_sync_at
                        : undefined
                    }
                    hint={
                      remote.last_run?.status === 'paused'
                        ? remote.enabled && remote.sync.enabled && remote.sync_state === 'paused'
                          ? 'This import will resume at the next automatic sync, keeping its saved progress. You can also resume it now from run details.'
                          : 'A paused run has unpublished progress. Resume or cancel it from run details before starting another sync.'
                        : undefined
                    }
                  />
                  <div>
                    <dt className="text-muted-foreground">Data received</dt>
                    <dd className="mt-1">
                      {remote.has_checkpoint
                        ? catalogEntitiesSummary(remote.received_entities)
                        : 'Not synchronized yet'}
                    </dd>
                  </div>
                </dl>
                <div className="card-actions">
                  <CollectDialog
                    providerId={remote.id}
                    remote
                    trigger={
                      <Button size="sm" disabled={!remote.valid || !remote.enabled || active}>
                        <PlayIcon aria-hidden="true" />
                        Run manual import
                      </Button>
                    }
                  />
                  <Button size="sm" variant="outline" onClick={() => setEditing(remote)}>
                    <PencilSimpleIcon aria-hidden="true" />
                    Edit
                  </Button>
                  <Button size="sm" variant="outline" asChild>
                    <Link
                      to={`${filesExplorerPath}?provider=${encodeURIComponent(remote.id)}`}
                      state={listState}
                    >
                      <MagnifyingGlassIcon aria-hidden="true" />
                      View imported data
                    </Link>
                  </Button>
                  <ConfirmAction
                    title={`Delete remote catalog “${remote.name || remote.id}”?`}
                    description="The connection, imported torrents, synchronization history, saved progress and local identifications will be permanently deleted. Secrets, shared metadata and debrid caches are kept. This cannot be undone."
                    label="Delete remote catalog"
                    variant="destructive"
                    trigger={
                      <Button
                        size="sm"
                        variant="destructive"
                        disabled={['queued', 'running'].includes(remote.last_run?.status ?? '')}
                      >
                        <TrashIcon aria-hidden="true" />
                        Delete
                      </Button>
                    }
                    action={async () => {
                      await api<void>(`/providers/${encodeURIComponent(remote.id)}`, {
                        method: 'DELETE',
                        body: JSON.stringify({ revision: remote.revision }),
                      })
                      await refreshData()
                    }}
                  />
                </div>
              </section>
            )
          })}
        </div>
      ) : (
        !remotes.isError && (
          <Empty
            icon={filtered ? MagnifyingGlassIcon : CloudArrowDownIcon}
            title={filtered ? 'No remote catalogs match these filters' : 'No remote catalogs'}
            description={
              filtered
                ? 'Clear the filters to see your other remote catalogs.'
                : 'Add a shared HTTPS catalog URL and select or store its password in Secrets.'
            }
          />
        )
      )}
      <Dialog
        open={editing !== null}
        onOpenChange={(open) => {
          if (!open && !saving) setEditing(null)
        }}
      >
        <DialogContent
          aria-describedby={undefined}
          data-settings-editor="remote"
          data-settings-entity={editing === 'new' ? 'new' : editing?.id}
          className="sm:max-w-2xl"
          showCloseButton={!saving}
        >
          <DialogHeader>
            <DialogTitle>
              {editing === 'new' ? 'Add remote catalog' : 'Edit remote catalog'}
            </DialogTitle>
          </DialogHeader>
          {editing && (
            <RemoteDocument
              key={editing === 'new' ? 'new' : editing.id}
              remote={editing === 'new' ? undefined : editing}
              onSaving={setSaving}
              onSaved={() => {
                setEditing(null)
                notify('Remote catalog settings saved.')
              }}
            />
          )}
        </DialogContent>
      </Dialog>
    </div>
  )
}

function RemoteDocument({
  remote,
  onSaving,
  onSaved,
}: {
  remote?: RemoteCatalog
  onSaving: (value: boolean) => void
  onSaved: () => void
}) {
  const document = useQuery({
    queryKey: ['remote-document', remote?.id],
    queryFn: ({ signal }) =>
      api<ProviderDocument>(`/providers/${encodeURIComponent(remote!.id)}`, { signal }),
    enabled: Boolean(remote),
    staleTime: 0,
    gcTime: 0,
    refetchInterval: false,
    refetchOnWindowFocus: false,
  })
  if (remote && document.isPending) return <Loading label="Loading remote definition" />
  if (remote && !document.data)
    return <ErrorNotice error={document.error} retry={() => void document.refetch()} />
  return <RemoteForm document={document.data} onSaving={onSaving} onSaved={onSaved} />
}

function RemoteForm({
  document,
  onSaving,
  onSaved,
}: {
  document?: ProviderDocument
  onSaving: (value: boolean) => void
  onSaved: () => void
}) {
  const [original, setOriginal] = useState(document)
  const [draft, setDraft] = useState(() => remoteDraft(document))
  const [reloaded, setReloaded] = useState(false)
  const [localError, setLocalError] = useState<Error | null>(null)
  function change<K extends keyof RemoteDraft>(key: K, value: RemoteDraft[K]) {
    setDraft((current) => ({ ...current, [key]: value }))
    setLocalError(null)
    setReloaded(false)
    save.reset()
  }
  const save = useMutation({
    gcTime: 0,
    mutationFn: async () => {
      const reference = draft.secretRef.trim()
      const json = remoteJSON(original, draft, reference)
      let validation: Validation
      try {
        validation = await api<Validation>('/providers/validate', {
          method: 'POST',
          body: JSON.stringify({ json }),
        })
      } catch (error) {
        throw safeConfigurationError(error)
      }
      if (!validation.valid)
        throw new ApiError(
          422,
          'The remote definition is invalid. Review the settings before saving.',
          validation.issues ?? [],
        )
      let result: ProviderDocument
      try {
        result = await api<ProviderDocument>(
          `/providers/${encodeURIComponent(original?.provider.id ?? draft.id.trim())}`,
          { method: 'PUT', body: JSON.stringify({ json, revision: original?.revision ?? '' }) },
        )
      } catch (error) {
        throw safeConfigurationError(error)
      }
      await refreshData()
      setOriginal(result)
      onSaved()
    },
    onMutate: () => onSaving(true),
    onSettled: () => onSaving(false),
  })
  const reload = useMutation({
    mutationFn: () =>
      api<ProviderDocument>(
        `/providers/${encodeURIComponent(original?.provider.id ?? draft.id.trim())}`,
      ),
    onSuccess: (latest) => {
      setDraft((current) => mergeRemoteDraft(current, remoteDraft(original), remoteDraft(latest)))
      setOriginal(latest)
      setReloaded(true)
      save.reset()
    },
  })
  const conflict = save.error instanceof ApiError && save.error.status === 409
  const busy = save.isPending || reload.isPending
  const dirty = JSON.stringify(draft) !== JSON.stringify(remoteDraft(original))
  useUnsavedChanges(dirty, 'remote catalog', busy)
  return (
    <form
      className="space-y-4"
      autoComplete="off"
      onSubmit={(event) => {
        event.preventDefault()
        if (busy || conflict || (original && !dirty)) return
        setLocalError(null)
        try {
          validateRemoteURL(draft.url.trim())
          if (!draft.secretRef.trim()) throw new Error('Select or add a sharing password.')
          save.mutate()
        } catch (error) {
          setLocalError(error instanceof Error ? error : new Error('Review the remote settings.'))
        }
      }}
    >
      <fieldset className="min-w-0 space-y-4" disabled={busy}>
        <div className="form-grid">
          <div className="field">
            <Label
              htmlFor="remote-id"
              help={<> Unique locally. Imported data stays in this source’s namespace. </>}
            >
              Local source identifier
            </Label>
            <Input
              id="remote-id"
              required
              pattern="[A-Za-z0-9][A-Za-z0-9_-]*"
              maxLength={128}
              placeholder="catalog-main"
              readOnly={Boolean(original)}
              value={draft.id}
              onChange={(event) => change('id', event.target.value)}
            />
          </div>
          <div className="field">
            <Label htmlFor="remote-name">Display name</Label>
            <Input
              id="remote-name"
              required
              maxLength={200}
              placeholder="e.g. Friend catalog"
              value={draft.name}
              onChange={(event) => change('name', event.target.value)}
            />
          </div>
        </div>
        <div className="field">
          <Label
            htmlFor="remote-url"
            help={<> Use the owner’s HTTPS catalog URL without credentials or query parameters. </>}
          >
            HTTPS catalog URL
          </Label>
          <Input
            id="remote-url"
            type="url"
            required
            value={draft.url}
            onChange={(event) => change('url', event.target.value)}
            placeholder="https://catalog.example/api/catalogs/share-id"
            autoComplete="off"
            spellCheck={false}
          />

          {original && draft.url.trim() !== original.provider.url && (
            <p className="notice notice-warning notice-compact" role="status">
              Changing the URL starts a new snapshot on the next sync; the current copy stays until
              completion.
            </p>
          )}
        </div>
        <SecretPicker
          label="Sharing password"
          value={draft.secretRef}
          savedValue={original?.provider.auth?.secret_ref ?? ''}
          onChange={(reference) => change('secretRef', reference)}
          prefix={`${draft.id || draft.name || 'remote_catalog'}_sharing_password`}
          addLabel="Add sharing password"
          valueLabel="Sharing password"
          emptyLabel="Select a secret"
          required
          disabled={busy}
        />
        <div className="switch-row rounded-2xl bg-white/[0.035] px-3.5 py-2">
          <Label
            htmlFor="remote-enabled"
            help={
              <>Allows manual and automatic imports. Disabling does not cancel an existing run.</>
            }
          >
            Connection enabled
          </Label>
          <Switch
            id="remote-enabled"
            checked={draft.enabled}
            onCheckedChange={(value) => change('enabled', value)}
          />
        </div>
        <CatalogDataControls
          id="remote-data"
          receiving
          value={draft}
          onChange={(value) => {
            setLocalError(null)
            setReloaded(false)
            save.reset()
            setDraft((current) => ({
              ...current,
              metadata: value.metadata ?? false,
              availability: value.availability ?? false,
              identifiers: value.identifiers ?? false,
              languages: value.languages ?? false,
              technical: value.technical ?? false,
              files: value.files ?? false,
            }))
          }}
        />
        <Disclosure
          data-settings-section="Automatic synchronization"
          title="Automatic synchronization"
          help={
            <>
              <p>
                Connect to a shared catalog and choose which additional data to receive.
                Identification and reviews stay local.
              </p>
              <p>
                The first sync imports a snapshot. Later syncs request changes from the saved
                checkpoint. Incomplete imports keep the current published copy intact.
              </p>
              <p>
                Saving waits for the next automatic sync. Use Run manual import for an immediate
                import. Failed or incomplete runs leave the published copy and checkpoint unchanged.
              </p>
              {original && (
                <p>
                  Editing a source with a paused scheduled run can block automatic continuation.
                  Resume or cancel the old run from history. Imported fields cannot be changed in
                  this form.
                </p>
              )}
            </>
          }
        >
          <div className="switch-row">
            <Label htmlFor="remote-auto-sync">Automatic synchronization</Label>
            <Switch
              id="remote-auto-sync"
              checked={draft.autoSync}
              onCheckedChange={(value) => change('autoSync', value)}
            />
          </div>
          <div className="field">
            <Label htmlFor="remote-sync-minutes">Synchronization interval (minutes)</Label>
            <Input
              id="remote-sync-minutes"
              type="number"
              min={1}
              max={525600}
              step={1}
              required
              placeholder="60"
              value={draft.intervalMinutes}
              onChange={(event) => change('intervalMinutes', event.target.value)}
            />
          </div>
        </Disclosure>
      </fieldset>

      <ErrorNotice error={localError} />
      <ErrorNotice error={save.error} />
      <ErrorNotice error={reload.error} />
      {conflict && (
        <div className="notice notice-warning space-y-3" role="status">
          <p>
            Your draft is preserved. Reload the current source to retain its comments and unrelated
            settings. Only your changed form values will be reapplied; review them before saving.
          </p>
          <Button type="button" variant="outline" disabled={busy} onClick={() => reload.mutate()}>
            <ArrowClockwiseIcon aria-hidden="true" />
            Reload source, keep edits
          </Button>
        </div>
      )}
      {reloaded && !conflict && (
        <p role="status" className="notice">
          Latest source loaded. Your changed fields are preserved; untouched fields reflect the
          server. Review before saving again.
        </p>
      )}
      <FormStatus dirty={dirty} saving={save.isPending} />
      <DialogFooter>
        <Button
          type="submit"
          disabled={
            busy ||
            conflict ||
            Boolean(original && !dirty) ||
            !draft.name.trim() ||
            !draft.id.trim()
          }
        >
          {original ? <FloppyDiskIcon aria-hidden="true" /> : <PlusIcon aria-hidden="true" />}
          {save.isPending ? 'Saving…' : original ? 'Save' : 'Create remote catalog'}
        </Button>
      </DialogFooter>
    </form>
  )
}
