import { InfoTip } from '@/components/ui/info-tip'
import {
  CheckCircleIcon,
  PencilSimpleIcon,
  PlusIcon,
  TrashIcon,
  XIcon,
} from '@phosphor-icons/react'
import { debridProviders } from '@/lib/debrid'
import { randomID } from '@/lib/random-id'
import { useSettingsEditor } from '@/lib/settings-navigation'
import { useProviders } from '@/lib/use-shared-queries'
import { RuntimeSettingsPanel } from '@/components/runtime-settings'
import { SettingsSections } from '@/components/settings-sections'
import { useMemo, useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'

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
import type { NetworkAudience, NetworkProxy, NetworkSettings } from '@/lib/network-types'
import {
  adminOverrideFor,
  collectAllAssignedRoutes,
  countScopedOverrides,
  inheritedCellFallback,
  isProxyInUse,
  routeLabel,
} from '@/lib/network-routing'
import { useNetworkSettings, useSaveNetwork } from '@/lib/network-settings'
import type { TrustedUser } from '@/lib/trusted-users'
import { ProxyEditor } from '@/components/network/proxy-editor-dialog'
import { RouteSelectOptions } from '@/components/network/route-options'
import { ConfirmAction, Empty, ErrorNotice, Loading, ResultCount } from '@/components/common'
import { RevisionFormFooter } from '@/components/revision-form-footer'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Disclosure } from '@/components/ui/disclosure'
import { PageActions } from '@/components/page-actions'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { cn } from '@/lib/utils'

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
        className={cn('native-select min-w-0 w-full', inherit && value && 'ring-1 ring-primary/50')}
        value={value}
        disabled={disabled}
        onChange={(event) => onChange(event.target.value)}
      >
        <RouteSelectOptions
          proxies={settings.proxies}
          inheritLabel={inherit}
          debridAPI={debridAPI}
        />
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

const matrixPrefixes = { api: 'debrid:', downloads: 'download:', stremio: 'stremio:' } as const
type MatrixKind = keyof typeof matrixPrefixes
type SimpleScope = 'sources' | 'metadata' | 'antivirus' | 'notifications'
type RoutingScope = 'default' | 'debrid' | SimpleScope

const routingScopes: RoutingScope[] = [
  'default',
  'sources',
  'metadata',
  'debrid',
  'notifications',
  'antivirus',
]

function matrixTargets(kind: MatrixKind): string[] {
  const prefix = matrixPrefixes[kind]
  return debridProviders.map((provider) => `${prefix}${provider.id}`)
}

type RoutingDraft = {
  base: NetworkSettings
  defaultRoute?: string
  // Flat overrides edited in this scope (Admin baseline for debrid matrix targets).
  overrides: Record<string, string>
  // Role overrides for debrid targets ("trusted", "public").
  roleEdits?: Partial<Record<'trusted' | 'public', Record<string, string>>>
  // Per-trusted-user overrides for debrid targets.
  userEdits?: Record<string, Record<string, string>>
}

function cleanMap(map?: Record<string, string>): Record<string, string> {
  const out: Record<string, string> = {}
  for (const [k, v] of Object.entries(map ?? {})) {
    if (v) out[k] = v
  }
  return out
}

function isRoutingScopeDirty(scope: RoutingScope, draft: RoutingDraft | undefined): boolean {
  if (!draft) return false
  if (scope === 'default') {
    return draft.defaultRoute !== undefined && draft.defaultRoute !== draft.base.default
  }
  if (scope === 'debrid') {
    for (const [target, val] of Object.entries(draft.overrides)) {
      if (adminOverrideFor(draft.base, target) !== val) return true
    }
    for (const role of ['trusted', 'public'] as const) {
      const edits = draft.roleEdits?.[role]
      if (!edits) continue
      for (const [target, val] of Object.entries(edits)) {
        if ((draft.base.role_routing?.[role]?.[target] ?? '') !== val) return true
      }
    }
    for (const [userID, edits] of Object.entries(draft.userEdits ?? {})) {
      for (const [target, val] of Object.entries(edits)) {
        if ((draft.base.user_routing?.[userID]?.[target] ?? '') !== val) return true
      }
    }
    return false
  }
  return Object.entries(draft.overrides).some(
    ([key, value]) => (draft.base.overrides[key] ?? '') !== value,
  )
}

