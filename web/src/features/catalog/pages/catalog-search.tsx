import { FiltersDisclosure } from '@/components/filters-disclosure'
import {
  DownloadSimpleIcon,
  ListChecksIcon,
  MagnifyingGlassIcon,
  TrendUpIcon,
} from '@phosphor-icons/react'
import { CatalogPosterRail } from '@/features/catalog/components/catalog-poster-rail'
import {
  ReleaseAlertDialog,
  type ReleaseAlertTarget,
} from '@/features/catalog/components/release-alert-dialog'
import {
  catalogCardSubtitle,
  catalogCardSummary,
  catalogMetricLabel,
  catalogMetricTitle,
} from '@/lib/catalog-cards'
import { useBrowserPreferences } from '@/lib/browser-preferences'
import { useCatalogSearch } from '@/features/catalog/lib/use-catalog-search'
import { useLayoutEffect, useMemo, useRef, useState } from 'react'
import { FilterSelect } from '@/components/filter-select'
import { catalogMediaTypes } from '@/features/connections/lib/connection-options'
import { browserLanguage } from '@/lib/language-preferences'
import { Link } from 'react-router-dom'

import { params } from '@/lib/api'
import { useReleaseAlerts } from '@/features/catalog/lib/use-release-alerts'
import { number } from '@/lib/format'
import { findAlert, ownAlerts } from '@/lib/notification-types'
import {
  catalogSearchPath,
  catalogTorrentsPath,
  catalogTrendingPath,
  usePublicSearch,
} from '@/features/catalog/lib/public-search'
import { routes } from '@/app/navigation/routes'
import { useListViewState } from '@/app/navigation/detail-navigation'
import { useViewSearchParams } from '@/lib/use-view-search-params'
import { ClearFiltersButton, Empty, ErrorNotice, ResultCount } from '@/components/common'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'

