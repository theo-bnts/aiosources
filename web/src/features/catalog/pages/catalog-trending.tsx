import { MagnifyingGlassIcon, TrendUpIcon } from '@phosphor-icons/react'
import { Link } from 'react-router-dom'

import { useBrowserPreferences } from '@/lib/browser-preferences'
import {
  defaultTrendingPeriod,
  parseTrendingPeriod,
  trendingPeriodLabel,
  trendingPeriods,
  type CatalogTrendingItem,
  type TrendingPeriod,
} from '@/features/catalog/lib/catalog-trending'
import { useListViewState } from '@/app/navigation/detail-navigation'
import { useViewSearchParams } from '@/lib/use-view-search-params'
import { browserLanguage } from '@/lib/language-preferences'
import { catalogSearchPath, usePublicSearch } from '@/features/catalog/lib/public-search'
import { useCatalogTrending } from '@/features/catalog/lib/use-catalog-trending'
import {
  catalogCardSubtitle,
  catalogCardSummary,
  catalogMetricLabel,
  catalogMetricTitle,
} from '@/lib/catalog-cards'
import { cn } from '@/lib/utils'
import { CatalogPosterRail } from '@/features/catalog/components/catalog-poster-rail'
import { Empty, ErrorNotice } from '@/components/common'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'

export function CatalogTrendingPage() {
  const visitor = usePublicSearch()
  const searchPath = catalogSearchPath(visitor)
  const language = browserLanguage()
  const preferences = useBrowserPreferences()
  const [search, setSearch] = useViewSearchParams()
  const listState = useListViewState()
  const period = parseTrendingPeriod(search.get('period'))
  const periodLabel = trendingPeriodLabel(period)

  const trending = useCatalogTrending({
    period,
    language,
    limit: preferences.pageSize,
  })

  const visibleSections = trending.sections.filter(
    (section) => section.isPending || section.items.length > 0,
  )

  function changePeriod(nextPeriod: TrendingPeriod) {
    const next = new URLSearchParams(search)
    if (nextPeriod === defaultTrendingPeriod) {
      next.delete('period')
    } else {
      next.set('period', nextPeriod)
    }
    setSearch(next, { flushSync: true, preventScrollReset: true })
  }

  return (
    <div className="page min-w-0">
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div className="field w-full sm:w-52">
          <Label htmlFor="trending-period">Period</Label>
          <select
            id="trending-period"
            name="period"
            className="native-select w-full"
            value={period}
            onChange={(event) => changePeriod(parseTrendingPeriod(event.target.value))}
          >
            {trendingPeriods.map((option) => (
              <option key={option.value} value={option.value}>
                {option.label}
              </option>
            ))}
          </select>
        </div>
        {trending.isFetching && !trending.isPending && (
          <p role="status" className="help">
            Updating trending titles…
          </p>
        )}
      </div>

      <ErrorNotice error={trending.firstError} retry={trending.retryFailed} />

      {visibleSections.length > 0 ? (
        <div
          className={cn(
            'min-w-0 space-y-8 transition-opacity duration-150',
            trending.isPlaceholderData && trending.isFetching && 'opacity-70',
          )}
        >
          {visibleSections.map((section, index) => (
            <CatalogPosterRail
              key={section.id}
              category={{ id: section.id, label: section.label, frame: section.frame }}
              items={section.items.map((item: CatalogTrendingItem) => ({
                id: item.id,
                title: item.title,
                subtitle: catalogCardSubtitle(item),
                cover: item.cover,
                summary: catalogCardSummary(item),
                metric: catalogMetricLabel(item),
                metricTitle: catalogMetricTitle(item),
                to: `${searchPath}/${item.id}`,
                unavailable: item.torrents === 0,
              }))}
              loading={section.isPending}
              loadingLabel={`Loading trending ${section.label.toLowerCase()}`}
              eagerRow={index === 0}
              listState={listState}
              resetScrollKey={`${period}:${preferences.pageSize}`}
            />
          ))}
        </div>
      ) : (
        !trending.hasError &&
        !trending.isPending && (
          <Empty
            icon={TrendUpIcon}
            title="No trending titles"
            description={`No trending titles in the ${periodLabel.toLowerCase()}.`}
            action={
              !visitor || visitor.info.search_enabled ? (
                <Button asChild variant="outline">
                  <Link to={searchPath}>
                    <MagnifyingGlassIcon aria-hidden="true" />
                    Search titles
                  </Link>
                </Button>
              ) : undefined
            }
          />
        )
      )}
    </div>
  )
}
