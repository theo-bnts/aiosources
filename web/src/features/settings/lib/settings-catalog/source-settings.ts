import { debridProviders } from '../../../../lib/debrid-providers.ts'
import { routes } from '../../../../app/navigation/routes.ts'
import { addSettings, providerSettingSuffix, type Setting } from './types.ts'

export function buildSourceAndVisitorSettings(): Setting[] {
  const settings: Setting[] = []
  const add = (
    base: Omit<Setting, 'id' | 'title'>,
    fields: readonly (readonly [string, string, string?])[],
  ) => addSettings(settings, base, fields)

  // Source configuration is indexed by field labels, independent of source names,
  // credentials, imported records and adapter-specific default values.
  function source(
    stage: string,
    fields: readonly (readonly [string, string, string?])[],
    options?: { adapters?: string[]; fallback?: string },
  ) {
    add(
      {
        route: routes.sources.indexers.torrents.settings,
        group: `Sources / Indexers / Torrents / ${stage === 'collection' ? 'Imports' : stage.charAt(0).toUpperCase() + stage.slice(1)}`,
        entity: 'source',
        stage,
        adapters: options?.adapters,
        fallback: options?.fallback,
      },
      fields.map(([id, title, keywords]) => [`source.${id}`, title, keywords]),
    )
  }
  source('identity', [
    ['name', 'Display name'],
    ['id', 'Source identifier'],
    ['adapter', 'Source type', 'adapter torznab HTML JSON'],
    ['enabled', 'Source enabled'],
    ['version', 'Definition version'],
  ])
  source(
    'connection',
    [
      ['url', 'Source URL'],
      ['auth', 'Authentication type'],
      ['secret', 'Secret reference'],
      ['username', 'Username reference'],
      ['password', 'Password reference'],
      ['placement', 'Credential placement'],
      ['parameter', 'Credential parameter name'],
      ['headers', 'HTTP headers'],
      ['secret-headers', 'Secret header references'],
      ['method', 'HTTP method'],
      ['base-query', 'Base query · all imports', 'full incremental rebuild update'],
      ['incremental-query', 'Update query overrides', 'incremental ordering'],
      ['listing-paths', 'Additional listing paths'],
      ['catalog', 'Normalized catalog'],
    ],
    { fallback: 'Endpoint' },
  )
  source(
    'connection',
    [
      ['query', 'Search query'],
      ['categories', 'Categories'],
      ['body', 'Request body · JSON'],
    ],
    { adapters: ['json', 'http_json', 'torznab'], fallback: 'Endpoint' },
  )
  source(
    'connection',
    [
      ['search-mode', 'Search mode'],
      ['category-requests', 'Category requests'],
    ],
    { adapters: ['torznab'], fallback: 'Endpoint' },
  )
  source(
    'pagination',
    [
      ['pagination', 'Pagination type'],
      ['start', 'Starting page or offset'],
      ['size', 'Page size'],
      ['page-param', 'Page parameter'],
      ['offset-param', 'Offset parameter'],
      ['size-param', 'Page-size parameter'],
      ['location', 'Parameter location'],
    ],
    { fallback: 'Page strategy' },
  )
  source(
    'pagination',
    [
      ['cursor-param', 'Cursor parameter'],
      ['next', 'Next page / cursor pointer'],
      ['total', 'Total pointer'],
      ['current', 'Current page pointer'],
    ],
    { adapters: ['json', 'http_json', 'torznab'], fallback: 'Page strategy' },
  )
  source(
    'pagination',
    [
      ['next-selector', 'Next-page link selector'],
      ['empty', 'Empty-result selector'],
    ],
    { adapters: ['html'], fallback: 'Page strategy' },
  )
  source(
    'mapping',
    [
      ['native-from', 'Native ID from'],
      ['native-pattern', 'Native ID pattern'],
    ],
    { adapters: ['torznab'], fallback: 'Record selection' },
  )
  source(
    'mapping',
    [
      ['items', 'Items pointer'],
      ['native-id', 'Native source ID pointer'],
      ['fields', 'Field mappings'],
    ],
    { adapters: ['json', 'http_json'], fallback: 'Record selection' },
  )
  source(
    'mapping',
    [
      ['container', 'Listing container selector'],
      ['record', 'Record selector'],
      ['native-selector', 'Native ID selector'],
    ],
    { adapters: ['html'], fallback: 'Record selection' },
  )
  source('mapping', [['detail-container', 'Detail container selector']], {
    adapters: ['html'],
    fallback: 'Detail pages',
  })
  source(
    'mapping',
    [
      [
        'html-fields',
        'Field mappings',
        'HTML title info hash size publication date categories IMDb TMDB TVDB season episode languages selector attribute format date layout timezone extraction pattern required multiple values',
      ],
      [
        'html-details',
        'Detail pages',
        'HTML detail link selector attribute format required additional fields',
      ],
    ],
    { adapters: ['html'], fallback: 'Record selection' },
  )
  source(
    'pagination',
    [
      [
        'html-checks',
        'Response checks',
        'HTML total records current position selector attribute format required',
      ],
      ['html-request', 'Request parameters', 'HTML form query parameter location page size'],
      [
        'html-invalid',
        'Invalid records',
        'HTML invalid-record policy reject missing required field stop page',
      ],
    ],
    { adapters: ['html'], fallback: 'Page strategy' },
  )
  source('mapping', [['output', 'Output fields', 'published fields output data']], {
    fallback: 'Record selection',
  })
  source(
    'collection',
    [
      ['request-interval', 'Request interval', 'pacing frequence cadence'],
      ['timeout', 'Request timeout', 'delay delai'],
    ],
    { fallback: 'Request pacing' },
  )
  source('collection', [['rate-reset', 'Rate-limit reset interpretation']], {
    fallback: 'Rate-limit headers',
  })
  source('collection', [['options', 'Options']], { fallback: 'Adapter options' })
  source(
    'collection',
    [
      ['minute', 'Requests per minute'],
      ['hour', 'Requests per hour'],
      ['day', 'Requests per day'],
    ],
    { fallback: 'Rolling request budgets' },
  )
  source(
    'collection',
    [
      [
        'xml-controls',
        'Replace invalid XML control characters',
        'Torznab compatibility forbidden control characters XML parsing',
      ],
    ],
    { adapters: ['torznab'], fallback: 'Adapter options' },
  )
  source(
    'collection',
    [
      ['window', 'Window pages'],
      ['minimum', 'Minimum expected total'],
      ['coverage', 'Coverage total mode', 'at least exact advisory coverage pagination'],
      ['order', 'Update listing order', 'incremental'],
      ['totals', 'Total pointers'],
      ['enrich', 'Source detail fields'],
      [
        'detail-updates',
        'Fetch source details after imports',
        'updates incremental full rebuild metadata details',
      ],
      ['scopes', 'Scopes'],
      ['partitions', 'Partitions'],
      ['variants', 'Query variants'],
    ],
    { adapters: ['json', 'http_json'], fallback: 'Bounded traversal' },
  )
  source(
    'collection',
    [
      ['options-url', 'Options URL'],
      ['groups', 'Groups pointer'],
      ['values', 'Values pointer'],
      ['value', 'Value pointer'],
      ['query-param', 'Query parameter'],
      ['priority', 'Priority pointer'],
    ],
    { adapters: ['json', 'http_json'], fallback: 'Bounded traversal' },
  )
  source(
    'collection',
    [
      ['discovery', 'Discovery query'],
      ['first-id', 'First native ID'],
      ['resolve-url', 'Resolve URL'],
      ['resolve-pattern', 'Resolve path pattern'],
      ['detail-url', 'Detail URL'],
      ['detail-pointer', 'Detail record pointer'],
      ['detail-native', 'Detail native ID pointer'],
      ['detail-fields', 'Detail field mappings'],
    ],
    { adapters: ['json', 'http_json'], fallback: 'Bounded traversal' },
  )
  source(
    'schedules',
    [
      ['schedule-enabled', 'Schedule enabled'],
      ['timing', 'Timing', 'interval daily time cron expression schedule frequence horaire'],
      ['timezone', 'Timezone', 'schedule timezone fuseau horaire'],
      ['interval', 'Interval'],
      ['daily', 'Daily time'],
      ['cron', 'Cron expression'],
      ['mode', 'Collection mode'],
      [
        'detail-filters',
        'Detail filters',
        'metadata filters categories identification status unmatched ambiguous',
      ],
      ['rebuild', 'Rebuild whole source periodically'],
      ['budget', 'Page budget per tick'],
      ['known-pages', 'Known-page boundary'],
      [
        'retry-failed',
        'Retry failed scheduled imports',
        'automatic retry resume recovery failed import checkpoint reprise echec',
      ],
    ],
    { fallback: 'Automatic imports' },
  )

  // Public destinations are a separate allowlist. No administrator labels or source
  // names are exposed by the public index, including on an administrator's /public view.
  for (const p of debridProviders) {
    settings.push({
      id: `visitor.debrid.${providerSettingSuffix(p.id)}`,
      title: `${p.name} API key`,
      label: `${p.name} API key`,
      route: routes.public.debrid,
      group: 'Debrid',
      public: 'debrid',
      debridService: p.id,
      keywords: 'credential token cle',
    })
  }
  settings.push({
    id: 'visitor.debrid.announces',
    title: 'Private source announce URLs',
    group: 'Debrid / Announce URLs',
    route: routes.public.debrid,
    control: 'public-announce-settings',
    public: 'debrid',
    requiresAnnounces: true,
    keywords: 'private tracker passkey annonce sources',
  })

  for (const [area, route] of [
    ['stremio', routes.public.stremio],
    ['torznab', routes.public.torznab],
  ] as const) {
    const filtersGroup = `Connections / ${area === 'stremio' ? 'Stremio' : 'Torznab'} / Filters`
    add(
      {
        route,
        group: filtersGroup,
        public: area,
        reveal: ['Filters'],
      },
      [[`visitor.${area}.media`, 'Media types']],
    )
    settings.push({
      id: `visitor.${area}.sources`,
      title: 'Sources',
      label: 'Sources',
      route,
      group: filtersGroup,
      public: area,
      reveal: ['Filters'],
      requiresSources: true,
    })
    add(
      {
        route,
        group: filtersGroup,
        public: area,
        reveal: ['Filters'],
      },
      [
        [`visitor.${area}.cached`, 'Cached results only'],
        ...(area === 'stremio'
          ? ([
              [`visitor.${area}.saved-cache`, 'Use saved cache checks only'],
              [`visitor.${area}.errors`, 'Show error messages in Stremio'],
            ] as const)
          : []),
        [`visitor.${area}.services`, 'Services'],
        [`visitor.${area}.max-results`, 'Maximum results'],
        ...(area === 'stremio'
          ? ([
              [`visitor.${area}.max-cached`, 'Cached results target', 'maximum limit'],
              [`visitor.${area}.extra-checks`, 'Extra checks after the response', 'background'],
            ] as const)
          : ([[`visitor.${area}.max-cached`, 'Maximum cached results']] as const)),
        [
          `visitor.${area}.response`,
          area === 'stremio' ? 'Stream response timeout (seconds)' : 'Response timeout (seconds)',
        ],
        ...(area === 'stremio'
          ? ([
              [`visitor.${area}.language-filter`, 'Filter languages'],
              [`visitor.${area}.language`, 'Preferred language'],
              [`visitor.${area}.include`, 'Include'],
            ] as const)
          : []),
      ],
    )
    add(
      {
        route,
        group: `Connections / ${area === 'stremio' ? 'Stremio' : 'Torznab'} / Sorting`,
        public: area,
        reveal: ['Sorting'],
      },
      [
        [
          `visitor.${area}.sorting`,
          'Sort by',
          area === 'stremio'
            ? 'cached language size publication age name source ascending descending priority'
            : 'cached size publication age name source ascending descending priority',
        ],
        [`visitor.${area}.sorting-secondary`, 'Then by (2)'],
        [`visitor.${area}.sorting-third`, 'Then by (3)'],
      ],
    )
  }

  return settings
}
