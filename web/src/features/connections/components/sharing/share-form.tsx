import { InfoTip } from '@/components/ui/info-tip'
import { ArrowClockwiseIcon, FloppyDiskIcon, PlusIcon } from '@phosphor-icons/react'
import {
  catalogEntitiesKey,
  catalogIncludesTorrents,
  hasAnyCatalogEntity,
  normalizeCatalogEntities,
  type CatalogEntities,
} from '@/features/connections/lib/catalog-types'
import {
  CatalogDataControls,
  CatalogPublishedFields,
} from '@/features/connections/components/catalog-data-controls'
import { ResultSorting } from '@/components/result-controls'
import { DateTimeInput, useDateTimeZoneLabel } from '@/components/date-time-input'
import { SourceFilter } from '@/components/source-filter'
import { Disclosure } from '@/components/ui/disclosure'
import { TorznabFilters } from '@/features/connections/components/torznab-filters'
import {
  StremioConnectionFilters,
  defaultStremioPreferences,
  stremioPreferencesKey,
} from '@/features/connections/components/stremio-connection-filters'
import { resolvedLanguage } from '@/lib/language-preferences'
import { torznabCachePreferences } from '@/features/connections/lib/torznab-preferences'
import { ErrorNotice } from '@/components/common'
import { useUnsavedChanges } from '@/lib/unsaved-changes'
import { useState } from 'react'
import { useMutation } from '@tanstack/react-query'
import { api, ApiError, refreshData } from '@/lib/api'
import type {
  CatalogShare,
  CatalogShares,
  SharePassword,
  ConnectionFormat,
  TorznabPreferences,
} from '@/features/connections/lib/catalog-types'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { FormStatus } from '@/components/form-status'
import { Badge } from '@/components/ui/badge'
import { DialogFooter } from '@/components/ui/dialog'
import { shareExpired, connectionEndpoint } from '@/features/connections/lib/share-state'

