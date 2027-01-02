import { debridProviders } from '../../../../lib/debrid-providers.ts'
import { routes } from '../../../../app/navigation/routes.ts'
import { runtimeSections, type RuntimeSection } from '../runtime-settings-definitions.ts'
import { importNumberFields } from '../import-settings-definitions.ts'
import { addSettings, providerSettingSuffix, type Setting } from './types.ts'

export function buildAppSettings(): Setting[] {
  const settings: Setting[] = []
  const add = (
    base: Omit<Setting, 'id' | 'title'>,
    fields: readonly (readonly [string, string, string?])[],
  ) => addSettings(settings, base, fields)
  settings.push(
    {
      id: 'trusted.accounts',
      title: 'Trusted',
      label: 'Add user',
      route: routes.administration.users,
      group: 'Administration / Users',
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
      group: 'Administration / Network / Outgoing / Routing / Alerts & notifications',
      control: 'network-notifications',
      reveal: ['Alerts & notifications'],
      keywords: 'notifications alerts webhook proxy routing reseau',
    },
  )
  const importCategory = (key: string) =>
    key === 'workers'
      ? 'Concurrency'
      : key.startsWith('max_quota')
        ? 'Quota handling'
        : 'Useful progress'
  const runtimeLocations: Record<RuntimeSection, [string, string]> = {
    debrid: [routes.debrid.settings, 'Debrid'],
    debrid_retries: [routes.debrid.settings, 'Debrid'],
    outgoing: [
      routes.administration.network.outgoing.proxies,
      'Administration / Network / Outgoing',
    ],
    connections: [routes.administration.network.incoming, 'Administration / Network / Incoming'],
    stremio: [routes.connections.stremio.settings, 'Connections / Stremio / Settings'],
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
  for (const [key, field] of Object.entries(importNumberFields)) {
    const category = importCategory(key)
    settings.push({
      id: `imports.${key}`,
      title: field.label,
      route: routes.sources.indexers.torrents.settings,
      group: `Sources / Indexers / Torrents / ${category}`,
      control: `collection-${key}`,
      reveal: [category],
      keywords: `import execution ${field.help}`,
    })
  }
  settings.push(
    {
      id: 'imports.progress',
      title: 'At the no-progress threshold',
      label: 'At the no-progress threshold',
      route: routes.sources.indexers.torrents.settings,
      group: 'Sources / Indexers / Torrents / Useful progress',
      reveal: ['Useful progress'],
      keywords: 'import execution pause stop no progress',
    },
    {
      id: 'imports.recovery',
      title: 'Automatically resume interrupted imports',
      label: 'Automatically resume interrupted imports',
      route: routes.sources.indexers.torrents.settings,
      group: 'Sources / Indexers / Torrents / Recovery',
      reveal: ['Recovery'],
      keywords: 'import execution recovery restart checkpoint reprise redemarrage',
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
        'NVD CPE NIST WinGet Microsoft Homebrew Cask CaskFlow Wikidata Wikimedia icons software applications logiciels metadata',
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
        'WinGet CaskFlow Wikidata Wikimedia Commons icons PNG ICO remote artwork catalog filters',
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
      ['metadata.music-languages', 'Filter by release language', 'music catalog filters langue'],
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
        'Filter by language',
        'edition translation catalog filters langue',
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
    [
      'debrid.cache',
      'Cached and maximum uncached validity (minutes)',
      'availability expiration cache',
    ],
    [
      'debrid.refresh',
      'Recheck cached results after (%)',
      'automatic availability refresh renew background half share percent reverification',
    ],
    [
      'debrid.uncached',
      'Uncached result validity (% of release age)',
      'not cached recheck share percent expiration pas en cache',
    ],
  ])
  add(
    {
      route: routes.debrid.settings,
      group: 'Debrid / Announce URLs',
      entity: 'tracker',
    },
    [
      ['tracker.private', 'Private source', 'private public tracker privee publique'],
      ['tracker.announce', 'Announce URL secret', 'passkey tracker announce annonce seeders'],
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
  settings.push({
    id: 'search.auto-seeders',
    title: 'Automatically check seeders',
    route: routes.browse.searchSettings,
    group: 'Browse / Search / Settings / Availability checks',
    reveal: ['Availability checks'],
    control: 'aiosources-toggle-auto_seeders',
    keywords: 'trackers torrents sorting recherche tri automatique',
  })
  settings.push({
    id: 'public.enabled',
    title: 'Enable public access',
    route: routes.administration.users,
    group: 'Administration / Users / Public / Settings',
    control: 'public-access-enabled',
    keywords: 'public access acces',
  })
  for (const [id, title, control] of [
    ['public.trending', 'Allow Trending', 'public-trending-enabled'],
    ['public.search', 'Allow Search', 'public-search-enabled'],
    ['public.seeders', 'Allow seeder checks', 'public-seeders-enabled'],
    ['public.stremio', 'Allow Stremio connections', 'public-stremio-enabled'],
    ['public.torznab', 'Allow Torznab connections', 'public-torznab-enabled'],
    ['public.catalog', 'Allow shared catalogs', 'public-catalog-enabled'],
  ] as const) {
    settings.push({
      id,
      title,
      route: routes.administration.users,
      group: 'Administration / Users / Public / Settings',
      control,
      reveal: ['Permissions'],
      keywords: 'public access acces',
    })
  }
  for (const [id, title, control] of [
    ['public.credentials.debrid', 'Use instance debrid accounts', 'public-credentials-debrid'],
    ['public.credentials.announces', 'Use instance announce URLs', 'public-credentials-announces'],
  ] as const) {
    settings.push({
      id,
      title,
      route: routes.administration.users,
      group: 'Administration / Users / Public / Credentials',
      control,
      reveal: ['Credentials'],
      keywords: 'admin instance credentials keys announces debrid identifiants cles',
    })
  }
  for (const [audience, label, idPrefix, controlPrefix] of [
    ['public', 'Public', 'public.catalog', 'public-catalog-allowed'],
    ['trusted', 'Trusted', 'trusted.catalog', 'trusted-catalog-allowed'],
  ] as const) {
    const disclosure = `${label} shared catalog data`
    const group = `Administration / Users / ${label} / ${disclosure}`
    const keywords = `${audience} sharing catalog permissions`
    settings.push({
      id: `${idPrefix}-sources`,
      title: 'Sources',
      label: 'Sources',
      control: `${controlPrefix}-sources`,
      route: routes.administration.users,
      group,
      reveal: [disclosure],
      keywords,
    })
    for (const [id, title, category, control] of [
      ['torrents', 'Torrent records', 'Torrents', `${controlPrefix}-data-torrents`],
      ['fields', 'Published fields', 'Torrents', `${controlPrefix}-fields`],
      ['identifiers', 'Identifiers and episodes', 'Torrents', `${controlPrefix}-data-identifiers`],
      ['languages', 'Audio and subtitle languages', 'Torrents', `${controlPrefix}-data-languages`],
      ['technical', 'Audio and video information', 'Torrents', `${controlPrefix}-data-technical`],
      ['files', 'File information', 'Torrents', `${controlPrefix}-data-files`],
      ['metadata', 'Film and series information', 'Metadata', `${controlPrefix}-data-metadata`],
      ['availability', 'Debrid cache observations', 'Debrid', `${controlPrefix}-data-availability`],
      [
        'availability-services',
        'Debrid services',
        'Debrid',
        `${controlPrefix}-data-availability-services`,
      ],
    ] as const) {
      settings.push({
        id: `${idPrefix}-${id}`,
        title,
        label: title,
        control,
        route: routes.administration.users,
        group: `${group} / ${category}`,
        reveal: [disclosure],
        keywords,
      })
    }
  }
  for (const [id, title, category, catalogEntity] of [
    ['torrents', 'Torrent records', 'Torrents', 'torrents'],
    ['fields', 'Published fields', 'Torrents', 'torrents'],
    ['identifiers', 'Identifiers and episodes', 'Torrents', 'identifiers'],
    ['languages', 'Audio and subtitle languages', 'Torrents', 'languages'],
    ['technical', 'Audio and video information', 'Torrents', 'technical'],
    ['files', 'File information', 'Torrents', 'files'],
    ['metadata', 'Film and series information', 'Metadata', 'metadata'],
    ['availability', 'Debrid cache observations', 'Debrid', 'availability'],
    ['availability-services', 'Debrid services', 'Debrid', 'availability'],
  ] as const) {
    settings.push({
      id: `visitor.catalog.${id}`,
      title,
      label: title,
      route: routes.public.sharedCatalogs,
      group: `Connections / Shared catalogs / Shared data / ${category}`,
      reveal: ['Shared data'],
      public: 'catalog',
      catalogEntity,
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
    [['routing.default', 'Outgoing connections', 'default connection']],
  )
  add(
    {
      route: routes.administration.network.outgoing.routing,
      group: 'Administration / Network / Outgoing / Routing / Metadata',
      reveal: ['Metadata'],
      keywords: 'proxy VPN WARP route reseau connexion',
    },
    [
      ['routing.tmdb', 'TMDB'],
      ['routing.igdb', 'IGDB'],
      ['routing.software', 'Software'],
      ['routing.musicbrainz', 'MusicBrainz'],
      ['routing.openlibrary', 'Open Library'],
    ],
  )
  for (const p of debridProviders) {
    settings.push({
      id: `routing.${providerSettingSuffix(p.id)}`,
      title: `${p.name} API`,
      route: routes.administration.network.outgoing.routing,
      group: 'Administration / Network / Outgoing / Routing / Debrid',
      control: `network-debrid:${p.id}`,
      reveal: ['Debrid'],
      keywords: 'proxy VPN WARP route reseau connexion api admin trusted public audience',
    })
  }
  for (const p of debridProviders) {
    settings.push({
      id: `routing.download.${providerSettingSuffix(p.id)}`,
      title: `${p.name} downloads`,
      route: routes.administration.network.outgoing.routing,
      group: 'Administration / Network / Outgoing / Routing / Debrid',
      control: `network-download:${p.id}`,
      reveal: ['Debrid'],
      keywords:
        'proxy VPN WARP route reseau connexion direct browser download admin trusted public audience',
    })
  }
  for (const p of debridProviders) {
    settings.push({
      id: `routing.stremio.${providerSettingSuffix(p.id)}`,
      title: `${p.name} Stremio playback`,
      route: routes.administration.network.outgoing.routing,
      group: 'Administration / Network / Outgoing / Routing / Debrid',
      control: `network-stremio:${p.id}`,
      reveal: ['Debrid'],
      keywords:
        'proxy VPN WARP route reseau connexion player Nuvio AIOStreams streaming admin trusted public audience',
    })
  }
  settings.push({
    id: 'routing.antivirus',
    title: 'VirusTotal routing',
    route: routes.administration.network.outgoing.routing,
    group: 'Administration / Network / Outgoing / Routing / Antivirus',
    control: 'network-security:virustotal',
    reveal: ['Antivirus'],
    keywords: 'antivirus virustotal scan security proxy routing reseau',
  })
  settings.push({
    id: 'routing.source',
    title: 'Source connection',
    route: routes.administration.network.outgoing.routing,
    group: 'Administration / Network / Outgoing / Routing / Sources',
    reveal: ['Sources'],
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
  settings.push(
    {
      id: 'security.secrets',
      title: 'Secrets',
      route: routes.administration.security.secrets,
      group: 'Administration / Security / Secrets',
      control: 'secrets',
      keywords:
        'password credential key token mot de passe cle reference auth.secret_ref auth.username_ref auth.password_ref http.secret_headers',
    },
    {
      id: 'security.antivirus.enabled',
      title: 'Enable antivirus scanning',
      route: routes.administration.security.antivirus.settings,
      group: 'Administration / Security / Antivirus',
      control: 'vt-enabled',
      keywords: 'antivirus virustotal malware scan analyse fichier securite download',
    },
    {
      id: 'security.antivirus.key',
      title: 'VirusTotal API key',
      route: routes.administration.security.antivirus.settings,
      group: 'Administration / Security / Antivirus / VirusTotal',
      control: 'vt-api-key',
      keywords: 'antivirus virustotal api key secret token cle',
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
  for (const [section, fields] of [
    [
      'Access by audience',
      [
        ['security.antivirus.admin', 'Administrator', 'permissions acces'],
        ['security.antivirus.trusted', 'Trusted users (default)', 'user permissions acces'],
        ['security.antivirus.public', 'Public visitors', 'permissions acces visiteurs'],
      ],
    ],
    [
      'Scan limits',
      [
        ['security.antivirus.max-size', 'Maximum file size (MB)', '650 taille limite'],
        ['security.antivirus.cache', 'Verdict cache retention (hours)', 'result resultat duree'],
        ['security.antivirus.categories', 'Media categories', 'types software games books'],
      ],
    ],
    [
      'Request limits',
      [
        ['security.antivirus.minute', 'Requests per minute', 'quota rate limit requetes'],
        ['security.antivirus.daily', 'Daily request limit (UTC)', 'quota day jour requetes'],
        ['security.antivirus.monthly', 'Monthly request limit (UTC)', 'quota month mois requetes'],
      ],
    ],
  ] as const)
    add(
      {
        route: routes.administration.security.antivirus.settings,
        group: `Administration / Security / Antivirus / ${section}`,
        reveal: [section],
        keywords: 'antivirus virustotal scan analyse',
      },
      fields,
    )
  for (const [id, title] of [
    ['page-size', 'Rows per page'],
    ['refresh', 'Automatic refresh'],
    ['date-format', 'Date format'],
    ['time-zone', 'Time zone'],
    ['accent-color', 'Accent color'],
  ] as const)
    settings.push({
      id: `interface.${id}`,
      title,
      route: '',
      group: 'Interface preferences',
      control: `interface-${id}`,
      public: 'interface',
      keywords:
        'browser preferences display pagination dates time refresh accent color theme background palette random navigateur affichage fuseau rafraichissement couleur fond accentuation aleatoire',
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
    ],
  )
  add(
    {
      route: routes.sources.remoteCatalogs.settings,
      group: 'Sources / Remote catalogs / Settings / Automatic synchronization',
      entity: 'remote',
      reveal: ['Automatic synchronization'],
      keywords: 'remote catalog catalogue distant sync import',
    },
    [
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
        reveal: ['Shared data'],
      },
      [
        [`${entity}.torrents`, 'Torrent records', 'records entries'],
        ...(entity === 'share' ? [[`${entity}.fields`, 'Published fields'] as const] : []),
        [
          `${entity}.identifiers`,
          'Identifiers and episodes',
          'media IDs categories years seasons numbering',
        ],
        [`${entity}.languages`, 'Audio and subtitle languages'],
        [
          `${entity}.technical`,
          'Audio and video information',
          'quality codecs HDR duration bitrate',
        ],
        [`${entity}.files`, 'File information', 'filenames folders sizes'],
      ],
    )
    add(
      {
        route,
        group: `${group} / Shared data / Metadata`,
        entity,
        reveal: ['Shared data'],
      },
      [[`${entity}.metadata`, 'Film and series information', 'TMDB titles translations']],
    )
    add(
      {
        route,
        group: `${group} / Shared data / Debrid`,
        entity,
        reveal: ['Shared data'],
      },
      [
        [`${entity}.availability`, 'Debrid cache observations', 'shared availability'],
        [
          `${entity}.availability-services`,
          'Debrid services',
          'alldebrid debridlink premiumize torbox',
        ],
      ],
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
              ? ([
                  [`${entity}.saved-cache`, 'Use saved cache checks only'],
                  [`${entity}.errors`, 'Show error messages in Stremio'],
                ] as const)
              : []),
            [`${entity}.services`, 'Services'],
          ],
    )
    if (entity !== 'share') {
      add({ route, group: `${group} / Filters`, entity, reveal: ['Filters'] }, [
        [`${entity}.max-results`, 'Maximum results'],
        ...(entity === 'stremio'
          ? ([
              [`${entity}.max-cached`, 'Cached results target', 'maximum limit'],
              [`${entity}.extra-checks`, 'Extra checks after the response', 'background'],
            ] as const)
          : []),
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

  return settings
}