function applyRoutingScope(scope: RoutingScope, draft: RoutingDraft): NetworkSettings {
  if (scope === 'default') {
    return { ...draft.base, default: draft.defaultRoute ?? draft.base.default }
  }
  const overrides = { ...draft.base.overrides }
  if (scope === 'debrid') {
    const roleRouting: Partial<Record<NetworkAudience, Record<string, string>>> = {}
    for (const role of ['admin', 'trusted', 'public'] as const) {
      const existing = cleanMap(draft.base.role_routing?.[role])
      if (Object.keys(existing).length > 0) roleRouting[role] = existing
    }
    let editedAdminDownloads = false
    for (const [target, val] of Object.entries(draft.overrides)) {
      if (target.startsWith('download:')) editedAdminDownloads = true
      if (val) overrides[target] = val
      else delete overrides[target]
      // Admin edits live directly in overrides; remove any legacy role_routing.admin duplicate.
      if (roleRouting.admin) {
        delete roleRouting.admin[target]
        if (Object.keys(roleRouting.admin).length === 0) delete roleRouting.admin
      }
    }
    if (editedAdminDownloads) {
      delete overrides.downloads
      if (roleRouting.admin) {
        delete roleRouting.admin.downloads
        if (Object.keys(roleRouting.admin).length === 0) delete roleRouting.admin
      }
    }
    for (const role of ['trusted', 'public'] as const) {
      const edits = draft.roleEdits?.[role]
      if (!edits) continue
      const nextMap = { ...(roleRouting[role] ?? {}) }
      let editedDownloads = false
      for (const [target, val] of Object.entries(edits)) {
        if (target.startsWith('download:')) editedDownloads = true
        if (val) nextMap[target] = val
        else delete nextMap[target]
      }
      if (editedDownloads) delete nextMap.downloads
      const cleaned = cleanMap(nextMap)
      if (Object.keys(cleaned).length > 0) roleRouting[role] = cleaned
      else delete roleRouting[role]
    }
    const userRouting: Record<string, Record<string, string>> = {}
    for (const [userID, existing] of Object.entries(draft.base.user_routing ?? {})) {
      const cleaned = cleanMap(existing)
      if (Object.keys(cleaned).length > 0) userRouting[userID] = cleaned
    }
    for (const [userID, edits] of Object.entries(draft.userEdits ?? {})) {
      const nextMap = { ...(userRouting[userID] ?? {}) }
      let editedDownloads = false
      for (const [target, val] of Object.entries(edits)) {
        if (target.startsWith('download:')) editedDownloads = true
        if (val) nextMap[target] = val
        else delete nextMap[target]
      }
      if (editedDownloads) delete nextMap.downloads
      const cleaned = cleanMap(nextMap)
      if (Object.keys(cleaned).length > 0) userRouting[userID] = cleaned
      else delete userRouting[userID]
    }
    return { ...draft.base, overrides, role_routing: roleRouting, user_routing: userRouting }
  }
  for (const [key, value] of Object.entries(draft.overrides)) {
    if (value) overrides[key] = value
    else delete overrides[key]
  }
  return { ...draft.base, overrides }
}

function routingOverrideTitle(title: string, configured: boolean, detail?: string) {
  return (
    <span className="flex flex-wrap items-center justify-between gap-2">
      <span>{title}</span>
      {configured && (
        <span className="text-xs font-normal text-muted-foreground">{detail ?? 'Configured'}</span>
      )}
    </span>
  )
}

