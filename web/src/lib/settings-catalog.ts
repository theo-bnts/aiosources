import type { CatalogEntities } from './catalog-types'
import { debridProviders } from './debrid.ts'
import { routes } from './routes.ts'
import { runtimeSections, type RuntimeSection } from './runtime-settings-definitions.ts'
import { importNumberFields } from './import-settings-definitions.ts'
import { sourceSettingsPath } from './source-navigation.ts'

export type SettingsEntity =
  'source' | 'remote' | 'stremio' | 'torznab' | 'share' | 'proxy' | 'tracker' | 'source-route'
export type Setting = {
  id: string
  title: string
  group: string
  route: string
  // Targets describe controls, never their values. Labels also cover generated React IDs.
  control?: string
  label?: string
  fallback?: string
  reveal?: string[]
  keywords?: string
  entity?: SettingsEntity
  stage?: string
  adapters?: string[]
  public?: 'debrid' | 'trending' | 'search' | 'stremio' | 'torznab' | 'catalog' | 'interface'
  catalogEntity?: keyof CatalogEntities
  debridService?: string
  requiresSources?: boolean
  requiresAnnounces?: boolean
}

const settings: Setting[] = []
settings.push(
  {
    id: 'trusted.accounts',
    title: 'Trusted',
    label: 'Add user',
    route: routes.administration.users.trusted,
    group: 'Administration / Users / Trusted',
    keywords:
      'trusted user account email password permissions enable disable alerts utilisateur confiance mot de passe',
  },
  {
    id: 'alerts.channels',
    title: 'Notification channels',
    label: 'Add channel',
    route: routes.connections.alerts.settings,
    group: 'Connections / Alerts / Settings',
    keywords:
      'alerts release notifications watchlist discord webhook telegram ntfy gotify slack mattermost channel alerte',
  },
  {
    id: 'network.notifications',
    title: 'Notification channels routing',
    route: routes.administration.network.outgoing.routing,
    group: 'Administration / Network / Outgoing / Routing',
    control: 'network-notifications',
    keywords: 'notifications alerts webhook proxy routing reseau',
  },
)
const importCategory = (key: string) =>
  key === 'workers'
    ? 'Concurrency'
    : key.startsWith('max_quota')
      ? 'Quota handling'
      : 'Useful progress'
const providerSettingSuffix = (id: string) =>
  id === 'alldebrid' ? 'ad' : id === 'torbox' ? 'tb' : id
function add(
  base: Omit<Setting, 'id' | 'title'>,
  fields: readonly (readonly [string, string, string?])[],
) {
  for (const [id, title, keywords] of fields)
    settings.push({
      ...base,
      id,
      title,
      keywords: [base.keywords, keywords].filter(Boolean).join(' '),
      label: title,
    })
}

const runtimeLocations: Record<RuntimeSection, [string, string]> = {
  debrid: [routes.debrid.settings, 'Debrid'],
  debrid_retries: [routes.debrid.settings, 'Debrid'],
  outgoing: [routes.administration.network.outgoing.proxies, 'Administration / Network / Outgoing'],
  connections: [routes.administration.network.incoming, 'Administration / Network / Incoming'],
  downloads: [routes.administration.network.incoming, 'Administration / Network / Incoming'],
  payloads: [routes.administration.security.limits, 'Administration / Security / Limits'],
  history: [routes.administration.storage.settings, 'Administration / Storage'],
  security: [routes.administration.security.limits, 'Administration / Security / Limits'],
  trusted_security: [routes.administration.security.limits, 'Administration / Security / Limits'],
  source_retries: [routes.sources.indexers.torrents.settings, 'Sources / Indexers / Torrents'],
  identification: [routes.metadata.identification.settings, 'Metadata / Identification'],
  matching: [routes.metadata.identification.settings, 'Metadata / Identification'],
  metadata: [routes.metadata.catalogs.videos.settings, 'Metadata / Catalogs / Videos'],
  metadata_retries: [
    routes.metadata.catalogs.videos.settings,
    'Metadata / Catalogs / Videos, Games, Software, Music & Books',
  ],
}
for (const section of Object.keys(runtimeSections) as RuntimeSection[]) {
  const definition = runtimeSections[section]
  const [route, group] = runtimeLocations[section]
  for (const [key, title] of definition.fields)
    settings.push({
      id: `runtime.${section}.${key}`,
      title,
      route,
      group: `${group} / ${definition.title}`,
      control: `runtime-${section}-${key}`,
      reveal: [definition.title],
      keywords: `${section.replaceAll('_', ' ')} ${key.replaceAll('_', ' ')} ${definition.help}`,
    })
}
for (const [key, field] of Object.entries(importNumberFields))
  settings.push({
    id: `imports.${key}`,
    title: field.label,
    route: routes.sources.indexers.torrents.settings,
    group: `Sources / Indexers / Torrents / Import execution / ${importCategory(key)}`,
    control: `collection-${key}`,
    reveal: ['Import execution', importCategory(key)],
    keywords: field.help,
  })
