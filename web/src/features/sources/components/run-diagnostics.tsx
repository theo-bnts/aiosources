import { number } from '@/lib/format'
import { runDiagnosticReasons } from '@/features/sources/lib/run-diagnostic-reasons'

export const paginationRemediation =
  'Check the source pagination fields, ordering and total policy. If the upstream response is corrected, Resume retries the rejected page. If source JSON must change, start a new run: Resume keeps the original configuration.'

export const htmlRemediation =
  'Check the HTML selectors, authentication, page size and Preview before starting a new run.'

export function RunFailureDiagnostic({ data }: { data: Record<string, unknown> | undefined }) {
  const reason = data?.failure_reason
  if (typeof reason !== 'string' || !Object.hasOwn(runDiagnosticReasons, reason)) return null
  const context = [
    ['http_status', 'HTTP'],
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
  const remediation = reason.startsWith('html_') ? htmlRemediation : paginationRemediation
  return (
    <div className="mt-2 space-y-2 text-xs leading-5">
      <p className="font-medium">{runDiagnosticReasons[reason]}</p>
      {context.length > 0 && <p className="font-mono">{context.join(' · ')}</p>}
      <p className="text-muted-foreground">Checkpoint unchanged. {remediation}</p>
    </div>
  )
}
