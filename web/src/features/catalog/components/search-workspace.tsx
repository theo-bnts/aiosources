import { DownloadSimpleIcon, GearSixIcon, MagnifyingGlassIcon } from '@phosphor-icons/react'
import { Suspense, useRef, type ReactNode } from 'react'
import { Outlet, useLocation } from 'react-router-dom'
import { routes } from '@/app/navigation/routes'
import { params } from '@/lib/api'
import { usePageTabNavigate } from '@/app/navigation/page-tabs'
import { catalogSearchPath, usePublicSearch } from '@/features/access/lib/public-search'
import { prefetchRoute } from '@/app/navigation/route-prefetch'
import { Loading } from '@/components/common'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'

export function SearchWorkspace({ children }: { children?: ReactNode }) {
  const visitor = usePublicSearch()
  const location = useLocation()
  const navigate = usePageTabNavigate()
  const containerRef = useRef<HTMLDivElement>(null)
  const searchPath = catalogSearchPath(visitor)
  const torrentsPath = `${searchPath}/torrents`
  const tabs = [
    { path: searchPath, label: 'Titles', icon: MagnifyingGlassIcon },
    { path: torrentsPath, label: 'Torrents', icon: DownloadSimpleIcon },
    ...(!visitor
      ? [{ path: routes.browse.searchSettings, label: 'Settings', icon: GearSixIcon }]
      : []),
  ]
  const current = tabs.find((tab) => tab.path === location.pathname)?.path ?? searchPath

  function switchTab(nextPath: string) {
    if (nextPath === current) return
    const input = containerRef.current?.querySelector<HTMLInputElement>(
      '#catalog-query, #direct-torrent-query',
    )
    const fallbackQ = new URLSearchParams(location.search).get('q') ?? ''
    const q = (input ? input.value : fallbackQ).trim()
    navigate(q ? `${nextPath}?${params({ q })}` : nextPath)
  }

  return (
    <div ref={containerRef} className="page">
      <Tabs className="gap-5" value={current} onValueChange={switchTab}>
        <div className="flex min-w-0 items-start gap-3" data-workspace-toolbar>
          <TabsList aria-label="Search views" containerClassName="flex-1">
            {tabs.map((tab) => (
              <TabsTrigger
                key={tab.path}
                value={tab.path}
                className="shrink-0"
                onMouseEnter={() => prefetchRoute(tab.path)}
                onFocus={() => prefetchRoute(tab.path)}
                onPointerDown={() => prefetchRoute(tab.path)}
              >
                <tab.icon aria-hidden="true" />
                {tab.label}
              </TabsTrigger>
            ))}
          </TabsList>
        </div>
        {tabs.map((tab) => (
          <TabsContent key={tab.path} value={tab.path} className="min-w-0 [&_.page]:p-0">
            {tab.path === current && (
              <Suspense fallback={<Loading label="Loading Search" />}>
                {children ?? <Outlet />}
              </Suspense>
            )}
          </TabsContent>
        ))}
      </Tabs>
    </div>
  )
}
