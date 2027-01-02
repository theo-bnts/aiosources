import { FiltersDisclosure } from '@/components/filters-disclosure'
import { catalogQueryKey } from '@/lib/query-keys'
import { useProviders } from '@/lib/use-shared-queries'
import { useMemo, useRef } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import {
  CaretDoubleLeftIcon,
  GearSixIcon,
  MagnifyingGlassIcon,
  TrendUpIcon,
} from '@phosphor-icons/react'
import { cn } from '@/lib/utils'
import { params } from '@/lib/api'
import {
  catalogAPI,
  catalogSearchPath,
  catalogTrendingPath,
  usePublicSearch,
} from '@/features/catalog/lib/public-search'
import { routes } from '@/app/navigation/routes'
import { useViewSearchParams } from '@/lib/use-view-search-params'
import { useURLPagination } from '@/lib/pagination'
import { browserLanguage } from '@/lib/language-preferences'
import { readResponseSeconds, readResultSorting } from '@/lib/result-preferences'
import { keepReleasePage } from '@/features/catalog/lib/catalog-availability'
import { useCatalogAvailabilityStream } from '@/features/catalog/lib/use-catalog-availability'
import type { CatalogRelease } from '@/features/catalog/lib/catalog-search-types'
import type { Page } from '@/lib/types'
import { useCatalogSorting } from '@/features/catalog/components/catalog-sorting'
import { CatalogReleaseList } from '@/features/catalog/components/catalog-release-list'
import { torrentMediaTypes } from '@/features/connections/lib/connection-options'
import { FilterSelect } from '@/components/filter-select'
import { SourceMultiSelect } from '@/components/source-multi-select'
import { ResultSorting, ResponseTimeoutFilter } from '@/components/result-controls'
import {
  ClearFiltersButton,
  Empty,
  ErrorNotice,
  Loading,
  Pager,
  ResultCount,
} from '@/components/common'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { Button } from '@/components/ui/button'