settings.push(
  {
    id: 'imports.progress',
    title: 'At the no-progress threshold',
    label: 'At the no-progress threshold',
    route: routes.sources.indexers.torrents.settings,
    group: 'Sources / Indexers / Torrents / Import execution / Useful progress',
    reveal: ['Import execution', 'Useful progress'],
    keywords: 'pause stop no progress',
  },
  {
    id: 'imports.recovery',
    title: 'Automatically resume interrupted imports',
    label: 'Automatically resume interrupted imports',
    route: routes.sources.indexers.torrents.settings,
    group: 'Sources / Indexers / Torrents / Import execution / Recovery',
    reveal: ['Import execution', 'Recovery'],
    keywords: 'recovery restart checkpoint reprise redemarrage',
  },
)
add(
  {
    route: routes.metadata.catalogs.videos.settings,
    group: 'Metadata / Catalogs / Videos / Settings',
    keywords: 'TMDB films movies series video metadonnees',
  },
  [
    ['metadata.key', 'TMDB read access token', 'API key token cle'],
    ['metadata.rate', 'TMDB requests per second', 'rate limit requests requetes'],
    ['metadata.sync', 'Automatically update film & series information'],
    [
      'metadata.interval',
      'Information update interval (minutes)',
      'schedule frequency cadence intervalle',
    ],
  ],
)
add(
  {
    route: routes.metadata.catalogs.games.settings,
    group: 'Metadata / Catalogs / Games / Settings',
    keywords: 'IGDB Twitch games jeux video metadata',
  },
  [
    ['metadata.games-client', 'Twitch client ID', 'IGDB client ID secret'],
    ['metadata.games-key', 'Twitch client secret', 'IGDB API key'],
    ['metadata.games-auto', 'Automatically update game information'],
    ['metadata.games-interval', 'Game information update interval (minutes)'],
    ['metadata.games-rate', 'IGDB requests per second'],
    ['metadata.games-reconcile', 'Full catalog reconciliation (days)'],
  ],
)
add(
  {
    route: routes.metadata.catalogs.software.settings,
    group: 'Metadata / Catalogs / Software / Settings',
    keywords:
      'NVD CPE NIST WinGet Microsoft Homebrew Cask selfh.st icons software applications logiciels metadata',
  },
  [
    [
      'metadata.software-key',
      'NVD API key (optional)',
      'NIST NVD CPE api key rate limit incremental secret',
    ],
    [
      'metadata.software',
      'Automatically update software information',
      'NVD WinGet Homebrew software applications logiciels',
    ],
    [
      'metadata.software-interval',
      'Software information update interval (minutes)',
      'schedule frequency cadence intervalle',
    ],
    [
      'metadata.software-nvd',
      'Include commercial & vendor catalog (NVD CPE)',
      'NIST NVD CPE commercial vendor software catalog filters',
    ],
    [
      'metadata.software-plugins',
      'Exclude web plugins, CMS extensions and developer libraries',
      'WordPress Drupal Joomla Jenkins npm PyPI RubyGems Maven firmware catalog filters',
    ],
    [
      'metadata.software-os',
      'Include operating systems',
      'Windows Linux macOS ISO operating systems catalog filters',
    ],
    [
      'metadata.software-icons',
      'Include software icons index',
      'selfh.st icons PNG remote artwork catalog filters',
    ],
    [
      'metadata.software-platforms',
      'Platforms',
      'Windows macOS Linux Android iOS operating systems catalog filters',
    ],
  ],
)
add(
  {
    route: routes.metadata.catalogs.music.settings,
    group: 'Metadata / Catalogs / Music / Settings',
    keywords:
      'MusicBrainz Cover Art Archive Discogs Wikidata music musique albums flac mp3 metadata',
  },
  [
    [
      'metadata.music-key',
      'MetaBrainz Live Data Feed token (optional)',
      'replication hourly updates metabrainz token',
    ],
    [
      'metadata.music',
      'Automatically update music information',
      'MusicBrainz Cover Art Archive albums singles',
    ],
    [
      'metadata.music-interval',
      'Music information update interval (minutes)',
      'MusicBrainz schedule frequency cadence',
    ],
    [
      'metadata.music-official',
      'Official releases only',
      'bootleg promotional pseudo release catalog filters',
    ],
    [
      'metadata.music-spoken',
      'Exclude audiobooks and spoken word',
      'audiobook drama spokenword catalog filters',
    ],
    [
      'metadata.music-covers',
      'Import Cover Art Archive index',
      'cover art front artwork archive catalog filters',
    ],
    [
      'metadata.music-types',
      'Release types',
      'album ep single broadcast primary type catalog filters',
    ],
    ['metadata.music-languages', 'Filter music languages', 'language release catalog filters'],
  ],
)
add(
  {
    route: routes.metadata.catalogs.books.settings,
    group: 'Metadata / Catalogs / Books / Settings',
    keywords: 'Open Library books ebooks audiobooks livres metadonnees',
  },
  [
    [
      'metadata.books',
      'Automatically update book information',
      'Open Library ebooks audiobooks livres',
    ],
    [
      'metadata.book-interval',
      'Book information update interval (minutes)',
      'Open Library schedule frequency cadence',
    ],
    [
      'metadata.book-selection',
      'Relevant editions only',
      'digital audio ebook scanned selection catalog filters',
    ],
    [
      'metadata.book-languages',
      'Filter book languages',
      'language edition translation catalog filters',
    ],
  ],
)
add(
  {
    route: routes.metadata.identification.settings,
    group: 'Metadata / Identification / Settings',
    keywords: 'matching films series books automatic identification',
  },
  [
    ['metadata.match', 'Automatically identify torrents'],
    [
      'metadata.match-interval',
      'Identification interval (seconds)',
      'matching schedule frequency cadence intervalle',
    ],
  ],
)
add({ route: routes.debrid.settings, group: 'Debrid / Settings' }, [
  ...debridProviders.map(
    (p) =>
      [
        `debrid.${providerSettingSuffix(p.id)}`,
        `${p.name} API key`,
        'credential token cle',
      ] as const,
  ),
  ['debrid.cache', 'Cache validity (minutes)', 'availability expiration cache'],
  [
    'debrid.rechecks',
    'Automatically recheck availability',
    'automatic retry background cache reverification',
  ],
])
add(
  {
    route: routes.debrid.settings,
    group: 'Debrid / Private source playback',
    entity: 'tracker',
    reveal: ['Private source playback'],
  },
  [
    ['tracker.private', 'Private source', 'private tracker privee'],
    ['tracker.announce', 'Announce URL secret', 'passkey tracker announce annonce'],
  ],
)
add(
  {
    route: routes.administration.storage.settings,
    group: 'Administration / Storage / Settings',
    keywords: 'storage stockage disk espace retention',
    reveal: ['Torrent data'],
  },
  [
    ['storage.fields', 'All mapped source fields', 'compact complete descriptions space'],
    ['storage.additional', 'Additional source fields', 'mapping fields extras'],
    ['storage.records', 'Successful processed records', 'diagnostics import records'],
    ['storage.record-fields', 'Processed record field copies', 'diagnostics fields'],
    ['storage.publication', 'Published change history', 'changes differences history'],
  ],
)
add(
  {
    route: routes.administration.storage.settings,
    group: 'Administration / Storage / Search indexes',
    reveal: ['Search indexes'],
  },
  [
    ['storage.index.words', 'Whole-word torrent search', 'fulltext index performance storage'],
    ['storage.index.fragments', 'Partial torrent search', 'fragments index performance storage'],
    ['storage.index.categories', 'Torrent category filters', 'categories index'],
    ['storage.index.size', 'Torrent size filters and sorting', 'size index'],
    ['storage.index.dates', 'Torrent date filters and sorting', 'date index'],
    ['storage.index.records', 'Processed record search', 'diagnostic index'],
  ],
)
add(
  {
    route: routes.administration.storage.settings,
    group: 'Administration / Storage / Retention overrides',
    reveal: ['Retention overrides'],
  },
  [
    ['storage.retention.sources', 'Source diagnostics (days)', 'retention source records'],
    ['storage.retention.changes', 'Published changes (days)', 'retention history'],
    ['storage.retention.logs', 'Activity logs (days)', 'retention logs'],
    ['storage.retention.operations', 'Operation history (days)', 'retention downloads'],
    ['storage.retention.requests', 'Stremio request history (days)', 'retention requests'],
    ['storage.retention.sharing', 'Catalog sharing changes (days)', 'retention sharing journal'],
    [
      'storage.retention.request-limit',
      'Maximum retained Stremio requests',
      'retention request limit count',
    ],
    [
      'storage.retention.request-results',
      'Stremio result details',
      'retention request results fields',
    ],
  ],
)
settings.push(
  {
    id: 'storage.database.export',
    title: 'Export database',
    route: routes.administration.storage.settings,
    group: 'Administration / Storage / Database backup',
    label: 'Export database',
    control: 'database-backup-export',
    reveal: ['Database backup'],
    keywords: 'backup export dump pg_dump sauvegarde exporter base donnees',
  },
  {
    id: 'storage.database.import',
    title: 'Import database',
    route: routes.administration.storage.settings,
    group: 'Administration / Storage / Database backup',
    label: 'Import database',
    control: 'database-backup-import',
    reveal: ['Database backup'],
    keywords: 'backup import restore dump pg_restore restaurer importer base donnees',
  },
  {
    id: 'storage.reset',
    title: 'Reset all source data',
    route: routes.administration.storage.settings,
    group: 'Administration / Storage / Maintenance',
    label: 'Reset all source data',
    reveal: ['Maintenance'],
    keywords: 'reset delete reinitialiser supprimer maintenance',
  },
)
add(
  {
    route: routes.administration.network.incoming,
    group: 'Administration / Network / Incoming / Trusted proxy',
    keywords: 'cloudflare tunnel ip header entete reseau proxy confiance',
  },
  [
    ['incoming.enabled', 'Trust an incoming proxy header'],
    ['incoming.header', 'IP address header'],
    ['incoming.format', 'Header format'],
    ['incoming.proxies', 'Trusted proxy addresses', 'CIDR networks'],
  ],
)
add(
  {
    route: routes.administration.security.limits,
    group: 'Administration / Security / Limits / Public request limits',
    reveal: ['Public request limits'],
    keywords: 'public rate limit quota limite requetes',
  },
  [
    ['limits.setup', 'Link creations per minute'],
    ['limits.requests', 'Public requests per minute'],
    ['limits.concurrent', 'Simultaneous public requests'],
  ],
)
add(
  {
    route: routes.administration.users.public,
    group: 'Administration / Users / Public / Settings',
    keywords: 'public access acces',
  },
  [['public.enabled', 'Enable public access']],
)
add(
  {
    route: routes.administration.users.public,
    group: 'Administration / Users / Public / Settings',
    reveal: ['Permissions'],
    keywords: 'public access acces',
  },
  [
    ['public.trending', 'Allow Trending'],
    ['public.search', 'Allow Search'],
    ['public.stremio', 'Allow Stremio connections'],
    ['public.torznab', 'Allow Torznab connections'],
    ['public.catalog', 'Allow shared catalogs'],
  ],
)
add(
  {
    route: routes.administration.users.public,
    group: 'Administration / Users / Public / Credentials',
    reveal: ['Credentials'],
    keywords: 'admin instance credentials keys announces debrid identifiants cles',
  },
  [
    ['public.credentials.debrid', 'Use instance debrid accounts'],
    ['public.credentials.announces', 'Use instance announce URLs'],
  ],
)
add(
  {
    route: routes.administration.users.public,
    group: 'Administration / Users / Public / Shared catalog data',
    reveal: ['Shared catalog data', 'Filters'],
    keywords: 'public sharing catalog permissions',
  },
  [['public.catalog-sources', 'Sources']],
)
for (const [id, title, category] of [
  ['fields', 'Published fields', 'Torrents'],
  ['identifiers', 'Identifiers and episodes', 'Torrents'],
  ['languages', 'Audio and subtitle languages', 'Torrents'],
  ['technical', 'Audio and video information', 'Torrents'],
  ['files', 'File information', 'Torrents'],
  ['metadata', 'Film and series information', 'Metadata'],
  ['availability', 'Debrid cache observations', 'Debrid'],
] as const) {
  settings.push({
    id: `public.catalog-${id}`,
    title,
    label: title,
    route: routes.administration.users.public,
    group: `Administration / Users / Public / Shared catalog data / ${category}`,
    reveal: ['Shared catalog data', 'Shared data', category],
    keywords: 'public sharing permissions',
  })
  settings.push({
    id: `visitor.catalog.${id}`,
    title,
    label: title,
    route: routes.public.sharedCatalogs,
    group: `Connections / Shared catalogs / Shared data / ${category}`,
    reveal: ['Shared data', category],
    public: 'catalog',
    catalogEntity: id === 'fields' ? undefined : id,
  })
}
settings.push({
  id: 'visitor.catalog.sources',
  title: 'Sources',
  label: 'Sources',
  route: routes.public.sharedCatalogs,
  group: 'Connections / Shared catalogs / Filters',
  reveal: ['Filters'],
  public: 'catalog',
})

