import { CheckCircleIcon, PencilSimpleIcon, PlusIcon, TrashIcon } from '@phosphor-icons/react'
import { randomID } from '@/lib/random-id'
import { useSettingsEditor } from '@/app/navigation/settings-navigation'
import { RuntimeSettingsPanel } from '@/features/settings/components/runtime-settings'
import { SettingsSections } from '@/features/settings/components/settings-sections'
import { useState } from 'react'
import { useMutation } from '@tanstack/react-query'
import { api, commitRevisionQueryData, ConnectionError, queryClient, refreshData } from '@/lib/api'
import { useNotification } from '@/lib/notifications'
import { Link } from 'react-router'
import { routes } from '@/app/navigation/routes'
import { QUERY_KEYS } from '@/lib/query-keys'
import { ListFilters, useListFilters } from '@/components/list-filters'
import { compareListNames } from '@/lib/list-view'
import type { NetworkProxy, NetworkSettings } from '@/features/administration/lib/network-types'
import { isProxyInUse } from '@/features/administration/lib/network-routing'
import { useNetworkSettings, useSaveNetwork } from '@/features/administration/lib/network-settings'
import { ProxyEditor } from '@/features/administration/components/network/proxy-editor-dialog'
import { ConfirmAction, Empty, ErrorNotice, Loading, ResultCount } from '@/components/common'
import { Button } from '@/components/ui/button'
import { PageActions } from '@/components/page-actions'
import { Switch } from '@/components/ui/switch'

const newProxy = (): NetworkProxy => ({
  id: `proxy-${randomID()}`,
  name: '',
  url: '',
  enabled: false,
  type: '',
  username_ref: '',
  password_ref: '',
  api_password_ref: '',
})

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
          proxy: proxy === 'new' ? newProxy() : proxy,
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
                proxy: newProxy(),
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
              const used = isProxyInUse(settings, proxy.id)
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
                      loading={probe.isPending && probe.variables === proxy.id}
                      onClick={() => probe.mutate(proxy.id)}
                    >
                      <CheckCircleIcon aria-hidden="true" />
                      Test connection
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
                      description="The proxy profile will be deleted. Stored secrets are kept."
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
                        const result = await api<NetworkSettings>('/settings/network', {
                          method: 'PUT',
                          body: JSON.stringify({
                            ...settings,
                            proxies: settings.proxies.filter((item) => item.id !== proxy.id),
                          }),
                        })
                        await commitRevisionQueryData(QUERY_KEYS.networkSettings, result)
                        void queryClient.invalidateQueries({
                          queryKey: QUERY_KEYS.networkIncomingStatus,
                        })
                        void refreshData()
                        notify(`Proxy “${proxy.name}” deleted.`)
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
                : 'Add a WARP, VPN or other HTTP(S) or SOCKS5 proxy, test it, enable it, then choose where to use it in Routing.'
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

export { NetworkRoutingPage } from './routing'
