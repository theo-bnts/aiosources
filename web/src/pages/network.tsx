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

import { api, ApiError, ConnectionError } from '@/lib/api'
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

export function NetworkRoutingPage() {
  const query = useNetworkSettings()
  const providers = useProviders()
  const [draft, setDraft] = useState<NetworkSettings | null>(null)
  const save = useSaveNetwork(() => setDraft(null))
  const sources = [...(providers.data?.items ?? [])].sort(compareListNames)
  const dirty = Boolean(
    draft &&
    query.data &&
    (draft.default !== query.data.default ||
      [...new Set([...Object.keys(draft.overrides), ...Object.keys(query.data.overrides)])].some(
        (key) => draft.overrides[key] !== query.data?.overrides[key],
      )),
  )
  const settings = (dirty ? draft : null) ?? query.data
  const conflict =
    Boolean(dirty && draft && query.data && draft.revision !== query.data.revision) ||
    (save.error instanceof ApiError && save.error.status === 409)
  useUnsavedChanges(dirty, 'network routing', save.isPending)
  function route(target: string, value: string) {
    if (!settings) return
    save.reset()
    const overrides = { ...settings.overrides }
    if (value) overrides[target] = value
    else delete overrides[target]
    setDraft({ ...settings, overrides })
  }
  return (
    <div className="page">
      <ErrorNotice error={query.error} retry={() => void query.refetch()} />
      <ErrorNotice error={providers.error} retry={() => void providers.refetch()} />
      {query.isPending ? (
        <Loading label="Loading network routing" />
      ) : (
        settings && (
          <form
            className="space-y-5"
            onSubmit={(event) => {
              event.preventDefault()
              if (dirty && !conflict && !save.isPending) save.mutate(settings)
            }}
          >
            <section className="section-card">
              <div className="flex min-w-0 items-center gap-1.5">
                <h2 className="section-title">Default connection</h2>
                <InfoTip label="Default connection">
                  Applies to sources, metadata, debrid services and browser downloads unless
                  overridden below. System connection preserves existing system proxy settings.
                </InfoTip>
              </div>
              <div className="max-w-xl">
                <ConnectionSelect
                  id="network-default"
                  label="Outgoing connections"
                  value={settings.default}
                  settings={settings}
                  disabled={save.isPending}
                  onChange={(value) => {
                    save.reset()
                    setDraft({ ...settings, default: value })
                  }}
                />
              </div>
            </section>
            <section className="section-card">
              <h2 className="section-title">Sources</h2>
              {providers.isPending ? (
                <Loading label="Loading sources" />
              ) : sources.length ? (
                <div className="grid gap-5 md:grid-cols-2">
                  {sources.map((source) => (
                    <ConnectionSelect
                      key={source.id}
                      id={`network-source-${source.id}`}
                      label={source.name || source.id}
                      value={settings.overrides[`source:${source.id}`] ?? ''}
                      settings={settings}
                      inherit="Use default connection"
                      disabled={save.isPending}
                      onChange={(value) => route(`source:${source.id}`, value)}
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
            </section>
            <section className="section-card">
              <h2 className="section-title">Metadata</h2>
              <div className="grid gap-5 md:grid-cols-2">
                {metadataRoutingTargets.map(([target, label]) => (
                  <ConnectionSelect
                    key={target}
                    id={`network-${target}`}
                    label={label}
                    value={settings.overrides[target] ?? ''}
                    settings={settings}
                    inherit="Use default connection"
                    disabled={save.isPending}
                    onChange={(value) => route(target, value)}
                  />
                ))}
              </div>
            </section>
            <section className="section-card">
              <div className="flex min-w-0 items-center gap-1.5">
                <h2 className="section-title">Debrid</h2>
                <InfoTip label="Debrid">
                  Browser downloads inherit their debrid service’s connection unless overridden.
                  MediaFlow relays API calls. Choose a compatible connection for browser downloads
                  when using MediaFlow. Stremio playback links are opened by your player.
                </InfoTip>
              </div>
              <div className="grid gap-5 md:grid-cols-2">
                {[
                  ...debridProviders.map((provider) => [`debrid:${provider.id}`, provider.name]),
                  ['downloads', 'Browser downloads'],
                ].map(([target, label]) => (
                  <ConnectionSelect
                    key={target}
                    id={`network-${target}`}
                    label={label}
                    value={settings.overrides[target] ?? ''}
                    settings={settings}
                    debridAPI={target !== 'downloads'}
                    inherit={
                      target === 'downloads'
                        ? 'Use debrid connection or default'
                        : 'Use default connection'
                    }
                    disabled={save.isPending}
                    onChange={(value) => route(target, value)}
                  />
                ))}
              </div>
            </section>
            <section className="section-card">
              <h2 className="section-title">Alerts & notifications</h2>
              <div className="grid gap-5 md:grid-cols-2">
                <ConnectionSelect
                  id="network-notifications"
                  label="Notification channels"
                  value={settings.overrides.notifications ?? ''}
                  settings={settings}
                  inherit="Use default connection"
                  disabled={save.isPending}
                  onChange={(value) => route('notifications', value)}
                />
              </div>
            </section>
            {settings.proxies.some((proxy) => !proxy.enabled && proxyInUse(settings, proxy.id)) && (
              <p role="status" className="notice notice-warning">
                Some connections use a disabled proxy. Enable it in Proxies or choose another
                connection.
              </p>
            )}
            <RevisionFormFooter
              conflict={conflict}
              conflictMessage="Network settings changed. Your draft is preserved; discard it to load the saved settings."
              reloadLabel="Discard changes and reload"
              reloadInToolbar
              onReload={() => {
                setDraft(null)
                save.reset()
              }}
              error={save.error}
              dirty={dirty}
              saving={save.isPending}
              saved={save.isSuccess}
            />
          </form>
        )
      )}
    </div>
  )
}
