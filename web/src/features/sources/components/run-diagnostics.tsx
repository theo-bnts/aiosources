import { number } from '@/lib/format'
import { runDiagnosticReasons } from '@/features/sources/lib/run-diagnostic-reasons'

function remediation(reason: string) {
  if (reason === 'catalog_selection_mismatch')
    return 'Choose at least one data type the owner shares under Shared data. For cache-only syncs, both instances must also select a common debrid service. Start a new sync after changing the settings.'
  if (reason === 'catalog_torrents_required')
    return 'Ask the owner to update their instance to support syncing without torrent records.'
  if (reason === 'catalog_protocol_unsupported')
    return 'Update both instances to the latest version, then start a new sync.'
  if (reason === 'catalog_permissions_changed')
    return 'Start a new sync. Resume keeps the shared data selected when this sync started.'
  if (reason === 'torznab_api_error')
    return 'Check that the indexer still exists at this URL, that it works and that its request limit is not reached. Resume retries the rejected page.'
  if (reason.startsWith('html_'))
    return 'Check the HTML selectors, authentication, page size and Preview before starting a new run.'
  return 'Check the source pagination fields, ordering and total policy. If the upstream response is corrected, Resume retries the rejected page. If source JSON must change, start a new run. Resume keeps the original configuration.'
}

export function RunFailureDiagnostic({ data }: { data: Record<string, unknown> | undefined }) {
  const reason = data?.failure_reason
  if (typeof reason !== 'string' || !Object.hasOwn(runDiagnosticReasons, reason)) return null
  const context = [
    ['http_status', 'HTTP'],
    ['api_error_code', 'API error code'],
    ['page', 'Page'],
    ['requested_page', 'Requested page'],
    ['listing_index', 'Listing position'],
    ['listing_count', 'Listing count'],
    ['record_index', 'Record position on page'],
    ['offset', 'Requested offset'],
    ['expected_total', 'Expected total'],
    ['actual_total', 'Actual total'],
    ['expected_position', 'Expected position'],
    ['actual_position', 'Actual position'],
  ].flatMap(([key, label]) => {
    const value = data?.[key]
    return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0
      ? [`${label}: ${number(value)}`]
      : []
  })
  if (typeof data?.field_name === 'string' && data.field_name.trim()) {
    context.push(`Field: ${data.field_name}`)
  }
  return (
    <div className="mt-2 space-y-2 text-xs leading-5">
      <p className="font-medium">{runDiagnosticReasons[reason]}</p>
      {context.length > 0 && <p className="font-mono">{context.join(' · ')}</p>}
      <p className="text-muted-foreground">Checkpoint unchanged. {remediation(reason)}</p>
    </div>
  )
}
