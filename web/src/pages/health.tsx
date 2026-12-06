import { useState } from 'react'
import { InfoTip } from '@/components/ui/info-tip'
import { useQuery } from '@tanstack/react-query'
import { api, AUTO_REFRESH_INTERVAL } from '@/lib/api'
import { chartColors, headroomColor } from '@/lib/charts'
import { bytes, percentage, useDate } from '@/lib/format'
import type { SystemHealth } from '@/lib/health-types'
import { ChartTooltip, LegendDot, SegmentedBar, TooltipMetric } from '@/components/charts'
import { ErrorNotice, Loading } from '@/components/common'
import { Badge } from '@/components/ui/badge'
import { storageStatus } from '@/lib/storage-status'
import { StorageSettingsPanel } from '@/components/storage-settings'
import { StorageBreakdown } from '@/components/storage-breakdown'
import { cn } from '@/lib/utils'

export function HealthPage() {
  const date = useDate()
  const [activeDbPart, setActiveDbPart] = useState<string | null>(null)
  const [activeDiskPart, setActiveDiskPart] = useState<string | null>(null)
  const query = useQuery({
    queryKey: ['system-health'],
    queryFn: ({ signal }) => api<SystemHealth>('/system-health', { signal }),
    refetchInterval: AUTO_REFRESH_INTERVAL,
  })
  const report = query.data
  const stale =
    Boolean(query.error) ||
    Boolean(report && Date.now() - Date.parse(report.checked_at) > 3 * 60_000)
  const database =
    report && storageStatus(report.database.available, report.database.measured_at, stale)
  const disk = report && storageStatus(report.disk.available, report.disk.measured_at, stale)

  const dbTableBytes =
    report?.database.categories.reduce(
      (sum, category) => sum + Math.max(0, category.table_bytes),
      0,
    ) ?? 0
  const dbIndexBytes =
    report?.database.categories.reduce(
      (sum, category) => sum + Math.max(0, category.index_bytes),
      0,
    ) ?? 0
  const dbOverheadBytes = Math.max(0, report?.database.other_database_bytes ?? 0)
  const dbPartsTotal = dbTableBytes + dbIndexBytes + dbOverheadBytes
  const dbParts = [
    { id: 'data', label: 'Data', value: dbTableBytes, color: chartColors.accent },
    { id: 'indexes', label: 'Indexes', value: dbIndexBytes, color: chartColors.accentSecondary },
    { id: 'overhead', label: 'Overhead', value: dbOverheadBytes, color: chartColors.neutral },
  ].filter((part) => part.value > 0)

  const diskTotal = Math.max(0, report?.disk.total_bytes ?? 0)
  const diskAvailable = Math.min(diskTotal, Math.max(0, report?.disk.available_bytes ?? 0))
  const diskUsed = Math.max(0, diskTotal - diskAvailable)
  const diskFreeColor = headroomColor(diskTotal > 0 ? diskAvailable / diskTotal : 0)
  const diskParts = [
    {
      id: 'used',
      label: 'Used space',
      short: 'Used',
      value: diskUsed,
      color: chartColors.neutralSoft,
      tooltipColor: chartColors.neutral,
    },
    {
      id: 'free',
      label: 'Free space',
      short: 'Free',
      value: diskAvailable,
      color: diskFreeColor,
      tooltipColor: diskFreeColor,
    },
  ]

  return (
    <div className="page">
      <ErrorNotice error={query.error} retry={() => void query.refetch()} />
      {query.isPending ? (
        <Loading label="Loading storage measurements" />
      ) : (
        report && (
          <>
            <div className="grid items-stretch gap-4 lg:grid-cols-2">
              <section className="statistic-card flex flex-col gap-4">
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <h2 className="stat-group-title">PostgreSQL database</h2>
                  {database?.label !== 'Available' && (
                    <Badge variant={database?.variant}>{database?.label}</Badge>
                  )}
                </div>
                {report.database.measured_at ? (
                  <>
                    <div className="space-y-1.5">
                      <p className="stat-value-hero">{bytes(report.database.total_bytes)}</p>
                      <p className="help">Measured {date(report.database.measured_at)}.</p>
                    </div>
                    {report.database.total_bytes > 0 && dbPartsTotal > 0 && (
                      <div className="mt-auto space-y-2.5 pt-1">
                        <SegmentedBar
                          size="sm"
                          tooltipSide="bottom"
                          label="PostgreSQL allocation by data, indexes and overhead"
                          total={report.database.total_bytes}
                          formatValue={bytes}
                          activeId={activeDbPart}
                          onActiveChange={setActiveDbPart}
                          segments={dbParts.map((part) => ({
                            id: part.id,
                            label: part.label,
                            value: part.value,
                            color: part.color,
                            detail: `of ${bytes(report.database.total_bytes)}`,
                          }))}
                        />
                        <div
                          className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground"
                          onPointerLeave={(event) => {
                            if (event.pointerType === 'mouse') setActiveDbPart(null)
                          }}
                        >
                          {dbParts.map((part) => (
                            <ChartTooltip
                              key={part.id}
                              side="bottom"
                              onTouchOpenChange={(open) => setActiveDbPart(open ? part.id : null)}
                              content={
                                <TooltipMetric
                                  color={part.color}
                                  label={part.label}
                                  value={bytes(part.value)}
                                  share={percentage(part.value, report.database.total_bytes)}
                                  detail={`of ${bytes(report.database.total_bytes)}`}
                                />
                              }
                            >
                              <span
                                tabIndex={0}
                                role="img"
                                aria-label={`${part.label}: ${bytes(part.value)} (${percentage(part.value, report.database.total_bytes)})`}
                                className={cn(
                                  'inline-flex cursor-default items-center gap-1.5 rounded-sm outline-none transition-opacity duration-200 focus-visible:ring-2 focus-visible:ring-ring',
                                  activeDbPart !== null && activeDbPart !== part.id && 'opacity-40',
                                )}
                                onPointerEnter={(event) => {
                                  if (event.pointerType === 'mouse') setActiveDbPart(part.id)
                                }}
                              >
                                <LegendDot color={part.color} size="xs" />
                                <span>{part.label}</span>
                              </span>
                            </ChartTooltip>
                          ))}
                        </div>
                      </div>
                    )}
                  </>
                ) : (
                  <p className="help">No database measurement available yet.</p>
                )}
                {!report.database.available && (
                  <p className="notice notice-warning" role="status">
                    The database could not be measured. Earlier values remain visible and may be out
                    of date.
                  </p>
                )}
              </section>
              <section className="statistic-card flex flex-col gap-4">
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <div className="flex min-w-0 items-center gap-1.5">
                    <h2 className="stat-group-title">Local available space</h2>
                    <InfoTip label="Local available space" size="sm">
                      Space available to AIOSources on this server. PostgreSQL may use another
                      volume or server.
                    </InfoTip>
                  </div>
                  {disk?.label !== 'Available' && (
                    <Badge variant={disk?.variant}>{disk?.label}</Badge>
                  )}
                </div>
                {report.disk.available ? (
                  <>
                    <div className="space-y-1.5">
                      <p className="stat-value-hero flex flex-wrap items-baseline gap-x-2 gap-y-1">
                        <span>{bytes(report.disk.available_bytes)}</span>
                        <span className="text-sm font-normal tracking-normal text-muted-foreground">
                          of {bytes(report.disk.total_bytes)}
                        </span>
                      </p>
                      <p className="help">Measured {date(report.disk.measured_at)}.</p>
                    </div>
                    {diskTotal > 0 && (
                      <div className="mt-auto space-y-2.5 pt-1">
                        <SegmentedBar
                          size="sm"
                          tooltipSide="bottom"
                          label="Local filesystem capacity"
                          total={diskTotal}
                          formatValue={bytes}
                          activeId={activeDiskPart}
                          onActiveChange={setActiveDiskPart}
                          segments={diskParts.map((part) => ({
                            id: part.id,
                            label: part.label,
                            value: part.value,
                            color: part.color,
                            detail: `of ${bytes(diskTotal)}`,
                          }))}
                        />
                        <div
                          className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground"
                          onPointerLeave={(event) => {
                            if (event.pointerType === 'mouse') setActiveDiskPart(null)
                          }}
                        >
                          {diskParts.map((part) => (
                            <ChartTooltip
                              key={part.id}
                              side="bottom"
                              onTouchOpenChange={(open) => setActiveDiskPart(open ? part.id : null)}
                              content={
                                <TooltipMetric
                                  color={part.tooltipColor}
                                  label={part.label}
                                  value={bytes(part.value)}
                                  share={percentage(part.value, diskTotal)}
                                  detail={`of ${bytes(diskTotal)}`}
                                />
                              }
                            >
                              <span
                                tabIndex={0}
                                role="img"
                                aria-label={`${part.label}: ${bytes(part.value)} (${percentage(part.value, diskTotal)})`}
                                className={cn(
                                  'inline-flex cursor-default items-center gap-1.5 rounded-sm outline-none transition-opacity duration-200 focus-visible:ring-2 focus-visible:ring-ring',
                                  activeDiskPart !== null &&
                                    activeDiskPart !== part.id &&
                                    'opacity-40',
                                )}
                                onPointerEnter={(event) => {
                                  if (event.pointerType === 'mouse' && part.value > 0)
                                    setActiveDiskPart(part.id)
                                }}
                              >
                                <LegendDot color={part.color} size="xs" />
                                <span>{part.short}</span>
                              </span>
                            </ChartTooltip>
                          ))}
                        </div>
                      </div>
                    )}
                  </>
                ) : (
                  <p className="notice notice-warning" role="status">
                    Local filesystem measurement is unavailable.
                  </p>
                )}
              </section>
            </div>
            <StorageBreakdown report={report} />
          </>
        )
      )}
    </div>
  )
}

export function StorageSettingsPage() {
  return (
    <div className="page">
      <StorageSettingsPanel />
    </div>
  )
}
