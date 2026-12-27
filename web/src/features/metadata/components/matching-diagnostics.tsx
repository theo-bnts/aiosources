import { FiltersDisclosure } from '@/components/filters-disclosure'
import { QUERY_KEYS } from '@/lib/query-keys'
import { useProviders } from '@/lib/use-shared-queries'
import { MagnifyingGlassIcon, ListChecksIcon, PlugsConnectedIcon } from '@phosphor-icons/react'
import { Link } from 'react-router'
import { routes } from '@/app/navigation/routes'
import { FilterSelect } from '@/components/filter-select'
import { compareListNames } from '@/lib/list-view'
import {
  ResultCount,
  ClearFiltersButton,
  ListEmpty,
  ErrorNotice,
  Loading,
  Pager,
} from '@/components/common'
import { useState } from 'react'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { cn } from '@/lib/utils'
import { OccurrenceLink } from '@/app/navigation/occurrence-navigation'
import { api, AUTO_REFRESH_INTERVAL, params } from '@/lib/api'
import { catalogPrimaryYear, catalogSubtypeLabel } from '@/lib/catalog-cards'
import { browserLanguage } from '@/lib/language-preferences'
import { useMediaQuery } from '@/lib/use-media-query'
import { useSourceNames } from '@/lib/source-names'
import type { MatchDiagnostic } from '@/features/metadata/lib/types'
import type { Page } from '@/lib/types'
import { useURLPagination } from '@/lib/pagination'
import { useViewSearchParams } from '@/lib/use-view-search-params'
import { useDate } from '@/lib/format'
import { identificationResults } from '@/features/metadata/lib/identification'
import { matchingReasons } from '@/features/metadata/lib/matching-reasons'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Button } from '@/components/ui/button'
import { Badge } from '@/components/ui/badge'
import { IdentificationReview } from '@/features/metadata/components/identification-review'
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from '@/components/ui/table'

function IdentifiedTitle({ item }: { item: MatchDiagnostic }) {
  if (!item.work_type) return null
  return (
    <p className="mt-1 break-words text-sm">
      Identified as {item.work_title} ·{' '}
      {[catalogSubtypeLabel({ type: item.work_type }), catalogPrimaryYear(item.work_years)]
        .filter(Boolean)
        .join(' · ')}
    </p>
  )
}

