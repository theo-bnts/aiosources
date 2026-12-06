import { useState } from 'react'
import { InfoTip } from '@/components/ui/info-tip'
import { chartColors } from '@/lib/charts'
import { debridProviders } from '@/lib/debrid'
import { useQuery } from '@tanstack/react-query'
import { Link, useNavigate } from 'react-router-dom'
import { api, COLLECTION_REFRESH_INTERVAL } from '@/lib/api'
import { number, percentage, useDate } from '@/lib/format'
import { routes } from '@/lib/routes'
import type { Config } from '@/lib/aiosource-types'
import {
  ChartTooltip,
  DonutChart,
  LegendDot,
  SegmentedBar,
  StatusPills,
  TooltipMetric,
} from '@/components/charts'
import { ErrorNotice, Loading } from '@/components/common'
import { Badge } from '@/components/ui/badge'
import { StatisticGroup, StatisticItem } from '@/components/statistic'
import { cn } from '@/lib/utils'

type CacheStats = {
  service: string
  cached: number
  uncached: number
  last_checked: string
  checks?: { cached: number; uncached: number; last_checked: string | null }
}

function ProviderCacheCard({
  provider,
  configured,
  item,
  date,
}: {
  provider: (typeof debridProviders)[number]
  configured: boolean
  item?: CacheStats
  date: ReturnType<typeof useDate>
}) {
  const [active, setActive] = useState<string | null>(null)
  const { name } = provider
  const counts = item?.checks ?? item
  const cached = counts?.cached ?? 0
  const uncached = counts?.uncached ?? 0
  const total = cached + uncached
  const positiveOnly = 'positiveOnly' in provider && provider.positiveOnly && uncached === 0
  const observationKind = item?.checks ? 'account checks' : 'shared observations'

  return (
    <section className="statistic-card flex h-full flex-col gap-5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-1.5">
          <h3 className="section-title mb-0">
            <Link className="data-link" to={`${routes.debrid.settings}#${provider.secret}`}>
              {name}
            </Link>
          </h3>
          {'hint' in provider && <InfoTip label={name}>{provider.hint}</InfoTip>}
        </div>
        <Badge variant={configured ? 'success' : 'secondary'}>
          {configured ? 'Configured' : 'Not configured'}
        </Badge>
      </div>

      <dl className="grid grid-cols-2 gap-4">
        <div
          className={cn(
            'min-w-0 transition-opacity duration-200',
            active !== null && active !== 'cached' && 'opacity-40',
          )}
          onMouseEnter={() => {
            if (!positiveOnly && cached > 0) setActive('cached')
          }}
          onMouseLeave={() => setActive(null)}
        >
          <dt className="flex items-center gap-1.5 text-sm text-muted-foreground">
            <LegendDot color={chartColors.positive} />
            Cached
          </dt>
          <dd className="mt-1.5 text-xl font-semibold tabular-nums text-foreground">
            {!positiveOnly && total > 0 ? (
              <ChartTooltip
                content={
                  <TooltipMetric
                    color={chartColors.positive}
                    label="Cached"
                    value={number(cached)}
                    share={percentage(cached, total)}
                    detail={`of ${number(total)} ${observationKind}`}
                  />
                }
              >
                <span className="cursor-default">{number(cached)}</span>
              </ChartTooltip>
            ) : (
              <span>{number(cached)}</span>
            )}
          </dd>
        </div>
        <div
          className={cn(
            'min-w-0 transition-opacity duration-200',
            active !== null && active !== 'uncached' && 'opacity-40',
          )}
          onMouseEnter={() => {
            if (!positiveOnly && uncached > 0) setActive('uncached')
          }}
          onMouseLeave={() => setActive(null)}
        >
          <dt className="flex items-center gap-1.5 text-sm text-muted-foreground">
            {!positiveOnly && <LegendDot color={chartColors.neutral} />}
            Not cached
          </dt>
          <dd className="mt-1.5 text-xl font-semibold tabular-nums">
            {positiveOnly ? (
              <span className="text-sm font-normal text-muted-foreground">Not reported</span>
            ) : total > 0 ? (
              <ChartTooltip
                content={
                  <TooltipMetric
                    color={chartColors.neutral}
                    label="Not cached"
                    value={number(uncached)}
                    share={percentage(uncached, total)}
                    detail={`of ${number(total)} ${observationKind}`}
                  />
                }
              >
                <span className="cursor-default">{number(uncached)}</span>
              </ChartTooltip>
            ) : (
              <span>{number(uncached)}</span>
            )}
          </dd>
        </div>
      </dl>

      {!positiveOnly && total > 0 && (
        <SegmentedBar
          size="sm"
          tooltipSide="bottom"
          label={`${name} cache availability`}
          total={total}
          activeId={active}
          onActiveChange={setActive}
          segments={[
            {
              id: 'cached',
              label: 'Cached',
              value: cached,
              color: chartColors.positive,
              detail: `of ${number(total)} ${observationKind}`,
            },
            {
              id: 'uncached',
              label: 'Not cached',
              value: uncached,
              color: chartColors.neutral,
              detail: `of ${number(total)} ${observationKind}`,
            },
          ]}
        />
      )}

      {total > 0 && (
        <p className="help">
          {`${number(total)} ${observationKind} · Last check: ${date(counts?.last_checked ?? undefined)}`}
        </p>
      )}
      {item?.checks && (
        <p className="help">
          Shared cache: {number(item.cached)} cached · {number(item.uncached)} not cached
        </p>
      )}
    </section>
  )
}