add(
  {
    route: routes.administration.network.outgoing.routing,
    group: 'Administration / Network / Outgoing / Routing',
    keywords: 'proxy VPN WARP route reseau connexion',
  },
  [
    ['routing.default', 'Outgoing connections', 'default connection'],
    ['routing.tmdb', 'TMDB'],
    ['routing.igdb', 'IGDB'],
    ['routing.software', 'Software'],
    ['routing.musicbrainz', 'MusicBrainz'],
    ['routing.openlibrary', 'Open Library'],
    ...debridProviders.map((p) => [`routing.${providerSettingSuffix(p.id)}`, p.name] as const),
    ['routing.downloads', 'Browser downloads'],
  ],
)
settings.push({
  id: 'routing.source',
  title: 'Source connection',
  route: routes.administration.network.outgoing.routing,
  group: 'Administration / Network / Outgoing / Routing',
  entity: 'source-route',
  keywords: 'source proxy VPN WARP routing',
})
add(
  {
    route: routes.administration.network.outgoing.proxies,
    group: 'Administration / Network / Outgoing / Proxies',
    entity: 'proxy',
    keywords: 'proxy VPN WARP SOCKS HTTP MediaFlow reseau',
  },
  [
    ['proxy.name', 'Name'],
    ['proxy.type', 'Proxy type'],
    ['proxy.url', 'Proxy URL'],
    ['proxy.username', 'Username'],
    ['proxy.password', 'Password', 'MediaFlow API password'],
  ],
)
for (const setting of settings.filter((entry) => entry.entity === 'proxy')) {
  if (setting.id === 'proxy.username') setting.reveal = ['Authentication']
  if (setting.id === 'proxy.password') setting.control = 'proxy-password'
}
settings.push({
  id: 'security.secret-references',
  title: 'Using references in JSON',
  group: 'Administration / Security / Secrets',
  route: routes.administration.security.secrets,
  control: 'secret-reference-help',
  reveal: ['Using references in JSON'],
  keywords: 'secrets auth.secret_ref auth.username_ref auth.password_ref http.secret_headers',
})
settings.push(
  {
    id: 'security.secrets',
    title: 'Secrets',
    route: routes.administration.security.secrets,
    group: 'Administration / Security / Secrets',
    control: 'secrets',
    keywords: 'password credential key token mot de passe cle',
  },

  {
    id: 'security.sessions',
    title: 'Active sessions',
    route: routes.administration.security.activeSessions,
    group: 'Administration / Security / Active sessions',
    control: 'sessions',
    keywords: 'devices sign out appareils deconnexion',
  },
)
for (const [id, title] of [
  ['page-size', 'Rows per page'],
  ['refresh', 'Automatic refresh'],
  ['date-format', 'Date format'],
  ['time-zone', 'Time zone'],
] as const)
  settings.push({
    id: `interface.${id}`,
    title,
    route: '',
    group: 'Interface preferences',
    control: `interface-${id}`,
    public: 'interface',
    keywords:
      'browser preferences display pagination dates time refresh navigateur affichage fuseau rafraichissement',
  })

