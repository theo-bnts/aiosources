import { compareListNames } from '@/lib/list-view'
import {
  NETWORK_CLIENT_DIRECT,
  NETWORK_DIRECT,
  NETWORK_SYSTEM,
  routeLabel,
} from '@/features/administration/lib/network-routing'
import type { NetworkProxy } from '@/features/administration/lib/network-types'

export function RouteSelectOptions({
  proxies,
  inheritLabel,
  debridAPI = false,
  clientDirect,
  compact = false,
}: {
  proxies: readonly NetworkProxy[]
  inheritLabel?: string
  debridAPI?: boolean
  clientDirect?: 'browser' | 'player'
  compact?: boolean
}) {
  const sorted = [...proxies]
    .filter((proxy) => debridAPI || proxy.type !== 'mediaflow')
    .sort(compareListNames)
  return (
    <>
      {inheritLabel && <option value="">{inheritLabel}</option>}
      <option value={NETWORK_SYSTEM}>{compact ? 'System' : 'System connection'}</option>
      <option value={NETWORK_DIRECT}>{compact ? 'Server direct' : 'Direct from server'}</option>
      {clientDirect && (
        <option value={NETWORK_CLIENT_DIRECT}>
          {routeLabel(NETWORK_CLIENT_DIRECT, proxies, {
            compact,
            playback: clientDirect === 'player',
          })}
        </option>
      )}
      {sorted.map((proxy) => (
        <option key={proxy.id} value={proxy.id} disabled={!proxy.enabled}>
          {proxy.name}
          {proxy.type === 'mediaflow' ? ' · MediaFlow' : ''}
          {!proxy.enabled ? ' · disabled' : ''}
        </option>
      ))}
    </>
  )
}
