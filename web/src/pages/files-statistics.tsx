import { useMemo, useState } from 'react'
import { CloudArrowDownIcon, PlugsConnectedIcon } from '@phosphor-icons/react'
import { useQuery } from '@tanstack/react-query'
import { Link, useNavigate } from 'react-router-dom'
import {
  ChartTooltip,
  DonutChart,
  LegendDot,
  SegmentedBar,
  TooltipMetric,
} from '@/components/charts'
import { Empty, ErrorNotice, Loading } from '@/components/common'
import { useSourceTorrentStats } from '@/components/source-torrent-stats'
import { StatisticGroup, StatisticItem } from '@/components/statistic'
import { Button } from '@/components/ui/button'
import { api, params } from '@/lib/api'
import { chartColors, groupTopSegments } from '@/lib/charts'
import { number, percentage } from '@/lib/format'
import { compareListNames } from '@/lib/list-view'
import { routes } from '@/lib/routes'
import { filesExplorerPath } from '@/lib/source-navigation'
import type { Items, ProviderSummary } from '@/lib/types'
import { cn } from '@/lib/utils'

const OTHER_SOURCES_ID = '__other_sources__'

export default function FilesStatisticsPage() {
  const navigate = useNavigate()
  const [activeOrigin, setActiveOrigin] = useState<string | null>(null)
  const [activeSource, setActiveSource] = useState<string | null>(null)
  const providers = useQuery({
    queryKey: ['providers'],
    queryFn: ({ signal }) => api<Items<ProviderSummary>>('/providers', { signal }),
  })
  const counts = useSourceTorrentStats(true)
  const total = counts.totals?.imported
  const rows = useMemo(
    () =>
      (providers.data?.items ?? [])
        .map((source) => ({
          id: source.id,
          name: source.name || source.id,
          remote: source.remote_catalog,
          imported: counts.bySource.get(source.id)?.imported ?? 0,
        }))
        .filter(({ imported }) => imported > 0)
        .sort((a, b) => b.imported - a.imported || compareListNames(a, b)),
    [providers.data, counts.bySource],
  )
  let local = 0
  let remote = 0
  for (const row of rows) {
    if (row.remote) remote += row.imported
    else local += row.imported
  }

  const grouped = useMemo(
    () =>
      groupTopSegments(
        rows.map((row) => ({ id: row.id, label: row.name, value: row.imported })),
        { maxItems: 10, otherLabel: 'Other sources', otherId: OTHER_SOURCES_ID },
      ),
    [rows],
  )

  const dominantOrigin =
    local >= remote
      ? { value: percentage(local, total ?? 0), label: 'local' }
      : { value: percentage(remote, total ?? 0), label: 'remote' }

  return (
    <div className="page">
      <ErrorNotice error={providers.error} retry={() => void providers.refetch()} />
      <ErrorNotice error={counts.error} retry={() => void counts.refetch()} />
      {(counts.isPending || providers.isPending) && <Loading label="Loading file statistics" />}
      {total !== undefined && providers.data && (
        <>
          <div className="grid gap-4 md:grid-cols-2">
            <StatisticGroup
              title="Catalog"
              help="Each published record counts once per source. The same torrent can appear in multiple sources."
              columns={1}
            >
              <StatisticItem
                label="Imported files"
                value={total}
                size="hero"
                to={filesExplorerPath}
              />
            </StatisticGroup>
            <StatisticGroup
              title="Origin"
              columns={2}
              aside={
                total > 0 ? (
                  <DonutChart
                    label="File origin split"
                    size={88}
                    strokeWidth={9}
                    total={total}
                    centerValue={dominantOrigin.value}
                    centerLabel={dominantOrigin.label}
                    activeId={activeOrigin}
                    onActiveChange={setActiveOrigin}
                    segments={[
                      {
                        id: 'local',
                        label: 'Local sources',
                        shortLabel: 'local',
                        value: local,
                        color: chartColors.accent,
                        detail: `of ${number(total)} imported files`,
                      },
                      {
                        id: 'remote',
                        label: 'Remote catalogs',
                        shortLabel: 'remote',
                        value: remote,
                        color: chartColors.accentSecondary,
                        detail: `of ${number(total)} imported files`,
                      },
                    ]}
                  />
                ) : undefined
              }
            >
              <StatisticItem
                label="Local sources"
                value={local}
                indicator={chartColors.accent}
                dimmed={activeOrigin !== null && activeOrigin !== 'local'}
                onHighlight={
                  total > 0 && local > 0
                    ? (active) => setActiveOrigin(active ? 'local' : null)
                    : undefined
                }
                tooltip={
                  total > 0 ? (
                    <TooltipMetric
                      color={chartColors.accent}
                      label="Local sources"
                      value={number(local)}
                      share={percentage(local, total)}
                      detail={`of ${number(total)} imported files`}
                    />
                  ) : undefined
                }
              />
              <StatisticItem
                label="Remote catalogs"
                value={remote}
                indicator={chartColors.accentSecondary}
                dimmed={activeOrigin !== null && activeOrigin !== 'remote'}
                onHighlight={
                  total > 0 && remote > 0
                    ? (active) => setActiveOrigin(active ? 'remote' : null)
                    : undefined
                }
                tooltip={
                  total > 0 ? (
                    <TooltipMetric
                      color={chartColors.accentSecondary}
                      label="Remote catalogs"
                      value={number(remote)}
                      share={percentage(remote, total)}
                      detail={`of ${number(total)} imported files`}
                    />
                  ) : undefined
                }
              />
            </StatisticGroup>
          </div>
          {rows.length > 0 && total > 0 && (
            <section className="section-card" aria-labelledby="files-by-source">
              <h2 className="section-title" id="files-by-source">
                Files by source
              </h2>
              <SegmentedBar
                size="lg"
                label="Files distribution by source"
                total={total}
                activeId={activeSource}
                onActiveChange={setActiveSource}
                segments={grouped.segments.map((segment) => ({
                  id: segment.id,
                  label: segment.label,
                  inlineLabel: segment.source ? segment.label : 'Other sources',
                  value: segment.value,
                  color: segment.color,
                  detail: segment.source
                    ? `of ${number(total)} imported files · Click to browse`
                    : `of ${number(total)} imported files`,
                  onClick: segment.source
                    ? () =>
                        navigate(`${filesExplorerPath}?${params({ provider: segment.source!.id })}`)
                    : undefined,
                }))}
              />
              <ul
                className="flex flex-wrap items-center gap-x-5 gap-y-2 text-sm"
                aria-label="Sources with imported files"
                onMouseLeave={() => setActiveSource(null)}
              >
                {rows.map((row) => {
                  const segmentKey = grouped.otherIds.has(row.id) ? OTHER_SOURCES_ID : row.id
                  const color = grouped.colorById.get(row.id) ?? chartColors.accent
                  const isDimmed = activeSource !== null && activeSource !== segmentKey
                  return (
                    <li
                      key={row.id}
                      className={cn(
                        'min-w-0 transition-opacity duration-200',
                        isDimmed && 'opacity-35',
                      )}
                      onMouseEnter={() => setActiveSource(segmentKey)}
                    >
                      <ChartTooltip
                        side="bottom"
                        content={
                          <TooltipMetric
                            color={color}
                            label={row.name}
                            value={number(row.imported)}
                            share={percentage(row.imported, total)}
                            detail={`of ${number(total)} imported files`}
                          />
                        }
                      >
                        <Link
                          className="inline-flex min-w-0 items-center gap-2 text-foreground/90 underline-offset-4 transition-colors hover:text-primary hover:underline"
                          to={`${filesExplorerPath}?${params({ provider: row.id })}`}
                        >
                          <LegendDot color={color} />
                          <span className="truncate">{row.name}</span>
                        </Link>
                      </ChartTooltip>
                    </li>
                  )
                })}
              </ul>
            </section>
          )}
          {total === 0 && (
            <Empty
              title="No imported files"
              description="Files appear here when a source import or remote catalog sync publishes them."
              action={
                <div className="flex flex-wrap gap-2">
                  <Button asChild variant="outline">
                    <Link to={routes.sources.indexers.torrents.settings}>
                      <PlugsConnectedIcon aria-hidden="true" />
                      Open source settings
                    </Link>
                  </Button>
                  <Button asChild variant="outline">
                    <Link to={routes.sources.remoteCatalogs.settings}>
                      <CloudArrowDownIcon aria-hidden="true" />
                      Open remote catalogs
                    </Link>
                  </Button>
                </div>
              }
            />
          )}
        </>
      )}
    </div>
  )
}
