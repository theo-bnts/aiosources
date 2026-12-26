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
  CatalogBreakdown,
  CatalogImportCounts,
  CatalogSchedule,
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
    status?.maintenance?.status === 'running' && status.maintenance.scope === 'software'
  const automatic = Boolean(status?.software_enabled)
  const needsAttention = Boolean(software?.error || software?.needs_full_import)
  const iconsMatched = software ? Math.min(software.icons, software.works) : 0
  const overviewLoading = query.isPending ? 'Loading software statistics' : undefined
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
      <CatalogSchedule
        name="software"
        paths={routes.metadata.catalogs.software}
        loading={query.isPending}
        resetting={resetting}
        status={
          software && {
            label: softwareSyncLabel(software, automatic),
            running: software.running,
            automatic,
            needsAttention,
            lastSync: software.last_sync,
            changesThrough: software.nvd_changes_through,
            nextUpdate: software.next_update,
          }
        }
        changesLabel="NVD changes applied through"
        details={[
          {
            label: 'NVD update mode',
            value: software?.nvd_key_configured
              ? 'Incremental API (API key)'
              : 'Incremental API (public rate)',
            to: routes.metadata.catalogs.software.settings,
          },
          {
            label: 'NVD snapshot date',
            value: software?.nvd_snapshot_at ? date(software.nvd_snapshot_at, 'date') : undefined,
          },
        ]}
      />
      {software && (
        <Disclosure title="Import details">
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
                {
                  id: 'wikidata',
                  label: 'Wikidata',
                  value: software.wikidata_icons_indexed,
                  color: softwareSourceColors.wikidata,
                  detail: `of ${number(software.icons_indexed)} indexed icons`,
                },
              ]}
            />
          )}
          <CatalogImportCounts
            read={software.position}
            filtered={software.filtered}
            unreadable={software.skipped}
          />
        </Disclosure>
      )}
    </div>
  )
}
