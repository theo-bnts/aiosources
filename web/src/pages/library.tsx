import { InfoTip } from '@/components/ui/info-tip'
import {
  ArrowRightIcon,
  DownloadSimpleIcon,
  FileTextIcon,
  ListBulletsIcon,
  PlugsConnectedIcon,
} from '@phosphor-icons/react'

import {
  ClearFiltersButton,
  ErrorNotice,
  ListEmpty,
  Loading,
  PageHeader,
  Pager,
  ResultCount,
} from '@/components/common'
import { useEffect } from 'react'
import { keepPreviousData, useMutation, useQuery } from '@tanstack/react-query'
import { Link, useParams } from 'react-router-dom'
import { cn } from '@/lib/utils'

import { api, ApiError, AUTO_REFRESH_INTERVAL, downloadBytes, rawPage } from '@/lib/api'
import { useSourceNames } from '@/lib/source-names'
import type { Page, RawDetail, Torrent } from '@/lib/types'
import { useDate, number } from '@/lib/format'
import { resetListView } from '@/lib/list-view'
import { useURLPagination } from '@/lib/pagination'
import { useListViewState, useViewSearchParams } from '@/lib/detail-navigation'
import { rawPagePath, routes, runDetailPath } from '@/lib/routes'
import { Button } from '@/components/ui/button'
import { Tabs, TabsList, TabsTrigger, TabsContent } from '@/components/ui/tabs'
import { CodeEditor } from '@/components/lazy-code-editor'
import { TorrentSearchForm } from '@/components/torrent-filters'
import { TorrentTable } from '@/components/torrent-history'
import { readTorrentFilters, torrentFilterParams, type TorrentFilters } from '@/lib/search-types'
import { decodeSearchJSON, exactJSON } from '@/lib/search-json'

function DownloadButton({
  path,
  filename,
  label,
}: {
  path: string
  filename: string
  label: string
}) {
  const download = useMutation({ mutationFn: () => downloadBytes(path, filename) })
  useEffect(() => {
    download.reset()
  }, [path])
  return (
    <div className="space-y-2">
      <Button variant="outline" disabled={download.isPending} onClick={() => download.mutate()}>
        <DownloadSimpleIcon aria-hidden="true" />
        {download.isPending ? 'Downloading…' : label}
      </Button>
      <ErrorNotice error={download.error} scope="action" />
    </div>
  )
}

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
    queryKey: ['torrents', query.toString()],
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
  const listState = useListViewState()
  const { id = '' } = useParams()
  const detail = useQuery({
    queryKey: ['raw-record', id],
    queryFn: ({ signal }) =>
      api<RawDetail>(`/raw/${encodeURIComponent(id)}`, { signal }, decodeSearchJSON<RawDetail>),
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
        <PageHeader
          title="Processed record"
          back={{ to: routes.sources.indexers.torrents.history, label: 'Torrent history' }}
        />
        <ErrorNotice error={detail.error} retry={() => void detail.refetch()} />
      </div>
    )
  const { record, raw, byte_length: byteLength } = detail.data
  const payloadRetained = record.payload_retained !== false
  const language = record.content_type.includes('json')
    ? 'json'
    : record.content_type.includes('xml') || raw?.trimStart().startsWith('<')
      ? 'xml'
      : 'text'
  return (
    <div className="page">
      <PageHeader
        title={`Processed record #${record.id}`}
        description={`${sourceName(record.provider_id)} · ${record.source_id || 'Source ID missing'}`}
        back={{
          to: `${runDetailPath(record.run_id)}?tab=raw`,
          label: 'Processed records',
        }}
        actions={
          payloadRetained && (
            <DownloadButton
              path={`/raw/${encodeURIComponent(String(record.id))}/download`}
              filename={`record-${record.id}.${language === 'text' ? 'bin' : language}`}
              label="Download original"
            />
          )
        }
      />
      <ErrorNotice error={detail.error} retry={() => void detail.refetch()} />
      {record.error && <ErrorNotice error={new Error(record.error)} />}
      {!payloadRetained && (
        <div className="notice flex flex-wrap items-center gap-1.5">
          <p>Original content not retained.</p>
          <InfoTip label="Original content">
            Original content was not retained. Imported fields, processing results and collection
            checkpoints are preserved.
          </InfoTip>
        </div>
      )}
      {record.auxiliary && (
        <div className="notice flex flex-wrap items-center gap-1.5">
          <p>Metadata update.</p>
          <InfoTip label="Metadata update">
            Metadata update record. It preserves processing history and does not represent an
            additional torrent.
          </InfoTip>
        </div>
      )}
      {record.ignored && (
        <div className="notice flex flex-wrap items-center gap-1.5">
          <p>Ignored for publication.</p>
          <InfoTip label="Processing result">
            Record ignored for publication; its processing result is preserved.
          </InfoTip>
        </div>
      )}
      <dl className="grid gap-5 border-y border-border py-5 text-sm sm:grid-cols-2 xl:grid-cols-4">
        <div>
          <dt className="text-xs text-muted-foreground">Received format</dt>
          <dd className="mono mt-2 break-all">{record.content_type || 'Not specified'}</dd>
        </div>
        <div>
          <dt className="text-xs text-muted-foreground">Original size</dt>
          <dd className="mt-2">
            {payloadRetained && byteLength !== null ? `${number(byteLength)} bytes` : 'Not stored'}
          </dd>
        </div>
        <div>
          <dt className="text-xs text-muted-foreground">Observed</dt>
          <dd className="mt-2">{date(record.created_at)}</dd>
        </div>
        <div>
          <dt className="text-xs text-muted-foreground">Source page</dt>
          <dd className="mt-2">
            {record.page_id > 0 && payloadRetained ? (
              <Link
                className="data-link inline-flex items-center gap-2"
                to={rawPagePath(record.page_id)}
                state={listState}
              >
                <FileTextIcon aria-hidden="true" />
                Page {record.page} · #{record.page_id}
              </Link>
            ) : record.page_id > 0 ? (
              `Page ${record.page} · response not stored`
            ) : (
              'Unavailable'
            )}
          </dd>
        </div>
      </dl>
      <Tabs key={record.id} defaultValue={payloadRetained ? 'original' : 'fields'}>
        <TabsList>
          <TabsTrigger value="original">
            <FileTextIcon aria-hidden="true" />
            Original content
          </TabsTrigger>
          <TabsTrigger value="fields">
            <ListBulletsIcon aria-hidden="true" />
            Interpreted fields
          </TabsTrigger>
        </TabsList>
        <TabsContent value="original" className="mt-5 space-y-3">
          {payloadRetained ? (
            <CodeEditor
              value={raw ?? ''}
              language={language}
              label="Original record content"
              help={
                <>
                  Text view without reformatting. The download preserves the original bytes,
                  including non-text data.
                </>
              }
              height="600px"
              readOnly
            />
          ) : (
            <p className="notice">Original content was not stored for this record.</p>
          )}
        </TabsContent>
        <TabsContent value="fields" className="mt-5 space-y-3">
          {record.fields == null || Object.keys(record.fields).length === 0 ? (
            <div className="notice flex flex-wrap items-center gap-1.5">
              <p>No parsed fields were archived with this record.</p>
              <InfoTip label="Archived fields">
                No parsed fields are stored with this record. Full, Incremental and Metadata keep
                fields in the catalog or private Full staging, not duplicate snapshots here. Preview
                keeps its parsed sample here without publication.
              </InfoTip>
            </div>
          ) : (
            <CodeEditor
              value={exactJSON(record.fields)}
              language="json"
              label="Interpreted record fields"
              help={
                <>
                  Parsed fields are separate from raw payloads. Missing values are not replaced by
                  zero.
                </>
              }
              height="460px"
              readOnly
            />
          )}
        </TabsContent>
      </Tabs>
      {record.page_id > 0 && payloadRetained && (
        <section className="flex flex-wrap items-center justify-between gap-4">
          <div>
            <h2 className="section-title">Complete provider response</h2>
          </div>
          <div className="toolbar">
            <Button variant="ghost" asChild>
              <Link to={rawPagePath(record.page_id)} state={listState}>
                View page
                <ArrowRightIcon aria-hidden="true" />
              </Link>
            </Button>
            <DownloadButton
              path={`/pages/${encodeURIComponent(String(record.page_id))}/download`}
              filename={`page-${record.page_id}.bin`}
              label="Download page"
            />
          </div>
        </section>
      )}
    </div>
  )
}

