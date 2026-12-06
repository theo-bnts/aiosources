import { InfoTip } from '@/components/ui/info-tip'
import { CheckCircleIcon, PencilSimpleIcon, PlusIcon, TrashIcon } from '@phosphor-icons/react'
import { debridProviders } from '@/lib/debrid'
import { randomID } from '@/lib/random-id'
import { useSettingsEditor } from '@/lib/settings-navigation'
import { useProviders } from '@/lib/use-shared-queries'
import { RuntimeSettingsPanel } from '@/components/runtime-settings'
import { SettingsSections } from '@/components/settings-sections'
import { useState } from 'react'
import { useMutation } from '@tanstack/react-query'

import {
  api,
  ApiError,
  commitRevisionQueryData,
  ConnectionError,
  queryClient,
  refreshData,
} from '@/lib/api'
import { useNotification } from '@/lib/notifications'
import { useUnsavedChanges } from '@/lib/unsaved-changes'
import { Link } from 'react-router-dom'
import { routes } from '@/lib/routes'
import { ListFilters, useListFilters } from '@/components/list-filters'
import { compareListNames } from '@/lib/list-view'
import type { NetworkProxy, NetworkSettings } from '@/lib/network-types'
import { useNetworkSettings, useSaveNetwork } from '@/lib/network-settings'
import { ProxyEditor } from '@/components/network/proxy-editor-dialog'
import { ConfirmAction, Empty, ErrorNotice, Loading, ResultCount } from '@/components/common'
import { RevisionFormFooter } from '@/components/revision-form-footer'
import { Button } from '@/components/ui/button'
import { Disclosure } from '@/components/ui/disclosure'
import { PageActions } from '@/components/page-actions'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'

function proxyInUse(settings: NetworkSettings, id: string) {
  return settings.default === id || Object.values(settings.overrides).includes(id)
}