export function NetworkRoutingPage() {
  const query = useNetworkSettings()
  const providers = useProviders()
  const trustedQuery = useQuery({
    queryKey: ['trusted-users'],
    queryFn: ({ signal }) => api<{ items: TrustedUser[] }>('/trusted-users', { signal }),
  })
  const [drafts, setDrafts] = useState<Partial<Record<RoutingScope, RoutingDraft>>>({})
  const [feedback, setFeedback] = useState<
    Partial<Record<RoutingScope, { error?: unknown; saved?: boolean }>>
  >({})
  // Shared Trusted column selector across both Debrid API and Debrid downloads cards.
  // Empty string means "Trusted · Default"; otherwise a trusted user ID.
  const [selectedTrustedUser, setSelectedTrustedUser] = useState('')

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
  const trustedUsers = useMemo(
    () => [...(trustedQuery.data?.items ?? [])].sort((a, b) => a.email.localeCompare(b.email)),
    [trustedQuery.data?.items],
  )
  const activeTrustedID = trustedUsers.some((u) => u.id === selectedTrustedUser)
    ? selectedTrustedUser
    : ''
  const activeTrustedAccount = trustedUsers.find((u) => u.id === activeTrustedID)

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

  function setSimpleRoute(scope: SimpleScope, target: string, value: string) {
    if (!saved) return
    setDrafts((current) => {
      const previous = current[scope]
      const base = previous?.base ?? saved
      const overrides = { ...(previous?.overrides ?? {}) }
      if ((base.overrides[target] ?? '') === value) delete overrides[target]
      else overrides[target] = value
      const nextDraft: RoutingDraft = { base, overrides }
      const next: Partial<Record<RoutingScope, RoutingDraft>> = { ...current, [scope]: nextDraft }
      if (base.revision === saved.revision && !isRoutingScopeDirty(scope, nextDraft)) {
        delete next[scope]
      }
      return next
    })
    setFeedback((current) => ({ ...current, [scope]: undefined }))
  }

  function setAdminMatrixRoute(target: string, value: string) {
    if (!saved) return
    setDrafts((current) => {
      const previous = current.debrid
      const base = previous?.base ?? saved
      const overrides = { ...(previous?.overrides ?? {}) }
      if (adminOverrideFor(base, target) === value) delete overrides[target]
      else overrides[target] = value
      const nextDraft: RoutingDraft = {
        base,
        overrides,
        roleEdits: previous?.roleEdits,
        userEdits: previous?.userEdits,
      }
      const next: Partial<Record<RoutingScope, RoutingDraft>> = { ...current, debrid: nextDraft }
      if (base.revision === saved.revision && !isRoutingScopeDirty('debrid', nextDraft)) {
        delete next.debrid
      }
      return next
    })
    setFeedback((current) => ({ ...current, debrid: undefined }))
  }

  function setRoleMatrixRoute(role: 'trusted' | 'public', target: string, value: string) {
    if (!saved) return
    setDrafts((current) => {
      const previous = current.debrid
      const base = previous?.base ?? saved
      const roleEdits = { ...(previous?.roleEdits ?? {}) }
      const map = { ...(roleEdits[role] ?? {}) }
      if ((base.role_routing?.[role]?.[target] ?? '') === value) delete map[target]
      else map[target] = value
      if (Object.keys(map).length > 0) roleEdits[role] = map
      else delete roleEdits[role]
      const nextDraft: RoutingDraft = {
        base,
        overrides: { ...(previous?.overrides ?? {}) },
        roleEdits,
        userEdits: previous?.userEdits,
      }
      const next: Partial<Record<RoutingScope, RoutingDraft>> = { ...current, debrid: nextDraft }
      if (base.revision === saved.revision && !isRoutingScopeDirty('debrid', nextDraft)) {
        delete next.debrid
      }
      return next
    })
    setFeedback((current) => ({ ...current, debrid: undefined }))
  }

  function setUserMatrixRoute(userID: string, target: string, value: string) {
    if (!saved) return
    setDrafts((current) => {
      const previous = current.debrid
      const base = previous?.base ?? saved
      const userEdits = { ...(previous?.userEdits ?? {}) }
      const map = { ...(userEdits[userID] ?? {}) }
      if ((base.user_routing?.[userID]?.[target] ?? '') === value) delete map[target]
      else map[target] = value
      if (Object.keys(map).length > 0) userEdits[userID] = map
      else delete userEdits[userID]
      const nextDraft: RoutingDraft = {
        base,
        overrides: { ...(previous?.overrides ?? {}) },
        roleEdits: previous?.roleEdits,
        userEdits,
      }
      const next: Partial<Record<RoutingScope, RoutingDraft>> = { ...current, debrid: nextDraft }
      if (base.revision === saved.revision && !isRoutingScopeDirty('debrid', nextDraft)) {
        delete next.debrid
      }
      return next
    })
    setFeedback((current) => ({ ...current, debrid: undefined }))
  }

  function clearUserMatrixRoutes(userID: string, kind?: MatrixKind) {
    if (!saved) return
    const targets = kind
      ? matrixTargets(kind)
      : [...matrixTargets('api'), ...matrixTargets('downloads'), ...matrixTargets('stremio')]
    setDrafts((current) => {
      const previous = current.debrid
      const base = previous?.base ?? saved
      const userEdits = { ...(previous?.userEdits ?? {}) }
      const map = { ...(userEdits[userID] ?? {}) }
      for (const target of targets) {
        if ((base.user_routing?.[userID]?.[target] ?? '') !== '') map[target] = ''
        else delete map[target]
      }
      if (Object.keys(map).length > 0) userEdits[userID] = map
      else delete userEdits[userID]
      const nextDraft: RoutingDraft = {
        base,
        overrides: { ...(previous?.overrides ?? {}) },
        roleEdits: previous?.roleEdits,
        userEdits,
      }
      const next: Partial<Record<RoutingScope, RoutingDraft>> = { ...current, debrid: nextDraft }
      if (base.revision === saved.revision && !isRoutingScopeDirty('debrid', nextDraft)) {
        delete next.debrid
      }
      return next
    })
    setFeedback((current) => ({ ...current, debrid: undefined }))
  }

  function simpleValue(scope: SimpleScope, target: string) {
    const draft = drafts[scope]
    if (draft && target in draft.overrides) return draft.overrides[target]
    return saved?.overrides[target] ?? ''
  }

  function adminValue(target: string) {
    const draft = drafts.debrid
    if (draft && target in draft.overrides) return draft.overrides[target]
    return saved ? adminOverrideFor(saved, target) : ''
  }

  function roleValue(role: 'trusted' | 'public', target: string) {
    const edits = drafts.debrid?.roleEdits?.[role]
    if (edits && target in edits) return edits[target]
    return saved?.role_routing?.[role]?.[target] ?? ''
  }

  function userValue(userID: string, target: string) {
    const edits = drafts.debrid?.userEdits?.[userID]
    if (edits && target in edits) return edits[target]
    return saved?.user_routing?.[userID]?.[target] ?? ''
  }

  // Merged live preview snapshot so every "Inherit (...)" option updates immediately across cards.
  const previewSettings = useMemo<NetworkSettings | undefined>(() => {
    if (!saved) return undefined
    let current = saved
    for (const scope of routingScopes) {
      const draft = drafts[scope]
      if (!draft) continue
      current = applyRoutingScope(scope, { ...draft, base: current })
    }
    return current
  }, [saved, drafts])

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

  function formatFallback(scope: Parameters<typeof inheritedCellFallback>[1], target: string) {
    if (!previewSettings || !saved) return 'Inherit'
    const fb = inheritedCellFallback(previewSettings, scope, target)
    const label = routeLabel(fb.route, saved.proxies, {
      compact: true,
      playback: target.startsWith('stremio:'),
    })
    return fb.isDefault ? `Default (${label})` : `Inherit (${label})`
  }

  function countMatrixOverrides(kind: MatrixKind) {
    if (!previewSettings) return { total: 0, customUsers: 0 }
    const prefix = matrixPrefixes[kind]
    let total = 0
    for (const target of matrixTargets(kind)) {
      if (adminOverrideFor(previewSettings, target)) total++
      if (previewSettings.role_routing?.trusted?.[target]) total++
      if (previewSettings.role_routing?.public?.[target]) total++
    }
    let customUsers = 0
    for (const map of Object.values(previewSettings.user_routing ?? {})) {
      const c = countScopedOverrides(map, prefix)
      if (c > 0) {
        customUsers++
        total += c
      }
    }
    return { total, customUsers }
  }

  function renderTrustedSelector(ariaLabel: string, kind?: MatrixKind, showLabel = true) {
    if (!previewSettings) return null
    const prefix = kind ? matrixPrefixes[kind] : undefined
    const selectedUserOverrideCount = activeTrustedID
      ? countScopedOverrides(previewSettings.user_routing?.[activeTrustedID], prefix)
      : 0
    const clearTarget = kind
      ? { api: 'API', downloads: 'Downloads', stremio: 'Stremio playback' }[kind]
      : 'debrid'
    return (
      <div className="flex min-w-0 items-center gap-2">
        {showLabel && <span className="shrink-0">Trusted</span>}
        {trustedUsers.length > 0 && (
          <select
            aria-label={ariaLabel}
            className={cn(
              'native-select min-w-0 flex-1',
              activeTrustedID && 'font-medium ring-1 ring-primary/50',
            )}
            value={activeTrustedID}
            disabled={save.isPending}
            onChange={(e) => setSelectedTrustedUser(e.target.value)}
          >
            <option value="">Default</option>
            {trustedUsers.map((user) => {
              const userCount = countScopedOverrides(
                previewSettings.user_routing?.[user.id],
                prefix,
              )
              return (
                <option key={user.id} value={user.id}>
                  {user.email}
                  {userCount > 0 ? ` (${userCount} override${userCount === 1 ? '' : 's'})` : ''}
                </option>
              )
            })}
          </select>
        )}
        {activeTrustedID && selectedUserOverrideCount > 0 && (
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            title={`Clear ${clearTarget} overrides for ${activeTrustedAccount?.email ?? 'this user'}`}
            aria-label={`Clear ${clearTarget} overrides for ${activeTrustedAccount?.email ?? 'this user'}`}
            disabled={save.isPending}
            onClick={() => clearUserMatrixRoutes(activeTrustedID, kind)}
          >
            <XIcon aria-hidden="true" />
          </Button>
        )}
      </div>
    )
  }

  function renderDebridSubtable({
    kind,
    title,
    help,
    divider = false,
  }: {
    kind: MatrixKind
    title: string
    help: string
    divider?: boolean
  }) {
    if (!saved || !previewSettings) return null
    const prefix = matrixPrefixes[kind]
    const counts = countMatrixOverrides(kind)
    const debridAPI = kind === 'api'
    const clientDirect =
      kind === 'stremio' ? 'player' : kind === 'downloads' ? 'browser' : undefined
    const trustedScope = activeTrustedID
      ? ({ kind: 'trusted-user', userID: activeTrustedID } as const)
      : ({ kind: 'trusted-default' } as const)

    return (
      <div className={cn('space-y-3', divider && 'border-t border-white/[0.06] pt-5')}>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex min-w-0 items-center gap-1.5">
            <h3 className="text-xs font-medium text-muted-foreground">{title}</h3>
            <InfoTip label={title} size="sm">
              {help}
            </InfoTip>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            {counts.customUsers > 0 && (
              <Badge variant="secondary">
                {counts.customUsers} custom user{counts.customUsers === 1 ? '' : 's'}
              </Badge>
            )}
            {counts.total > 0 && (
              <Badge variant="outline">
                {counts.total} override{counts.total === 1 ? '' : 's'}
              </Badge>
            )}
          </div>
        </div>

        {/* Desktop 3-audience matrix (Admin | Trusted [Default/User] | Public) */}
        <div className="table-frame hidden md:block">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="w-36">Service</TableHead>
                <TableHead>Admin</TableHead>
                <TableHead className="w-[34%] py-2">
                  {renderTrustedSelector(`${title} trusted user selector`, kind)}
                </TableHead>
                <TableHead>Public</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {debridProviders.map((provider) => {
                const target = `${prefix}${provider.id}`
                const aVal = adminValue(target)
                const tVal = activeTrustedID
                  ? userValue(activeTrustedID, target)
                  : roleValue('trusted', target)
                const pVal = roleValue('public', target)
                return (
                  <TableRow key={target}>
                    <TableCell className="font-medium text-foreground">{provider.name}</TableCell>
                    <TableCell>
                      <select
                        id={`network-${target}`}
                        aria-label={`${provider.name} ${title} for Admin`}
                        className={cn(
                          'native-select w-full',
                          aVal && 'font-medium ring-1 ring-primary/50',
                        )}
                        value={aVal}
                        disabled={save.isPending}
                        onChange={(e) => setAdminMatrixRoute(target, e.target.value)}
                      >
                        <RouteSelectOptions
                          proxies={saved.proxies}
                          inheritLabel={formatFallback({ kind: 'admin' }, target)}
                          debridAPI={debridAPI}
                          clientDirect={clientDirect}
                          compact
                        />
                      </select>
                    </TableCell>
                    <TableCell>
                      <select
                        aria-label={`${provider.name} ${title} for ${activeTrustedAccount?.email ?? 'Trusted default'}`}
                        className={cn(
                          'native-select w-full',
                          tVal && 'font-medium ring-1 ring-primary/50',
                        )}
                        value={tVal}
                        disabled={save.isPending}
                        onChange={(e) =>
                          activeTrustedID
                            ? setUserMatrixRoute(activeTrustedID, target, e.target.value)
                            : setRoleMatrixRoute('trusted', target, e.target.value)
                        }
                      >
                        <RouteSelectOptions
                          proxies={saved.proxies}
                          inheritLabel={formatFallback(trustedScope, target)}
                          debridAPI={debridAPI}
                          clientDirect={clientDirect}
                          compact
                        />
                      </select>
                    </TableCell>
                    <TableCell>
                      <select
                        aria-label={`${provider.name} ${title} for Public`}
                        className={cn(
                          'native-select w-full',
                          pVal && 'font-medium ring-1 ring-primary/50',
                        )}
                        value={pVal}
                        disabled={save.isPending}
                        onChange={(e) => setRoleMatrixRoute('public', target, e.target.value)}
                      >
                        <RouteSelectOptions
                          proxies={saved.proxies}
                          inheritLabel={formatFallback({ kind: 'public' }, target)}
                          debridAPI={debridAPI}
                          clientDirect={clientDirect}
                          compact
                        />
                      </select>
                    </TableCell>
                  </TableRow>
                )
              })}
            </TableBody>
          </Table>
        </div>

        {/* Mobile stacked view */}
        <div className="space-y-3 md:hidden">
          {debridProviders.map((provider) => {
            const target = `${prefix}${provider.id}`
            const aVal = adminValue(target)
            const tVal = activeTrustedID
              ? userValue(activeTrustedID, target)
              : roleValue('trusted', target)
            const pVal = roleValue('public', target)
            return (
              <div
                key={target}
                className="space-y-2.5 rounded-xl bg-white/[0.03] p-3.5 ring-1 ring-inset ring-white/[0.08]"
              >
                <div className="text-sm font-medium text-foreground">{provider.name}</div>
                <div className="grid gap-2.5 sm:grid-cols-3">
                  <div className="field">
                    <Label>Admin</Label>
                    <select
                      aria-label={`${provider.name} ${title} for Admin (mobile)`}
                      className={cn(
                        'native-select w-full',
                        aVal && 'font-medium ring-1 ring-primary/50',
                      )}
                      value={aVal}
                      disabled={save.isPending}
                      onChange={(e) => setAdminMatrixRoute(target, e.target.value)}
                    >
                      <RouteSelectOptions
                        proxies={saved.proxies}
                        inheritLabel={formatFallback({ kind: 'admin' }, target)}
                        debridAPI={debridAPI}
                        clientDirect={clientDirect}
                        compact
                      />
                    </select>
                  </div>
                  <div className="field">
                    <Label className="truncate">
                      {activeTrustedAccount?.email ?? 'Trusted (default)'}
                    </Label>
                    <select
                      aria-label={`${provider.name} ${title} for Trusted (mobile)`}
                      className={cn(
                        'native-select w-full',
                        tVal && 'font-medium ring-1 ring-primary/50',
                      )}
                      value={tVal}
                      disabled={save.isPending}
                      onChange={(e) =>
                        activeTrustedID
                          ? setUserMatrixRoute(activeTrustedID, target, e.target.value)
                          : setRoleMatrixRoute('trusted', target, e.target.value)
                      }
                    >
                      <RouteSelectOptions
                        proxies={saved.proxies}
                        inheritLabel={formatFallback(trustedScope, target)}
                        debridAPI={debridAPI}
                        clientDirect={clientDirect}
                        compact
                      />
                    </select>
                  </div>
                  <div className="field">
                    <Label>Public</Label>
                    <select
                      aria-label={`${provider.name} ${title} for Public (mobile)`}
                      className={cn(
                        'native-select w-full',
                        pVal && 'font-medium ring-1 ring-primary/50',
                      )}
                      value={pVal}
                      disabled={save.isPending}
                      onChange={(e) => setRoleMatrixRoute('public', target, e.target.value)}
                    >
                      <RouteSelectOptions
                        proxies={saved.proxies}
                        inheritLabel={formatFallback({ kind: 'public' }, target)}
                        debridAPI={debridAPI}
                        clientDirect={clientDirect}
                        compact
                      />
                    </select>
                  </div>
                </div>
              </div>
            )
          })}
        </div>
      </div>
    )
  }

  const disabledProxyIDs = new Set(
    (saved?.proxies ?? []).filter((proxy) => !proxy.enabled).map((proxy) => proxy.id),
  )
  const defaultValue = drafts.default?.defaultRoute ?? saved?.default ?? 'system'
  const sourceTargets = sources.map((source) => `source:${source.id}`)
  const metadataTargets = metadataRoutingTargets.map(([target]) => target)
  const sourcesConfigured =
    Boolean(
      saved &&
      Object.entries(saved.overrides).some(([key, val]) => key.startsWith('source:') && val),
    ) || sourceTargets.some((target) => Boolean(simpleValue('sources', target)))
  const metadataConfigured = metadataTargets.some((target) =>
    Boolean(simpleValue('metadata', target)),
  )
  const apiCounts = countMatrixOverrides('api')
  const downloadCounts = countMatrixOverrides('downloads')
  const playbackCounts = countMatrixOverrides('stremio')
  const debridTotalOverrides = apiCounts.total + downloadCounts.total + playbackCounts.total
  const debridCustomUsers = previewSettings
    ? Object.values(previewSettings.user_routing ?? {}).filter(
        (map) => countScopedOverrides(map) > 0,
      ).length
    : 0
  const debridConfigured = debridTotalOverrides > 0
  const debridSummary = debridConfigured
    ? [
        `${debridTotalOverrides} override${debridTotalOverrides === 1 ? '' : 's'}`,
        ...(debridCustomUsers > 0
          ? [`${debridCustomUsers} custom user${debridCustomUsers === 1 ? '' : 's'}`]
          : []),
      ].join(' · ')
    : undefined
  const antivirusConfigured = Boolean(simpleValue('antivirus', 'security:virustotal'))
  const notificationsConfigured = Boolean(simpleValue('notifications', 'notifications'))

  const hasDisabledOverride = Boolean(
    previewSettings &&
    disabledProxyIDs.size > 0 &&
    collectAllAssignedRoutes(previewSettings).some((id) => disabledProxyIDs.has(id)),
  )

  return (
    <div className="page">
      <ErrorNotice error={query.error} retry={() => void query.refetch()} />
      <ErrorNotice error={providers.error} retry={() => void providers.refetch()} />
      {query.isPending ? (
        <Loading label="Loading network routing" />
      ) : (
        saved &&
        previewSettings && (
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
                    Fallback route for all server-side outgoing requests unless overridden below —
                    including newly added sources, unsaved Torznab checks and public tracker seeder
                    scraping. “System connection” preserves host HTTP_PROXY / HTTPS_PROXY settings;
                    “Direct from server” connects from the server while ignoring host proxy
                    variables.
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
                          value={simpleValue('sources', `source:${source.id}`)}
                          settings={saved}
                          inherit={`Inherit (${routeLabel(previewSettings.default, saved.proxies, { compact: true })})`}
                          disabled={save.isPending}
                          onChange={(value) =>
                            setSimpleRoute('sources', `source:${source.id}`, value)
                          }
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
                        value={simpleValue('metadata', target)}
                        settings={saved}
                        inherit={`Inherit (${routeLabel(previewSettings.default, saved.proxies, { compact: true })})`}
                        disabled={save.isPending}
                        onChange={(value) => setSimpleRoute('metadata', target, value)}
                      />
                    ))}
                  </div>
                  {scopeFooter('metadata')}
                </form>
              </Disclosure>

              <Disclosure
                id="network-routing-debrid"
                data-settings-section="Debrid"
                title={routingOverrideTitle('Debrid', debridConfigured, debridSummary)}
              >
                <form
                  aria-label="Debrid"
                  className="space-y-5"
                  onSubmit={(event) => {
                    event.preventDefault()
                    submitScope('debrid')
                  }}
                >
                  {trustedUsers.length > 0 && (
                    <div className="field md:hidden">
                      <Label>Trusted column</Label>
                      {renderTrustedSelector(
                        'Debrid trusted user selector (mobile)',
                        undefined,
                        false,
                      )}
                    </div>
                  )}

                  {renderDebridSubtable({
                    kind: 'api',
                    title: 'API',
                    help: 'Server-side API requests for availability checks and download link preparation. Admin serves as the baseline (also used by background checks). Switch the Trusted column dropdown to override an individual trusted user without revoking their session. MediaFlow Proxy applies to API requests only.',
                  })}

                  {renderDebridSubtable({
                    kind: 'downloads',
                    title: 'Downloads',
                    help: 'Browser file downloads per debrid service. Admin inherits each service’s API connection by default. Trusted users default to the server connection (matching default instance credentials); public visitors default to Direct to browser to keep file bandwidth off the server. Direct to browser (no relay) redirects straight to the debrid link, so server-side antivirus scanning is unavailable for those downloads.',
                    divider: true,
                  })}

                  {renderDebridSubtable({
                    kind: 'stremio',
                    title: 'Stremio playback',
                    help: 'Video playback in Stremio, Nuvio and AIOStreams. Direct to player opens the debrid link on the client. Other routes stream video through this server and use its bandwidth. Trusted users inherit Admin settings. Public playback stays direct unless you choose a route here. Torrent playback uses the client’s connection.',
                    divider: true,
                  })}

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
                    value={simpleValue('notifications', 'notifications')}
                    settings={saved}
                    inherit={`Inherit (${routeLabel(previewSettings.default, saved.proxies, { compact: true })})`}
                    disabled={save.isPending}
                    onChange={(value) => setSimpleRoute('notifications', 'notifications', value)}
                  />
                  {scopeFooter('notifications')}
                </form>
              </Disclosure>

              <Disclosure
                id="network-routing-antivirus"
                data-settings-section="Antivirus"
                title={routingOverrideTitle('Antivirus', antivirusConfigured)}
              >
                <form
                  aria-label="Antivirus"
                  className="space-y-5"
                  onSubmit={(event) => {
                    event.preventDefault()
                    submitScope('antivirus')
                  }}
                >
                  <ConnectionSelect
                    id="network-security:virustotal"
                    label="VirusTotal"
                    value={simpleValue('antivirus', 'security:virustotal')}
                    settings={saved}
                    inherit={`Inherit (${routeLabel(previewSettings.default, saved.proxies, { compact: true })})`}
                    disabled={save.isPending}
                    onChange={(value) => setSimpleRoute('antivirus', 'security:virustotal', value)}
                  />
                  <p className="help">
                    Server-side antivirus uploads, status polling and API key checks.{' '}
                    <Link
                      to={routes.administration.security.antivirus.settings}
                      className="data-link"
                    >
                      Open Antivirus settings
                    </Link>
                  </p>
                  {scopeFooter('antivirus')}
                </form>
              </Disclosure>
            </SettingsSections>
          </>
        )
      )}
    </div>
  )
}
