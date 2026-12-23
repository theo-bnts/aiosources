import { DetailPageHeader } from '@/app/navigation/detail-page-header'
import { catalogQueryKey } from '@/lib/query-keys'
import { BellIcon, CaretDoubleLeftIcon, TelevisionIcon } from '@phosphor-icons/react'
import {
  ReleaseAlertDialog,
  type ReleaseAlertTarget,
} from '@/features/catalog/components/release-alert-dialog'
import { useCatalogAvailabilityStream } from '@/features/catalog/lib/use-catalog-availability'
import { useMemo, useState } from 'react'
import { useCatalogSorting } from '@/features/catalog/components/catalog-sorting'
import { CatalogReleaseList } from '@/features/catalog/components/catalog-release-list'
import { FilterSelect } from '@/components/filter-select'
import { Disclosure } from '@/components/ui/disclosure'
import { ResultSorting, ResponseTimeout } from '@/components/result-controls'
import { readResponseSeconds, readResultSorting } from '@/lib/result-preferences'
import { LanguageFilter } from '@/components/language-filter'
import {
  useLanguagePreferences,
  resolvedLanguage,
  browserLanguage,
} from '@/lib/language-preferences'
import { useQuery } from '@tanstack/react-query'
import { Link, useParams } from 'react-router-dom'

import { params } from '@/lib/api'
import { formatAlertEpisode } from '@/lib/notification-types'
import { useReleaseAlerts } from '@/features/catalog/lib/use-release-alerts'
import { isWholeNumberString } from '@/lib/format'
import {
  catalogAPI,
  catalogSearchPath,
  catalogTrendingPath,
  usePublicSearch,
} from '@/features/catalog/lib/public-search'
import { hasVisitorPersonalAnnounces } from '@/features/connections/lib/public-types'
import { routes, visitorRoutes } from '@/app/navigation/routes'
import { useSourceNames } from '@/lib/source-names'
import { useViewSearchParams } from '@/lib/use-view-search-params'
import { useURLPagination } from '@/lib/pagination'
import type { Page } from '@/lib/types'
import type {
  CatalogTitle,
  CatalogRelease,
  CatalogSelection,
} from '@/features/catalog/lib/catalog-search-types'
import { Empty, ErrorNotice, Loading, Pager, ResultCount } from '@/components/common'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'

import { CatalogTitleSummary } from '@/features/catalog/components/catalog-title-summary'

