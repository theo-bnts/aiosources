import { useMemo, useState } from 'react'
import {
  ArrowSquareOutIcon,
  CheckCircleIcon,
  InfoIcon,
  WarningCircleIcon,
} from '@phosphor-icons/react'
import { number, percentage, useDate } from '@/lib/format'
import { cn } from '@/lib/utils'
import {
  buildVerdictSegments,
  isSafeVirusTotalURL,
  reportCautionNote,
  scanStatsSummary,
  verdictPresentation,
  type VirusTotalReport,
} from '@/lib/virustotal-types'
import { ChartTooltip, LegendDot, SegmentedBar, TooltipMetric } from '@/components/charts'
import { Badge } from '@/components/ui/badge'

export function VerdictBarCard({
  report,
  compact = false,
}: {
  report: VirusTotalReport
  compact?: boolean
}) {
  const formatDate = useDate()
  const [activeSegment, setActiveSegment] = useState<string | null>(null)
  const presentation = verdictPresentation(report.verdict)
  const summary = scanStatsSummary(report.stats)
  const segments = useMemo(() => buildVerdictSegments(report.stats), [report.stats])
  const caution = reportCautionNote(report)
  const safeLink = isSafeVirusTotalURL(report.report_url) ? report.report_url : undefined

  const Icon =
    report.verdict === 'clean'
      ? CheckCircleIcon
      : report.verdict === 'malicious' || report.verdict === 'suspicious'
        ? WarningCircleIcon
        : InfoIcon
  const iconClass =
    report.verdict === 'clean'
      ? 'text-emerald-300'
      : report.verdict === 'malicious'
        ? 'text-destructive'
        : report.verdict === 'suspicious'
          ? 'text-warning-foreground'
          : 'text-muted-foreground'

  return (
    <div className="space-y-3 rounded-2xl bg-white/[0.04] p-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <Icon aria-hidden="true" className={`size-5 shrink-0 ${iconClass}`} />
          <span className="text-sm font-medium text-foreground">{presentation.headline}</span>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {report.cached && (
            <span className="text-xs text-muted-foreground">
              Cached · {formatDate(report.scanned_at)}
            </span>
          )}
          <Badge variant={presentation.badgeVariant}>{presentation.label}</Badge>
        </div>
      </div>

      <div className="space-y-2">
        <div className="flex items-baseline justify-between gap-2 text-xs">
          <span className="font-mono font-semibold tabular-nums text-foreground">
            {summary.scanned > 0
              ? `${summary.flagged} / ${summary.scanned} detection${summary.flagged === 1 ? '' : 's'}`
              : 'No engine results'}
          </span>
          {summary.unscanned > 0 && (
            <span className="text-muted-foreground tabular-nums">
              {summary.unscanned} not scanned
            </span>
          )}
        </div>

        {segments.length > 0 && (
          <>
            <SegmentedBar
              segments={segments}
              total={summary.total}
              label="Antivirus engine verdict"
              tooltipSide="top"
              activeId={activeSegment}
              onActiveChange={setActiveSegment}
            />
            <div
              className="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-xs text-muted-foreground"
              onPointerLeave={(event) => {
                if (event.pointerType === 'mouse') setActiveSegment(null)
              }}
            >
              {segments.map((seg) => (
                <ChartTooltip
                  key={seg.id}
                  side="bottom"
                  onTouchOpenChange={(open) => setActiveSegment(open ? seg.id : null)}
                  content={
                    <TooltipMetric
                      color={seg.color}
                      label={seg.label}
                      value={number(seg.value)}
                      share={percentage(seg.value, summary.total)}
                      detail={seg.detail}
                    />
                  }
                >
                  <span
                    tabIndex={0}
                    role="img"
                    aria-label={`${seg.label}: ${number(seg.value)} (${percentage(seg.value, summary.total)})`}
                    className={cn(
                      'inline-flex cursor-default items-center gap-1.5 rounded-sm outline-none transition-opacity duration-200 focus-visible:ring-2 focus-visible:ring-ring',
                      activeSegment !== null && activeSegment !== seg.id && 'opacity-40',
                    )}
                    onPointerEnter={(event) => {
                      if (event.pointerType === 'mouse' && seg.value > 0) setActiveSegment(seg.id)
                    }}
                  >
                    <LegendDot color={seg.color} size="xs" />
                    <span>{seg.label}</span>
                  </span>
                </ChartTooltip>
              ))}
            </div>
          </>
        )}
      </div>

      {caution && <p className="help">{caution}</p>}

      {compact && safeLink && (
        <div className="flex justify-end pt-0.5">
          <a
            href={safeLink}
            target="_blank"
            rel="noopener noreferrer"
            className="inline-flex items-center gap-1 text-xs text-muted-foreground underline-offset-4 transition-colors hover:text-foreground hover:underline"
          >
            VirusTotal report
            <ArrowSquareOutIcon aria-hidden="true" className="size-3.5 shrink-0" />
          </a>
        </div>
      )}
    </div>
  )
}
