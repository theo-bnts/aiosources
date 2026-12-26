import { QUERY_KEYS } from '@/lib/query-keys'
import {
  ArrowRightIcon,
  ClockCounterClockwiseIcon,
  DatabaseIcon,
  LinkIcon,
} from '@phosphor-icons/react'
import { ResultCount, ListEmpty, ErrorNotice, Loading, Pager } from '@/components/common'
import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, params } from '@/lib/api'
import { useSourceNames } from '@/lib/source-names'
import type { Page, Torrent } from '@/lib/types'
import type { OccurrenceHistory } from '@/features/activity/lib/history-types'
import { decodeSearchJSON, exactJSON } from '@/features/sources/lib/lossless-json'
import { useDate } from '@/lib/format'
import { useURLPagination } from '@/lib/pagination'
import { useListViewState } from '@/app/navigation/detail-navigation'
import { useViewSearchParams } from '@/lib/use-view-search-params'
import { rawRecordPath } from '@/app/navigation/routes'
import { Button } from '@/components/ui/button'
import { Disclosure } from '@/components/ui/disclosure'
import { InfoTip } from '@/components/ui/info-tip'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { CodeEditor } from '@/components/lazy-code-editor'
import { TorrentTable } from '@/features/sources/components/torrents/torrent-table'
import { ChangeEntry, Provenance } from '@/features/sources/components/torrents/torrent-changes'

