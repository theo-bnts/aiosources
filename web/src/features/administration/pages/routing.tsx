import { useRoutingDrafts } from '@/features/administration/lib/use-routing-drafts'
import { InfoTip } from '@/components/ui/info-tip'
import { XIcon } from '@phosphor-icons/react'
import { DebridRoutingMatrix } from '@/features/administration/components/network/debrid-routing-matrix'
import { useProviders, useTrustedUsers } from '@/lib/use-shared-queries'
import { SettingsSections } from '@/features/settings/components/settings-sections'
import { useMemo, useState } from 'react'
import { Link } from 'react-router-dom'
import { routes } from '@/app/navigation/routes'
import { compareListNames } from '@/lib/list-view'
import type { NetworkSettings } from '@/features/administration/lib/network-types'
import {
  adminOverrideFor,
  collectAllAssignedRoutes,
  countScopedOverrides,
  routeLabel,
} from '@/features/administration/lib/network-routing'
import { useNetworkSettings } from '@/features/administration/lib/network-settings'
import { RouteSelectOptions } from '@/features/administration/components/network/route-options'
import { ErrorNotice, Loading } from '@/components/common'
import { RevisionFormFooter } from '@/components/revision-form-footer'
import { Button } from '@/components/ui/button'
import { Disclosure } from '@/components/ui/disclosure'
import { Label } from '@/components/ui/label'
import { cn } from '@/lib/utils'
import {
  metadataRoutingTargets,
  matrixPrefixes,
  type MatrixKind,
  type RoutingScope,
  matrixTargets,
} from '@/features/administration/lib/routing-draft'

function ConnectionSelect({
  id,
  label,
  value,
  settings,
  onChange,
  inherit,
  disabled,
}: {
  id: string
  label: string
  value: string
  settings: NetworkSettings
  onChange: (value: string) => void
  inherit?: string
  disabled?: boolean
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
        <RouteSelectOptions proxies={settings.proxies} inheritLabel={inherit} />
      </select>
    </div>
  )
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
  const trustedQuery = useTrustedUsers()
  // Shared Trusted column selector across both Debrid API and Debrid downloads cards.
  // Empty string means "Trusted · Default"; otherwise a trusted user ID.
  const [selectedTrustedUser, setSelectedTrustedUser] = useState('')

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

  const routing = useRoutingDrafts(saved)
  const {
    previewSettings,
    scopeState,
    submitScope,
    discardScope,
    setDefaultRoute,
    setSimpleRoute,
    clearUserMatrixRoutes,
    simpleValue,
    saving: busy,
    defaultValue,
  } = routing

  function scopeFooter(scope: RoutingScope) {
    const { dirty, error, conflict, saving, savedFlag } = scopeState(scope)
    return (
      <RevisionFormFooter
        conflict={conflict}
        conflictMessage="Network settings changed. Your draft is preserved; discard it to load the saved settings."
        reloadLabel="Discard changes and reload"
        reloadInToolbar
        onReload={() => discardScope(scope)}
        error={error}
        dirty={dirty}
        saving={saving}
        saved={Boolean(savedFlag)}
        busy={busy}
      />
    )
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
            disabled={busy}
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
            disabled={busy}
            onClick={() => clearUserMatrixRoutes(activeTrustedID, kind)}
          >
            <XIcon aria-hidden="true" />
          </Button>
        )}
      </div>
    )
  }

  const disabledProxyIDs = new Set(
    (saved?.proxies ?? []).filter((proxy) => !proxy.enabled).map((proxy) => proxy.id),
  )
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
      <ErrorNotice error={trustedQuery.error} retry={() => void trustedQuery.refetch()} />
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
                    variables. UDP trackers are always contacted directly.
                  </InfoTip>
                </div>
                <ConnectionSelect
                  id="network-default"
                  label="Outgoing connections"
                  value={defaultValue}
                  settings={saved}
                  disabled={busy}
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
                          disabled={busy}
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
                        disabled={busy}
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

                  <DebridRoutingMatrix
                    kind="api"
                    title="API"
                    help="Server-side API requests for availability checks and download link preparation. Background checks use the route of the person whose search started them. Admin serves as the baseline (also used by alerts and maintenance). Switch the Trusted column dropdown to override an individual trusted user without revoking their session. MediaFlow Proxy applies to API requests only."
                    counts={apiCounts}
                    settings={previewSettings}
                    routing={routing}
                    trusted={activeTrustedAccount}
                    selector={renderTrustedSelector('API trusted user selector', 'api')}
                  />

                  <DebridRoutingMatrix
                    kind="downloads"
                    title="Downloads"
                    help="Browser file downloads per debrid service. Admin inherits each service’s API connection by default. Trusted users default to the server connection (matching default instance credentials); public visitors default to Direct to browser to keep file bandwidth off the server. Direct to browser (no relay) redirects straight to the debrid link, so server-side antivirus scanning is unavailable for those downloads."
                    counts={downloadCounts}
                    settings={previewSettings}
                    routing={routing}
                    trusted={activeTrustedAccount}
                    selector={renderTrustedSelector('Downloads trusted user selector', 'downloads')}
                  />

                  <DebridRoutingMatrix
                    kind="stremio"
                    title="Stremio playback"
                    help="Video playback in Stremio, Nuvio and AIOStreams. Admin and Trusted inherit each service’s API connection by default. Public visitors default to Direct to player. Other routes use this server’s bandwidth. If the API uses MediaFlow, select a separate playback route. Direct torrents use the client’s connection."
                    counts={playbackCounts}
                    settings={previewSettings}
                    routing={routing}
                    trusted={activeTrustedAccount}
                    selector={renderTrustedSelector(
                      'Stremio playback trusted user selector',
                      'stremio',
                    )}
                  />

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
                    disabled={busy}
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
                    disabled={busy}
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