add(
  {
    route: routes.sources.remoteCatalogs.settings,
    group: 'Sources / Remote catalogs / Settings',
    entity: 'remote',
    keywords: 'remote catalog catalogue distant sync import',
  },
  [
    ['remote.id', 'Local source identifier'],
    ['remote.name', 'Display name'],
    ['remote.url', 'HTTPS catalog URL'],
    ['remote.password', 'Sharing password'],
    ['remote.enabled', 'Connection enabled'],
    ['remote.auto', 'Automatic synchronization'],
    ['remote.interval', 'Synchronization interval (minutes)'],
  ],
)
for (const [entity, route, group] of [
  ['share', routes.connections.sharedCatalogs.settings, 'Connections / Shared catalogs'],
  ['remote', routes.sources.remoteCatalogs.settings, 'Sources / Remote catalogs'],
] as const) {
  add(
    {
      route,
      group: `${group} / Shared data / Torrents`,
      entity,
      reveal: ['Shared data', 'Torrents'],
    },
    [
      ...(entity === 'share' ? [[`${entity}.fields`, 'Published fields'] as const] : []),
      [
        `${entity}.identifiers`,
        'Identifiers and episodes',
        'media IDs categories years seasons numbering',
      ],
      [`${entity}.languages`, 'Audio and subtitle languages'],
      [`${entity}.technical`, 'Audio and video information', 'quality codecs HDR duration bitrate'],
      [`${entity}.files`, 'File information', 'filenames folders sizes'],
    ],
  )
  add(
    {
      route,
      group: `${group} / Shared data / Metadata`,
      entity,
      reveal: ['Shared data', 'Metadata'],
    },
    [[`${entity}.metadata`, 'Film and series information', 'TMDB titles translations']],
  )
  add(
    { route, group: `${group} / Shared data / Debrid`, entity, reveal: ['Shared data', 'Debrid'] },
    [[`${entity}.availability`, 'Debrid cache observations', 'shared availability']],
  )
}
for (const [entity, route, name] of [
  ['stremio', routes.connections.stremio.settings, 'Stremio'],
  ['torznab', routes.connections.torznab, 'Torznab'],
  ['share', routes.connections.sharedCatalogs.settings, 'Shared catalogs'],
] as const) {
  const group = `Connections / ${name}`
  add({ route, group: `${group} / Settings`, entity }, [
    [`${entity}.name`, entity === 'share' ? 'Recipient / share name' : 'Access name'],
  ])
  add(
    { route, group: `${group} / Filters`, entity, reveal: ['Filters'] },
    entity === 'share'
      ? [[`${entity}.sources`, 'Sources']]
      : [
          [`${entity}.media`, 'Media types'],
          [`${entity}.sources`, 'Sources'],
          [`${entity}.cached`, 'Cached results only'],
          ...(entity === 'stremio'
            ? ([[`${entity}.saved-cache`, 'Use saved cache checks only']] as const)
            : []),
          [`${entity}.services`, 'Services'],
        ],
  )
  if (entity !== 'share') {
    add({ route, group: `${group} / Filters`, entity, reveal: ['Filters'] }, [
      [`${entity}.max-results`, 'Maximum results'],
      [`${entity}.max-cached`, 'Maximum cached results'],
      [
        `${entity}.response`,
        entity === 'stremio' ? 'Stream response timeout (seconds)' : 'Response timeout (seconds)',
      ],
    ])
    add({ route, group: `${group} / Sorting`, entity, reveal: ['Sorting'] }, [
      [
        `${entity}.sorting`,
        'Sort by',
        entity === 'stremio'
          ? 'cached language size publication age name source ascending descending priority'
          : 'cached size publication age name source ascending descending priority',
      ],
      [`${entity}.sorting-secondary`, 'Then by (2)'],
      [`${entity}.sorting-third`, 'Then by (3)'],
    ])
  }
  if (entity === 'stremio')
    add({ route, group: `${group} / Filters`, entity, reveal: ['Filters'] }, [
      ['stremio.language-filter', 'Filter languages'],
      ['stremio.language', 'Preferred language'],
      ['stremio.include', 'Include'],
    ])
  for (const [key, title, control] of [
    ['expires', 'Expires at', 'share-expires'],
    ['rate', 'Requests per minute', 'share-request-limit'],
    [
      'concurrent',
      entity === 'share' ? 'Concurrent downloads' : 'Concurrent requests',
      'share-concurrent-limit',
    ],
  ])
    settings.push({
      id: `${entity}.${key}`,
      title,
      route,
      group: `${group} / ${key === 'expires' ? 'Expiration' : 'Request limits'}`,
      entity,
      control,
      reveal: [key === 'expires' ? 'Expiration' : 'Request limits'],
      keywords: 'expiration expiry rate limits expiration limites',
    })
}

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
    ['base-query', 'Base query · Full and all modes'],
    ['incremental-query', 'Incremental query overrides'],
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
    ['order', 'Incremental listing order'],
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
  { adapters: ['json', 'http_json'], fallback: 'Discovered filter options' },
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
  { adapters: ['json', 'http_json'], fallback: 'ID recovery & detail mapping' },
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
  })
}
settings.push({
  id: 'visitor.debrid.announces',
  title: 'Private source announce URLs',
  group: 'Debrid / Private source playback',
  route: routes.public.debrid,
  control: 'public-announce-settings',
  reveal: ['Private source playback'],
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
        ? ([[`visitor.${area}.saved-cache`, 'Use saved cache checks only']] as const)
        : []),
      [`visitor.${area}.services`, 'Services'],
      [`visitor.${area}.max-results`, 'Maximum results'],
      [`visitor.${area}.max-cached`, 'Maximum cached results'],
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
          ? 'cached language size publication age name ascending descending priority'
          : 'cached size publication age name ascending descending priority',
      ],
      [`visitor.${area}.sorting-secondary`, 'Then by (2)'],
      [`visitor.${area}.sorting-third`, 'Then by (3)'],
    ],
  )
}

