import {
  AppWindowIcon,
  BellIcon,
  BookOpenIcon,
  BroadcastIcon,
  CloudArrowDownIcon,
  CloudCheckIcon,
  CompassIcon,
  DatabaseIcon,
  DevicesIcon,
  DownloadSimpleIcon,
  FilmStripIcon,
  GameControllerIcon,
  GaugeIcon,
  GearSixIcon,
  GlobeIcon,
  KeyIcon,
  ListChecksIcon,
  ListMagnifyingGlassIcon,
  MagnifyingGlassIcon,
  MusicNotesIcon,
  PlayCircleIcon,
  PlugsConnectedIcon,
  ShareNetworkIcon,
  ShieldCheckIcon,
  StackIcon,
  TerminalWindowIcon,
  TrendUpIcon,
  UsersThreeIcon,
  type Icon,
} from '@phosphor-icons/react'
import { routes } from '@/lib/routes'

export type NavigationItem = {
  to: string
  match?: string
  label: string
  description: string
  icon: Icon
  children?: NavigationItem[]
}

export type NavigationGroup = {
  id: string
  label: string
  icon: Icon
  defaultOpen: boolean
  standalone?: boolean
  items: NavigationItem[]
}

export function navigationItems(items: NavigationItem[]): NavigationItem[] {
  return items.flatMap((item) => [item, ...navigationItems(item.children ?? [])])
}

export function navigationSections(groups: NavigationGroup[]) {
  return groups
    .flatMap((group) => navigationItems(group.items))
    .filter((item) => item.children?.length)
}

export const navigationGroups: NavigationGroup[] = [
  {
    id: 'collection',
    label: 'Sources',
    icon: DownloadSimpleIcon,
    defaultOpen: true,
    items: [
      {
        to: routes.sources.indexers.base,
        label: 'Indexers',
        description: 'Manage your indexer connections.',
        icon: PlugsConnectedIcon,
        children: [
          {
            to: routes.sources.indexers.torrents.statistics,
            match: routes.sources.indexers.torrents.base,
            label: 'Torrents',
            description: 'Torrent source connections and automatic imports.',
            icon: DownloadSimpleIcon,
          },
        ],
      },
      {
        to: routes.sources.remoteCatalogs.statistics,
        match: routes.sources.remoteCatalogs.base,
        label: 'Remote catalogs',
        description: 'Import read-only catalogs shared by other instances.',
        icon: CloudArrowDownIcon,
      },
      {
        to: routes.sources.files.statistics,
        match: routes.sources.files.base,
        label: 'Files',
        description: 'Browse imported files and see how they are distributed across sources.',
        icon: ListMagnifyingGlassIcon,
      },
    ],
  },
  {
    id: 'catalog',
    label: 'Metadata',
    icon: StackIcon,
    defaultOpen: true,
    items: [
      {
        to: routes.metadata.catalogs.base,
        label: 'Catalogs',
        description: 'Manage video, game, software, music and book information.',
        icon: DatabaseIcon,
        children: [
          {
            to: routes.metadata.catalogs.videos.statistics,
            match: routes.metadata.catalogs.videos.base,
            label: 'Videos',
            description: 'Film and series information, updates and history.',
            icon: FilmStripIcon,
          },
          {
            to: routes.metadata.catalogs.games.statistics,
            match: routes.metadata.catalogs.games.base,
            label: 'Games',
            description: 'Game information, updates and history.',
            icon: GameControllerIcon,
          },
          {
            to: routes.metadata.catalogs.software.statistics,
            match: routes.metadata.catalogs.software.base,
            label: 'Software',
            description: 'Software application catalog, icons index and history.',
            icon: AppWindowIcon,
          },
          {
            to: routes.metadata.catalogs.music.statistics,
            match: routes.metadata.catalogs.music.base,
            label: 'Music',
            description: 'Music release information, Cover Art Archive index and history.',
            icon: MusicNotesIcon,
          },
          {
            to: routes.metadata.catalogs.books.statistics,
            match: routes.metadata.catalogs.books.base,
            label: 'Books',
            description: 'Book and audiobook information, updates and history.',
            icon: BookOpenIcon,
          },
        ],
      },
      {
        to: routes.metadata.identification.statistics,
        match: routes.metadata.identification.base,
        label: 'Identification',
        description: 'Review and correct torrent identification.',
        icon: ListChecksIcon,
      },
    ],
  },
  {
    id: 'playback',
    label: 'Debrid',
    standalone: true,
    icon: CloudCheckIcon,
    defaultOpen: true,
    items: [
      {
        to: routes.debrid.statistics,
        match: routes.debrid.base,
        label: 'Debrid',
        description: 'Cache availability and playback providers.',
        icon: CloudCheckIcon,
      },
    ],
  },
  {
    id: 'browse',
    label: 'Browse',
    icon: CompassIcon,
    defaultOpen: true,
    items: [
      {
        to: routes.browse.trending,
        label: 'Trending',
        description: 'Most active identified titles across each category for a chosen period.',
        icon: TrendUpIcon,
      },
      {
        to: routes.browse.search,
        label: 'Search',
        description: 'Find identified titles and download through your debrid services.',
        icon: MagnifyingGlassIcon,
      },
    ],
  },
  {
    id: 'integrations',
    label: 'Connections',
    icon: PlugsConnectedIcon,
    defaultOpen: true,
    items: [
      {
        to: routes.connections.torznab,
        label: 'Torznab',
        description: 'Connect external applications to your published catalog.',
        icon: BroadcastIcon,
      },
      {
        to: routes.connections.stremio.statistics,
        match: routes.connections.stremio.base,
        label: 'Stremio',
        description: 'Connect your catalog to Stremio or AIOStreams.',
        icon: PlayCircleIcon,
      },
      {
        to: routes.connections.sharedCatalogs.statistics,
        match: routes.connections.sharedCatalogs.base,
        label: 'Shared catalogs',
        description: 'Share published catalogs with other instances.',
        icon: ShareNetworkIcon,
      },
      {
        to: routes.connections.alerts.active,
        match: routes.connections.alerts.base,
        label: 'Alerts',
        description: 'Configure notification channels and track release alerts.',
        icon: BellIcon,
      },
    ],
  },
  {
    id: 'administration',
    label: 'Administration',
    icon: GearSixIcon,
    defaultOpen: true,
    items: [
      {
        to: routes.administration.security.base,
        label: 'Security',
        description: 'Encrypted secrets, sign-in protection and active sessions.',
        icon: ShieldCheckIcon,
        children: [
          {
            to: routes.administration.security.secrets,
            label: 'Secrets',
            description: 'Manage encrypted credentials.',
            icon: KeyIcon,
          },
          {
            to: routes.administration.security.limits,
            label: 'Limits',
            description: 'Manage administrator, trusted user and public access limits.',
            icon: GaugeIcon,
          },
          {
            to: routes.administration.security.activeSessions,
            label: 'Active sessions',
            description: 'Review and revoke signed-in devices.',
            icon: DevicesIcon,
          },
        ],
      },
      {
        to: routes.administration.network.base,
        label: 'Network',
        description: 'Incoming proxy trust and outgoing connections.',
        icon: GlobeIcon,
        children: [
          {
            to: routes.administration.network.incoming,
            label: 'Incoming',
            description: 'Recognize visitor IP addresses behind trusted proxies.',
            icon: ShieldCheckIcon,
          },
          {
            to: routes.administration.network.outgoing.proxies,
            match: routes.administration.network.outgoing.base,
            label: 'Outgoing',
            description: 'Manage proxies and choose how services connect.',
            icon: GlobeIcon,
          },
        ],
      },
      {
        to: routes.administration.users.base,
        label: 'Users',
        description: 'Trusted user accounts and visitor access.',
        icon: UsersThreeIcon,
        children: [
          {
            to: routes.administration.users.trusted,
            label: 'Trusted',
            description: 'Manage user accounts, feature permissions and credentials.',
            icon: UsersThreeIcon,
          },
          {
            to: routes.administration.users.public,
            label: 'Public',
            description: 'Manage visitor permissions and credentials.',
            icon: GlobeIcon,
          },
        ],
      },
      {
        to: routes.administration.storage.statistics,
        match: routes.administration.storage.base,
        label: 'Storage',
        description: 'PostgreSQL storage, local available space and data retention.',
        icon: DatabaseIcon,
      },
      {
        to: routes.administration.logs,
        label: 'Logs',
        description: 'Service activity and alerts.',
        icon: TerminalWindowIcon,
      },
    ],
  },
]

