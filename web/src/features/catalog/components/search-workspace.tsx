import { WorkspaceTabs } from '@/app/navigation/workspace-layout'
import { DownloadSimpleIcon, GearSixIcon, MagnifyingGlassIcon } from '@phosphor-icons/react'
import { Suspense, useRef, type ReactNode } from 'react'
import { Outlet, useLocation } from 'react-router-dom'
import { routes } from '@/app/navigation/routes'
import { params } from '@/lib/api'
import { usePageTabNavigate } from '@/app/navigation/page-tabs'
import {
  catalogSearchPath,
  catalogTorrentsPath,
  usePublicSearch,
} from '@/features/catalog/lib/public-search'
import { Loading } from '@/components/common'

export function SearchWorkspace({ children }: { children?: ReactNode }) {
  const visitor = usePublicSearch()
  const location = useLocation()
  const navigate = usePageTabNavigate()
  const containerRef = useRef<HTMLDivElement>(null)
  const searchPath = catalogSearchPath(visitor)
  const torrentsPath = catalogTorrentsPath(visitor)
  const tabs = [
    { path: searchPath, label: 'Titles', icon: MagnifyingGlassIcon },
    { path: torrentsPath, label: 'Torrents', icon: DownloadSimpleIcon },
    ...(!visitor
      ? [{ path: routes.browse.searchSettings, label: 'Settings', icon: GearSixIcon }]
      : []),
  ]
  const current = tabs.find((tab) => tab.path === location.pathname)?.path ?? searchPath

  function switchTab(nextPath: string) {
    const input = containerRef.current?.querySelector<HTMLInputElement>(
      '#catalog-query, #direct-torrent-query',
    )
    const fallbackQ = new URLSearchParams(location.search).get('q') ?? ''
    const q = (input ? input.value : fallbackQ).trim()
    navigate(q ? `${nextPath}?${params({ q })}` : nextPath)
  }

  return (
    <div ref={containerRef} className="page">
      <WorkspaceTabs title="Search" tabs={tabs} current={current} onSelect={switchTab}>
        <Suspense fallback={<Loading label="Loading Search" />}>{children ?? <Outlet />}</Suspense>
      </WorkspaceTabs>
    </div>
  )
}