export const settingsCatalog: readonly Setting[] = settings
const byID = new Map(settings.map((setting) => [setting.id, setting]))
export function settingByID(id: string) {
  return byID.get(id)
}
export function settingsHash(id: string) {
  return `#setting=${encodeURIComponent(id)}`
}
export function settingFromHash(hash: string) {
  if (!hash.startsWith('#setting=')) return undefined
  try {
    return settingByID(decodeURIComponent(hash.slice(9)))
  } catch {
    return undefined
  }
}
export function settingURL(setting: Setting, entity?: string, create = false) {
  if (setting.entity === 'source' && create) return routes.sources.indexers.torrents.newSource
  let route = setting.route
  if (setting.entity === 'source' && entity) route = sourceSettingsPath(entity)
  const url = new URL(route || '/', 'https://settings.invalid')
  if (setting.entity && entity) url.searchParams.set('configure', entity)
  return url.pathname + url.search + settingsHash(setting.id)
}

export type SettingsVisibility = {
  admin: boolean
  debrid?: boolean
  trending?: boolean
  search?: boolean
  stremio?: boolean
  torznab?: boolean
  catalog?: boolean
  catalogEntities?: CatalogEntities
  sources?: boolean
  announces?: boolean
  services?: readonly string[]
}
export function visibleSettings(visibility: SettingsVisibility) {
  const hasDebrid =
    visibility.debrid ??
    Boolean(
      (visibility.services?.length &&
        (visibility.stremio || visibility.search || visibility.trending)) ||
      (visibility.announces &&
        (visibility.stremio || visibility.search || visibility.trending || visibility.torznab)),
    )
  return settingsCatalog.filter((setting) => {
    if (setting.public === 'interface') return true
    if (visibility.admin) return !setting.public
    if (!setting.public) return false
    if (setting.public === 'debrid' ? !hasDebrid : !visibility[setting.public]) return false
    if (setting.catalogEntity && !visibility.catalogEntities?.[setting.catalogEntity]) return false
    if (setting.requiresSources && !visibility.sources) return false
    if (setting.requiresAnnounces && !visibility.announces) return false
    if (setting.debridService && !visibility.services?.includes(setting.debridService)) return false
    return true
  })
}

