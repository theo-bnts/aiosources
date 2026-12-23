import { DetailPageHeader } from '@/app/navigation/detail-page-header'
import { QUERY_KEYS } from '@/lib/query-keys'
import { InfoTip } from '@/components/ui/info-tip'
import { PlugsConnectedIcon } from '@phosphor-icons/react'

import {
  ClearFiltersButton,
  ErrorNotice,
  ListEmpty,
  Loading,
  Pager,
  ResultCount,
} from '@/components/common'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { Link, useParams } from 'react-router-dom'
import { cn } from '@/lib/utils'

import { api } from '@/lib/api'
import { useSourceNames } from '@/lib/source-names'
import type { Page, RawRecord, Torrent } from '@/lib/types'
import { useDate, number } from '@/lib/format'
import { resetListView } from '@/lib/list-view'
import { useURLPagination } from '@/lib/pagination'
import { useViewSearchParams } from '@/lib/use-view-search-params'
import { routes, runDetailPath } from '@/app/navigation/routes'
import { Button } from '@/components/ui/button'
import { CodeEditor } from '@/components/lazy-code-editor'
import { TorrentSearchForm } from '@/features/sources/components/torrent-filters'
import { TorrentTable } from '@/features/sources/components/torrent-history'
import {
  readTorrentFilters,
  torrentFilterParams,
  type TorrentFilters,
} from '@/features/sources/lib/search-types'
import { decodeSearchJSON, exactJSON } from '@/features/sources/lib/search-json'

export function TorrentsPage() {
  const [search, setSearch] = useViewSearchParams()
  const filters = readTorrentFilters(search)
  const filterKey = torrentFilterParams(filters).toString()
  const explicitLimit = search.get('limit')
  const pagination = useURLPagination()
  const { limit, offset } = pagination
  const query = torrentFilterParams(filters)
  query.set('limit', String(limit))
  query.set('offset', String(offset))
  const torrents = useQuery({
    queryKey: [...QUERY_KEYS.torrents, query.toString()],
    queryFn: ({ signal }) =>
      api<Page<Torrent>>(`/torrents?${query}`, { signal }, decodeSearchJSON<Page<Torrent>>),
    placeholderData: keepPreviousData,
  })
  const hasFilters = Object.entries(filters).some(([key, value]) =>
    key === 'sort' ? value !== 'recent' : Array.isArray(value) ? value.length > 0 : Boolean(value),
  )
  function applyFilters(nextFilters: TorrentFilters) {
    const next = torrentFilterParams(nextFilters)
    if (explicitLimit) next.set('limit', explicitLimit)
    // Commit the applied form before accepting a new draft. A delayed navigation
    // must not replace text entered while the previous results are still loading.
    setSearch(next, { flushSync: true })
  }
  return (
    <div className="page">
      <TorrentSearchForm key={filterKey} filters={filters} onApply={applyFilters} />
      <ErrorNotice error={torrents.error} retry={() => void torrents.refetch()} />
      {torrents.isPending ? (
        <Loading label="Searching published occurrences" />
      ) : (
        torrents.data && (
          <div
            className={cn(
              'space-y-7 transition-opacity duration-150',
              torrents.isPlaceholderData && torrents.isFetching && 'opacity-70',
            )}
          >
            <ResultCount total={torrents.data.total} label="torrents" />
            {torrents.data.items?.length ? (
              <TorrentTable items={torrents.data.items} />
            ) : (
              <ListEmpty
                title={offset ? 'No torrents on this page' : 'No torrents in this view'}
                description="Import torrents from a source to search them here. Previews do not add published torrents."
                filtered={hasFilters}
                offset={offset}
                onFirstPage={() => setSearch(resetListView(search))}
                action={
                  hasFilters ? (
                    <ClearFiltersButton onClear={() => applyFilters({})} />
                  ) : (
                    <Button variant="outline" asChild>
                      <Link to={routes.sources.indexers.torrents.settings}>
                        <PlugsConnectedIcon aria-hidden="true" />
                        Choose a source
                      </Link>
                    </Button>
                  )
                }
              />
            )}
            <Pager
              total={torrents.data.total}
              limit={torrents.data.limit}
              offset={torrents.data.offset}
              busy={torrents.isFetching}
              onChange={pagination.setOffset}
            />
          </div>
        )
      )}
    </div>
  )
}

export function RawDetailPage() {
  const sourceName = useSourceNames()
  const date = useDate()
  const { id = '' } = useParams()
  const detail = useQuery({
    queryKey: QUERY_KEYS.rawRecord(id),
    queryFn: ({ signal }) =>
      api<RawRecord>(`/raw/${encodeURIComponent(id)}`, { signal }, decodeSearchJSON<RawRecord>),
  })
  if (detail.isPending)
    return (
      <div className="page">
        <Loading />
      </div>
    )
  if (!detail.data)
    return (
      <div className="page">
        <DetailPageHeader
          title="Processed record"
          back={{ to: routes.sources.indexers.torrents.history, label: 'Torrent history' }}
        />
        <ErrorNotice error={detail.error} retry={() => void detail.refetch()} scope="blocking" />
      </div>
    )
  const record = detail.data
  return (
    <div className="page">
      <DetailPageHeader
        title={`Processed record #${record.id}`}
        description={`${sourceName(record.provider_id)} · ${record.source_id || 'Source ID missing'}`}
        back={{
          to: `${runDetailPath(record.run_id)}?tab=raw`,
          label: 'Processed records',
        }}
      />
      <ErrorNotice error={detail.error} retry={() => void detail.refetch()} />
      {record.error && <ErrorNotice error={new Error(record.error)} />}
      {record.auxiliary && (
        <div className="notice flex flex-wrap items-center gap-1.5">
          <p>Metadata update.</p>
          <InfoTip label="Metadata update">
            Metadata update record. It preserves processing history and does not represent an
            additional torrent.
          </InfoTip>
        </div>
      )}
      {record.ignored && <p className="notice">Ignored for publication.</p>}
      <dl className="grid gap-5 border-y border-border py-5 text-sm sm:grid-cols-3">
        <div>
          <dt className="text-xs text-muted-foreground">Received format</dt>
          <dd className="mono mt-2 break-all">{record.content_type || 'Not specified'}</dd>
        </div>
        <div>
          <dt className="text-xs text-muted-foreground">Observed</dt>
          <dd className="mt-2">{date(record.created_at)}</dd>
        </div>
        <div>
          <dt className="text-xs text-muted-foreground">Source page</dt>
          <dd className="mt-2">
            {record.page_id > 0 ? `Page ${number(record.page)}` : 'Unavailable'}
          </dd>
        </div>
      </dl>
      {record.fields == null || Object.keys(record.fields).length === 0 ? (
        <div className="notice flex flex-wrap items-center gap-1.5">
          <p>No parsed fields are stored with this record.</p>
          <InfoTip label="Stored fields">
            Updates, (Re)builds and source details keep fields in the catalog or private (Re)build
            staging, not duplicate snapshots here. Preview keeps its parsed sample here without
            publication.
          </InfoTip>
        </div>
      ) : (
        <CodeEditor
          value={exactJSON(record.fields)}
          language="json"
          label="Interpreted fields"
          help="Missing values are not replaced by zero."
          height="460px"
          readOnly
        />
      )}
    </div>
  )
}
