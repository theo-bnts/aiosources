import {
  catalogEntitiesSummary,
  catalogIncludesTorrents,
  type CatalogEntities,
  type ConnectionFormat,
} from '@/features/connections/lib/catalog-types'
import {
  catalogFieldsSummary,
  type ConnectionSummaryInput,
  connectionSummary,
} from '@/features/connections/lib/catalog-display'

function formatSources(
  selectedIDs: readonly string[] | undefined,
  available: readonly { id: string; name: string }[],
) {
  if (!selectedIDs?.length) return 'All available sources'
  return selectedIDs
    .map((id) => available.find((source) => source.id === id)?.name || id)
    .join(', ')
}

export function CatalogDataSummary({
  entities,
  fields,
}: {
  entities?: CatalogEntities
  fields: readonly string[]
}) {
  return (
    <div className="min-w-0">
      <dt className="text-muted-foreground">Shared data</dt>
      <dd className="mt-1 break-words [overflow-wrap:anywhere]">
        <span>{catalogEntitiesSummary(entities)}</span>
        {catalogIncludesTorrents(entities) && (
          <span className="mt-1 block text-muted-foreground">
            <span>Published fields</span> · <span>{catalogFieldsSummary(fields)}</span>
          </span>
        )}
      </dd>
    </div>
  )
}

export function ConnectionSummaryPreview({
  format,
  config,
  sources,
  selectedSourceIDs,
  showSources = false,
  fields,
  catalogEntities,
}: {
  format: ConnectionFormat
  config?: ConnectionSummaryInput
  sources?: readonly { id: string; name: string }[]
  selectedSourceIDs?: readonly string[]
  showSources?: boolean
  fields?: readonly string[]
  catalogEntities?: CatalogEntities
}) {
  const summary =
    format === 'stremio' || format === 'torznab'
      ? connectionSummary(config ?? { format }, format)
      : undefined
  const stremio = format === 'stremio'
  return (
    <dl
      aria-label="Connection summary"
      className="glass-surface grid gap-4 rounded-2xl p-4 text-sm md:grid-cols-2"
    >
      {showSources && (
        <div className="min-w-0">
          <dt className="text-muted-foreground">Sources</dt>
          <dd className="mt-1 break-words [overflow-wrap:anywhere]">
            {formatSources(selectedSourceIDs, sources ?? [])}
          </dd>
        </div>
      )}
      {format === 'catalog' ? (
        <CatalogDataSummary entities={catalogEntities} fields={fields ?? []} />
      ) : (
        <div className="min-w-0">
          <dt className="text-muted-foreground">Filters</dt>
          <dd className="mt-1 break-words [overflow-wrap:anywhere]">
            {summary?.filters || 'All results'}
          </dd>
        </div>
      )}
      {summary?.sorting && (
        <div className="min-w-0">
          <dt className="text-muted-foreground">Sorting</dt>
          <dd className="mt-1 break-words [overflow-wrap:anywhere]">{summary.sorting}</dd>
        </div>
      )}
      {summary?.limits && (
        <div className="min-w-0">
          <dt className="text-muted-foreground">Result limits</dt>
          <dd className="mt-1 break-words [overflow-wrap:anywhere]">{summary.limits}</dd>
        </div>
      )}
      {summary?.response && (
        <div className="min-w-0">
          <dt className="text-muted-foreground">
            {stremio ? 'Stream response timeout' : 'Response timeout'}
          </dt>
          <dd className="mt-1">{summary.response}</dd>
        </div>
      )}
    </dl>
  )
}
