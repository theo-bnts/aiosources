import { QUERY_KEYS } from '@/lib/query-keys'
import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link, useNavigate } from 'react-router-dom'
import { api, COLLECTION_REFRESH_INTERVAL } from '@/lib/api'
import type { Status } from '@/features/metadata/lib/types'
import { catalogCategories } from '@/lib/catalog-cards'
import { chartColors } from '@/lib/charts'
import { identificationColors, metadataCatalogColor } from '@/lib/chart-categories'
import {
  identificationResults,
  identificationStatuses,
} from '@/features/metadata/lib/identification'
import {
  identificationCorrespondencesPath,
  identificationResultsPath,
} from '@/app/navigation/metadata-navigation'
import { routes } from '@/app/navigation/routes'
import { number, percentage, useDate } from '@/lib/format'
import {
  BAR_HEIGHT_CLASS,
  ProgressMeter,
  SegmentedBar,
  TooltipMetric,
  type ChartSegment,
} from '@/components/charts'
import { ErrorNotice } from '@/components/common'
import { StatisticGroup, StatisticItem } from '@/components/statistic'
import { Badge } from '@/components/ui/badge'
import { Spinner } from '@/components/ui/spinner'

type Coverage = Pick<
  Status['status'],
  'matched' | 'matched_by_type' | 'unmatched' | 'ambiguous' | 'matching_pending'
>
type Summary = Pick<
  Status['status'],
  | 'correspondences_pending'
  | 'correspondence_groups'
  | 'correspondence_members'
  | 'correspondence_enriched'
  | 'last_match'
> &
  Pick<Status, 'matching' | 'matching_error'> &
  Pick<Status['automation'], 'identification' | 'next_identification'>

function IdentifiedByType({ status }: { status?: Coverage }) {
  if (status && (!status.matched || !status.matched_by_type)) return null
  const matched = status?.matched ?? 0

  const segments = catalogCategories
    .map(({ id, label }) => ({
      id,
      label,
      value: status?.matched_by_type?.[id] ?? 0,
      color: metadataCatalogColor(id),
      detail: `of ${number(matched)} identified ${matched === 1 ? 'torrent' : 'torrents'}`,
    }))
    .sort((a, b) => b.value - a.value)

  return (
    <StatisticGroup
      title="Identified torrents by metadata type"
      help="Each identified torrent counts once, even when several torrents match the same work. Videos include movies and series."
      footer={
        status ? (
          <SegmentedBar
            size="lg"
            segments={segments}
            total={matched}
            label="Share of identified torrents by metadata type"
          />
        ) : (
          <div className="flex h-8 items-center text-muted-foreground">
            <Spinner label="Loading metadata types" />
          </div>
        )
      }
    />
  )
}

