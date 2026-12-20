import { Navigate, useLocation, useParams } from 'react-router-dom'
import { settingFromHash } from '@/features/settings/lib/settings-catalog'
import {
  rawPagePath,
  rawRecordPath,
  routes,
  runDetailPath,
  stremioRequestPath,
} from '@/app/navigation/routes'
import { sourceSettingsPath } from '@/app/navigation/source-navigation'
import {
  identificationResultsPath,
  legacyMetadataHistory,
} from '@/app/navigation/metadata-navigation'
import { IdentificationStatistics, SecurityLimitsPage } from '@/app/navigation/route-prefetch'

export const staticRedirects: readonly (readonly [string, string])[] = [
  ['sources', routes.sources.indexers.torrents.statistics],
  ['sources/indexers', routes.sources.indexers.torrents.statistics],
  ['sources/indexers/torrents', routes.sources.indexers.torrents.statistics],
  ['sources/remote-catalogs', routes.sources.remoteCatalogs.statistics],
  ['sources/files', routes.sources.files.statistics],
  ['sources/files/results', routes.sources.files.explorer],
  ['metadata/catalogs', routes.metadata.catalogs.videos.statistics],
  ['metadata/identification/matches', identificationResultsPath],
  ['debrid', routes.debrid.statistics],
  ['browse', routes.browse.trending],
  ['connections', routes.connections.torznab],
  ['connections/stremio', routes.connections.stremio.statistics],
  ['connections/shared-catalogs', routes.connections.sharedCatalogs.statistics],
  ['connections/alerts', routes.connections.alerts.active],
  ['alerts', routes.connections.alerts.active],
  ['administration', routes.administration.security.secrets],
  ['administration/security/antivirus', routes.administration.security.antivirus.statistics],
  ['administration/security/sessions', routes.administration.security.activeSessions],
  ['administration/network', routes.administration.network.incoming],
  ['administration/network/outgoing', routes.administration.network.outgoing.proxies],
  ['administration/users/trusted', routes.administration.users],
  ['administration/users/public', routes.administration.users],
  ['administration/storage', routes.administration.storage.statistics],
  // Legacy bookmark redirects
  ['indexers', routes.sources.indexers.torrents.statistics],
  ['providers', routes.sources.indexers.torrents.statistics],
  ['providers/settings', routes.sources.indexers.torrents.settings],
  ['providers/new', routes.sources.indexers.torrents.newSource],
  ['runs', routes.sources.indexers.torrents.history],
  ['remotes', routes.sources.remoteCatalogs.statistics],
  ['remotes/settings', routes.sources.remoteCatalogs.settings],
  ['remotes/history', routes.sources.remoteCatalogs.history],
  ['sharing/remotes', routes.sources.remoteCatalogs.settings],
  ['files', routes.sources.files.statistics],
  ['files/results', routes.sources.files.explorer],
  ['torrents', routes.sources.files.explorer],
  ['trending', routes.browse.trending],
  ['search', routes.browse.search],
  ['search/torrents', routes.browse.searchTorrents],
  ['torznab', routes.connections.torznab],
  ['addon', routes.connections.stremio.statistics],
  ['addon/settings', routes.connections.stremio.settings],
  ['addon/history', routes.connections.stremio.history],
  ['sharing', routes.connections.sharedCatalogs.statistics],
  ['sharing/settings', routes.connections.sharedCatalogs.settings],
  ['health', routes.administration.storage.statistics],
  ['health/settings', routes.administration.storage.settings],
  ['security/secrets', routes.administration.security.secrets],
  ['security/verification', routes.administration.security.limits],
  ['security/sessions', routes.administration.security.activeSessions],
  ['users', routes.administration.users],
  ['trusted-users', routes.administration.users],
  ['public-access', routes.administration.users],
  ['network', routes.administration.network.incoming],
  ['network/incoming', routes.administration.network.incoming],
  ['network/outgoing', routes.administration.network.outgoing.proxies],
  ['network/outgoing/routing', routes.administration.network.outgoing.routing],
  ['network/proxies', routes.administration.network.outgoing.proxies],
  ['network/routing', routes.administration.network.outgoing.routing],
  ['logs', routes.administration.logs],
  ['schedules', routes.sources.indexers.torrents.settings],
  ['settings', routes.sources.indexers.torrents.settings],
]

export const paramRedirects: readonly (readonly [string, (id: string) => string])[] = [
  ['providers/id/:id', sourceSettingsPath],
  ['providers/:id', sourceSettingsPath],
  ['runs/:id', (id) => runDetailPath(id)],
  ['raw/:id', rawRecordPath],
  ['pages/:id', rawPagePath],
  ['remotes/history/:id', (id) => runDetailPath(id, true)],
  ['search/:id', (id) => `${routes.browse.search}/${encodeURIComponent(id)}`],
  ['addon/history/:id', stremioRequestPath],
]

export function PreserveRedirect({ to }: { to: string }) {
  const { search, hash, state } = useLocation()
  return <Navigate to={`${to}${search}${hash}`} state={state} replace />
}