export function CatalogSearchPage() {
  const visitor = usePublicSearch()
  const searchPath = catalogSearchPath(visitor)
  const torrentsPath = catalogTorrentsPath(visitor)
  const trendingPath = catalogTrendingPath(visitor)
  const language = browserLanguage()
  const preferences = useBrowserPreferences()
  const [search, setSearch] = useViewSearchParams()
  const listState = useListViewState()
  const q = search.get('q') || ''
  const draftQueryRef = useRef(q)
  const formRef = useRef<HTMLFormElement>(null)
  // Synchronize the shortcut before the next input event. The form keeps its
  // own draft in a ref so typing never re-renders the poster rails below.
  useLayoutEffect(() => {
    draftQueryRef.current = q
  }, [q])
  const kind = search.get('type') || ''
  const year = search.get('year') || ''
  const canAlert = !visitor || (Boolean(visitor.trusted) && Boolean(visitor.info.alerts_enabled))
  const includeUnavailable = canAlert && search.get('unavailable') === 'true'
  const [alertTarget, setAlertTarget] = useState<ReleaseAlertTarget | null>(null)
  const alertsQuery = useReleaseAlerts({
    trusted: Boolean(visitor?.trusted),
    language,
    enabled: canAlert && includeUnavailable,
  })
  const alerts = useMemo(
    () => ownAlerts(alertsQuery.data?.items, Boolean(visitor?.trusted)),
    [alertsQuery.data, visitor?.trusted],
  )
  const query = useCatalogSearch({
    q,
    type: kind,
    year,
    language,
    includeUnavailable,
    initialLimit: preferences.pageSize,
  })
  const visibleSections = query.sections.filter(
    (section) => section.isPending || section.items.length > 0,
  )
  const hasMatches = query.sections.some((section) => section.items.length > 0)
  const resetScrollKey = `${q}\0${kind}\0${year}\0${includeUnavailable}\0${preferences.pageSize}`
  // The switch applies at once, with everything typed or chosen around it.
  function apply(form: HTMLFormElement, unavailable: boolean) {
    const data = new FormData(form)
    const next = new URLSearchParams()
    const typed = String(data.get('q') || '').trim()
    const query = typed.length >= 2 ? typed : q
    draftQueryRef.current = query
    if (query) next.set('q', query)
    if (data.get('type')) next.set('type', String(data.get('type')))
    if (data.get('year')) next.set('year', String(data.get('year')))
    if (unavailable) next.set('unavailable', 'true')
    setSearch(next, { flushSync: true })
  }
  return (
    <div className="min-w-0 space-y-6">
      <form
        ref={formRef}
        className="filter-panel space-y-4"
        onSubmit={(event) => {
          event.preventDefault()
          apply(event.currentTarget, includeUnavailable)
        }}
      >
        <div className="field min-w-48 flex-1">
          <Label htmlFor="catalog-query">Title, author or identifier</Label>
          <Input
            key={q}
            id="catalog-query"
            name="q"
            type="search"
            defaultValue={q}
            onInput={(event) => {
              draftQueryRef.current = event.currentTarget.value
            }}
            minLength={2}
            maxLength={500}
            required
            placeholder="Search movies, series, games, software, music and books"
          />
        </div>
        <FiltersDisclosure active={[kind, year, includeUnavailable].filter(Boolean).length}>
          <div className="form-grid">
            <div className="field">
              <Label htmlFor="catalog-type">Type</Label>
              <FilterSelect
                key={kind}
                id="catalog-type"
                name="type"
                label="Type"
                allLabel="All media"
                defaultValue={kind}
                options={catalogMediaTypes}
                selectGroups
              />
            </div>
            <div className="field min-w-0">
              <Label htmlFor="catalog-year">Year</Label>
              <Input
                key={year}
                id="catalog-year"
                name="year"
                type="number"
                min={1000}
                max={9999}
                step={1}
                defaultValue={year}
                placeholder="Any year"
              />
            </div>
          </div>
          {canAlert && (
            <div className="switch-row">
              <Label
                htmlFor="catalog-unavailable"
                help="Include titles from your local metadata catalogs that have no source releases yet so you can set a release alert."
              >
                Include titles without releases
              </Label>
              <Switch
                id="catalog-unavailable"
                checked={includeUnavailable}
                onCheckedChange={(checked) => {
                  const form = formRef.current!
                  if ((form.elements.namedItem('year') as HTMLInputElement).reportValidity())
                    apply(form, checked)
                }}
              />
            </div>
          )}
        </FiltersDisclosure>
        <div className="flex flex-wrap gap-2">
          <Button id="catalog-submit" type="submit">
            <MagnifyingGlassIcon aria-hidden="true" />
            Search
          </Button>
          <ClearFiltersButton
            onClear={() => {
              draftQueryRef.current = ''
              setSearch(new URLSearchParams(), { flushSync: true })
            }}
          />
        </div>
      </form>
      <ErrorNotice error={query.error} retry={query.refetch} />
      {q.trim().length < 2 ? (
        <Empty
          title="Find a title"
          description={
            visitor
              ? visitor.info.use_instance_debrid
                ? 'Search the identified catalog, then choose a version to download through the instance’s debrid accounts.'
                : 'Search the identified catalog, then choose a version to download through your debrid services.'
              : 'Search your identified catalog, then choose a version to download through your debrid services.'
          }
          icon={MagnifyingGlassIcon}
          action={
            !visitor || visitor.info.trending_enabled ? (
              <Button asChild variant="outline">
                <Link to={trendingPath}>
                  <TrendUpIcon aria-hidden="true" />
                  Browse trending
                </Link>
              </Button>
            ) : undefined
          }
        />
      ) : (
        <>
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
            {query.completedCategories > 0 && <ResultCount total={query.total} label="titles" />}
            <p
              className="help"
              role="status"
              aria-label="Category search progress"
              data-search-complete={query.complete}
              title={query.categoryStatus}
            >
              {query.completedCategories > 0 && '· '}
              {query.completedCategories}/{query.totalCategories}{' '}
              {query.totalCategories === 1 ? 'category' : 'categories'} complete
            </p>
          </div>
          {visibleSections.length > 0 ? (
            <div
              className="min-w-0 space-y-8"
              aria-label={!hasMatches && query.isPending ? 'Searching titles' : undefined}
            >
              {visibleSections.map((section, index) => (
                <CatalogPosterRail
                  key={section.id}
                  category={{ id: section.id, label: section.label, frame: section.frame }}
                  items={section.items.map((title) => {
                    const noReleases = title.releases === 0
                    const unavailable = noReleases && canAlert
                    const alertActive = unavailable && Boolean(findAlert(alerts, title))
                    const metricInput = {
                      type: title.type,
                      torrents: title.releases,
                      episodes: title.episodes,
                      seasons: title.season_count,
                      torrents_per_episode: title.torrents_per_episode,
                      torrents_per_season: title.torrents_per_season,
                    }
                    return {
                      id: title.id,
                      title: title.title,
                      subtitle: catalogCardSubtitle(title),
                      cover: title.cover,
                      summary: catalogCardSummary(title),
                      metric: unavailable
                        ? alertActive
                          ? 'Alert active'
                          : 'No releases'
                        : catalogMetricLabel(metricInput),
                      metricTitle: unavailable ? undefined : catalogMetricTitle(metricInput),
                      to: `${searchPath}/${title.id}?${params({ q })}`,
                      unavailable: noReleases,
                      alertActive,
                      ...(unavailable
                        ? {
                            onSelect: () =>
                              setAlertTarget({
                                mode: 'create',
                                work: title,
                                unavailableNotice: true,
                              }),
                          }
                        : {}),
                    }
                  })}
                  loading={section.isPending}
                  loadingLabel={`Searching ${section.label.toLowerCase()}`}
                  countLabel={
                    section.items.length < section.total
                      ? `${number(section.items.length)} of ${number(section.total)}`
                      : number(section.total)
                  }
                  countHelp={
                    section.total > section.items.length && !section.hasMore
                      ? `Only the first ${number(section.items.length)} titles are listed. Refine the search to find the others.`
                      : undefined
                  }
                  eagerRow={index === 0}
                  listState={listState}
                  resetScrollKey={resetScrollKey}
                  dimmed={section.isPlaceholderData && section.isFetching}
                  hasMore={section.hasMore}
                  loadingMore={section.isPlaceholderData && section.isFetching}
                  onLoadMore={section.loadMore}
                />
              ))}
            </div>
          ) : !query.error ? (
            <Empty
              title="No matching titles"
              description={
                includeUnavailable
                  ? 'No titles match this search in your local metadata catalogs.'
                  : visitor
                    ? canAlert
                      ? 'No identified titles with available releases match this search. Enable “Include titles without releases” in Filters to set an alert.'
                      : 'No identified titles match this search.'
                    : 'Only titles with currently identified source releases appear here. Check Sources and Metadata if an imported title is missing, or enable “Include titles without releases” in Filters to set an alert.'
              }
              action={
                <div className="flex flex-wrap gap-2">
                  <Button asChild variant="outline">
                    <Link to={`${torrentsPath}?${params({ q })}`}>
                      <DownloadSimpleIcon aria-hidden="true" />
                      Search torrents
                    </Link>
                  </Button>
                  {!visitor && (
                    <Button asChild variant="outline">
                      <Link to={routes.metadata.identification.results}>
                        <ListChecksIcon aria-hidden="true" />
                        Check identification
                      </Link>
                    </Button>
                  )}
                </div>
              }
            />
          ) : null}
        </>
      )}
      {canAlert && (
        <ReleaseAlertDialog
          open={alertTarget !== null}
          onOpenChange={(next) => {
            if (!next) setAlertTarget(null)
          }}
          target={alertTarget}
          trusted={Boolean(visitor?.trusted)}
          trustedSources={visitor?.info.sources}
          ownAlerts={alerts}
        />
      )}
    </div>
  )
}
