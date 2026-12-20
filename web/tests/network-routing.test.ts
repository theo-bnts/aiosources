import assert from 'node:assert/strict'
import test from 'node:test'
import {
  collectAllAssignedRoutes,
  countScopedOverrides,
  inheritedCellFallback,
  isProxyInUse,
  NETWORK_CLIENT_DIRECT,
  NETWORK_DIRECT,
  NETWORK_SYSTEM,
  resolveRouteFor,
  routeLabel,
  summarizeServiceDownloads,
} from '../src/features/administration/lib/network-routing.ts'
import type { NetworkSettings } from '../src/features/administration/lib/network-types.ts'

const services = ['alldebrid', 'debridlink', 'deepbrid', 'premiumize', 'realdebrid', 'torbox']

const sample: NetworkSettings = {
  revision: 3,
  incoming: { enabled: false, ip_header: 'X-Forwarded-For', format: 'chain', trusted_proxies: [] },
  public_limits: { setup_per_minute: 12, requests_per_minute: 120, concurrent: 50 },
  default: NETWORK_SYSTEM,
  proxies: [
    { id: 'warp', name: 'WARP', url: 'socks5://warp:40000', enabled: true },
    { id: 'vpn', name: 'VPN', url: 'http://vpn:8080', enabled: false },
  ],
  overrides: {
    'debrid:realdebrid': 'warp',
  },
  role_routing: {
    trusted: { 'download:realdebrid': 'warp', 'download:torbox': 'warp' },
    public: { 'download:torbox': 'warp' },
  },
  user_routing: {
    alice: { 'download:realdebrid': NETWORK_CLIENT_DIRECT },
    bob: { 'download:realdebrid': NETWORK_DIRECT, 'debrid:torbox': 'vpn' },
  },
}

test('resolveRouteFor mirrors Admin baseline, Trusted server default, and Public direct default', () => {
  assert.equal(resolveRouteFor(sample, { role: 'admin' }, 'download:realdebrid'), 'warp')
  assert.equal(resolveRouteFor(sample, { role: 'admin' }, 'download:torbox'), NETWORK_SYSTEM)
  // Trusted inherits Admin/server connection by default, unless overridden
  assert.equal(resolveRouteFor(sample, { role: 'trusted' }, 'download:alldebrid'), NETWORK_SYSTEM)
  assert.equal(resolveRouteFor(sample, { role: 'trusted' }, 'download:torbox'), 'warp')
  // Public defaults to client_direct on downloads unless overridden per service
  assert.equal(
    resolveRouteFor(sample, { role: 'public' }, 'download:realdebrid'),
    NETWORK_CLIENT_DIRECT,
  )
  assert.equal(resolveRouteFor(sample, { role: 'public' }, 'download:torbox'), 'warp')
  // Public API calls still inherit the Admin/server connection
  assert.equal(resolveRouteFor(sample, { role: 'public' }, 'debrid:realdebrid'), 'warp')
  // Trusted per-user overrides win over Trusted default
  assert.equal(
    resolveRouteFor(sample, { role: 'trusted', userID: 'alice' }, 'download:realdebrid'),
    NETWORK_CLIENT_DIRECT,
  )
  assert.equal(
    resolveRouteFor(sample, { role: 'trusted', userID: 'bob' }, 'download:realdebrid'),
    NETWORK_DIRECT,
  )
  assert.equal(
    resolveRouteFor(sample, { role: 'trusted', userID: 'bob' }, 'download:torbox'),
    'warp',
  )
  assert.equal(resolveRouteFor(sample, { role: 'trusted', userID: 'bob' }, 'debrid:torbox'), 'vpn')
})

