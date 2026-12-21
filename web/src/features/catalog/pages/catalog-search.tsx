import { DetailPageHeader } from '@/app/navigation/detail-page-header'
import { catalogQueryKey } from '@/lib/query-keys'
import {
  BellIcon,
  CaretDoubleLeftIcon,
  DownloadSimpleIcon,
  ListChecksIcon,
  MagnifyingGlassIcon,
  TelevisionIcon,
  TrendUpIcon,
} from '@phosphor-icons/react'
import { CatalogCover } from '@/features/catalog/components/catalog-cover'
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
  catalogSubtypeLabel,
} from '@/lib/catalog-cards'
import { useBrowserPreferences } from '@/lib/browser-preferences'
import { useCatalogSearch } from '@/features/catalog/lib/use-catalog-search'
import { useCatalogAvailabilityStream } from '@/features/catalog/lib/use-catalog-availability'
import { useLayoutEffect, useMemo, useRef, useState } from 'react'
import { useCatalogSorting } from '@/features/catalog/components/catalog-sorting'
import { CatalogReleaseList } from '@/features/catalog/components/catalog-release-list'
import { FilterSelect } from '@/components/filter-select'
import { catalogMediaTypes } from '@/features/connections/lib/connection-options'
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
import { isWholeNumberString, number } from '@/lib/format'
import {
  catalogAPI,
  catalogSearchPath,
  catalogTorrentsPath,
  catalogTrendingPath,
  usePublicSearch,
} from '@/features/catalog/lib/public-search'
import { hasVisitorPersonalAnnounces } from '@/features/connections/lib/public-types'
import { routes, visitorRoutes } from '@/app/navigation/routes'
import { useSourceNames } from '@/lib/source-names'
import { useListViewState } from '@/app/navigation/detail-navigation'
import { useViewSearchParams } from '@/lib/use-view-search-params'
import { useURLPagination } from '@/lib/pagination'
import type { Page } from '@/lib/types'
import type {
  CatalogTitle,
  CatalogRelease,
  CatalogSelection,
} from '@/features/catalog/lib/catalog-search-types'
import {
  ClearFiltersButton,
  Empty,
  ErrorNotice,
  Loading,
  Pager,
  ResultCount,
} from '@/components/common'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'

const softwarePlatformLabels: Record<string, string> = {
  windows: 'Windows',
  macos: 'macOS',
  linux: 'Linux',
  android: 'Android',
  ios: 'iOS',
}

