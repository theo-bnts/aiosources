import { InfoTip } from '@/components/ui/info-tip'
import { debridProviders } from '@/lib/debrid'
import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { api, COLLECTION_REFRESH_INTERVAL } from '@/lib/api'
import { number, percentage, useDate } from '@/lib/format'
import { routes } from '@/lib/routes'
import type { Config } from '@/lib/aiosource-types'
import { ErrorNotice, Loading } from '@/components/common'
import { Badge } from '@/components/ui/badge'
import { StatisticGroup, StatisticItem } from '@/components/statistic'

type CacheStats = {
  service: string
  cached: number
  uncached: number
  last_checked: string
  checks?: { cached: number; uncached: number; last_checked: string | null }
}

export function DebridStatistics({ config }: { config: Config }) {
  const date = useDate()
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
              >
                <StatisticItem
                  label="Cached"
                  value={totals.cached}
                  detail={`(${percentage(totals.cached, totals.cached + totals.uncached)})`}
                />
                <StatisticItem
                  label="Not cached"
                  value={totals.uncached}
                  detail={`(${percentage(totals.uncached, totals.cached + totals.uncached)})`}
                />
              </StatisticGroup>
              <StatisticGroup title="Instance accounts" columns={2}>
                <StatisticItem
                  label="Configured services"
                  value={debridProviders.filter((provider) => config[provider.secret]).length}
                  detail={`/ ${debridProviders.length}`}
                />
                <StatisticItem label="Account observations" value={totals.account} />
              </StatisticGroup>
            </div>
            <div className="grid items-stretch gap-4 md:grid-cols-2 xl:grid-cols-3">
              {debridProviders.map((provider) => {
                const { id: service, name } = provider
                const configured = Boolean(config[provider.secret])
                const item = query.data.items.find((item) => item.service === service)
                const counts = item?.checks ?? item
                const cached = counts?.cached ?? 0,
                  uncached = counts?.uncached ?? 0,
                  total = cached + uncached
                const positiveOnly =
                  'positiveOnly' in provider && provider.positiveOnly && uncached === 0
                return (
                  <section className="statistic-card flex h-full flex-col gap-5" key={service}>
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex min-w-0 items-center gap-1.5">
                        <h3 className="section-title mb-0">
                          <Link
                            className="data-link"
                            to={`${routes.debrid.settings}#${provider.secret}`}
                          >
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
                      <div>
                        <dt className="text-sm text-muted-foreground">Cached</dt>
                        <dd className="mt-1.5 flex flex-wrap items-baseline gap-x-1.5 text-xl font-semibold tabular-nums text-primary">
                          <span>{number(cached)}</span>
                          {!positiveOnly && (
                            <>
                              {' '}
                              <span className="text-xs font-normal text-muted-foreground">
                                ({percentage(cached, total)})
                              </span>
                            </>
                          )}
                        </dd>
                      </div>
                      <div>
                        <dt className="text-sm text-muted-foreground">Not cached</dt>
                        <dd className="mt-1.5 flex flex-wrap items-baseline gap-x-1.5 text-xl font-semibold tabular-nums">
                          {positiveOnly ? (
                            <span className="text-sm font-normal text-muted-foreground">
                              Not reported
                            </span>
                          ) : (
                            <>
                              <span>{number(uncached)}</span>{' '}
                              <span className="text-xs font-normal text-muted-foreground">
                                ({percentage(uncached, total)})
                              </span>
                            </>
                          )}
                        </dd>
                      </div>
                    </dl>
                    {total > 0 && (
                      <p className="help">
                        {`${number(total)} ${item?.checks ? 'account checks' : 'shared observations'} · Last check: ${date(counts?.last_checked ?? undefined)}`}
                      </p>
                    )}
                    {item?.checks && (
                      <p className="help">
                        Shared cache: {number(item.cached)} cached · {number(item.uncached)} not
                        cached
                      </p>
                    )}
                  </section>
                )
              })}
            </div>
          </section>
        )
      )}
    </>
  )
}
