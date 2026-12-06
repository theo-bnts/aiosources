import { useMemo, useState } from 'react'
import { CloudArrowDownIcon, PlugsConnectedIcon } from '@phosphor-icons/react'
import { useQuery } from '@tanstack/react-query'
import { Link, useNavigate } from 'react-router-dom'
import { SegmentedBar, TooltipMetric } from '@/components/charts'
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
              footer={
                total > 0 ? (
                  <SegmentedBar
                    size="sm"
                    tooltipSide="bottom"
                    label="File origin split"
                    total={total}
                    activeId={activeOrigin}
                    onActiveChange={setActiveOrigin}
                    segments={[
                      {
                        id: 'local',
                        label: 'Local sources',
                        value: local,
                        color: chartColors.accent,
                        detail: `of ${number(total)} imported files`,
                      },
                      {
                        id: 'remote',
                        label: 'Remote catalogs',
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
                segments={grouped.segments.map((segment) => {
                  const target = segment.source
                    ? `${filesExplorerPath}?${params({ provider: segment.source.id })}`
                    : undefined
                  return {
                    id: segment.id,
                    label: segment.label,
                    inlineLabel: segment.source ? segment.label : 'Other sources',
                    value: segment.value,
                    color: segment.color,
                    to: target,
                    detail: `of ${number(total)} imported files`,
                    onClick: target ? () => navigate(target) : undefined,
                    overflowChildren: segment.groupedItems?.map((entry) => ({
                      id: entry.id,
                      label: entry.label,
                      value: entry.value,
                      color: chartColors.neutral,
                      to: `${filesExplorerPath}?${params({ provider: entry.id })}`,
                      detail: `of ${number(total)} imported files`,
                    })),
                  }
                })}
              />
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
