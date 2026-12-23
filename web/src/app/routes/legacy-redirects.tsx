import { Navigate, useLocation, useParams } from 'react-router-dom'
import { settingFromHash } from '@/features/settings/lib/settings-catalog'
import { routes, runDetailPath } from '@/app/navigation/routes'
import {
  identificationResultsPath,
  legacyMetadataHistory,
} from '@/app/navigation/metadata-navigation'
import { IdentificationStatistics, SecurityLimitsPage } from '@/app/navigation/route-prefetch'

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
