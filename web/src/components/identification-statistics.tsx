import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link, useNavigate } from 'react-router-dom'
import { api, COLLECTION_REFRESH_INTERVAL } from '@/lib/api'
import type { Status } from '@/lib/aiosource-types'
import { catalogCategories } from '@/lib/catalog-cards'
import { chartColors, identificationColors, metadataCatalogColor } from '@/lib/charts'
import { identificationResults, identificationStatuses } from '@/lib/identification'
import {
  identificationCorrespondencesPath,
  identificationResultsPath,
} from '@/lib/metadata-navigation'
import { routes } from '@/lib/routes'
import { number, percentage, useDate } from '@/lib/format'
import { SegmentedBar, TooltipMetric, type ChartSegment } from '@/components/charts'
import { ErrorNotice, Loading } from '@/components/common'
import { StatisticGroup, StatisticItem } from '@/components/statistic'
import { Badge } from '@/components/ui/badge'

function IdentifiedByType({ status }: { status: Status['status'] }) {
  const [active, setActive] = useState<string | null>(null)
  const { matched, matched_by_type: counts } = status
  if (!matched || !counts) return null

  const segments = catalogCategories
    .map(({ id, label }) => ({
      id,
      label,
      value: counts[id],
      color: metadataCatalogColor(id),
      detail: `of ${number(matched)} identified ${matched === 1 ? 'torrent' : 'torrents'}`,
    }))
    .sort((a, b) => b.value - a.value)

  return (
    <StatisticGroup
      title="Identified torrents by metadata type"
      help="Each identified torrent counts once, even when several torrents match the same work. Videos include movies and series."
      columns={5}
      footer={
        <SegmentedBar
          segments={segments}
          total={matched}
          label="Share of identified torrents by metadata type"
          activeId={active}
          onActiveChange={setActive}
        />
      }
    >
      {segments.map(({ id, label, value, color, detail }) => (
        <StatisticItem
          key={id}
          label={label}
          value={percentage(value, matched)}
          detail={`(${number(value)})`}
          indicator={color}
          dimmed={active !== null && active !== id}
          onHighlight={value > 0 ? (highlight) => setActive(highlight ? id : null) : undefined}
          tooltip={
            <TooltipMetric
              color={color}
              label={label}
              value={number(value)}
              share={percentage(value, matched)}
              detail={detail}
            />
          }
        />
      ))}
    </StatisticGroup>
  )
}

export function IdentificationStatistics() {
  const date = useDate()
  const navigate = useNavigate()
  const [activeDecision, setActiveDecision] = useState<string | null>(null)
  const [activeEnrichment, setActiveEnrichment] = useState<string | null>(null)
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

  const coverageSegments: ChartSegment[] = identificationStatuses.map((decision) => {
    const count = status.status[decision === 'pending' ? 'matching_pending' : decision]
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

  const members = status.status.correspondence_members ?? 0
  const enriched = Math.min(status.status.correspondence_enriched ?? 0, members)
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
      {notice}
      <StatisticGroup
        title="Identification coverage"
        columns={4}
        footer={
          total > 0 ? (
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
          const count = status.status[decision === 'pending' ? 'matching_pending' : decision]
          const label =
            decision === 'matched' ? 'Identified' : identificationResults[decision].label
          const color = identificationColors[decision]
          return (
            <StatisticItem
              key={decision}
              label={label}
              linkLabel={decision === 'matched' ? 'View identified torrents' : undefined}
              value={count}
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
              to={`${identificationResultsPath}?match_status=${decision}`}
            />
          )
        })}
      </StatisticGroup>
      <IdentifiedByType status={status.status} />
      <div className="grid gap-4 lg:grid-cols-2">
        <StatisticGroup
          title="Cross-source correspondences"
          columns={2}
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
        >
          <StatisticItem
            label="Groups"
            value={status.status.correspondence_groups ?? 0}
            to={identificationCorrespondencesPath}
            help="Verified release groups linking identical torrents across multiple sources."
          />
          <StatisticItem
            label="Linked torrents"
            value={members}
            to={identificationCorrespondencesPath}
            tooltip={
              total > 0 && members > 0 ? (
                <TooltipMetric
                  label="Linked torrents"
                  value={number(members)}
                  share={percentage(members, total)}
                  detail={`of ${number(total)} imported torrents`}
                />
              ) : undefined
            }
          />
          <StatisticItem
            label="Enriched torrents"
            value={status.status.correspondence_enriched ?? 0}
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
                  value={number(status.status.correspondence_enriched ?? 0)}
                  share={percentage(enriched, members)}
                  detail={`of ${number(members)} linked torrents`}
                />
              ) : undefined
            }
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