export function IdentificationStatistics() {
  const date = useDate()
  const navigate = useNavigate()
  const [activeDecision, setActiveDecision] = useState<string | null>(null)
  const [activeEnrichment, setActiveEnrichment] = useState<string | null>(null)
  const summary = useQuery({
    queryKey: QUERY_KEYS.aiosourcesIdentification,
    queryFn: ({ signal }) => api<Summary>('/aiosources/identification', { signal }),
    refetchInterval: COLLECTION_REFRESH_INTERVAL,
    gcTime: 0,
  })
  const coverage = useQuery({
    queryKey: QUERY_KEYS.aiosourcesCoverage,
    queryFn: ({ signal }) => api<Coverage>('/aiosources/identification/coverage', { signal }),
    refetchInterval: COLLECTION_REFRESH_INTERVAL,
    gcTime: 0,
  })
  const status = summary.data
  const counts = coverage.data
  const total = counts
    ? counts.matched + counts.ambiguous + counts.unmatched + counts.matching_pending
    : 0
  const next = status?.next_identification

  const coverageSegments: ChartSegment[] = identificationStatuses.map((decision) => {
    const count = counts?.[decision === 'pending' ? 'matching_pending' : decision] ?? 0
    const label = decision === 'matched' ? 'Identified' : identificationResults[decision].label
    return {
      id: decision,
      label,
      value: count,
      color: identificationColors[decision],
      detail: total > 0 ? `of ${number(total)} imported torrents` : undefined,
      onClick: () => navigate(`${identificationResultsPath}?match_status=${decision}`),
    }
  })

  const members = status?.correspondence_members ?? 0
  const hasLinkedShare = status && total > 0 && members <= total
  const enriched = Math.min(status?.correspondence_enriched ?? 0, members)
  const notEnriched = Math.max(0, members - enriched)
  const enrichmentSegments: ChartSegment[] = [
    {
      id: 'enriched',
      label: 'Enriched torrents',
      value: enriched,
      color: chartColors.info,
      detail: members > 0 ? `of ${number(members)} linked torrents` : undefined,
      onClick: () => navigate(`${identificationCorrespondencesPath}?corr_enriched=true`),
    },
    {
      id: 'not-enriched',
      label: 'Without added languages',
      value: notEnriched,
      color: chartColors.neutralSoft,
      detail: members > 0 ? `of ${number(members)} linked torrents` : undefined,
    },
  ]

  return (
    <section className="page" aria-label="Identification statistics">
      <ErrorNotice error={coverage.error} retry={() => void coverage.refetch()} />
      <StatisticGroup
        title="Identification coverage"
        columns={4}
        footer={
          coverage.isPending ? (
            <div aria-hidden="true" className={BAR_HEIGHT_CLASS} />
          ) : total > 0 ? (
            <SegmentedBar
              segments={coverageSegments}
              total={total}
              label="Identification coverage breakdown"
              tooltipSide="bottom"
              activeId={activeDecision}
              onActiveChange={setActiveDecision}
            />
          ) : undefined
        }
      >
        {identificationStatuses.map((decision) => {
          const count = counts?.[decision === 'pending' ? 'matching_pending' : decision] ?? 0
          const label =
            decision === 'matched' ? 'Identified' : identificationResults[decision].label
          const color = identificationColors[decision]
          return (
            <StatisticItem
              key={decision}
              label={label}
              linkLabel={decision === 'matched' ? 'View identified torrents' : undefined}
              value={counts ? count : 'Not available'}
              loadingLabel={coverage.isPending ? `Loading ${label.toLowerCase()}` : undefined}
              indicator={color}
              dimmed={activeDecision !== null && activeDecision !== decision}
              onHighlight={
                total > 0 && count > 0
                  ? (active) => setActiveDecision(active ? decision : null)
                  : undefined
              }
              tooltip={
                total > 0 ? (
                  <TooltipMetric
                    color={color}
                    label={label}
                    value={number(count)}
                    share={percentage(count, total)}
                    detail={`of ${number(total)} imported torrents`}
                  />
                ) : undefined
              }
              to={counts ? `${identificationResultsPath}?match_status=${decision}` : undefined}
            />
          )
        })}
      </StatisticGroup>
      {(counts || coverage.isPending) && <IdentifiedByType status={counts} />}
      <ErrorNotice error={summary.error} retry={() => void summary.refetch()} />
      <div className="grid gap-4 lg:grid-cols-2">
        <StatisticGroup title="Cross-source correspondences" columns={2}>
          <StatisticItem
            label="Groups"
            value={status?.correspondence_groups ?? 'Not available'}
            loadingLabel={summary.isPending ? 'Loading groups' : undefined}
            to={status ? identificationCorrespondencesPath : undefined}
            help="Verified release groups linking identical torrents across multiple sources."
          />
          <StatisticItem
            label="Pending"
            value={status?.correspondences_pending ?? 'Not available'}
            loadingLabel={summary.isPending ? 'Loading pending correspondences' : undefined}
            to={status ? identificationCorrespondencesPath : undefined}
          />
          <StatisticItem
            label="Linked torrents"
            value={status ? members : 'Not available'}
            loadingLabel={summary.isPending ? 'Loading linked torrents' : undefined}
            to={status ? identificationCorrespondencesPath : undefined}
            tooltip={
              hasLinkedShare ? (
                <TooltipMetric
                  color={chartColors.accent}
                  label="Linked torrents"
                  value={number(members)}
                  share={percentage(members, total)}
                  detail={`of ${number(total)} imported torrents`}
                />
              ) : undefined
            }
            footer={
              hasLinkedShare ? (
                <ProgressMeter
                  label="Linked torrents"
                  value={members}
                  total={total}
                  detail={`of ${number(total)} imported torrents`}
                />
              ) : undefined
            }
          />
          <StatisticItem
            label="Enriched torrents"
            value={status?.correspondence_enriched ?? 'Not available'}
            loadingLabel={summary.isPending ? 'Loading enriched torrents' : undefined}
            indicator={members > 0 ? chartColors.info : undefined}
            dimmed={activeEnrichment !== null && activeEnrichment !== 'enriched'}
            onHighlight={
              members > 0 && enriched > 0
                ? (active) => setActiveEnrichment(active ? 'enriched' : null)
                : undefined
            }
            tooltip={
              members > 0 ? (
                <TooltipMetric
                  color={chartColors.info}
                  label="Enriched torrents"
                  value={number(status?.correspondence_enriched ?? 0)}
                  share={percentage(enriched, members)}
                  detail={`of ${number(members)} linked torrents`}
                />
              ) : undefined
            }
            to={status ? `${identificationCorrespondencesPath}?corr_enriched=true` : undefined}
            footer={
              members > 0 ? (
                <SegmentedBar
                  segments={enrichmentSegments}
                  total={members}
                  label="Language enrichment across linked torrents"
                  tooltipSide="bottom"
                  activeId={activeEnrichment}
                  onActiveChange={setActiveEnrichment}
                />
              ) : undefined
            }
            help="Torrents receiving additional audio or subtitle languages from verified cross-source peers."
          />
        </StatisticGroup>
        <StatisticGroup
          title="Schedule & status"
          columns={1}
          action={
            status && (
              <Link
                to={routes.metadata.identification.history}
                aria-label="View identification history"
              >
                <Badge
                  variant={
                    status.matching ? 'info' : status.matching_error ? 'warning' : 'secondary'
                  }
                >
                  {status.matching
                    ? 'Identification running'
                    : status.matching_error
                      ? 'Identification needs attention'
                      : 'Identification idle'}
                </Badge>
              </Link>
            )
          }
        >
          <StatisticItem
            label="Last identification"
            loadingLabel={summary.isPending ? 'Loading last identification' : undefined}
            value={
              !status
                ? 'Not available'
                : status.last_match
                  ? date(status.last_match)
                  : 'No completed identification'
            }
            size="sm"
            to={status ? routes.metadata.identification.history : undefined}
          />
          <StatisticItem
            label="Next automatic identification"
            loadingLabel={summary.isPending ? 'Loading next identification' : undefined}
            value={
              !status
                ? 'Not available'
                : status.matching
                  ? 'Running'
                  : next
                    ? date(next)
                    : status.identification === 'disabled'
                      ? 'Disabled'
                      : status.identification === 'up_to_date'
                        ? 'Up to date'
                        : 'Waiting for information'
            }
            size="sm"
            to={status ? routes.metadata.identification.settings : undefined}
          />
        </StatisticGroup>
      </div>
    </section>
  )
}