export function NetworkPage() {
  const filters = useListFilters()
  const query = useNetworkSettings()
  const save = useSaveNetwork()
  const notify = useNotification()
  const [editing, setEditing] = useState<{ proxy: NetworkProxy; settings: NetworkSettings } | null>(
    null,
  )
  const probe = useMutation({
    mutationFn: (id: string) =>
      api<{ exit_ip: string; warp: string; duration_ms: number }>('/settings/network/test', {
        method: 'POST',
        body: JSON.stringify({ id }),
      }),
    onSuccess: (result) =>
      notify(
        `Proxy connection verified. Exit IP: ${result.exit_ip}${['on', 'plus'].includes(result.warp) ? ' · WARP connected' : ''}.`,
      ),
    onError: (error) => {
      if (!(error instanceof ConnectionError)) notify({ message: error.message, warning: true })
    },
  })
  const settings = query.data
  const items = [...(settings?.proxies ?? [])].sort(compareListNames)
  const visible = items.filter(
    (proxy) =>
      filters.matchesItem(proxy.id, proxy.name, proxy.id, proxy.url) &&
      filters.matchesState(proxy.enabled ? 'enabled' : 'disabled'),
  )
  const filtered = Boolean(filters.query || filters.selection || filters.state)
  useSettingsEditor(
    'proxy',
    settings?.proxies,
    (proxy) => {
      if (settings)
        setEditing({
          settings,
          proxy:
            proxy === 'new'
              ? { id: `proxy-${randomID()}`, name: '', url: '', enabled: false }
              : proxy,
        })
    },
    () => setEditing(null),
    editing
      ? editing.settings.proxies.some((proxy) => proxy.id === editing.proxy.id)
        ? editing.proxy.id
        : 'new'
      : null,
  )
  return (
    <div className="page">
      <PageActions>
        <Button
          disabled={!settings || save.isPending || settings.proxies.length >= 32}
          onClick={() => {
            if (settings)
              setEditing({
                settings,
                proxy: { id: `proxy-${randomID()}`, name: '', url: '', enabled: false },
              })
          }}
        >
          <PlusIcon aria-hidden="true" />
          Add proxy
        </Button>
      </PageActions>
      <ErrorNotice error={query.error} retry={() => void query.refetch()} />
      <ErrorNotice
        error={probe.error instanceof ConnectionError ? probe.error : null}
        scope="action"
      />
      <ErrorNotice error={save.error} retry={() => void query.refetch().then(() => save.reset())} />
      {settings &&
        (items.length || filtered ? (
          <ListFilters
            kind="proxy"
            filters={filters}
            entries={items}
            count={visible.length}
            total={items.length}
            states={[
              { value: 'enabled', label: 'Enabled' },
              { value: 'disabled', label: 'Disabled' },
            ]}
          />
        ) : (
          <ResultCount total={0} label="proxies" />
        ))}
      {query.isPending ? (
        <Loading label="Loading proxies" />
      ) : (
        settings &&
        (visible.length ? (
          <div className="space-y-4">
            {visible.map((proxy) => {
              const used = proxyInUse(settings, proxy.id)
              return (
                <section key={proxy.id} className="section-card" aria-label={`Proxy ${proxy.name}`}>
                  <div className="flex items-center justify-between gap-3">
                    <div className="min-w-0 flex-1">
                      <h2 className="section-title break-words">{proxy.name}</h2>
                      <p className="mono mt-1 break-all text-muted-foreground">{proxy.url}</p>
                      {proxy.type === 'mediaflow' && (
                        <p className="help">MediaFlow Proxy · Debrid API</p>
                      )}
                    </div>
                    <Switch
                      checked={proxy.enabled}
                      aria-label={`${proxy.enabled ? 'Disable' : 'Enable'} ${proxy.name}`}
                      disabled={save.isPending}
                      onCheckedChange={(enabled) =>
                        save.mutate({
                          ...settings,
                          proxies: settings.proxies.map((item) =>
                            item.id === proxy.id ? { ...item, enabled } : item,
                          ),
                        })
                      }
                    />
                  </div>
                  {used && !proxy.enabled && (
                    <p role="status" className="notice notice-warning">
                      Connections assigned to this proxy are stopped until it is enabled or their
                      routing is changed.
                    </p>
                  )}
                  <div className="toolbar">
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={probe.isPending || save.isPending}
                      onClick={() => probe.mutate(proxy.id)}
                    >
                      <CheckCircleIcon aria-hidden="true" />
                      {probe.isPending && probe.variables === proxy.id
                        ? 'Testing…'
                        : 'Test connection'}
                    </Button>
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={save.isPending}
                      onClick={() => setEditing({ proxy, settings })}
                    >
                      <PencilSimpleIcon aria-hidden="true" />
                      Edit
                    </Button>
                    <ConfirmAction
                      title={`Delete proxy “${proxy.name}”?`}
                      description="The proxy profile will be removed. Stored secrets are kept."
                      label="Delete proxy"
                      variant="destructive"
                      trigger={
                        <Button
                          size="sm"
                          variant="destructive"
                          disabled={save.isPending || used}
                          title={
                            used
                              ? 'Change its routing assignments before deleting this proxy.'
                              : undefined
                          }
                        >
                          <TrashIcon aria-hidden="true" />
                          Delete
                        </Button>
                      }
                      action={async () => {
                        await save.mutateAsync({
                          ...settings,
                          proxies: settings.proxies.filter((item) => item.id !== proxy.id),
                        })
                      }}
                    />
                  </div>
                  {used && (
                    <p className="help">
                      Assigned in{' '}
                      <Link
                        to={routes.administration.network.outgoing.routing}
                        className="data-link"
                      >
                        Routing
                      </Link>
                      . Change those assignments before deleting this proxy.
                    </p>
                  )}
                </section>
              )
            })}
          </div>
        ) : (
          <Empty
            title={filtered ? 'No proxies match these filters' : 'No proxies configured'}
            description={
              filtered
                ? 'Clear the filters to see your other proxies.'
                : 'Add a WARP, VPN or other HTTP(S) or SOCKS5 proxy, then choose where to use it in Routing.'
            }
          />
        ))
      )}
      <SettingsSections>
        <RuntimeSettingsPanel section="outgoing" />
      </SettingsSections>
      {editing && (
        <ProxyEditor
          key={editing.proxy.id}
          initial={editing.proxy}
          snapshot={editing.settings}
          onClose={() => setEditing(null)}
        />
      )}
    </div>
  )
}