function TitleDetails({ title, compact = true }: { title: CatalogTitle; compact?: boolean }) {
  const parts = [
    catalogSubtypeLabel(title),
    title.vendor,
    title.software_platforms?.length
      ? title.software_platforms.map((p) => softwarePlatformLabels[p] ?? p).join(', ')
      : null,
    title.latest_version && !compact ? `v${title.latest_version.replace(/^v/i, '')}` : null,
    title.license && !compact ? title.license : null,
    title.platforms?.length ? title.platforms.map((p) => p.name).join(', ') : null,
    title.authors?.length ? title.authors.join(', ') : null,
    title.artists?.length ? title.artists.join(', ') : null,
    title.years.length > 0 ? title.years.join(', ') : null,
    title.labels?.length && !compact ? title.labels.slice(0, 3).join(', ') : null,
    title.imdb,
  ].filter(Boolean)
  return <p className={`help break-words ${compact ? 'line-clamp-3' : ''}`}>{parts.join(' · ')}</p>
}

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
  const activeAlertsByWork = useMemo(
    () => new Set((alertsQuery.data?.items ?? []).map((item) => item.work_id)),
    [alertsQuery.data],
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
  function toggleUnavailable(enabled: boolean) {
    const next = new URLSearchParams(search)
    const trimmed = draftQueryRef.current.trim()
    if (trimmed.length >= 2) next.set('q', trimmed)
    if (enabled) next.set('unavailable', 'true')
    else next.delete('unavailable')
    setSearch(next, { flushSync: true })
  }
  return (
    <div className="min-w-0 space-y-6">
      <form
        className="filter-panel space-y-4"
        onSubmit={(event) => {
          event.preventDefault()
          const data = new FormData(event.currentTarget)
          const next = new URLSearchParams()
          const trimmed = String(data.get('q') || '').trim()
          draftQueryRef.current = trimmed
          next.set('q', trimmed)
          if (data.get('type')) next.set('type', String(data.get('type')))
          if (data.get('year')) next.set('year', String(data.get('year')))
          if (includeUnavailable) next.set('unavailable', 'true')
          setSearch(next, { flushSync: true })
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
        <Disclosure title="Filters">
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
                onCheckedChange={toggleUnavailable}
              />
            </div>
          )}
        </Disclosure>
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
            <ResultCount total={query.total} label="titles" />
            <p
              className="help"
              role="status"
              aria-label="Category search progress"
              data-search-complete={query.complete}
              title={query.categoryStatus}
            >
              · {query.completedCategories}/{query.totalCategories}{' '}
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
                    const alertActive = unavailable && activeAlertsByWork.has(title.id)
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
          existingAlerts={alertsQuery.data?.items ?? undefined}
        />
      )}
    </div>
  )
}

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
  const resolvedItems = useCatalogAvailabilityStream({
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
            <div className="flex min-w-0 items-start gap-4">
              <CatalogCover
                src={title.data.cover}
                book={title.data.type === 'book'}
                game={title.data.type === 'game'}
                software={title.data.type === 'software'}
                music={title.data.type === 'music'}
                large
              />
              <div className="min-w-0 space-y-2">
                <TitleDetails title={title.data} compact={false} />
                {title.data.type === 'software' && title.data.description && (
                  <p className="text-sm text-muted-foreground">{title.data.description}</p>
                )}
                {title.data.type === 'software' &&
                  (title.data.winget_id || title.data.homebrew_cask || title.data.nvd_cpe) && (
                    <div className="flex flex-wrap gap-x-4 gap-y-1">
                      {title.data.winget_id &&
                        /^[A-Za-z0-9][A-Za-z0-9._+-]{0,127}\.[A-Za-z0-9][A-Za-z0-9._+-]{0,127}$/.test(
                          title.data.winget_id,
                        ) &&
                        !title.data.winget_id.includes('..') && (
                          <a
                            className="data-link text-sm"
                            href={`https://github.com/microsoft/winget-pkgs/tree/master/manifests/${title.data.winget_id[0].toLowerCase()}/${title.data.winget_id.split('.').map(encodeURIComponent).join('/')}`}
                            target="_blank"
                            rel="noopener noreferrer"
                          >
                            View on WinGet
                          </a>
                        )}
                      {title.data.homebrew_cask &&
                        /^[a-z0-9][a-z0-9@+._-]{0,127}$/.test(title.data.homebrew_cask) &&
                        !title.data.homebrew_cask.includes('..') && (
                          <a
                            className="data-link text-sm"
                            href={`https://formulae.brew.sh/cask/${encodeURIComponent(title.data.homebrew_cask)}`}
                            target="_blank"
                            rel="noopener noreferrer"
                          >
                            View on Homebrew
                          </a>
                        )}
                      {title.data.nvd_cpe &&
                        /^cpe:2\.3:[ao]:[a-z0-9][a-z0-9._+-]{0,127}:[a-z0-9][a-z0-9._+-]{0,127}$/.test(
                          title.data.nvd_cpe,
                        ) && (
                          <a
                            className="data-link text-sm"
                            href={`https://nvd.nist.gov/products/cpe/search/results?namingFormat=2.3&keyword=${encodeURIComponent(title.data.nvd_cpe)}`}
                            target="_blank"
                            rel="noopener noreferrer"
                          >
                            View on NVD CPE
                          </a>
                        )}
                    </div>
                  )}
                {title.data.openlibrary && /^OL[1-9][0-9]*[MW]$/.test(title.data.openlibrary) && (
                  <a
                    className="data-link text-sm"
                    href={`https://openlibrary.org/${title.data.openlibrary.endsWith('M') ? 'books' : 'works'}/${title.data.openlibrary}`}
                    target="_blank"
                    rel="noopener noreferrer"
                  >
                    View on Open Library
                  </a>
                )}
                {title.data.musicbrainz &&
                  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/.test(
                    title.data.musicbrainz,
                  ) && (
                    <div className="flex flex-wrap gap-x-4 gap-y-1">
                      <a
                        className="data-link text-sm"
                        href={`https://musicbrainz.org/release-group/${title.data.musicbrainz}`}
                        target="_blank"
                        rel="noopener noreferrer"
                      >
                        View on MusicBrainz
                      </a>
                      {title.data.discogs_ids?.[0] &&
                        /^(?:master|release):[1-9][0-9]*$/.test(title.data.discogs_ids[0]) && (
                          <a
                            className="data-link text-sm"
                            href={`https://www.discogs.com/${title.data.discogs_ids[0].replace(':', '/')}`}
                            target="_blank"
                            rel="noopener noreferrer"
                          >
                            View on Discogs
                          </a>
                        )}
                      {title.data.wikidata_id && /^Q[1-9][0-9]*$/.test(title.data.wikidata_id) && (
                        <a
                          className="data-link text-sm"
                          href={`https://www.wikidata.org/wiki/${title.data.wikidata_id}`}
                          target="_blank"
                          rel="noopener noreferrer"
                        >
                          View on Wikidata
                        </a>
                      )}
                    </div>
                  )}
              </div>
            </div>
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
