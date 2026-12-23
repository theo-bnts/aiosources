import { DetailPageHeader } from '@/app/navigation/detail-page-header'
import { QUERY_KEYS } from '@/lib/query-keys'
import { InfoTip } from '@/components/ui/info-tip'
import { ErrorNotice, Loading } from '@/components/common'
import { useQuery } from '@tanstack/react-query'
import { useParams } from 'react-router-dom'
import { api } from '@/lib/api'
import { useSourceNames } from '@/lib/source-names'
import type { RawRecord } from '@/lib/types'
import { useDate, number } from '@/lib/format'
import { routes, runDetailPath } from '@/app/navigation/routes'
import { CodeEditor } from '@/components/lazy-code-editor'
import { decodeSearchJSON, exactJSON } from '@/features/sources/lib/lossless-json'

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