function ConnectionSelect({
  id,
  label,
  value,
  settings,
  onChange,
  inherit,
  disabled,
  debridAPI,
}: {
  id: string
  label: string
  value: string
  settings: NetworkSettings
  onChange: (value: string) => void
  inherit?: string
  disabled?: boolean
  debridAPI?: boolean
}) {
  return (
    <div className="field min-w-0">
      <Label htmlFor={id} className="break-words">
        {label}
      </Label>
      <select
        id={id}
        className="native-select min-w-0 w-full"
        value={value}
        disabled={disabled}
        onChange={(event) => onChange(event.target.value)}
      >
        {inherit && <option value="">{inherit}</option>}
        <option value="system">System connection</option>
        <option value="direct">Direct connection</option>
        {settings.proxies
          .filter((proxy) => debridAPI || proxy.type !== 'mediaflow')
          .sort(compareListNames)
          .map((proxy) => (
            <option key={proxy.id} value={proxy.id} disabled={!proxy.enabled}>
              {proxy.name}
              {proxy.type === 'mediaflow' ? ' · MediaFlow' : ''}
              {!proxy.enabled ? ' · disabled' : ''}
            </option>
          ))}
      </select>
    </div>
  )
}

const metadataRoutingTargets = [
  ['metadata:tmdb', 'TMDB'],
  ['metadata:igdb', 'IGDB'],
  ['metadata:software', 'Software'],
  ['metadata:musicbrainz', 'MusicBrainz'],
  ['metadata:openlibrary', 'Open Library'],
] as const

type RoutingScope = 'default' | 'sources' | 'metadata' | 'debrid' | 'notifications'
const routingScopes: RoutingScope[] = ['default', 'sources', 'metadata', 'debrid', 'notifications']

type RoutingDraft = {
  base: NetworkSettings
  defaultRoute?: string
  overrides: Record<string, string>
}

function isRoutingScopeDirty(scope: RoutingScope, draft: RoutingDraft | undefined) {
  if (!draft) return false
  if (scope === 'default')
    return draft.defaultRoute !== undefined && draft.defaultRoute !== draft.base.default
  return Object.entries(draft.overrides).some(
    ([key, value]) => (draft.base.overrides[key] ?? '') !== value,
  )
}

// Publish only the selected routing card/section so unsaved sibling drafts and
// concurrent edits are never folded into this write.
function applyRoutingScope(scope: RoutingScope, draft: RoutingDraft): NetworkSettings {
  if (scope === 'default') {
    return { ...draft.base, default: draft.defaultRoute ?? draft.base.default }
  }
  const overrides = { ...draft.base.overrides }
  for (const [key, value] of Object.entries(draft.overrides)) {
    if (value) overrides[key] = value
    else delete overrides[key]
  }
  return { ...draft.base, overrides }
}

function routingOverrideTitle(title: string, configured: boolean) {
  return (
    <span className="flex flex-wrap items-center justify-between gap-2">
      <span>{title}</span>
      {configured && <span className="text-xs font-normal text-muted-foreground">Configured</span>}
    </span>
  )
}

