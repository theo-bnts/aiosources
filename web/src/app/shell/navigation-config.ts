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
import { routes } from '@/app/navigation/routes'

export type NavigationItem = {
  to: string
  match?: string
  label: string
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
        icon: PlugsConnectedIcon,
        children: [
          {
            to: routes.sources.indexers.torrents.statistics,
            match: routes.sources.indexers.torrents.base,
            label: 'Torrents',
            icon: DownloadSimpleIcon,
          },
        ],
      },
      {
        to: routes.sources.remoteCatalogs.statistics,
        match: routes.sources.remoteCatalogs.base,
        label: 'Remote catalogs',
        icon: CloudArrowDownIcon,
      },
      {
        to: routes.sources.files.statistics,
        match: routes.sources.files.base,
        label: 'Files',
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
        icon: DatabaseIcon,
        children: [
          {
            to: routes.metadata.catalogs.videos.statistics,
            match: routes.metadata.catalogs.videos.base,
            label: 'Videos',
            icon: FilmStripIcon,
          },
          {
            to: routes.metadata.catalogs.games.statistics,
            match: routes.metadata.catalogs.games.base,
            label: 'Games',
            icon: GameControllerIcon,
          },
          {
            to: routes.metadata.catalogs.software.statistics,
            match: routes.metadata.catalogs.software.base,
            label: 'Software',
            icon: AppWindowIcon,
          },
          {
            to: routes.metadata.catalogs.music.statistics,
            match: routes.metadata.catalogs.music.base,
            label: 'Music',
            icon: MusicNotesIcon,
          },
          {
            to: routes.metadata.catalogs.books.statistics,
            match: routes.metadata.catalogs.books.base,
            label: 'Books',
            icon: BookOpenIcon,
          },
        ],
      },
      {
        to: routes.metadata.identification.statistics,
        match: routes.metadata.identification.base,
        label: 'Identification',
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
        icon: TrendUpIcon,
      },
      {
        to: routes.browse.search,
        label: 'Search',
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
        icon: BroadcastIcon,
      },
      {
        to: routes.connections.stremio.statistics,
        match: routes.connections.stremio.base,
        label: 'Stremio',
        icon: PlayCircleIcon,
      },
      {
        to: routes.connections.sharedCatalogs.statistics,
        match: routes.connections.sharedCatalogs.base,
        label: 'Shared catalogs',
        icon: ShareNetworkIcon,
      },
      {
        to: routes.connections.alerts.active,
        match: routes.connections.alerts.base,
        label: 'Alerts',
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
        icon: ShieldCheckIcon,
        children: [
          {
            to: routes.administration.security.secrets,
            label: 'Secrets',
            icon: KeyIcon,
          },
          {
            to: routes.administration.security.antivirus.statistics,
            match: routes.administration.security.antivirus.base,
            label: 'Antivirus',
            icon: ShieldCheckIcon,
          },
          {
            to: routes.administration.security.limits,
            label: 'Limits',
            icon: GaugeIcon,
          },
          {
            to: routes.administration.security.activeSessions,
            label: 'Active sessions',
            icon: DevicesIcon,
          },
        ],
      },
      {
        to: routes.administration.network.base,
        label: 'Network',
        icon: GlobeIcon,
        children: [
          {
            to: routes.administration.network.incoming,
            label: 'Incoming',
            icon: ShieldCheckIcon,
          },
          {
            to: routes.administration.network.outgoing.proxies,
            match: routes.administration.network.outgoing.base,
            label: 'Outgoing',
            icon: GlobeIcon,
          },
        ],
      },
      {
        to: routes.administration.users,
        label: 'Users',
        icon: UsersThreeIcon,
      },
      {
        to: routes.administration.storage.statistics,
        match: routes.administration.storage.base,
        label: 'Storage',
        icon: DatabaseIcon,
      },
      {
        to: routes.administration.logs,
        label: 'Logs',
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
        icon: TrendUpIcon,
      },
      {
        to: routes.public.search,
        label: 'Search',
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
        icon: BroadcastIcon,
      },
      {
        to: routes.public.stremio,
        label: 'Stremio',
        icon: PlayCircleIcon,
      },
      {
        to: routes.public.sharedCatalogs,
        label: 'Shared catalogs',
        icon: ShareNetworkIcon,
      },
      {
        to: routes.public.alerts,
        label: 'Alerts',
        icon: BellIcon,
      },
    ],
  },
]
