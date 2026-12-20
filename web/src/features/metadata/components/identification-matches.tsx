import { Suspense, type ReactNode } from 'react'
import { LinkIcon, ListChecksIcon } from '@phosphor-icons/react'
import { usePageTabNavigate } from '@/app/navigation/page-tabs'
import { prefetchRoute } from '@/app/navigation/route-prefetch'
import {
  identificationCorrespondencesPath,
  identificationResultsPath,
} from '@/app/navigation/metadata-navigation'
import { Loading } from '@/components/common'
import { tabsListVariants, tabsTriggerClassName } from '@/components/ui/tabs'

export type IdentificationMatchesView = 'results' | 'correspondences'

export function IdentificationMatchesLayout({
  view,
  children,
}: {
  view: IdentificationMatchesView
  children: ReactNode
}) {
  const navigate = usePageTabNavigate()
  return (
    <div className="min-w-0 space-y-5">
      <div className="min-w-0 max-w-full overflow-x-auto overflow-y-hidden">
        <div
          data-slot="tabs-list"
          data-variant="default"
          className={tabsListVariants({ variant: 'default' })}
          role="group"
          aria-label="Matches view"
        >
          <button
            type="button"
            data-slot="tabs-trigger"
            data-state={view === 'results' ? 'active' : 'inactive'}
            aria-pressed={view === 'results'}
            className={tabsTriggerClassName}
            onMouseEnter={() => prefetchRoute(identificationResultsPath)}
            onFocus={() => prefetchRoute(identificationResultsPath)}
            onPointerDown={() => prefetchRoute(identificationResultsPath)}
            onClick={() => {
              if (view !== 'results') navigate(identificationResultsPath)
            }}
          >
            <ListChecksIcon aria-hidden="true" />
            Results
          </button>
          <button
            type="button"
            data-slot="tabs-trigger"
            data-state={view === 'correspondences' ? 'active' : 'inactive'}
            aria-pressed={view === 'correspondences'}
            className={tabsTriggerClassName}
            onMouseEnter={() => prefetchRoute(identificationCorrespondencesPath)}
            onFocus={() => prefetchRoute(identificationCorrespondencesPath)}
            onPointerDown={() => prefetchRoute(identificationCorrespondencesPath)}
            onClick={() => {
              if (view !== 'correspondences') navigate(identificationCorrespondencesPath)
            }}
          >
            <LinkIcon aria-hidden="true" />
            Correspondences
          </button>
        </div>
      </div>
      <div className="min-w-0 [&_.page]:p-0">
        <Suspense fallback={<Loading label="Loading view" />}>{children}</Suspense>
      </div>
    </div>
  )
}