export function LegacyParamRedirect({ build }: { build: (id: string) => string }) {
  const { id = '' } = useParams()
  const { search, hash, state } = useLocation()
  return <Navigate to={`${build(id)}${search}${hash}`} state={state} replace />
}

export function LegacySecuritySettings() {
  const location = useLocation()
  const setting = settingFromHash(location.hash)
  const target = setting?.route.startsWith(`${routes.administration.security.base}/`)
    ? setting.route
    : location.hash === '#sessions'
      ? routes.administration.security.activeSessions
      : location.hash === '#verification' || location.hash.startsWith('#runtime-security')
        ? routes.administration.security.limits
        : routes.administration.security.secrets
  return (
    <Navigate to={`${target}${location.search}${location.hash}`} state={location.state} replace />
  )
}

export function LegacyPublicLimits() {
  const location = useLocation()
  return (
    <Navigate
      to={`${routes.administration.security.limits}${location.search}${location.hash || '#public-request-limits'}`}
      state={location.state}
      replace
    />
  )
}

function resolveSecurityLimitsHashTarget(hash: string) {
  const setting = settingFromHash(hash)
  return setting?.route.startsWith(`${routes.administration.security.base}/`)
    ? setting.route
    : hash === '#secrets'
      ? routes.administration.security.secrets
      : hash === '#sessions'
        ? routes.administration.security.activeSessions
        : ''
}

export function LegacySecurityLimits() {
  const location = useLocation()
  const target =
    resolveSecurityLimitsHashTarget(location.hash) || routes.administration.security.limits
  return (
    <Navigate to={`${target}${location.search}${location.hash}`} state={location.state} replace />
  )
}

export function SecurityLimitsRoute() {
  const location = useLocation()
  const target = resolveSecurityLimitsHashTarget(location.hash)
  if (target && target !== routes.administration.security.limits)
    return (
      <Navigate to={`${target}${location.search}${location.hash}`} state={location.state} replace />
    )
  return <SecurityLimitsPage />
}

export function LegacyImportSettings() {
  const location = useLocation()
  const search = new URLSearchParams(location.search)
  search.set('settings', 'advanced')
  return (
    <Navigate
      to={`${routes.sources.indexers.torrents.settings}?${search}#advanced-import-settings`}
      state={location.state}
      replace
    />
  )
}

export function LegacyActivity() {
  const location = useLocation()
  const search = new URLSearchParams(location.search)
  search.delete('unread')
  search.delete('include_deleted')
  if (location.pathname === '/webhooks') search.set('q', 'external_notification')
  return (
    <Navigate
      to={`${routes.administration.logs}${search.size ? '?' + search : ''}`}
      state={location.state}
      replace
    />
  )
}

export function LegacyRawHistory() {
  const location = useLocation()
  const search = new URLSearchParams(location.search)
  const rawRun = search.get('run') || search.get('run_id')
  const run = rawRun && /^[A-Za-z0-9_-]{1,128}$/.test(rawRun) ? rawRun : null
  const target = new URLSearchParams()
  if (run) {
    target.set('tab', 'raw')
    for (const key of ['q', 'status', 'offset', 'limit']) {
      const value = search.get(key)
      if (value) target.set('raw_' + key, value)
    }
  } else if (search.get('provider')) target.set('provider', search.get('provider')!)
  return (
    <Navigate
      to={`${run ? runDetailPath(run) : routes.sources.indexers.torrents.history}${target.size ? '?' + target : ''}`}
      replace
      state={location.state}
    />
  )
}

function legacyIdentificationResults(search: string, hash: string) {
  const params = new URLSearchParams(search)
  const hasFilters = [
    'match_status',
    'match_provider',
    'match_q',
    'match_limit',
    'match_offset',
  ].some((key) => params.has(key))
  return hasFilters || hash === '#matching-results' ? identificationResultsPath + search + hash : ''
}

export function IdentificationStatisticsRoute() {
  const location = useLocation()
  const results = legacyIdentificationResults(location.search, location.hash)
  return results ? (
    <Navigate to={results} state={location.state} replace />
  ) : (
    <IdentificationStatistics />
  )
}

export function LegacyIdentificationRoot() {
  const location = useLocation()
  const results = legacyIdentificationResults(location.search, location.hash)
  return (
    <Navigate
      to={
        results || `${routes.metadata.identification.statistics}${location.search}${location.hash}`
      }
      state={location.state}
      replace
    />
  )
}

export function LegacyMetadata({ view }: { view: 'statistics' | 'settings' | 'history' }) {
  const location = useLocation()
  const identification = legacyIdentificationResults(location.search, location.hash)
  const settingRoute = settingFromHash(location.hash)?.route
  const settingsPath = settingRoute?.startsWith('/metadata/')
    ? settingRoute
    : routes.metadata.catalogs.videos.settings
  const to =
    identification ||
    (view === 'history'
      ? legacyMetadataHistory(location.search)
      : view === 'settings'
        ? `${settingsPath}${location.search}${location.hash}`
        : `${routes.metadata.catalogs.videos.statistics}${location.search}${location.hash}`)
  return <Navigate to={to} state={location.state} replace />
}