export function DebridStatistics({ config }: { config: Config }) {
  const date = useDate()
  const navigate = useNavigate()
  const [activeShared, setActiveShared] = useState<string | null>(null)
  const query = useQuery({
    queryKey: ['debrid-statistics'],
    queryFn: ({ signal }) => api<{ items: CacheStats[] }>('/debrid/statistics', { signal }),
    refetchInterval: COLLECTION_REFRESH_INTERVAL,
  })
  const totals = (query.data?.items ?? []).reduce(
    (sum, item) => ({
      cached: sum.cached + item.cached,
      uncached: sum.uncached + item.uncached,
      account: sum.account + (item.checks ? item.checks.cached + item.checks.uncached : 0),
    }),
    { cached: 0, uncached: 0, account: 0 },
  )
  const sharedTotal = totals.cached + totals.uncached
  const configuredCount = debridProviders.filter((provider) => config[provider.secret]).length
  return (
    <>
      <ErrorNotice error={query.error} retry={() => void query.refetch()} />
      {query.isPending ? (
        <Loading label="Loading cache statistics" />
      ) : (
        query.data && (
          <section className="space-y-5" aria-label="Availability checks">
            <div className="grid gap-4 lg:grid-cols-2">
              <StatisticGroup
                title="Shared cache"
                help="Last known result per torrent and service within the cache period; not the percentage of your catalog available at the provider. Shared cache counts include only reusable observations."
                columns={2}
                aside={
                  sharedTotal > 0 ? (
                    <DonutChart
                      label="Shared cache ratio"
                      size={88}
                      strokeWidth={9}
                      total={sharedTotal}
                      centerValue={percentage(totals.cached, sharedTotal)}
                      centerLabel="cached"
                      activeId={activeShared}
                      onActiveChange={setActiveShared}
                      segments={[
                        {
                          id: 'cached',
                          label: 'Cached',
                          shortLabel: 'cached',
                          value: totals.cached,
                          color: chartColors.positive,
                          detail: `of ${number(sharedTotal)} observations`,
                        },
                        {
                          id: 'uncached',
                          label: 'Not cached',
                          shortLabel: 'uncached',
                          value: totals.uncached,
                          color: chartColors.neutral,
                          detail: `of ${number(sharedTotal)} observations`,
                        },
                      ]}
                    />
                  ) : undefined
                }
              >
                <StatisticItem
                  label="Cached"
                  value={totals.cached}
                  indicator={chartColors.positive}
                  dimmed={activeShared !== null && activeShared !== 'cached'}
                  onHighlight={
                    totals.cached > 0
                      ? (active) => setActiveShared(active ? 'cached' : null)
                      : undefined
                  }
                  tooltip={
                    sharedTotal > 0 ? (
                      <TooltipMetric
                        color={chartColors.positive}
                        label="Cached"
                        value={number(totals.cached)}
                        share={percentage(totals.cached, sharedTotal)}
                        detail={`of ${number(sharedTotal)} shared observations`}
                      />
                    ) : undefined
                  }
                />
                <StatisticItem
                  label="Not cached"
                  value={totals.uncached}
                  indicator={chartColors.neutral}
                  dimmed={activeShared !== null && activeShared !== 'uncached'}
                  onHighlight={
                    totals.uncached > 0
                      ? (active) => setActiveShared(active ? 'uncached' : null)
                      : undefined
                  }
                  tooltip={
                    sharedTotal > 0 ? (
                      <TooltipMetric
                        color={chartColors.neutral}
                        label="Not cached"
                        value={number(totals.uncached)}
                        share={percentage(totals.uncached, sharedTotal)}
                        detail={`of ${number(sharedTotal)} shared observations`}
                      />
                    ) : undefined
                  }
                />
              </StatisticGroup>
              <StatisticGroup
                title="Instance accounts"
                columns={2}
                footer={
                  <StatusPills
                    label="Configured debrid services"
                    items={debridProviders.map((provider) => {
                      const active = Boolean(config[provider.secret])
                      return {
                        id: provider.id,
                        label: provider.name,
                        status: active ? 'Configured' : 'Not configured',
                        active,
                        color: chartColors.positive,
                        onClick: () => navigate(`${routes.debrid.settings}#${provider.secret}`),
                      }
                    })}
                  />
                }
              >
                <StatisticItem
                  label="Configured services"
                  value={configuredCount}
                  detail={`/ ${debridProviders.length}`}
                  tooltip={
                    <TooltipMetric
                      color={configuredCount > 0 ? chartColors.positive : chartColors.neutral}
                      label="Configured services"
                      value={`${configuredCount} / ${debridProviders.length}`}
                      share={percentage(configuredCount, debridProviders.length)}
                    />
                  }
                />
                <StatisticItem label="Account observations" value={totals.account} />
              </StatisticGroup>
            </div>
            <div className="grid items-stretch gap-4 md:grid-cols-2 xl:grid-cols-3">
              {debridProviders.map((provider) => (
                <ProviderCacheCard
                  key={provider.id}
                  provider={provider}
                  configured={Boolean(config[provider.secret])}
                  item={query.data.items.find((entry) => entry.service === provider.id)}
                  date={date}
                />
              ))}
            </div>
          </section>
        )
      )}
    </>
  )
}
