import { useState } from 'react'
import { InfoTip } from '@/components/ui/info-tip'
import { chartColors } from '@/lib/charts'
import { debridProviders } from '@/lib/debrid'
import { useQuery } from '@tanstack/react-query'
import { Link, useNavigate } from 'react-router-dom'
import { api, COLLECTION_REFRESH_INTERVAL } from '@/lib/api'
import { number, percentage } from '@/lib/format'
import { routes } from '@/lib/routes'
import type { Config } from '@/lib/aiosource-types'
import {
  ChartTooltip,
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

type CleanupCounts = {
  pending: number
  failed: number
}

function isPositiveOnly(provider: (typeof debridProviders)[number], uncached: number) {
  return 'positiveOnly' in provider && provider.positiveOnly && uncached === 0
}

function DebridCacheLegend({
  activeStatus,
  onActiveChange,
}: {
  activeStatus: string | null
  onActiveChange: (status: string | null) => void
}) {
  const entries = [
    { id: 'cached', label: 'Cached', color: chartColors.positive },
    { id: 'uncached', label: 'Not cached', color: chartColors.neutral },
  ] as const
  return (
    <div
      className="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-xs text-muted-foreground"
      aria-label="Cache status legend"
      onPointerLeave={(event) => {
        if (event.pointerType === 'mouse') onActiveChange(null)
      }}
    >
      {entries.map((entry) => (
        <span
          key={entry.id}
          className={cn(
            'inline-flex cursor-default items-center gap-1.5 transition-opacity duration-200',
            activeStatus !== null && activeStatus !== entry.id && 'opacity-35',
          )}
          onPointerEnter={(event) => {
            if (event.pointerType === 'mouse') onActiveChange(entry.id)
          }}
        >
          <LegendDot color={entry.color} size="xs" />
          {entry.label}
        </span>
      ))}
    </div>
  )
}

function CacheAvailabilityRow({
  title,
  ariaLabel,
  cached,
  uncached,
  positiveOnly,
  detailKind,
  activeStatus,
  onActiveStatusChange,
}: {
  title: string
  ariaLabel: string
  cached: number
  uncached: number
  positiveOnly: boolean
  detailKind: string
  activeStatus: string | null
  onActiveStatusChange: (status: string | null) => void
}) {
  const total = cached + uncached
  if (total === 0) return null
  return (
    <div className="space-y-1.5">
      <p className="text-xs font-medium text-muted-foreground">{title}</p>
      {positiveOnly ? (
        <p className="inline-flex items-center gap-1.5 text-sm text-muted-foreground">
          <LegendDot color={chartColors.positive} size="xs" />
          <span className="font-semibold tabular-nums text-foreground">{number(cached)}</span>
          <span>cached · Not cached not reported</span>
        </p>
      ) : (
        <SegmentedBar
          tooltipSide="bottom"
          label={ariaLabel}
          total={total}
          activeId={activeStatus}
          onActiveChange={onActiveStatusChange}
          segments={[
            {
              id: 'cached',
              label: 'Cached',
              value: cached,
              color: chartColors.positive,
              detail: `of ${number(total)} ${detailKind}`,
            },
            {
              id: 'uncached',
              label: 'Not cached',
              value: uncached,
              color: chartColors.neutral,
              detail: `of ${number(total)} ${detailKind}`,
            },
          ]}
        />
      )}
    </div>
  )
}

function ProviderCacheCard({
  provider,
  configured,
  item,
  cleanup,
  activeStatus,
  onActiveStatusChange,
}: {
  provider: (typeof debridProviders)[number]
  configured: boolean
  item?: CacheStats
  cleanup?: CleanupCounts
  activeStatus: string | null
  onActiveStatusChange: (status: string | null) => void
}) {
  const [activeCleanup, setActiveCleanup] = useState<string | null>(null)
  const { name } = provider
  const accountCached = item?.checks?.cached ?? 0
  const accountUncached = item?.checks?.uncached ?? 0
  const accountTotal = accountCached + accountUncached
  const sharedCached = item?.cached ?? 0
  const sharedUncached = item?.uncached ?? 0
  const sharedTotal = sharedCached + sharedUncached
  const hasObservations = accountTotal > 0 || sharedTotal > 0
  const showCleanup =
    cleanup !== undefined && (configured || cleanup.pending > 0 || cleanup.failed > 0)
  const cleanupTotal = cleanup ? cleanup.pending + cleanup.failed : 0

  return (
    <section className="statistic-card flex h-full flex-col gap-3.5">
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

      {accountTotal > 0 && (
        <CacheAvailabilityRow
          title="Observed checks"
          ariaLabel={`${name} observed checks`}
          cached={accountCached}
          uncached={accountUncached}
          positiveOnly={isPositiveOnly(provider, accountUncached)}
          detailKind="account checks"
          activeStatus={activeStatus}
          onActiveStatusChange={onActiveStatusChange}
        />
      )}

      {sharedTotal > 0 && (
        <CacheAvailabilityRow
          title="Reusable cache"
          ariaLabel={`${name} reusable cache`}
          cached={sharedCached}
          uncached={sharedUncached}
          positiveOnly={isPositiveOnly(provider, sharedUncached)}
          detailKind="reusable observations"
          activeStatus={activeStatus}
          onActiveStatusChange={onActiveStatusChange}
        />
      )}

      {showCleanup && cleanup && (
        <div
          className={cn(
            'mt-auto space-y-2 text-xs text-muted-foreground',
            hasObservations && 'border-t pt-3',
          )}
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="font-medium text-foreground/85">Temporary cleanup</span>
            {cleanupTotal === 0 && <span>None pending</span>}
          </div>
          {cleanupTotal > 0 && (
            <>
              <SegmentedBar
                tooltipSide="bottom"
                label="AllDebrid temporary cleanup queue"
                total={cleanupTotal}
                activeId={activeCleanup}
                onActiveChange={setActiveCleanup}
                segments={[
                  {
                    id: 'pending',
                    label: 'Pending cleanup',
                    value: cleanup.pending,
                    color: chartColors.info,
                    detail: `of ${number(cleanupTotal)} tracked magnets`,
                  },
                  {
                    id: 'failed',
                    label: 'Needing attention',
                    value: cleanup.failed,
                    color: chartColors.danger,
                    detail: `of ${number(cleanupTotal)} tracked magnets`,
                  },
                ]}
              />
              <dl className="flex flex-wrap gap-x-4 gap-y-1">
                <div
                  className={cn(
                    'inline-flex items-center gap-1.5 transition-opacity duration-200',
                    activeCleanup !== null && activeCleanup !== 'pending' && 'opacity-40',
                  )}
                  onPointerEnter={(event) => {
                    if (event.pointerType === 'mouse' && cleanup.pending > 0)
                      setActiveCleanup('pending')
                  }}
                  onPointerLeave={(event) => {
                    if (event.pointerType === 'mouse') setActiveCleanup(null)
                  }}
                >
                  <LegendDot color={chartColors.info} size="xs" />
                  <dt className="inline">Pending: </dt>
                  <dd className="inline tabular-nums text-foreground">
                    <ChartTooltip
                      onTouchOpenChange={(open) => setActiveCleanup(open ? 'pending' : null)}
                      content={
                        <TooltipMetric
                          color={chartColors.info}
                          label="Pending cleanup"
                          value={number(cleanup.pending)}
                          share={percentage(cleanup.pending, cleanupTotal)}
                        />
                      }
                    >
                      <span className="cursor-default">{number(cleanup.pending)}</span>
                    </ChartTooltip>
                  </dd>
                </div>
                <div
                  className={cn(
                    'inline-flex items-center gap-1.5 transition-opacity duration-200',
                    activeCleanup !== null && activeCleanup !== 'failed' && 'opacity-40',
                  )}
                  onPointerEnter={(event) => {
                    if (event.pointerType === 'mouse' && cleanup.failed > 0)
                      setActiveCleanup('failed')
                  }}
                  onPointerLeave={(event) => {
                    if (event.pointerType === 'mouse') setActiveCleanup(null)
                  }}
                >
                  <LegendDot color={chartColors.danger} size="xs" />
                  <dt className="inline">Needing attention: </dt>
                  <dd className="inline tabular-nums text-foreground">
                    <ChartTooltip
                      onTouchOpenChange={(open) => setActiveCleanup(open ? 'failed' : null)}
                      content={
                        <TooltipMetric
                          color={chartColors.danger}
                          label="Needing attention"
                          value={number(cleanup.failed)}
                          share={percentage(cleanup.failed, cleanupTotal)}
                        />
                      }
                    >
                      <span className="cursor-default">{number(cleanup.failed)}</span>
                    </ChartTooltip>
                  </dd>
                </div>
              </dl>
            </>
          )}
          {cleanup.failed > 0 && (
            <p role="alert" className="notice notice-warning notice-compact">
              Retry temporary magnet cleanup in{' '}
              <Link className="data-link" to={`${routes.debrid.settings}#maintenance`}>
                Settings
              </Link>
              .
            </p>
          )}
        </div>
      )}
    </section>
  )
}

export function DebridStatistics({
  config,
  allDebridCleanup,
}: {
  config: Config
  allDebridCleanup?: CleanupCounts
}) {
  const navigate = useNavigate()
  const [activeShared, setActiveShared] = useState<string | null>(null)
  const [activeProviderStatus, setActiveProviderStatus] = useState<string | null>(null)
  const query = useQuery({
    queryKey: ['debrid-statistics'],
    queryFn: ({ signal }) => api<{ items: CacheStats[] }>('/debrid/statistics', { signal }),
    refetchInterval: COLLECTION_REFRESH_INTERVAL,
  })
  const items = query.data?.items ?? []
  const totals = items.reduce(
    (sum, item) => ({
      cached: sum.cached + item.cached,
      uncached: sum.uncached + item.uncached,
      account: sum.account + (item.checks ? item.checks.cached + item.checks.uncached : 0),
    }),
    { cached: 0, uncached: 0, account: 0 },
  )
  const sharedTotal = totals.cached + totals.uncached
  const configuredCount = debridProviders.filter((provider) => config[provider.secret]).length
  const visibleProviders = debridProviders
    .map((provider) => {
      const item = items.find((entry) => entry.service === provider.id)
      const cleanup = provider.id === 'alldebrid' ? allDebridCleanup : undefined
      const accountTotal = (item?.checks?.cached ?? 0) + (item?.checks?.uncached ?? 0)
      const reusableTotal = (item?.cached ?? 0) + (item?.uncached ?? 0)
      const cleanupTotal = cleanup ? cleanup.pending + cleanup.failed : 0
      return { provider, item, cleanup, accountTotal, reusableTotal, cleanupTotal }
    })
    .filter(
      ({ accountTotal, reusableTotal, cleanupTotal }) =>
        accountTotal > 0 || reusableTotal > 0 || cleanupTotal > 0,
    )
  const anyRatioBar = visibleProviders.some(({ provider, item, accountTotal, reusableTotal }) => {
    const accountRatio = accountTotal > 0 && !isPositiveOnly(provider, item?.checks?.uncached ?? 0)
    const reusableRatio = reusableTotal > 0 && !isPositiveOnly(provider, item?.uncached ?? 0)
    return accountRatio || reusableRatio
  })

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
                title="Reusable cache"
                help="Saved, account-independent availability results currently reused across requests within the cache period; not the percentage of your catalog available at the provider."
                columns={2}
                footer={
                  sharedTotal > 0 ? (
                    <SegmentedBar
                      tooltipSide="bottom"
                      label="Reusable cache ratio"
                      total={sharedTotal}
                      activeId={activeShared}
                      onActiveChange={setActiveShared}
                      segments={[
                        {
                          id: 'cached',
                          label: 'Cached',
                          value: totals.cached,
                          color: chartColors.positive,
                          detail: `of ${number(sharedTotal)} reusable observations`,
                        },
                        {
                          id: 'uncached',
                          label: 'Not cached',
                          value: totals.uncached,
                          color: chartColors.neutral,
                          detail: `of ${number(sharedTotal)} reusable observations`,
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
                        detail={`of ${number(sharedTotal)} reusable observations`}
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
                        detail={`of ${number(sharedTotal)} reusable observations`}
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
            {visibleProviders.length > 0 && (
              <div className="space-y-3">
                {anyRatioBar && (
                  <DebridCacheLegend
                    activeStatus={activeProviderStatus}
                    onActiveChange={setActiveProviderStatus}
                  />
                )}
                <div className="grid items-stretch gap-4 md:grid-cols-2 xl:grid-cols-3">
                  {visibleProviders.map(({ provider, item, cleanup }) => (
                    <ProviderCacheCard
                      key={provider.id}
                      provider={provider}
                      configured={Boolean(config[provider.secret])}
                      item={item}
                      cleanup={cleanup}
                      activeStatus={activeProviderStatus}
                      onActiveStatusChange={setActiveProviderStatus}
                    />
                  ))}
                </div>
              </div>
            )}
          </section>
        )
      )}
    </>
  )
}
