import { useDocumentTitle } from '@/lib/document-title'
import type { ReactNode } from 'react'
import { Suspense, useMemo, useState } from 'react'
import type { Icon } from '@phosphor-icons/react'
import { Outlet, useLocation } from 'react-router-dom'
import { usePageTabNavigate } from '@/app/navigation/page-tabs'
import { prefetchRoute } from '@/app/navigation/route-prefetch'
import { Loading, PageHeaderVisibility } from '@/components/common'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { PageActionsTarget } from '@/components/page-actions'

type WorkspaceTab = { path: string; matches?: readonly string[]; label: string; icon: Icon }

export function WorkspaceLayout({ title, tabs }: { title: string; tabs: WorkspaceTab[] }) {
  const location = useLocation()
  const [actions, setActions] = useState<HTMLDivElement | null>(null)
  const navigate = usePageTabNavigate()
  const current =
    tabs.find(
      (tab) => tab.path === location.pathname || tab.matches?.includes(location.pathname),
    ) ??
    [...tabs]
      .reverse()
      .find(
        (tab) => location.pathname === tab.path || location.pathname.startsWith(tab.path + '/'),
      ) ??
    tabs[0]
  useDocumentTitle('view', current.label)
  const rootView =
    current.path === location.pathname || Boolean(current.matches?.includes(location.pathname))
  const headerVisibility = useMemo(() => ({ title: !rootView, description: !rootView }), [rootView])
  return (
    <div className="page">
      <WorkspaceTabs
        title={title}
        tabs={tabs}
        current={current.path}
        onSelect={navigate}
        actions={<div ref={setActions} className="toolbar shrink-0 empty:hidden" />}
      >
        <PageActionsTarget.Provider value={rootView ? actions : null}>
          <PageHeaderVisibility.Provider value={headerVisibility}>
            <Suspense fallback={<Loading label="Loading view" />}>
              <Outlet />
            </Suspense>
          </PageHeaderVisibility.Provider>
        </PageActionsTarget.Provider>
      </WorkspaceTabs>
    </div>
  )
}

export function WorkspaceTabs({
  title,
  tabs,
  current,
  onSelect,
  actions,
  children,
}: {
  title: string
  tabs: WorkspaceTab[]
  current: string
  onSelect: (path: string) => void
  actions?: ReactNode
  children: ReactNode
}) {
  return (
    <Tabs
      className="gap-5"
      value={current}
      onValueChange={(value) => {
        if (value !== current) onSelect(value)
      }}
    >
      <div className="flex min-w-0 items-start gap-3" data-workspace-toolbar>
        <TabsList aria-label={`${title} views`} containerClassName="flex-1">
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
        {actions}
      </div>
      {tabs.map((tab) => (
        <TabsContent key={tab.path} value={tab.path} className="min-w-0 [&_.page]:p-0">
          {tab.path === current && children}
        </TabsContent>
      ))}
    </Tabs>
  )
}
