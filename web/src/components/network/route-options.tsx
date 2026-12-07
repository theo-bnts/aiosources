import { compareListNames } from '@/lib/list-view'
import { NETWORK_CLIENT_DIRECT, NETWORK_DIRECT, NETWORK_SYSTEM } from '@/lib/network-routing'
import type { NetworkProxy } from '@/lib/network-types'

export function RouteSelectOptions({
  proxies,
  inheritLabel,
  debridAPI = false,
  allowClientDirect = false,
  compact = false,
}: {
  proxies: readonly NetworkProxy[]
  inheritLabel?: string
  debridAPI?: boolean
  allowClientDirect?: boolean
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
      {allowClientDirect && (
        <option value={NETWORK_CLIENT_DIRECT}>
          {compact ? 'Direct to browser' : 'Direct to browser (no relay)'}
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