test('inheritedCellFallback marks Public downloads as Default (Direct to browser)', () => {
  assert.deepEqual(inheritedCellFallback(sample, { kind: 'public' }, 'download:realdebrid'), {
    route: NETWORK_CLIENT_DIRECT,
    isDefault: true,
  })
  assert.deepEqual(
    inheritedCellFallback(sample, { kind: 'trusted-user', userID: 'alice' }, 'download:realdebrid'),
    { route: 'warp', isDefault: false },
  )
  assert.deepEqual(inheritedCellFallback(sample, { kind: 'admin' }, 'download:realdebrid'), {
    route: 'warp',
    isDefault: false,
  })
  assert.deepEqual(
    inheritedCellFallback(sample, { kind: 'trusted-default' }, 'download:alldebrid'),
    { route: NETWORK_SYSTEM, isDefault: false },
  )
})

test('summarizeServiceDownloads, countScopedOverrides and proxy inspection stay accurate', () => {
  assert.equal(
    summarizeServiceDownloads(sample, { role: 'public' }, services),
    '5 direct · 1 relayed',
  )
  assert.equal(
    summarizeServiceDownloads({ ...sample, role_routing: {} }, { role: 'public' }, services),
    'Direct to browser',
  )
  assert.equal(countScopedOverrides(sample.user_routing?.bob, 'debrid:'), 1)
  assert.equal(countScopedOverrides(sample.user_routing?.bob, 'download:'), 1)
  assert.equal(isProxyInUse(sample, 'warp'), true)
  assert.equal(isProxyInUse(sample, 'vpn'), true)
  assert.equal(isProxyInUse(sample, 'unused'), false)
  assert.ok(collectAllAssignedRoutes(sample).includes('vpn'))
  assert.equal(routeLabel('vpn', sample.proxies, { compact: true }), 'VPN · disabled')
  assert.equal(
    routeLabel(NETWORK_CLIENT_DIRECT, sample.proxies, { compact: true }),
    'Direct to browser',
  )
})

test('Stremio playback shares download defaults but keeps independent overrides', () => {
  const target = 'stremio:realdebrid'
  const admin = { role: 'admin' } as const
  const visitor = { role: 'public' } as const
  const alice = { role: 'trusted', userID: 'alice' } as const
  const bob = { role: 'trusted', userID: 'bob' } as const
  assert.equal(resolveRouteFor(sample, admin, target), 'warp')
  assert.equal(resolveRouteFor(sample, alice, target), 'warp')
  assert.equal(resolveRouteFor(sample, bob, 'stremio:torbox'), 'vpn')
  assert.equal(resolveRouteFor(sample, visitor, 'stremio:torbox'), NETWORK_CLIENT_DIRECT)
  const settings = { ...sample, overrides: { ...sample.overrides, [target]: NETWORK_DIRECT } }
  assert.equal(resolveRouteFor(settings, alice, target), NETWORK_DIRECT)
  assert.equal(resolveRouteFor(settings, visitor, target), NETWORK_CLIENT_DIRECT)
  assert.deepEqual(inheritedCellFallback(settings, { kind: 'admin' }, target), {
    route: 'warp',
    isDefault: false,
  })
  assert.deepEqual(inheritedCellFallback(settings, { kind: 'public' }, target), {
    route: NETWORK_CLIENT_DIRECT,
    isDefault: true,
  })
  const custom = {
    ...settings,
    role_routing: { trusted: { [target]: NETWORK_DIRECT }, public: { [target]: 'warp' } },
    user_routing: { alice: { [target]: NETWORK_CLIENT_DIRECT } },
  }
  assert.equal(resolveRouteFor(custom, visitor, target), 'warp')
  assert.equal(resolveRouteFor(custom, alice, target), NETWORK_CLIENT_DIRECT)
  assert.deepEqual(
    inheritedCellFallback(custom, { kind: 'trusted-user', userID: 'alice' }, target),
    {
      route: NETWORK_DIRECT,
      isDefault: false,
    },
  )
  assert.equal(countScopedOverrides(custom.user_routing.alice, 'stremio:'), 1)
  assert.equal(
    routeLabel(NETWORK_CLIENT_DIRECT, [], { compact: true, playback: true }),
    'Direct to player',
  )
})
