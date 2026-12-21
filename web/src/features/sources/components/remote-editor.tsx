import { QUERY_KEYS } from '@/lib/query-keys'
import { ArrowClockwiseIcon, FloppyDiskIcon, PlusIcon } from '@phosphor-icons/react'
import { CatalogDataControls } from '@/features/connections/components/catalog-data-controls'
import { hasAnyCatalogEntity } from '@/features/connections/lib/catalog-types'
import { SecretPicker } from '@/features/administration/components/secret-picker'
import { useUnsavedChanges } from '@/lib/unsaved-changes'
import { useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'

import { api, ApiError, ConnectionError, refreshData } from '@/lib/api'
import type { RemoteCatalog } from '@/features/connections/lib/catalog-types'
import type { ProviderDocument, Validation } from '@/lib/types'
import {
  mergeRemoteDraft,
  remoteDraft,
  remoteJSON,
  validateRemoteURL,
} from '@/features/sources/lib/remote-config'
import type { RemoteDraft } from '@/features/sources/lib/remote-config'
import { FormStatus } from '@/components/form-status'
import { Button } from '@/components/ui/button'
import { Disclosure } from '@/components/ui/disclosure'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { DialogFooter } from '@/components/ui/dialog'
import { ErrorNotice, Loading } from '@/components/common'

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

export function RemoteDocument({
  remote,
  onSaving,
  onSaved,
}: {
  remote?: RemoteCatalog
  onSaving: (value: boolean) => void
  onSaved: () => void
}) {
  const document = useQuery({
    queryKey: QUERY_KEYS.remoteDocument(remote?.id),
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
    return (
      <ErrorNotice error={document.error} retry={() => void document.refetch()} scope="blocking" />
    )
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
              torrents: value.torrents !== false,
              metadata: value.metadata ?? false,
              availability: value.availability ?? false,
              availability_services: value.availability_services ?? [],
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
          <Button
            type="button"
            variant="outline"
            disabled={busy}
            loading={reload.isPending}
            onClick={() => reload.mutate()}
          >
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
            !draft.id.trim() ||
            !hasAnyCatalogEntity(draft)
          }
          loading={save.isPending}
        >
          {original ? <FloppyDiskIcon aria-hidden="true" /> : <PlusIcon aria-hidden="true" />}
          {original ? 'Save' : 'Create remote catalog'}
        </Button>
      </DialogFooter>
    </form>
  )
}