export function CatalogTorrentsPage() {
  const visitor = usePublicSearch()
  const searchPath = catalogSearchPath(visitor)
  const trendingPath = catalogTrendingPath(visitor)
  const [search, setSearch] = useViewSearchParams()
  const pagination = useURLPagination()
  const q = search.get('q') || ''
  const kind = search.get('type') || ''
  const discloseSources = !visitor || Boolean(visitor.info.sources)
  const providers = discloseSources ? (search.get('provider') || '').split(',').filter(Boolean) : []
  const cachedOnly = search.get('cached_only') === 'true'
  const sorting = readResultSorting(search.get('sorting')).filter(
    (rule) => rule.field !== 'language' && (discloseSources || rule.field !== 'source'),
  )
  const responseSeconds = readResponseSeconds(search.get('response_seconds'))
  const sources = useProviders(!visitor)
  const sourceOptions = visitor
    ? (visitor.info.sources ?? []).map((source) => ({ value: source.id, label: source.name }))
    : (sources.data?.items ?? []).map((source) => ({ value: source.id, label: source.name }))
  const seederSort = useCatalogSorting(sorting, q, (rules) =>
    filter('sorting', rules.length ? JSON.stringify(rules) : ''),
  )
  const queryParams = params({
    q,
    type: kind,
    provider: providers.join(','),
    cached_only: String(cachedOnly),
    defer_cache: 'true',
    skip_seeders: seederSort.skipSeeders ? 'true' : undefined,
    confirm_seeders: seederSort.confirmed ? 'true' : undefined,
    sorting: sorting.length ? JSON.stringify(sorting) : '',
    response_seconds: responseSeconds,
    language: browserLanguage(),
    limit: pagination.limit,
    offset: pagination.offset,
  })
  const torrentsQueryKey = useMemo(
    () => catalogQueryKey(visitor, 'torrents', queryParams),
    [visitor, queryParams],
  )
  const query = useQuery({
    queryKey: torrentsQueryKey,
    enabled: q.trim().length >= 2 && !seederSort.blocked,
    queryFn: ({ signal }) =>
      catalogAPI<Page<CatalogRelease>>(`/catalog/torrents?${queryParams}`, visitor, { signal }),
    placeholderData: (previous) => keepReleasePage(previous, seederSort.skipSeeders),
  })
  const { items: resolvedItems, serviceErrors } = useCatalogAvailabilityStream({
    workID: 'torrents',
    queryKey: torrentsQueryKey,
    items: query.data?.items,
    responseSeconds,
    skipSeeders: seederSort.skipSeeders,
    visitor,
    isPlaceholderData: query.isPlaceholderData,
  })
  const formRef = useRef<HTMLFormElement>(null)
  function draftQuery() {
    if (!formRef.current) return q
    const draft = String(new FormData(formRef.current).get('q') || '').trim()
    return draft.length === 1 ? q : draft
  }
  function filter(key: string, value: string) {
    const next = new URLSearchParams(search)
    if (key !== 'q') {
      const draft = draftQuery()
      if (draft) next.set('q', draft)
      else next.delete('q')
    }
    value ? next.set(key, value) : next.delete(key)
    next.delete('offset')
    setSearch(next, { flushSync: true, preventScrollReset: true })
  }
  return (
    <div className="min-w-0 space-y-6">
      <form
        ref={formRef}
        className="filter-panel space-y-4"
        onSubmit={(event) => {
          event.preventDefault()
          const data = new FormData(event.currentTarget)
          filter('q', String(data.get('q') || '').trim())
        }}
      >
        <div className="field">
          <Label htmlFor="direct-torrent-query">Title or info hash</Label>
          <Input
            key={q}
            id="direct-torrent-query"
            name="q"
            type="search"
            defaultValue={q}
            minLength={2}
            maxLength={500}
            required
            placeholder="Search torrent titles or info hashes"
          />
        </div>
        <FiltersDisclosure
          active={[kind, providers.length > 0, responseSeconds, cachedOnly].filter(Boolean).length}
        >
          <div className="form-grid">
            <div className="field">
              <Label
                htmlFor="direct-torrent-type"
                help="Torrents keep the type found during identification, even when no title matches. Unknown type includes those not identified yet."
              >
                Type
              </Label>
              <FilterSelect
                id="direct-torrent-type"
                label="Type"
                allLabel="All media"
                value={kind}
                onChange={(value) => filter('type', value)}
                options={torrentMediaTypes}
                selectGroups
              />
            </div>
            {discloseSources && (
              <div className="field">
                <Label htmlFor="direct-torrent-sources">Sources</Label>
                <SourceMultiSelect
                  id="direct-torrent-sources"
                  value={providers}
                  options={sourceOptions}
                  onChange={(value) => filter('provider', value.join(','))}
                />
              </div>
            )}
            <ResponseTimeoutFilter
              value={responseSeconds}
              onChange={(value) => filter('response_seconds', value ? String(value) : '')}
            />
          </div>
          <div className="switch-row">
            <Label htmlFor="direct-torrent-cached">Cached results only</Label>
            <Switch
              id="direct-torrent-cached"
              checked={cachedOnly}
              onCheckedChange={(checked) => filter('cached_only', checked ? 'true' : '')}
            />
          </div>
        </FiltersDisclosure>
        <div className="flex flex-wrap gap-2">
          <Button id="direct-torrent-submit" type="submit">
            <MagnifyingGlassIcon aria-hidden="true" />
            Search
          </Button>
          <ClearFiltersButton
            onClear={() => setSearch(new URLSearchParams(), { flushSync: true })}
          />
        </div>
      </form>
      {seederSort.confirmation}
      <ResultSorting
        value={sorting}
        onChange={(rules) => seederSort.change(rules, draftQuery())}
        sources={discloseSources}
        seeders={seederSort.allowed}
      />
      <ErrorNotice error={query.error} retry={() => void query.refetch()} />
      {!visitor && <ErrorNotice error={sources.error} retry={() => void sources.refetch()} />}
      {q.trim().length < 2 ? (
        <Empty
          title="Find a torrent"
          description="Enter a title or info hash to search published source releases directly."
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
      ) : query.isPending ? (
        <Loading label="Searching torrents" />
      ) : (
        query.data && (
          <div
            className={cn(
              'space-y-7 transition-opacity duration-150',
              query.isPlaceholderData && query.isFetching && 'opacity-70',
            )}
          >
            <ResultCount total={query.data.total} label="torrents" />
            {resolvedItems.length ? (
              <CatalogReleaseList
                items={resolvedItems}
                serviceErrors={serviceErrors}
                id="torrents"
                discloseSources={discloseSources}
              />
            ) : (
              <Empty
                title={query.data.total > 0 ? 'No torrents on this page' : 'No matching torrents'}
                description={
                  query.data.total > 0
                    ? 'Use the pagination controls to return to the available torrents.'
                    : visitor
                      ? 'No available source releases match this search and your permitted filters.'
                      : 'No published source releases match this search. Adjust the query or filters.'
                }
                action={
                  query.data.total > 0 ? (
                    <Button type="button" variant="outline" onClick={() => pagination.setOffset(0)}>
                      <CaretDoubleLeftIcon aria-hidden="true" />
                      Return to first page
                    </Button>
                  ) : (
                    <div className="flex flex-wrap gap-2">
                      <Button asChild variant="outline">
                        <Link to={q ? `${searchPath}?${params({ q })}` : searchPath}>
                          <MagnifyingGlassIcon aria-hidden="true" />
                          Search titles
                        </Link>
                      </Button>
                      {!visitor && (
                        <Button asChild variant="outline">
                          <Link to={routes.sources.indexers.torrents.settings}>
                            <GearSixIcon aria-hidden="true" />
                            Open source settings
                          </Link>
                        </Button>
                      )}
                    </div>
                  )
                }
              />
            )}
            <Pager
              total={query.data.total}
              limit={query.data.limit}
              offset={query.data.offset}
              onChange={pagination.setOffset}
              busy={query.isFetching}
            />
          </div>
        )
      )}
    </div>
  )
}