export function CatalogTitlePage({ publicID }: { publicID?: string }) {
  const visitor = usePublicSearch()
  const searchPath = catalogSearchPath(visitor)
  const [preferences, setPreferences] = useLanguagePreferences()
  const language = resolvedLanguage(preferences)
  const titleLanguage = browserLanguage()
  const { id: routeID = '' } = useParams()
  const id = publicID ?? routeID
  const [search, setSearch] = useViewSearchParams()
  const pagination = useURLPagination()
  const sourceName = useSourceNames(!visitor, visitor ? (visitor.info.sources ?? []) : undefined)
  const title = useQuery({
    queryKey: catalogQueryKey(visitor, 'title', id, titleLanguage, search.get('q')),
    queryFn: ({ signal }) =>
      catalogAPI<CatalogTitle>(
        `/catalog/${id}?${params({ language: titleLanguage, q: search.get('q') || '' })}`,
        visitor,
        { signal },
      ),
  })
  const parsePositiveInt = (raw: string | null, fallback: number, min = 0) =>
    isWholeNumberString(raw, min) ? Number(raw) : fallback
  const selection: CatalogSelection =
    title.data?.type === 'tv'
      ? {
          season: parsePositiveInt(search.get('season'), title.data.selection.season ?? 1, 0),
          episode: parsePositiveInt(search.get('episode'), title.data.selection.episode ?? 1, 1),
        }
      : {}
  const discloseSources = !visitor || Boolean(visitor.info.sources)
  const sort =
    !discloseSources && search.get('sort') === 'source'
      ? 'size_desc'
      : search.get('sort') || 'size_desc'
  const sorting = (
    search.has('sorting')
      ? readResultSorting(search.get('sorting'))
      : readResultSorting(
          search.has('sort') && sort !== 'size_desc'
            ? JSON.stringify([
                {
                  field: sort === 'source' ? 'source' : 'published',
                  direction: sort === 'source' ? 'asc' : 'desc',
                },
              ])
            : null,
        )
  ).filter((rule) => discloseSources || rule.field !== 'source')
  const responseSeconds = readResponseSeconds(search.get('response_seconds'))
  const cachedOnly = search.get('cached_only') === 'true'
  const provider = discloseSources ? search.get('provider') || '' : ''
  const seederSort = useCatalogSorting(
    sorting,
    JSON.stringify([id, selection.season, selection.episode]),
    (rules) => filter('sorting', rules.length ? JSON.stringify(rules) : ''),
  )
  const query = params({
    ...selection,
    language,
    language_mode: preferences.mode,
    sort,
    sorting: search.has('sorting') && sorting.length ? JSON.stringify(sorting) : '',
    response_seconds: responseSeconds,
    provider,
    cached_only: String(cachedOnly),
    defer_cache: 'true',
    skip_seeders: seederSort.skipSeeders ? 'true' : undefined,
    confirm_seeders: seederSort.confirmed ? 'true' : undefined,
    limit: pagination.limit,
    offset: pagination.offset,
  })
  const releasesQueryKey = useMemo(
    () => catalogQueryKey(visitor, 'releases', id, query),
    [visitor, id, query],
  )
  const releases = useQuery({
    queryKey: releasesQueryKey,
    queryFn: ({ signal }) =>
      catalogAPI<Page<CatalogRelease>>(`/catalog/${id}/releases?${query}`, visitor, { signal }),
    enabled: Boolean(title.data) && !seederSort.blocked,
  })
  const { items: resolvedItems, serviceErrors } = useCatalogAvailabilityStream({
    workID: id,
    queryKey: releasesQueryKey,
    items: releases.data?.items,
    selection,
    responseSeconds,
    skipSeeders: seederSort.skipSeeders,
    visitor,
  })
  const canAlert = !visitor || (Boolean(visitor.trusted) && Boolean(visitor.info.alerts_enabled))
  const [episodeAlertOpen, setEpisodeAlertOpen] = useState(false)
  const episodeAlertTarget = useMemo<ReleaseAlertTarget | null>(
    () =>
      episodeAlertOpen && title.data
        ? {
            mode: 'create',
            work: title.data,
            season: selection.season,
            episode: selection.episode,
            unavailableNotice: true,
          }
        : null,
    [episodeAlertOpen, title.data, selection.season, selection.episode],
  )
  const episodeAlerts = useReleaseAlerts({
    trusted: Boolean(visitor?.trusted),
    language: titleLanguage,
    enabled: canAlert && title.data?.type === 'tv',
  })
  const activeEpisodeAlert =
    title.data?.type === 'tv'
      ? episodeAlerts.data?.items?.find(
          (item) =>
            item.work_id === title.data!.id &&
            item.season === selection.season &&
            item.episode === selection.episode,
        )
      : undefined
  const noNarrowingFilters = !cachedOnly && !provider && preferences.mode === 'all'
  const canAlertEpisode =
    canAlert &&
    title.data?.type === 'tv' &&
    releases.data?.total === 0 &&
    noNarrowingFilters &&
    selection.season !== undefined &&
    selection.episode !== undefined
  const sourceOptions = [...(title.data?.providers ?? [])].sort((a, b) =>
    sourceName(a).localeCompare(sourceName(b)),
  )
  if (provider && !sourceOptions.includes(provider)) sourceOptions.push(provider)
  function filter(key: string, value: string) {
    const next = new URLSearchParams(search)
    if (key === 'sorting') next.delete('sort')
    value ? next.set(key, value) : next.delete(key)
    next.delete('offset')
    setSearch(next, { flushSync: true, preventScrollReset: true })
  }
  const backFallback =
    visitor && !visitor.info.search_enabled && visitor.info.trending_enabled
      ? { to: catalogTrendingPath(visitor), label: 'Trending' }
      : { to: searchPath, label: 'Search' }
  return (
    <div className="page min-w-0">
      <DetailPageHeader title={title.data?.title || 'Source releases'} back={backFallback} />
      <ErrorNotice
        error={title.error}
        retry={() => void title.refetch()}
        scope={title.data ? 'form' : 'blocking'}
      />
      {title.isPending ? (
        <Loading label="Loading title" />
      ) : (
        title.data && (
          <>
            <CatalogTitleSummary title={title.data} />
            <section aria-label="Source release filters" className="space-y-4">
              {title.data.type === 'tv' && (
                <form
                  key={`${selection.season}:${selection.episode}`}
                  className="flex flex-wrap items-end gap-3"
                  onSubmit={(event) => {
                    event.preventDefault()
                    const data = new FormData(event.currentTarget)
                    const next = new URLSearchParams(search)
                    next.set('season', String(data.get('season')))
                    next.set('episode', String(data.get('episode')))
                    next.delete('offset')
                    setSearch(next, { flushSync: true })
                  }}
                >
                  <div className="field w-24">
                    <Label htmlFor="catalog-season">Season</Label>
                    {title.data.seasons?.length ? (
                      <select
                        id="catalog-season"
                        name="season"
                        className="native-select"
                        defaultValue={selection.season}
                      >
                        {!title.data.seasons.includes(selection.season ?? 1) && (
                          <option value={selection.season}>{selection.season}</option>
                        )}
                        {title.data.seasons.map((season) => (
                          <option key={season} value={season}>
                            {season}
                          </option>
                        ))}
                      </select>
                    ) : (
                      <Input
                        id="catalog-season"
                        name="season"
                        type="number"
                        min={0}
                        max={999}
                        required
                        placeholder="1"
                        defaultValue={selection.season}
                      />
                    )}
                  </div>
                  <div className="field w-24">
                    <Label htmlFor="catalog-episode">Episode</Label>
                    <Input
                      id="catalog-episode"
                      name="episode"
                      type="number"
                      min={1}
                      max={9999}
                      required
                      placeholder="1"
                      defaultValue={selection.episode}
                    />
                  </div>
                  <Button id="catalog-episode-submit" type="submit" variant="outline">
                    <TelevisionIcon aria-hidden="true" />
                    Show episode
                  </Button>
                </form>
              )}

              <Disclosure title="Filters">
                <div className="switch-row">
                  <Label htmlFor="catalog-cached">Cached results only</Label>
                  <Switch
                    id="catalog-cached"
                    checked={cachedOnly}
                    onCheckedChange={(checked) => filter('cached_only', checked ? 'true' : '')}
                  />
                </div>
                <LanguageFilter
                  layout="stacked"
                  value={preferences}
                  sorting={sorting.some((rule) => rule.field === 'language')}
                  onChange={(next) => {
                    setPreferences(next)
                    if (search.has('offset')) filter('offset', '')
                  }}
                />
                <div className="form-grid">
                  {discloseSources && sourceOptions.length > 0 && (
                    <div className="field">
                      <Label htmlFor="release-source">Source</Label>
                      <FilterSelect
                        id="release-source"
                        label="Source"
                        allLabel="All sources"
                        value={provider}
                        onChange={(value) => filter('provider', value)}
                        options={sourceOptions.map((value) => ({
                          value,
                          label: sourceName(value),
                        }))}
                      />
                    </div>
                  )}
                  <ResponseTimeout
                    value={responseSeconds}
                    onChange={(value) => filter('response_seconds', value ? String(value) : '')}
                  />
                </div>
              </Disclosure>
            </section>
            {seederSort.confirmation}
            <ResultSorting
              value={sorting}
              onChange={seederSort.change}
              language
              sources={discloseSources}
              seeders={seederSort.allowed}
            />
            <ErrorNotice error={releases.error} retry={() => void releases.refetch()} />
            {releases.isPending ? (
              <Loading label="Checking source releases" />
            ) : (
              releases.data && (
                <>
                  <ResultCount total={releases.data.total} label="source releases" />
                  {(!visitor || hasVisitorPersonalAnnounces(visitor.info)) &&
                    resolvedItems.some((release) =>
                      release.services.some(
                        (service) =>
                          !service.can_add && ['unknown', 'uncached'].includes(service.state),
                      ),
                    ) && (
                      <p className="notice notice-compact">
                        Private sources without an announce URL allow cached downloads only. Add
                        your announce URL in{' '}
                        <Link
                          className="data-link"
                          to={
                            visitor
                              ? visitorRoutes(visitor.trusted ? '/trusted' : '/public').debrid
                              : routes.debrid.settings
                          }
                        >
                          Debrid settings
                        </Link>{' '}
                        to enable uncached downloads.
                      </p>
                    )}
                  {resolvedItems.length ? (
                    <CatalogReleaseList
                      items={resolvedItems}
                      serviceErrors={serviceErrors}
                      id={id}
                      selection={selection}
                      discloseSources={discloseSources}
                    />
                  ) : (
                    <Empty
                      title={
                        releases.data.total > 0
                          ? 'No releases on this page'
                          : cachedOnly
                            ? 'No cached releases'
                            : 'No source releases'
                      }
                      description={
                        releases.data.total > 0
                          ? 'Use the pagination controls to return to the available releases.'
                          : cachedOnly
                            ? 'No cached versions match these filters. Turn off Cached results only to see other permitted versions.'
                            : visitor && hasVisitorPersonalAnnounces(visitor.info)
                              ? 'No available versions match these filters. Private sources require verified cached files or your own permitted announce URL.'
                              : title.data.type === 'tv'
                                ? 'No releases match this episode and the selected filters. Try another episode or disable the language filter.'
                                : 'No releases match the selected source and language filters. Adjust them to see other versions.'
                      }
                      action={
                        releases.data.total > 0 ? (
                          <Button
                            type="button"
                            variant="outline"
                            onClick={() => pagination.setOffset(0)}
                          >
                            <CaretDoubleLeftIcon aria-hidden="true" />
                            Return to first page
                          </Button>
                        ) : canAlertEpisode ? (
                          <Button
                            type="button"
                            variant="outline"
                            onClick={() => setEpisodeAlertOpen(true)}
                          >
                            <BellIcon aria-hidden="true" />
                            {activeEpisodeAlert
                              ? `Manage alert (${formatAlertEpisode(selection.season, selection.episode)})`
                              : `Set release alert for ${formatAlertEpisode(selection.season, selection.episode)}`}
                          </Button>
                        ) : undefined
                      }
                    />
                  )}
                  <Pager
                    total={releases.data.total}
                    limit={releases.data.limit}
                    offset={releases.data.offset}
                    onChange={pagination.setOffset}
                    busy={releases.isFetching}
                  />
                  {canAlert && title.data.type === 'tv' && (
                    <ReleaseAlertDialog
                      open={episodeAlertOpen}
                      onOpenChange={setEpisodeAlertOpen}
                      target={episodeAlertTarget}
                      trusted={Boolean(visitor?.trusted)}
                      trustedSources={visitor?.info.sources}
                      existingAlerts={episodeAlerts.data?.items ?? undefined}
                    />
                  )}
                </>
              )
            )}
          </>
        )
      )}
    </div>
  )
}
