import type { TrustedPermissions } from '@/lib/types'

export const trustedPermissionControls = [
  ['trending_enabled', 'Allow Trending', undefined],
  ['search_enabled', 'Allow Search', undefined],
  [
    'seeders_enabled',
    'Allow seeder checks',
    'Show seeder counts and allow sorting by seeders in search results. When automatic checks are off, sorting asks for confirmation first.',
  ],
  [
    'alerts_enabled',
    'Allow release alerts',
    'Set availability alerts for titles without releases using notification channels enabled by the administrator.',
  ],
  [
    'torznab_enabled',
    'Allow Torznab connections',
    'Create read-only Torznab connections. The selected announce credential policy applies to private sources.',
  ],
  [
    'stremio_enabled',
    'Allow Stremio connections',
    'Create installation links for Stremio and AIOStreams using the permitted debrid credentials.',
  ],
  [
    'catalog_enabled',
    'Allow shared catalogs',
    'Export read-only catalog data within the shared catalog data permissions. Source definitions and credentials remain private.',
  ],
] as const satisfies readonly (readonly [keyof TrustedPermissions, string, string | undefined])[]

export function summarizePermissions(
  permissions: Partial<TrustedPermissions>,
  allowAntivirus: boolean,
): string {
  const names = trustedPermissionControls
    .filter(([key]) => permissions[key])
    .map(([, label]) =>
      label
        .replace(/^Allow /, '')
        .replace(/ connections$/, '')
        .replace(/^./, (value) => value.toUpperCase()),
    )
  if (allowAntivirus) names.push('Antivirus')
  return names.join(' · ') || 'No features enabled'
}
