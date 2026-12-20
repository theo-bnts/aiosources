import { debridCatalog } from '../../../lib/contracts.generated.ts'

export type DebridService = (typeof debridCatalog)[number]['id']
export type DebridSecret = (typeof debridCatalog)[number]['secret']

const providerDetails = {
  alldebrid: {
    credentialUrl: 'https://alldebrid.com/apikeys',
  },
  debridlink: {
    credentialUrl: 'https://debrid-link.com/webapp/apikey',
  },
  deepbrid: {
    credentialUrl: 'https://www.deepbrid.com/devices',
    positiveOnly: true,
    hint: 'Cache status is known after download preparation. Other torrents remain unknown.',
  },
  premiumize: {
    credentialUrl: 'https://www.premiumize.me/account',
  },
  realdebrid: {
    credentialUrl: 'https://real-debrid.com/apitoken',
    positiveOnly: true,
    hint: 'Checks ready files in your account. Other torrents stay unknown; no global cache check is available.',
  },
  torbox: {
    credentialUrl: 'https://torbox.app/settings',
  },
} as const satisfies Record<
  DebridService,
  { credentialUrl: string; positiveOnly?: boolean; hint?: string }
>

export const debridProviders = debridCatalog.map((provider) => ({
  ...provider,
  ...providerDetails[provider.id],
}))

export const debridServices = debridProviders.map(({ id, name }) => ({ id, name }))
export const serviceNames: Record<string, string> = {
  direct: 'Direct torrents',
  ...Object.fromEntries(debridProviders.map(({ id, name }) => [id, name])),
}
export function isDebridService(value: unknown): value is DebridService {
  return debridProviders.some((provider) => provider.id === value)
}
