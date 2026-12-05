import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { api, COLLECTION_REFRESH_INTERVAL } from '@/lib/api'
import type { Status } from '@/lib/aiosource-types'
import { identificationResults, identificationStatuses } from '@/lib/identification'
import {
  identificationCorrespondencesPath,
  identificationResultsPath,
} from '@/lib/metadata-navigation'
import { routes } from '@/lib/routes'
import { percentage, useDate } from '@/lib/format'
import { ErrorNotice, Loading } from '@/components/common'
import { StatisticGroup, StatisticItem } from '@/components/statistic'
import { Badge } from '@/components/ui/badge'

export function IdentificationStatistics() {
  const date = useDate()
  const query = useQuery({
    queryKey: ['aiosource'],
    queryFn: ({ signal }) => api<Status>('/aiosource', { signal }),
    refetchInterval: COLLECTION_REFRESH_INTERVAL,
  })
  const status = query.data
  const notice = <ErrorNotice error={query.error} retry={() => void query.refetch()} />
  if (!status)
    return (
      <div className="page">
        {notice}
        {query.isPending && <Loading label="Loading statistics" />}
      </div>
    )
  const total =
    status.status.matched +
    status.status.ambiguous +
    status.status.unmatched +
    status.status.matching_pending
  const next = status.automation.next_identification
  const matchedPct = total > 0 ? (status.status.matched / total) * 100 : 0
  const reviewPct = total > 0 ? (status.status.ambiguous / total) * 100 : 0
  const unmatchedPct = total > 0 ? (status.status.unmatched / total) * 100 : 0
  return (
    <section className="page" aria-label="Identification statistics">
      {notice}
      <StatisticGroup
        title="Identification coverage"
        columns={5}
        footer={
          total > 0 ? (
            <div
              className="flex h-1.5 w-full overflow-hidden rounded-full bg-white/[0.06]"
              aria-hidden="true"
            >
              {matchedPct > 0 && (
                <div className="h-full bg-primary" style={{ width: `${matchedPct}%` }} />
              )}
              {reviewPct > 0 && (
                <div className="h-full bg-warning/75" style={{ width: `${reviewPct}%` }} />
              )}
              {unmatchedPct > 0 && (
                <div className="h-full bg-white/20" style={{ width: `${unmatchedPct}%` }} />
              )}
            </div>
          ) : undefined
        }
      >
        <StatisticItem label="Imported torrents" value={total} to={identificationResultsPath} />
        {identificationStatuses.map((decision) => {
          const count = status.status[decision === 'pending' ? 'matching_pending' : decision]
          return (
            <StatisticItem
              key={decision}
              label={decision === 'matched' ? 'Identified' : identificationResults[decision].label}
              linkLabel={decision === 'matched' ? 'View identified torrents' : undefined}
              value={count}
              detail={`(${percentage(count, total)})`}
              to={`${identificationResultsPath}?match_status=${decision}`}
            />
          )
        })}
      </StatisticGroup>
      <div className="grid gap-4 lg:grid-cols-2">
        <StatisticGroup title="Cross-source correspondences" columns={2}>
          <StatisticItem
            label="Groups"
            value={status.status.correspondence_groups ?? 0}
            to={identificationCorrespondencesPath}
            help="Verified release groups linking identical torrents across multiple sources."
          />
          <StatisticItem
            label="Linked torrents"
            value={status.status.correspondence_members ?? 0}
            to={identificationCorrespondencesPath}
          />
          <StatisticItem
            label="Enriched torrents"
            value={status.status.correspondence_enriched ?? 0}
            to={`${identificationCorrespondencesPath}?corr_enriched=true`}
            help="Torrents receiving additional audio or subtitle languages from verified cross-source peers."
          />
          <StatisticItem
            label="Pending"
            value={status.status.correspondences_pending ?? 0}
            to={identificationCorrespondencesPath}
          />
        </StatisticGroup>
        <StatisticGroup
          title="Schedule & status"
          columns={1}
          action={
            <Link
              to={routes.metadata.identification.history}
              aria-label="View identification history"
            >
              <Badge
                variant={status.matching ? 'info' : status.matching_error ? 'warning' : 'secondary'}
              >
                {status.matching
                  ? 'Identification running'
                  : status.matching_error
                    ? 'Identification needs attention'
                    : 'Identification idle'}
              </Badge>
            </Link>
          }
        >
          <StatisticItem
            label="Last identification"
            value={
              status.status.last_match
                ? date(status.status.last_match)
                : 'No completed identification'
            }
            size="sm"
            to={routes.metadata.identification.history}
          />
          <StatisticItem
            label="Next automatic identification"
            value={
              status.matching
                ? 'Running'
                : next
                  ? date(next)
                  : !status.config.auto_match
                    ? 'Disabled'
                    : status.automation.identification === 'up_to_date'
                      ? 'Up to date'
                      : 'Waiting for information'
            }
            size="sm"
            to={routes.metadata.identification.settings}
          />
        </StatisticGroup>
      </div>
    </section>
  )
}