export function MatchingDiagnostics() {
  const sourceName = useSourceNames()
  const language = browserLanguage()
  const isDesktop = useMediaQuery('(min-width: 768px)')
  const [reviewing, setReviewing] = useState<MatchDiagnostic | null>(null)
  const [search, setSearch] = useViewSearchParams()
  const status = search.get('match_status') || 'all'
  const provider = search.get('match_provider') ?? ''
  const q = search.get('match_q') ?? ''
  const pagination = useURLPagination({ limitKey: 'match_limit', offsetKey: 'match_offset' })
  const { limit, offset } = pagination
  const date = useDate()
  const providers = useProviders()
  const records = useQuery({
    queryKey: [...QUERY_KEYS.matchingDiagnostics, { status, provider, q, limit, offset, language }],
    queryFn: ({ signal }) =>
      api<Page<MatchDiagnostic>>(
        `/aiosources/matches?${params({ status: status === 'all' ? '' : status, provider, q, limit, offset, language })}`,
        { signal },
      ),
    refetchInterval: AUTO_REFRESH_INTERVAL,
    placeholderData: keepPreviousData,
  })
  function filter(patch: Record<string, string>) {
    const next = new URLSearchParams(search)
    next.delete('match_offset')
    for (const [key, value] of Object.entries(patch))
      value ? next.set(key, value) : next.delete(key)
    setSearch(next, { flushSync: true })
  }
  return (
    <div className="page" id="matching-results">
      <form
        key={`${status}:${provider}:${q}`}
        className="filter-panel space-y-4"
        aria-label="Identification filters"
        onSubmit={(event) => {
          event.preventDefault()
          const values = new FormData(event.currentTarget)
          filter({
            match_q: String(values.get('q') ?? '').trim(),
            match_status: String(values.get('status') || 'all'),
            match_provider: String(values.get('provider') ?? ''),
          })
        }}
      >
        <div className="field min-w-0">
          <Label htmlFor="matching-search">Title, source ID or info hash</Label>
          <Input
            id="matching-search"
            name="q"
            defaultValue={q}
            placeholder="Search title fragments, source IDs or info hashes"
          />
        </div>
        <FiltersDisclosure active={[status !== 'all', provider].filter(Boolean).length}>
          <div className="form-grid">
            <div className="field min-w-0">
              <Label htmlFor="matching-status">Identification result</Label>
              <FilterSelect
                id="matching-status"
                name="status"
                label="Identification result"
                allLabel="All results"
                defaultValue={status === 'all' ? '' : status}
                options={Object.entries(identificationResults).map(([value, { label }]) => ({
                  value,
                  label,
                }))}
              />
            </div>
            <div className="field min-w-0">
              <Label htmlFor="matching-source">Source</Label>
              <FilterSelect
                id="matching-source"
                name="provider"
                label="Source"
                allLabel="All sources"
                defaultValue={provider}
                options={[...(providers.data?.items ?? [])]
                  .sort(compareListNames)
                  .map((item) => ({ value: item.id, label: item.name || item.id }))}
              />
            </div>
          </div>
        </FiltersDisclosure>
        <div className="flex flex-wrap gap-2">
          <Button id="matching-submit" type="submit">
            <MagnifyingGlassIcon aria-hidden="true" />
            Search
          </Button>
          <ClearFiltersButton
            onClear={() => filter({ match_status: 'all', match_provider: '', match_q: '' })}
          />
        </div>
      </form>
      <ErrorNotice
        error={records.error ?? providers.error}
        retry={() => {
          void records.refetch()
          void providers.refetch()
        }}
      />
      {records.isPending ? (
        <Loading />
      ) : (
        records.data && (
          <div
            className={cn(
              'space-y-7 transition-opacity duration-150',
              records.isPlaceholderData && records.isFetching && 'opacity-70',
            )}
          >
            <ResultCount total={records.data.total} label="torrents" />
            {records.data.items?.length ? (
              !isDesktop ? (
                <div role="list" aria-label="Identification results" className="space-y-3">
                  {records.data.items?.map((item) => (
                    <article
                      role="listitem"
                      key={item.occurrence_id}
                      className="glass-surface space-y-3 rounded-2xl p-4"
                    >
                      <div className="min-w-0">
                        <OccurrenceLink
                          className="data-link break-words font-medium"
                          occurrenceId={item.occurrence_id}
                        >
                          {item.title || item.source_id}
                        </OccurrenceLink>
                        <p className="help mt-1 break-words">
                          {sourceName(item.provider_id)} · {item.source_id}
                        </p>
                        <IdentifiedTitle item={item} />
                      </div>
                      <p className="text-sm font-medium">
                        <Badge variant={identificationResults[item.status].variant}>
                          {identificationResults[item.status].label}
                        </Badge>
                        {item.imdb && <span className="mono ml-2">{item.imdb}</span>}
                      </p>
                      <p className="help">
                        {matchingReasons[item.reason] ??
                          'Review the source information, then run identification again.'}
                      </p>
                      <p className="text-xs text-muted-foreground">
                        Last identified: {item.updated_at ? date(item.updated_at) : 'Not current'}
                      </p>
                      <Button
                        size="sm"
                        variant="outline"
                        onClick={() => setReviewing(item)}
                        aria-label={`Review ${item.title || item.source_id}`}
                      >
                        <ListChecksIcon aria-hidden="true" />
                        Review
                      </Button>
                    </article>
                  ))}
                </div>
              ) : (
                <div className="table-frame">
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead>Torrent / source</TableHead>
                        <TableHead>Result</TableHead>
                        <TableHead>Explanation</TableHead>
                        <TableHead>Last identified</TableHead>
                        <TableHead>
                          <span className="sr-only">Review</span>
                        </TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {records.data.items?.map((item) => (
                        <TableRow key={item.occurrence_id}>
                          <TableCell className="min-w-48 max-w-md whitespace-normal break-words">
                            <OccurrenceLink
                              className="data-link font-medium"
                              occurrenceId={item.occurrence_id}
                            >
                              {item.title || item.source_id}
                            </OccurrenceLink>
                            <p className="help mt-1">
                              {sourceName(item.provider_id)} · {item.source_id}
                            </p>
                            <IdentifiedTitle item={item} />
                          </TableCell>
                          <TableCell className="whitespace-normal">
                            <Badge variant={identificationResults[item.status].variant}>
                              {identificationResults[item.status].label}
                            </Badge>
                            {item.imdb && <p className="mono mt-1">{item.imdb}</p>}
                          </TableCell>
                          <TableCell className="min-w-64 max-w-xl whitespace-normal">
                            {matchingReasons[item.reason] ??
                              'Review the source information, then run identification again.'}
                          </TableCell>
                          <TableCell className="text-xs text-muted-foreground">
                            {item.updated_at ? date(item.updated_at) : 'Not current'}
                          </TableCell>
                          <TableCell>
                            <Button
                              variant="outline"
                              size="sm"
                              onClick={() => setReviewing(item)}
                              aria-label={`Review ${item.title || item.source_id}`}
                            >
                              <ListChecksIcon aria-hidden="true" />
                              Review
                            </Button>
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </div>
              )
            ) : (
              <ListEmpty
                title="No torrents in this view"
                description="Choose another result or source, or clear the search. Newly imported torrents appear as awaiting identification."
                filtered={status !== 'all' || Boolean(provider || q)}
                offset={offset}
                onFirstPage={() => pagination.setOffset(0)}
                action={
                  status === 'all' && !provider && !q ? (
                    <Button asChild variant="outline">
                      <Link to={routes.sources.indexers.torrents.settings}>
                        <PlugsConnectedIcon aria-hidden="true" />
                        Open source settings
                      </Link>
                    </Button>
                  ) : undefined
                }
              />
            )}
            <Pager
              total={records.data.total}
              limit={records.data.limit}
              offset={offset}
              onChange={pagination.setOffset}
              busy={records.isFetching}
            />
          </div>
        )
      )}
      {reviewing && (
        <IdentificationReview
          key={reviewing.occurrence_id}
          item={reviewing}
          onClose={() => setReviewing(null)}
        />
      )}
    </div>
  )
}