export function OccurrenceDialog({
  id,
  torrent: initialTorrent,
  onClose,
  onOpen,
  onReturnFocus,
}: {
  id: string
  torrent?: Torrent
  onClose: () => void
  onOpen: (torrent: Torrent, target: HTMLElement) => void
  onReturnFocus: () => void
}) {
  const date = useDate()
  const sourceName = useSourceNames()
  const listState = useListViewState()
  const historyPage = useURLPagination({
    limitKey: 'history_limit',
    offsetKey: 'history_offset',
    replace: true,
  })
  const relatedPage = useURLPagination({
    limitKey: 'related_limit',
    offsetKey: 'related_offset',
    replace: true,
  })
  const [search, setSearch] = useViewSearchParams()
  const valid = /^[a-f0-9]{64}$/.test(id)
  const historyOffset = historyPage.offset
  const relatedOffset = relatedPage.offset
  const requestedTab = search.get('occurrence_tab')
  const history = useQuery({
    queryKey: [...QUERY_KEYS.torrentHistory, id, historyOffset, historyPage.limit],
    queryFn: ({ signal }) =>
      api<OccurrenceHistory>(
        `/torrents/${encodeURIComponent(id)}/history?${params({ limit: historyPage.limit, offset: historyOffset })}`,
        { signal },
        decodeSearchJSON<OccurrenceHistory>,
      ),
    enabled: valid,
    placeholderData: (previousData, previousQuery) =>
      previousQuery?.queryKey[1] === id ? previousData : undefined,
  })
  const torrent = history.data ? history.data.current : initialTorrent
  const showFields =
    Boolean(torrent) ||
    (history.isPending &&
      !history.isError &&
      requestedTab !== 'history' &&
      requestedTab !== 'related')
  const activeTab =
    requestedTab === 'related' ||
    requestedTab === 'history' ||
    (requestedTab === 'fields' && showFields)
      ? requestedTab
      : showFields
        ? 'fields'
        : 'history'
  const related = useQuery({
    queryKey: [...QUERY_KEYS.torrentRelated, id, relatedOffset, relatedPage.limit],
    queryFn: ({ signal }) =>
      api<Page<Torrent>>(
        `/torrents/${encodeURIComponent(id)}/related?${params({ limit: relatedPage.limit, offset: relatedOffset })}`,
        { signal },
        decodeSearchJSON<Page<Torrent>>,
      ),
    enabled: valid && activeTab === 'related',
    placeholderData: (previousData, previousQuery) =>
      previousQuery?.queryKey[1] === id ? previousData : undefined,
  })
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
    >
      <DialogContent
        aria-describedby={torrent || history.data ? 'occurrence-description' : undefined}
        className="min-w-0 sm:max-w-5xl"
        onCloseAutoFocus={(event) => {
          event.preventDefault()
          onReturnFocus()
        }}
      >
        <DialogHeader>
          <div className="flex min-w-0 items-center gap-1.5">
            <DialogTitle>Source occurrence</DialogTitle>
            <InfoTip label="Source occurrence">
              Every source occurrence is independent. Matching info hashes do not merge records or
              remove them from search.
            </InfoTip>
          </div>
          {(torrent || history.data) && (
            <DialogDescription
              id="occurrence-description"
              className="break-all"
            >{`${sourceName(torrent?.provider_id ?? history.data?.provider_id)} · ${torrent?.source_id ?? history.data?.source_id}`}</DialogDescription>
          )}
        </DialogHeader>
        {!valid ? (
          <ErrorNotice
            error={
              new Error(
                'This occurrence ID is invalid. Open a record from the torrent list or run changes.',
              )
            }
          />
        ) : (
          <>
            <Tabs
              value={activeTab}
              onValueChange={(value) => {
                const next = new URLSearchParams(search)
                next.set('occurrence_tab', value)
                setSearch(next, { replace: true, preventScrollReset: true })
              }}
            >
              <TabsList aria-label="Occurrence views">
                {showFields && (
                  <TabsTrigger value="fields">
                    <DatabaseIcon aria-hidden="true" />
                    Published fields
                  </TabsTrigger>
                )}
                <TabsTrigger value="history">
                  <ClockCounterClockwiseIcon aria-hidden="true" />
                  Change history
                </TabsTrigger>
                <TabsTrigger value="related">
                  <LinkIcon aria-hidden="true" />
                  Related occurrences
                </TabsTrigger>
              </TabsList>
              {showFields && (
                <TabsContent value="fields" className="mt-5 space-y-4">
                  {torrent ? (
                    <>
                      <dl className="grid grid-cols-2 gap-4 text-xs">
                        <div>
                          <dt className="text-muted-foreground">First seen</dt>
                          <dd className="mt-1">{date(torrent.first_seen_at)}</dd>
                        </div>
                        <div>
                          <dt className="text-muted-foreground">Last seen</dt>
                          <dd className="mt-1">{date(torrent.last_seen_at)}</dd>
                        </div>
                      </dl>
                      <Provenance origin={torrent.origin} />
                      {torrent.historical && (
                        <div className="notice flex flex-wrap items-center gap-1.5">
                          <p>Imported history.</p>
                          <InfoTip label="Imported history">
                            Imported normalized history. No raw original was fabricated for this
                            data.
                          </InfoTip>
                        </div>
                      )}
                      <CodeEditor
                        label="Interpreted torrent fields"
                        value={exactJSON(torrent.fields ?? {})}
                        language="json"
                        readOnly
                        height="400px"
                      />
                      {torrent.raw_id != null && (
                        <Button asChild>
                          <Link to={rawRecordPath(torrent.raw_id)} state={listState}>
                            View processed record
                            <ArrowRightIcon aria-hidden="true" />
                          </Link>
                        </Button>
                      )}
                    </>
                  ) : (
                    <Loading />
                  )}
                </TabsContent>
              )}
              <TabsContent value="history" className="mt-5 space-y-4">
                <ErrorNotice error={history.error} retry={() => void history.refetch()} />
                {history.isPending ? (
                  <Loading label="Loading occurrence history" />
                ) : (
                  history.data && (
                    <>
                      <div className="flex items-center gap-1.5 text-sm font-medium">
                        <span>Published changes</span>
                        <InfoTip label="Change history">
                          Semantic publication changes, newest first. Processed records without
                          changed values are not updates. Missing fields and explicit null values
                          remain distinct.
                        </InfoTip>
                      </div>
                      <Provenance origin={history.data.origin} />
                      {history.data.history_since && (
                        <p className="help">History since {date(history.data.history_since)}.</p>
                      )}
                      {history.data.baseline && (
                        <Disclosure
                          title={
                            <>
                              Pre-existing{' '}
                              {history.data.baseline.deleted ? 'retired occurrence' : 'snapshot'} ·
                              baseline
                            </>
                          }
                          className="bg-muted/50"
                        >
                          <div className="space-y-3">
                            <div className="help flex flex-wrap items-center gap-1.5">
                              <p>Baseline · {date(history.data.baseline.recorded_at)}.</p>
                              <InfoTip label="Baseline">
                                Baseline recorded {date(history.data.baseline.recorded_at)} when
                                history tracking began. This is not an addition attributed to an
                                earlier run; older field transitions may not be available.
                              </InfoTip>
                            </div>
                            <Provenance origin={history.data.baseline.origin} />
                            {history.data.baseline.fields === null ? (
                              <p className="help">
                                No previous mapped field snapshot is available.
                              </p>
                            ) : (
                              <pre className="max-h-96 overflow-auto whitespace-pre-wrap break-all font-mono text-xs">
                                {exactJSON(history.data.baseline.fields)}
                              </pre>
                            )}
                          </div>
                        </Disclosure>
                      )}
                      <ResultCount total={history.data.total} label="changes" />
                      {history.data.items?.length ? (
                        history.data.items.map((change) => (
                          <ChangeEntry key={change.id} change={change} />
                        ))
                      ) : (
                        <ListEmpty
                          title={
                            historyOffset
                              ? 'No changes on this page'
                              : 'No tracked publication changes'
                          }
                          description={
                            history.data.baseline
                              ? 'The retained baseline is available above. No semantic transitions are recorded in this view.'
                              : 'No semantic transitions are recorded in this view. Retained legacy identities may not have earlier field snapshots.'
                          }
                          offset={historyOffset}
                          onFirstPage={() => historyPage.setOffset(0)}
                        />
                      )}
                      <Pager
                        total={history.data.total}
                        limit={history.data.limit}
                        offset={history.data.offset}
                        busy={history.isFetching}
                        onChange={historyPage.setOffset}
                      />
                    </>
                  )
                )}
              </TabsContent>
              <TabsContent value="related" className="mt-5 space-y-4">
                <ErrorNotice error={related.error} retry={() => void related.refetch()} />
                {related.isPending ? (
                  <Loading label="Loading related occurrences" />
                ) : (
                  related.data && (
                    <>
                      <ResultCount
                        total={related.data.total}
                        label="related torrents"
                        help={
                          <>
                            Other live occurrences with the same nonempty info hash. Each source
                            record is listed separately, including multiple records from one source.
                          </>
                        }
                      />
                      {related.data.items?.length ? (
                        <TorrentTable items={related.data.items} onOpen={onOpen} />
                      ) : (
                        <ListEmpty
                          title="No related occurrences"
                          description="There are no other live records with this info hash in the current page. Records without a usable info hash have no related matches."
                          offset={relatedOffset}
                          onFirstPage={() => relatedPage.setOffset(0)}
                        />
                      )}
                      <Pager
                        total={related.data.total}
                        limit={related.data.limit}
                        offset={related.data.offset}
                        busy={related.isFetching}
                        onChange={relatedPage.setOffset}
                      />
                    </>
                  )
                )}
              </TabsContent>
            </Tabs>
          </>
        )}
      </DialogContent>
    </Dialog>
  )
}