export function ShareForm({
  format,
  services,
  share,
  data,
  onSaving,
  onSaved,
}: {
  format: ConnectionFormat
  services: { id: string; name: string }[]
  share?: CatalogShare
  data: CatalogShares
  onSaving: (saving: boolean) => void
  onSaved: (credential?: SharePassword) => void
}) {
  const torznab = format === 'torznab'
  const stremio = format === 'stremio'
  const connection = format !== 'catalog'
  const endpoint = connectionEndpoint(format)
  const [mediaTypes, setMediaTypes] = useState(share?.media_types ?? [])
  const [streamPreferences, setStreamPreferences] = useState(
    share?.stream_preferences ?? defaultStremioPreferences(),
  )
  const [torznabPreferences, setTorznabPreferences] = useState<TorznabPreferences>(
    torznabCachePreferences(share?.torznab_preferences ?? {}),
  )
  const [original, setOriginal] = useState(share)
  const [name, setName] = useState(share?.name ?? '')
  const defaultScope = 'all'
  const requestsDefault = connection ? 0 : 120
  const concurrentDefault = connection ? 0 : 2
  const limitValue = (value: number | undefined, fallback: number) =>
    connection && (value ?? fallback) === 0 ? '' : String(value ?? fallback)
  const [scope, setScope] = useState<CatalogShare['scope']>(share?.scope ?? defaultScope)
  const [sourceIDs, setSourceIDs] = useState(share?.source_ids ?? [])
  const [fields, setFields] = useState(
    !connection && !catalogIncludesTorrents(share?.catalog_entities)
      ? data.fields
      : (share?.fields ?? data.fields),
  )
  const [catalogEntities, setCatalogEntities] = useState<CatalogEntities>(
    share?.catalog_entities ?? {},
  )
  const torrentsEnabled = connection || catalogIncludesTorrents(catalogEntities)
  const dateZone = useDateTimeZoneLabel()
  const [expiresAt, setExpiresAt] = useState(share?.expires_at ?? '')
  const [requestsPerMinute, setRequestsPerMinute] = useState(
    limitValue(share?.requests_per_minute, requestsDefault),
  )
  const [maxConcurrentDownloads, setMaxConcurrentDownloads] = useState(
    limitValue(share?.max_concurrent_downloads, concurrentDefault),
  )
  const [reloaded, setReloaded] = useState(false)
  const save = useMutation({
    gcTime: 0,
    mutationFn: async () => {
      if (scope === 'selected' && sourceIDs.length === 0)
        throw new Error('Select at least one source.')
      if (!connection && !hasAnyCatalogEntity(catalogEntities))
        throw new Error('Select at least one data type to share.')
      if (torrentsEnabled && !fields.length) throw new Error('Select at least one safe field.')
      const requests = Number(requestsPerMinute)
      const concurrent = Number(maxConcurrentDownloads)
      if (!Number.isInteger(requests) || requests < (connection ? 0 : 1) || requests > 3600)
        throw new Error(
          `Requests per minute must be a whole number between ${connection ? 0 : 1} and 3600.`,
        )
      if (!Number.isInteger(concurrent) || concurrent < (connection ? 0 : 1) || concurrent > 16)
        throw new Error(
          `Concurrent ${connection ? 'requests' : 'downloads'} must be a whole number between ${connection ? 0 : 1} and 16.`,
        )
      if (expiresAt && !Number.isFinite(new Date(expiresAt).getTime()))
        throw new Error('Choose a valid expiration date and time.')
      const body = {
        format,
        ...(!connection ? { catalog_entities: normalizeCatalogEntities(catalogEntities) } : {}),
        media_types: torznab ? mediaTypes : [],
        ...(torznab ? { torznab_preferences: torznabPreferences } : {}),
        ...(stremio
          ? {
              stream_preferences: {
                ...streamPreferences,
                language: resolvedLanguage(streamPreferences),
              },
            }
          : {}),
        name: name.trim(),
        enabled: original?.enabled ?? false,
        scope,
        source_ids: scope === 'all' ? [] : sourceIDs,
        fields: torrentsEnabled ? fields : [],
        expires_at: expiresAt || null,
        requests_per_minute: requests,
        max_concurrent_downloads: concurrent,
        ...(original ? { revision: original.revision } : {}),
      }
      if (original) {
        await api<CatalogShare>(`${endpoint}/${encodeURIComponent(original.id)}`, {
          method: 'PUT',
          body: JSON.stringify(body),
        })
        await refreshData()
        onSaved()
      } else {
        const result = await api<SharePassword>(endpoint, {
          method: 'POST',
          body: JSON.stringify(body),
        })
        await refreshData()
        onSaved(result)
      }
    },
    onMutate: () => onSaving(true),
    onSettled: () => onSaving(false),
  })
  const reload = useMutation({
    mutationFn: async () => {
      const latest = await api<CatalogShares>(endpoint)
      const current = latest.items?.find((item) => item.id === original?.id)
      if (!current)
        throw new Error(
          'This share was revoked. Close this draft and create a new share if needed.',
        )
      return current
    },
    onSuccess: (current) => {
      if (original) {
        if (name === original.name) setName(current.name)
        if (scope === original.scope) setScope(current.scope)
        if (JSON.stringify(sourceIDs) === JSON.stringify(original.source_ids))
          setSourceIDs(current.source_ids)
        if ([...fields].sort().join(',') === [...original.fields].sort().join(','))
          setFields(current.fields)
        if (catalogEntitiesKey(catalogEntities) === catalogEntitiesKey(original.catalog_entities))
          setCatalogEntities(current.catalog_entities ?? {})
        if (expiresAt === (original.expires_at ?? '')) setExpiresAt(current.expires_at ?? '')
        const normalizeLimit = (val: string) => (connection && val.trim() === '0' ? '' : val)
        if (
          normalizeLimit(requestsPerMinute) ===
          limitValue(original.requests_per_minute, requestsDefault)
        )
          setRequestsPerMinute(limitValue(current.requests_per_minute, requestsDefault))
        if (
          normalizeLimit(maxConcurrentDownloads) ===
          limitValue(original.max_concurrent_downloads, concurrentDefault)
        )
          setMaxConcurrentDownloads(limitValue(current.max_concurrent_downloads, concurrentDefault))
        if (JSON.stringify(mediaTypes) === JSON.stringify(original.media_types ?? []))
          setMediaTypes(current.media_types ?? [])
        if (
          stremio &&
          stremioPreferencesKey(streamPreferences) ===
            stremioPreferencesKey(original.stream_preferences ?? defaultStremioPreferences())
        )
          setStreamPreferences(current.stream_preferences ?? defaultStremioPreferences())
        if (
          torznab &&
          JSON.stringify(torznabPreferences) ===
            JSON.stringify(torznabCachePreferences(original.torznab_preferences ?? {}))
        )
          setTorznabPreferences(torznabCachePreferences(current.torznab_preferences ?? {}))
      }
      setOriginal(current)
      setReloaded(true)
      save.reset()
    },
  })
  const conflict = save.error instanceof ApiError && save.error.status === 409
  const busy = save.isPending || reload.isPending
  const dirty =
    (torznab &&
      JSON.stringify(torznabPreferences) !==
        JSON.stringify(torznabCachePreferences(original?.torznab_preferences ?? {}))) ||
    (stremio &&
      stremioPreferencesKey(streamPreferences) !==
        stremioPreferencesKey(original?.stream_preferences ?? defaultStremioPreferences())) ||
    JSON.stringify(mediaTypes) !== JSON.stringify(original?.media_types ?? []) ||
    name !== (original?.name ?? '') ||
    scope !== (original?.scope ?? defaultScope) ||
    JSON.stringify(sourceIDs) !== JSON.stringify(original?.source_ids ?? []) ||
    (!connection &&
      catalogEntitiesKey(catalogEntities) !== catalogEntitiesKey(original?.catalog_entities)) ||
    (torrentsEnabled &&
      [...fields].sort().join(',') !==
        [...(original?.fields?.length ? original.fields : data.fields)].sort().join(',')) ||
    expiresAt !== (original?.expires_at ?? '') ||
    (connection && requestsPerMinute.trim() === '0' ? '' : requestsPerMinute) !==
      limitValue(original?.requests_per_minute, requestsDefault) ||
    (connection && maxConcurrentDownloads.trim() === '0' ? '' : maxConcurrentDownloads) !==
      limitValue(original?.max_concurrent_downloads, concurrentDefault)
  useUnsavedChanges(
    dirty,
    stremio ? 'Stremio access' : torznab ? 'Torznab access' : 'catalog sharing',
    busy,
  )
  const unavailable = sourceIDs.filter((id) => !data.sources.some((source) => source.id === id))
  const sourceOptions = [
    ...data.sources,
    ...unavailable.map((id) => ({ id, name: `${id} (unavailable)` })),
  ]
  const selectSources = (ids: string[]) => {
    setSourceIDs(ids)
    setScope(ids.length ? 'selected' : 'all')
  }
  const expiration = (
    <div className="field">
      <Label htmlFor="share-expires">Expires at ({dateZone})</Label>
      <DateTimeInput
        id="share-expires"
        precision="seconds"
        value={expiresAt}
        onValueChange={setExpiresAt}
      />

      {expiresAt && new Date(expiresAt).getTime() <= Date.now() && (
        <p className="notice notice-warning notice-compact" role="alert">
          This date is in the past. Access will remain blocked.
        </p>
      )}
    </div>
  )
  const requestLimits = (
    <fieldset className="min-w-0 space-y-4">
      <div className="form-grid">
        <div className="field">
          <Label htmlFor="share-request-limit">Requests per minute</Label>
          <Input
            id="share-request-limit"
            type="number"
            required={!connection}
            placeholder={connection ? 'No limit' : '120'}
            min={connection ? 0 : 1}
            max="3600"
            step="1"
            value={requestsPerMinute}
            onChange={(event) => setRequestsPerMinute(event.target.value)}
          />
        </div>
        <div className="field">
          <Label htmlFor="share-concurrent-limit">
            {connection ? 'Concurrent requests' : 'Concurrent downloads'}
          </Label>
          <Input
            id="share-concurrent-limit"
            type="number"
            required={!connection}
            placeholder={connection ? 'No limit' : '2'}
            min={connection ? 0 : 1}
            max="16"
            step="1"
            value={maxConcurrentDownloads}
            onChange={(event) => setMaxConcurrentDownloads(event.target.value)}
          />
        </div>
      </div>
    </fieldset>
  )
  return (
    <form
      className="space-y-4"
      onSubmit={(event) => {
        event.preventDefault()
        if (!busy && !conflict && (!original || dirty)) save.mutate()
      }}
    >
      <fieldset className="min-w-0 space-y-4" disabled={busy}>
        <div className="field">
          <Label htmlFor="share-name">
            {connection ? 'Access name' : 'Recipient / share name'}
          </Label>
          <Input
            id="share-name"
            required
            maxLength={120}
            placeholder={
              stremio
                ? 'e.g. Living room TV'
                : format === 'torznab'
                  ? 'e.g. Prowlarr'
                  : 'e.g. Friend catalog'
            }
            value={name}
            onChange={(event) => setName(event.target.value)}
          />
        </div>
        {stremio ? (
          <StremioConnectionFilters
            value={streamPreferences}
            onChange={setStreamPreferences}
            services={services}
            sources={sourceOptions}
            sourceIDs={sourceIDs}
            onSourceIDsChange={selectSources}
          />
        ) : torznab ? (
          <>
            <Disclosure title="Filters">
              <TorznabFilters
                value={{ ...torznabPreferences, media: mediaTypes, sources: sourceIDs }}
                onChange={({ media, sources, ...options }) => {
                  setMediaTypes(media ?? [])
                  selectSources(sources ?? [])
                  setTorznabPreferences(torznabCachePreferences(options))
                }}
                sources={sourceOptions}
                showSources
              />
            </Disclosure>
            <ResultSorting
              value={torznabPreferences.sorting}
              onChange={(sorting) => setTorznabPreferences({ ...torznabPreferences, sorting })}
              defaultOrder="newest first"
            />
          </>
        ) : (
          <Disclosure title="Filters">
            <SourceFilter
              id="share-sources"
              value={sourceIDs}
              sources={sourceOptions}
              onChange={selectSources}
            />
          </Disclosure>
        )}
        {!connection && (
          <CatalogDataControls
            id="share-data"
            value={catalogEntities}
            onChange={(next) => {
              setCatalogEntities(next)
              if (catalogIncludesTorrents(next) && fields.length === 0) setFields(data.fields)
            }}
            publishedFields={
              <CatalogPublishedFields
                id="share-fields"
                value={fields}
                fields={data.fields}
                onChange={setFields}
              />
            }
          />
        )}
        <Disclosure
          title="Request limits"
          help={
            <>
              {connection
                ? 'Leave empty or enter 0 for no limit. Limits apply to all clients using this access key.'
                : 'Limits apply across all clients using this access key and all server instances. Every authenticated request counts toward a rolling minute. Clients exceeding a limit receive HTTP 429 with a retry delay.'}
            </>
          }
        >
          {requestLimits}
        </Disclosure>
        <Disclosure title="Expiration">{expiration}</Disclosure>
      </fieldset>
      <div className="flex flex-wrap items-center gap-1.5">
        <Badge
          variant={
            original && shareExpired(original)
              ? 'warning'
              : original?.enabled
                ? 'success'
                : 'secondary'
          }
        >
          {original
            ? `Access ${shareExpired(original) ? 'expired' : original.enabled ? 'enabled' : 'disabled'}`
            : 'Access starts disabled'}
        </Badge>
        <InfoTip label="Access settings">
          {original
            ? `Settings apply to every new request${stremio ? ' without reinstalling' : ', including saved cursors'}. Expired access stays blocked until its expiration is changed.`
            : `Access starts disabled. Save the generated ${stremio ? 'manifest URL' : connection ? 'API key' : 'password'} securely; enable access separately when ready.`}
        </InfoTip>
      </div>
      <ErrorNotice error={save.error} />
      <ErrorNotice error={reload.error} />
      {conflict && (
        <div className="notice notice-warning space-y-3" role="status">
          <p>
            This {connection ? 'access' : 'share'} changed on the server. Your settings draft is
            preserved. Reload its current revision, then review before saving. Its current enabled
            state will be kept.
          </p>
          <Button
            type="button"
            variant="outline"
            disabled={busy}
            loading={reload.isPending}
            onClick={() => reload.mutate()}
          >
            <ArrowClockwiseIcon aria-hidden="true" />
            Reload revision, keep draft
          </Button>
        </div>
      )}
      {reloaded && !conflict && (
        <p className="notice" role="status">
          Current revision loaded. Review your settings draft before saving.
        </p>
      )}
      <FormStatus dirty={dirty} saving={save.isPending} />
      <DialogFooter>
        <Button
          type="submit"
          disabled={
            busy ||
            Boolean(original && !dirty) ||
            conflict ||
            !name.trim() ||
            (!connection && !hasAnyCatalogEntity(catalogEntities)) ||
            (torrentsEnabled && fields.length === 0) ||
            (scope === 'selected' && sourceIDs.length === 0)
          }
          loading={save.isPending}
        >
          {original ? <FloppyDiskIcon aria-hidden="true" /> : <PlusIcon aria-hidden="true" />}
          {original ? 'Save' : connection ? 'Create access' : 'Create share'}
        </Button>
      </DialogFooter>
    </form>
  )
}