export function NetworkRoutingPage() {
  const query = useNetworkSettings()
  const providers = useProviders()
  const [drafts, setDrafts] = useState<Partial<Record<RoutingScope, RoutingDraft>>>({})
  const [feedback, setFeedback] = useState<
    Partial<Record<RoutingScope, { error?: unknown; saved?: boolean }>>
  >({})
  const save = useMutation({
    mutationFn: ({ settings }: { scope: RoutingScope; settings: NetworkSettings }) =>
      api<NetworkSettings>('/settings/network', {
        method: 'PUT',
        body: JSON.stringify(settings),
      }),
    onMutate: () => queryClient.cancelQueries({ queryKey: ['network-settings'] }),
    onSuccess: async (result, submitted) => {
      const latest = await commitRevisionQueryData(['network-settings'], result)
      setDrafts((previous) => {
        const next = { ...previous }
        delete next[submitted.scope]
        if (latest.revision === submitted.settings.revision + 1) {
          for (const scope of routingScopes) {
            const sibling = next[scope]
            if (sibling && sibling.base.revision === submitted.settings.revision) {
              next[scope] = { ...sibling, base: latest }
            }
          }
        }
        return next
      })
      setFeedback((current) => ({ ...current, [submitted.scope]: { saved: true } }))
      void queryClient.invalidateQueries({ queryKey: ['network-incoming-status'] })
      void refreshData()
    },
    onError: (error, submitted) => {
      setFeedback((current) => ({ ...current, [submitted.scope]: { error } }))
      void queryClient.invalidateQueries({ queryKey: ['network-settings'] })
    },
  })
  const saved = query.data
  const sources = [...(providers.data?.items ?? [])].sort(compareListNames)
  const anyDirty = routingScopes.some((scope) => isRoutingScopeDirty(scope, drafts[scope]))
  useUnsavedChanges(anyDirty, 'network routing', save.isPending)

  function setDefaultRoute(value: string) {
    if (!saved) return
    setDrafts((current) => {
      const previous = current.default
      const base = previous?.base ?? saved
      const nextDraft: RoutingDraft = { base, defaultRoute: value, overrides: {} }
      const next: Partial<Record<RoutingScope, RoutingDraft>> = { ...current, default: nextDraft }
      if (base.revision === saved.revision && value === saved.default) delete next.default
      return next
    })
    setFeedback((current) => ({ ...current, default: undefined }))
  }

  function route(scope: Exclude<RoutingScope, 'default'>, target: string, value: string) {
    if (!saved) return
    setDrafts((current) => {
      const previous = current[scope]
      const base = previous?.base ?? saved
      const overrides = { ...(previous?.overrides ?? {}) }
      if ((base.overrides[target] ?? '') === value) delete overrides[target]
      else overrides[target] = value
      const nextDraft: RoutingDraft = { base, overrides }
      const next = { ...current, [scope]: nextDraft }
      if (base.revision === saved.revision && !isRoutingScopeDirty(scope, nextDraft))
        delete next[scope]
      return next
    })
    setFeedback((current) => ({ ...current, [scope]: undefined }))
  }

  function overrideValue(scope: Exclude<RoutingScope, 'default'>, target: string) {
    const draft = drafts[scope]
    if (draft && target in draft.overrides) return draft.overrides[target]
    return saved?.overrides[target] ?? ''
  }

  function scopeState(scope: RoutingScope) {
    const draft = drafts[scope]
    const dirty = isRoutingScopeDirty(scope, draft)
    const error = feedback[scope]?.error
    const conflict = Boolean(
      (dirty && draft && saved && draft.base.revision !== saved.revision) ||
      (error instanceof ApiError && error.status === 409),
    )
    const saving = save.isPending && save.variables?.scope === scope
    return { draft, dirty, error, conflict, saving, savedFlag: feedback[scope]?.saved }
  }

  function submitScope(scope: RoutingScope) {
    const { draft, dirty, conflict } = scopeState(scope)
    if (draft && dirty && !conflict && !save.isPending) {
      save.mutate({ scope, settings: applyRoutingScope(scope, draft) })
    }
  }

  function scopeFooter(scope: RoutingScope) {
    const { dirty, error, conflict, saving, savedFlag } = scopeState(scope)
    return (
      <RevisionFormFooter
        conflict={conflict}
        conflictMessage="Network settings changed. Your draft is preserved; discard it to load the saved settings."
        reloadLabel="Discard changes and reload"
        reloadInToolbar
        onReload={() => {
          setDrafts((current) => {
            const next = { ...current }
            delete next[scope]
            return next
          })
          setFeedback((current) => ({ ...current, [scope]: undefined }))
        }}
        error={error}
        dirty={dirty}
        saving={saving}
        saved={Boolean(savedFlag)}
        busy={save.isPending}
      />
    )
  }

  const disabledProxyIDs = new Set(
    (saved?.proxies ?? []).filter((proxy) => !proxy.enabled).map((proxy) => proxy.id),
  )
  const defaultValue = drafts.default?.defaultRoute ?? saved?.default ?? 'system'
  const sourceTargets = sources.map((source) => `source:${source.id}`)
  const metadataTargets = metadataRoutingTargets.map(([target]) => target)
  const debridTargets = [...debridProviders.map((provider) => `debrid:${provider.id}`), 'downloads']
  const sourcesConfigured =
    Boolean(
      saved &&
      Object.entries(saved.overrides).some(([key, val]) => key.startsWith('source:') && val),
    ) || sourceTargets.some((target) => Boolean(overrideValue('sources', target)))
  const metadataConfigured = metadataTargets.some((target) =>
    Boolean(overrideValue('metadata', target)),
  )
  const debridConfigured = debridTargets.some((target) => Boolean(overrideValue('debrid', target)))
  const notificationsConfigured = Boolean(overrideValue('notifications', 'notifications'))
  const hasDisabledOverride =
    disabledProxyIDs.size > 0 &&
    (sourceTargets.some((t) => disabledProxyIDs.has(overrideValue('sources', t))) ||
      metadataTargets.some((t) => disabledProxyIDs.has(overrideValue('metadata', t))) ||
      debridTargets.some((t) => disabledProxyIDs.has(overrideValue('debrid', t))) ||
      disabledProxyIDs.has(overrideValue('notifications', 'notifications')) ||
      Object.values(saved?.overrides ?? {}).some((id) => disabledProxyIDs.has(id)))

  return (
    <div className="page">
      <ErrorNotice error={query.error} retry={() => void query.refetch()} />
      <ErrorNotice error={providers.error} retry={() => void providers.refetch()} />
      {query.isPending ? (
        <Loading label="Loading network routing" />
      ) : (
        saved && (
          <>
            <section className="section-card" aria-label="Default connection">
              <form
                aria-label="Default connection"
                className="space-y-5"
                onSubmit={(event) => {
                  event.preventDefault()
                  submitScope('default')
                }}
              >
                <div className="flex min-w-0 items-center gap-1.5">
                  <h2 className="section-title">Default connection</h2>
                  <InfoTip label="Default connection">
                    Applies to sources, metadata, debrid services and browser downloads unless
                    overridden below. System connection preserves existing system proxy settings.
                  </InfoTip>
                </div>
                <ConnectionSelect
                  id="network-default"
                  label="Outgoing connections"
                  value={defaultValue}
                  settings={saved}
                  disabled={save.isPending}
                  onChange={setDefaultRoute}
                />
                {disabledProxyIDs.has(defaultValue) && (
                  <p role="status" className="notice notice-warning">
                    The default connection uses a disabled proxy. Enable it in Proxies or choose
                    another connection.
                  </p>
                )}
                {scopeFooter('default')}
              </form>
            </section>
            {hasDisabledOverride && (
              <p role="status" className="notice notice-warning">
                Some connections use a disabled proxy. Enable it in Proxies or choose another
                connection.
              </p>
            )}
            <SettingsSections>
              <Disclosure
                id="network-routing-sources"
                data-settings-section="Sources"
                title={routingOverrideTitle('Sources', sourcesConfigured)}
              >
                <form
                  aria-label="Sources"
                  className="space-y-5"
                  onSubmit={(event) => {
                    event.preventDefault()
                    submitScope('sources')
                  }}
                >
                  {providers.isPending ? (
                    <Loading label="Loading sources" />
                  ) : sources.length ? (
                    <div className="form-grid">
                      {sources.map((source) => (
                        <ConnectionSelect
                          key={source.id}
                          id={`network-source-${source.id}`}
                          label={source.name || source.id}
                          value={overrideValue('sources', `source:${source.id}`)}
                          settings={saved}
                          inherit="Use default connection"
                          disabled={save.isPending}
                          onChange={(value) => route('sources', `source:${source.id}`, value)}
                        />
                      ))}
                    </div>
                  ) : (
                    !providers.isError && (
                      <p className="help">
                        No sources configured. New sources use the default connection.
                      </p>
                    )
                  )}
                  {sources.length > 0 && scopeFooter('sources')}
                </form>
              </Disclosure>
              <Disclosure
                id="network-routing-metadata"
                data-settings-section="Metadata"
                title={routingOverrideTitle('Metadata', metadataConfigured)}
              >
                <form
                  aria-label="Metadata"
                  className="space-y-5"
                  onSubmit={(event) => {
                    event.preventDefault()
                    submitScope('metadata')
                  }}
                >
                  <div className="form-grid">
                    {metadataRoutingTargets.map(([target, label]) => (
                      <ConnectionSelect
                        key={target}
                        id={`network-${target}`}
                        label={label}
                        value={overrideValue('metadata', target)}
                        settings={saved}
                        inherit="Use default connection"
                        disabled={save.isPending}
                        onChange={(value) => route('metadata', target, value)}
                      />
                    ))}
                  </div>
                  {scopeFooter('metadata')}
                </form>
              </Disclosure>
              <Disclosure
                id="network-routing-debrid"
                data-settings-section="Debrid"
                helpLabel="Debrid"
                help="Browser downloads inherit their debrid service’s connection unless overridden. MediaFlow relays API calls. Choose a compatible connection for browser downloads when using MediaFlow. Stremio playback links are opened by your player."
                title={routingOverrideTitle('Debrid', debridConfigured)}
              >
                <form
                  aria-label="Debrid"
                  className="space-y-5"
                  onSubmit={(event) => {
                    event.preventDefault()
                    submitScope('debrid')
                  }}
                >
                  <div className="form-grid">
                    {[
                      ...debridProviders.map((provider) => [
                        `debrid:${provider.id}`,
                        provider.name,
                      ]),
                      ['downloads', 'Browser downloads'],
                    ].map(([target, label]) => (
                      <ConnectionSelect
                        key={target}
                        id={`network-${target}`}
                        label={label}
                        value={overrideValue('debrid', target)}
                        settings={saved}
                        debridAPI={target !== 'downloads'}
                        inherit={
                          target === 'downloads'
                            ? 'Use debrid connection or default'
                            : 'Use default connection'
                        }
                        disabled={save.isPending}
                        onChange={(value) => route('debrid', target, value)}
                      />
                    ))}
                  </div>
                  {scopeFooter('debrid')}
                </form>
              </Disclosure>
              <Disclosure
                id="network-routing-notifications"
                data-settings-section="Alerts & notifications"
                title={routingOverrideTitle('Alerts & notifications', notificationsConfigured)}
              >
                <form
                  aria-label="Alerts & notifications"
                  className="space-y-5"
                  onSubmit={(event) => {
                    event.preventDefault()
                    submitScope('notifications')
                  }}
                >
                  <ConnectionSelect
                    id="network-notifications"
                    label="Notification channels"
                    value={overrideValue('notifications', 'notifications')}
                    settings={saved}
                    inherit="Use default connection"
                    disabled={save.isPending}
                    onChange={(value) => route('notifications', 'notifications', value)}
                  />
                  {scopeFooter('notifications')}
                </form>
              </Disclosure>
            </SettingsSections>
          </>
        )
      )}
    </div>
  )
}