export function normalizeSettingQuery(value: string) {
  return value
    .normalize('NFKD')
    .replace(/\p{M}/gu, '')
    .toLowerCase()
    .replace(/[^\p{L}\p{N}]+/gu, ' ')
    .trim()
}
type SearchEntry = {
  setting: Setting
  title: string
  group: string
  terms: string
  words: string[]
}
export function createSettingsIndex(entries: readonly Setting[]) {
  return entries.map((setting): SearchEntry => {
    const title = normalizeSettingQuery(setting.title)
    const group = normalizeSettingQuery(setting.group)
    const terms = normalizeSettingQuery(`${setting.id} ${setting.keywords ?? ''}`)
    return {
      setting,
      title,
      group,
      terms,
      words: [...new Set(`${title} ${group} ${terms}`.split(' '))],
    }
  })
}
function oneEdit(a: string, b: string) {
  if (Math.abs(a.length - b.length) > 1) return false
  let left = 0,
    right = 0,
    edits = 0
  while (left < a.length && right < b.length) {
    if (a[left] === b[right]) {
      left++
      right++
      continue
    }
    if (++edits > 1) return false
    if (a.length >= b.length) left++
    if (b.length >= a.length) right++
  }
  return edits + (left < a.length || right < b.length ? 1 : 0) <= 1
}
export function searchSettings(index: ReturnType<typeof createSettingsIndex>, query: string) {
  const normalized = normalizeSettingQuery(query).slice(0, 160)
  const tokens = [...new Set(normalized.split(' ').filter(Boolean))].slice(0, 12)
  if (!tokens.length) return []
  return index
    .flatMap((entry) => {
      let score = entry.title === normalized ? 1000 : entry.title.includes(normalized) ? 300 : 0
      for (const token of tokens) {
        if (entry.title.split(' ').includes(token)) score += 50
        else if (entry.title.includes(token)) score += 30
        else if (entry.group.includes(token)) score += 15
        else if (entry.terms.includes(token)) score += 5
        else if (
          token.length >= 5 &&
          entry.words.some((word) => word.length >= 5 && oneEdit(token, word))
        )
          score += 1
        else return []
      }
      return [{ setting: entry.setting, score }]
    })
    .sort(
      (a, b) =>
        b.score - a.score ||
        a.setting.group.localeCompare(b.setting.group) ||
        a.setting.title.localeCompare(b.setting.title),
    )
    .map(({ setting }) => setting)
}
