import { QUERY_KEYS } from '@/lib/query-keys'
import { useQuery } from '@tanstack/react-query'
import { api, LIVE_REFRESH_INTERVAL, COLLECTION_REFRESH_INTERVAL } from '@/lib/api'
import { chartColors } from '@/lib/charts'
import { softwareSourceColors } from '@/lib/chart-categories'
import { routes } from '@/app/navigation/routes'
import type { SoftwareInformationStatus } from '@/features/metadata/lib/types'
import { ProgressMeter, SegmentedBar, TooltipMetric } from '@/components/charts'
import { ErrorNotice } from '@/components/common'
import { Disclosure } from '@/components/ui/disclosure'
import { StatisticGroup, StatisticItem } from '@/components/statistic'
import { number, percentage, useDate } from '@/lib/format'
import { softwareSyncLabel } from '@/features/metadata/lib/information-sync'
import {
  nextUpdateText,
  CatalogActivityBadge,
  CatalogBreakdown,
} from '@/features/statistics/components/catalog-activity'

export function SoftwareStatisticsPage() {
  const date = useDate()
  const query = useQuery({
    queryKey: QUERY_KEYS.aiosourcesSoftware,
    gcTime: 0,
    queryFn: ({ signal }) =>
      api<SoftwareInformationStatus>('/aiosources/information/software', { signal }),
    refetchInterval: (current) =>
      current.state.data?.maintenance?.status === 'running' || current.state.data?.software?.running
        ? LIVE_REFRESH_INTERVAL()
        : COLLECTION_REFRESH_INTERVAL(),
  })
  const status = query.data
  const software = status?.software
  const resetting =
    status?.maintenance?.status === 'running' &&
    (status.maintenance.scope === 'software' || status.maintenance.scope === 'metadata')
  const automatic = Boolean(status?.software_enabled)
  const needsAttention = Boolean(software?.error || software?.needs_full_import)
  const iconsMatched = software ? Math.min(software.icons, software.works) : 0
  const overviewLoading = query.isPending ? 'Loading software statistics' : undefined
  const scheduleLoading = query.isPending ? 'Loading software schedule' : undefined
  return (
    <div className="page">
      <ErrorNotice error={query.error} retry={() => void query.refetch()} />
      <div className="grid gap-4 lg:grid-cols-2">
        <StatisticGroup title="Catalog overview" columns={2}>
          <StatisticItem
            label="Applications"
            value={software?.works ?? 'Not available'}
            loadingLabel={overviewLoading}
          />
          <StatisticItem
            label="Software icons"
            value={software?.icons ?? 'Not available'}
            loadingLabel={overviewLoading}
            tooltip={
              software && software.works > 0 ? (
                <TooltipMetric
                  color={chartColors.accent}
                  label="Icon coverage"
                  value={number(software.icons)}
                  share={percentage(iconsMatched, software.works)}
                  detail={`of ${number(software.works)} applications`}
                />
              ) : undefined
            }
            footer={
              software && software.works > 0 ? (
                <ProgressMeter
                  label="Software icon coverage"
                  value={iconsMatched}
                  total={software.works}
                  color={chartColors.accent}
                  detail={`of ${number(software.works)} applications`}
                />
              ) : undefined
            }
          />
        </StatisticGroup>
        <CatalogBreakdown
          title="Source entries"
          totalLabel="Total entries"
          label="Software source entries breakdown"
          loading={query.isPending}
          segments={
            software
              ? [
                  {
                    id: 'nvd',
                    label: 'NVD CPE entries',
                    value: software.nvd_entries,
                    color: softwareSourceColors.nvd,
                  },
                  {
                    id: 'winget',
                    label: 'WinGet packages',
                    value: software.winget_entries,
                    color: softwareSourceColors.winget,
                  },
                  {
                    id: 'homebrew',
                    label: 'Homebrew Casks',
                    value: software.homebrew_entries,
                    color: softwareSourceColors.homebrew,
                  },
                ]
              : undefined
          }
        />
      </div>
      <StatisticGroup
        title="Synchronization & schedule"
        columns="meta"
        action={
          software ? (
            <CatalogActivityBadge
              historyTo={routes.metadata.catalogs.software.history}
              resetting={resetting}
              running={software.running}
              needsAttention={needsAttention}
            />
          ) : undefined
        }
      >
        <StatisticItem
          label="Synchronization"
          value={
            software
              ? resetting
                ? 'Resetting information'
                : softwareSyncLabel(software, automatic)
              : 'Not available'
          }
          loadingLabel={scheduleLoading}
          size="sm"
          to={software ? routes.metadata.catalogs.software.settings : undefined}
        />
        <StatisticItem
          label="NVD update mode"
          value={
            software
              ? software.nvd_key_configured
                ? 'Incremental API (API key)'
                : 'Incremental API (public rate)'
              : 'Not available'
          }
          loadingLabel={scheduleLoading}
          size="sm"
          to={software ? routes.metadata.catalogs.software.settings : undefined}
        />
        <StatisticItem
          label="Last successful update"
          value={
            software
              ? software.last_sync
                ? date(software.last_sync)
                : 'No completed update'
              : 'Not available'
          }
          loadingLabel={scheduleLoading}
          size="sm"
          to={software ? routes.metadata.catalogs.software.history : undefined}
        />
        <StatisticItem
          label="NVD changes applied through"
          value={
            software
              ? software.nvd_changes_through
                ? date(software.nvd_changes_through)
                : 'Not established'
              : 'Not available'
          }
          loadingLabel={scheduleLoading}
          size="sm"
          to={software ? routes.metadata.catalogs.software.history : undefined}
        />
        <StatisticItem
          label="NVD snapshot date"
          value={
            software
              ? software.nvd_snapshot_at
                ? date(software.nvd_snapshot_at, 'date')
                : 'Not established'
              : 'Not available'
          }
          loadingLabel={scheduleLoading}
          size="sm"
        />
        <StatisticItem
          label="Next automatic update"
          value={
            software
              ? nextUpdateText(date, {
                  resetting,
                  running: software.running,
                  automatic,
                  nextUpdate: software.next_update,
                })
              : 'Not available'
          }
          loadingLabel={scheduleLoading}
          size="sm"
          to={software ? routes.metadata.catalogs.software.settings : undefined}
        />
      </StatisticGroup>
      {software && (
        <Disclosure title="Import details" lazy>
          <dl>
            <div>
              <dt className="text-sm text-muted-foreground">Total icons indexed</dt>
              <dd className="mt-1 font-medium tabular-nums">{number(software.icons_indexed)}</dd>
            </div>
          </dl>
          {software.icons_indexed > 0 && (
            <SegmentedBar
              size="lg"
              label="Indexed icons by source"
              total={software.icons_indexed}
              segments={[
                {
                  id: 'winget',
                  label: 'WinGet',
                  value: software.winget_icons_indexed,
                  color: softwareSourceColors.winget,
                  detail: `of ${number(software.icons_indexed)} indexed icons`,
                },
                {
                  id: 'caskflow',
                  label: 'CaskFlow',
                  value: software.caskflow_icons_indexed,
                  color: softwareSourceColors.caskflow,
                  detail: `of ${number(software.icons_indexed)} indexed icons`,
                },
              ]}
            />
          )}
          <dl className="grid gap-4 sm:grid-cols-3">
            <div>
              <dt className="text-sm text-muted-foreground">Rows processed</dt>
              <dd className="mt-1 font-medium tabular-nums">{number(software.position)}</dd>
            </div>
            <div>
              <dt className="text-sm text-muted-foreground">Excluded by catalog filters</dt>
              <dd className="mt-1 font-medium tabular-nums">{number(software.filtered)}</dd>
            </div>
            <div>
              <dt className="text-sm text-muted-foreground">Skipped records</dt>
              <dd className="mt-1 font-medium tabular-nums">{number(software.skipped)}</dd>
            </div>
          </dl>
        </Disclosure>
      )}
    </div>
  )
}