export function RawPageView() {
  const { id = '' } = useParams()
  const page = useQuery({
    queryKey: ['raw-page', id],
    queryFn: ({ signal }) => rawPage(id, signal),
    staleTime: Infinity,
    // Immutable archive bytes need one download; failed reads still recover.
    refetchInterval: (query) =>
      query.state.status === 'success' ? false : AUTO_REFRESH_INTERVAL(),
  })
  const text = page.data?.text ?? ''
  const trimmed = text.trimStart()
  const language =
    page.data?.contentType.includes('json') || trimmed.startsWith('{') || trimmed.startsWith('[')
      ? 'json'
      : page.data?.contentType.includes('xml') || trimmed.startsWith('<')
        ? 'xml'
        : 'text'
  return (
    <div className="page">
      <PageHeader
        title={`Original page #${id}`}
        description="Historical response archive"
        help="New response bodies are not stored. Historical archived responses remain available when their page exists."
        back={{ to: routes.sources.indexers.torrents.history, label: 'Torrent history' }}
        actions={
          page.data && (
            <DownloadButton
              path={`/pages/${encodeURIComponent(id)}/download`}
              filename={`page-${id}.bin`}
              label="Download page"
            />
          )
        }
      />
      {page.error instanceof ApiError && page.error.status === 404 ? (
        <div className="notice flex flex-wrap items-center gap-1.5">
          <p>Response unavailable.</p>
          <InfoTip label="Response archive">
            Response unavailable. New response bodies are not stored; historical archived responses
            remain available when their page exists.
          </InfoTip>
        </div>
      ) : (
        <ErrorNotice error={page.error} retry={() => void page.refetch()} />
      )}
      {page.isPending ? (
        <Loading />
      ) : (
        page.data && (
          <>
            <div className="notice flex flex-wrap items-center justify-between gap-3">
              <span>{number(page.data.byteLength)} original bytes</span>
              <span className="text-xs text-muted-foreground">
                UTF-8 display · no HTML executed · exact download
              </span>
            </div>
            <CodeEditor
              value={page.data.text}
              language={language}
              label="Complete original provider response"
              readOnly
              height="650px"
            />
          </>
        )
      )}
    </div>
  )
}