export const publicNavigationGroups: NavigationGroup[] = [
  {
    id: 'playback',
    label: 'Debrid',
    standalone: true,
    icon: CloudCheckIcon,
    defaultOpen: true,
    items: [
      {
        to: routes.public.debrid,
        label: 'Debrid',
        description: 'Connect your debrid accounts and private source playback settings.',
        icon: CloudCheckIcon,
      },
    ],
  },
  {
    id: 'browse',
    label: 'Browse',
    icon: CompassIcon,
    defaultOpen: true,
    items: [
      {
        to: routes.public.trending,
        label: 'Trending',
        description:
          'Most active films, series, games, software, music and books for a chosen period.',
        icon: TrendUpIcon,
      },
      {
        to: routes.public.search,
        label: 'Search',
        description:
          'Find films, series, games, software, music and books and download through your own debrid accounts.',
        icon: MagnifyingGlassIcon,
      },
    ],
  },
  {
    id: 'integrations',
    label: 'Connections',
    icon: PlugsConnectedIcon,
    defaultOpen: true,
    items: [
      {
        to: routes.public.torznab,
        label: 'Torznab',
        description: 'Connect a Torznab client with your own optional announce URLs.',
        icon: BroadcastIcon,
      },
      {
        to: routes.public.stremio,
        label: 'Stremio',
        description: 'Connect Stremio or AIOStreams with your own debrid accounts.',
        icon: PlayCircleIcon,
      },
      {
        to: routes.public.sharedCatalogs,
        label: 'Shared catalogs',
        description: 'Keep a read-only catalog copy on another AIOSources instance.',
        icon: ShareNetworkIcon,
      },
      {
        to: routes.public.alerts,
        label: 'Alerts',
        description: 'Manage your release availability alerts.',
        icon: BellIcon,
      },
    ],
  },
]
