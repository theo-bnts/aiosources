import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react'
import { createPortal } from 'react-dom'
import {
  ArrowClockwiseIcon,
  ArrowDownLeftIcon,
  ArrowSquareOutIcon,
  CheckCircleIcon,
  CircleNotchIcon,
  DownloadSimpleIcon,
  InfoIcon,
  ShieldCheckIcon,
  WarningCircleIcon,
  XIcon,
} from '@phosphor-icons/react'
import { api, ApiError, queryClient } from '@/lib/api'
import { bytes, number, percentage, useDate } from '@/lib/format'
import { useNotification } from '@/lib/notifications'
import { QUERY_KEYS } from '@/lib/query-keys'
import { useSessionExpired } from '@/lib/session-events'
import { cn } from '@/lib/utils'
import {
  buildVerdictSegments,
  createScanPollLoop,
  isSafeVirusTotalURL,
  isScanActive,
  reportCautionNote,
  scanStatsSummary,
  shouldShowScanPill,
  uploadProgressPercent,
  verdictPresentation,
  type ScanPollLoop,
  type StartVirusTotalScanResponse,
  type VirusTotalEligibility,
  type VirusTotalReport,
  type VirusTotalScan,
  type VirusTotalScanStatus,
} from '@/lib/virustotal-types'
import { chartColors } from '@/lib/charts'
import {
  ChartTooltip,
  LegendDot,
  ProgressMeter,
  SegmentedBar,
  TooltipMetric,
} from '@/components/charts'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { InfoTip } from '@/components/ui/info-tip'

export type DownloadPromptOptions = {
  downloadURL: string
  filename: string
  size?: number
  delivery?: 'relay' | 'direct'
  archive?: boolean
  fileCount?: number
  scan: VirusTotalEligibility
  onStartDownload: (url: string, options?: { direct?: boolean }) => boolean
}

type TrackedScan = {
  scan: VirusTotalScan
  statusURL: string
  sourceDownloadURL?: string
  dismissedPill?: boolean
}

type ActiveModal =
  | { kind: 'confirm'; options: DownloadPromptOptions; openedAt: number }
  | { kind: 'scan'; scanID: string }
  | null

type FileScanContextValue = {
  promptDownload: (options: DownloadPromptOptions) => void
  openScan: (scanID: string) => void
}

const FileScanContext = createContext<FileScanContextValue | null>(null)

export function useFileScan(): FileScanContextValue {
  const ctx = useContext(FileScanContext)
  if (!ctx) throw new Error('useFileScan requires FileScanProvider.')
  return ctx
}

function toRelativeAPIPath(path: string): string {
  return path.startsWith('/api/') ? path.slice(4) : path
}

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
        <div className="flex items-center gap-2">
          {report.cached && (
            <span className="text-xs text-muted-foreground" title={formatDate(report.scanned_at)}>
              Cached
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

function scanPillPresentation(scan: VirusTotalScan): {
  Icon: typeof CircleNotchIcon
  iconClass: string
  detail: string
  detailClass: string
} {
  if (isScanActive(scan.status)) {
    const detail =
      scan.status === 'uploading' && (scan.file_size ?? 0) > 0
        ? `${uploadProgressPercent(scan)}%`
        : scan.status === 'uploading'
          ? 'Uploading…'
          : scan.status === 'analyzing'
            ? 'Analyzing…'
            : scan.status === 'queued'
              ? 'Queued…'
              : 'Starting…'
    return {
      Icon: CircleNotchIcon,
      iconClass: 'text-primary motion-safe:animate-spin',
      detail,
      detailClass: 'font-mono text-muted-foreground',
    }
  }
  if (scan.status === 'completed' && scan.report) {
    const label = verdictPresentation(scan.report.verdict).label
    if (scan.report.verdict === 'clean') {
      return {
        Icon: CheckCircleIcon,
        iconClass: 'text-emerald-300',
        detail: label,
        detailClass: 'font-medium text-emerald-300',
      }
    }
    if (scan.report.verdict === 'malicious') {
      return {
        Icon: WarningCircleIcon,
        iconClass: 'text-destructive',
        detail: label,
        detailClass: 'font-medium text-destructive',
      }
    }
    if (scan.report.verdict === 'suspicious') {
      return {
        Icon: WarningCircleIcon,
        iconClass: 'text-warning-foreground',
        detail: label,
        detailClass: 'font-medium text-warning-foreground',
      }
    }
    return {
      Icon: InfoIcon,
      iconClass: 'text-muted-foreground',
      detail: label,
      detailClass: 'font-medium text-muted-foreground',
    }
  }
  return {
    Icon: WarningCircleIcon,
    iconClass: 'text-warning-foreground',
    detail: scan.status === 'failed' ? 'Failed' : 'Unavailable',
    detailClass: 'font-medium text-warning-foreground',
  }
}

export function FileScanProvider({ children }: { children: ReactNode }) {
  const notify = useNotification()
  const [modal, setModal] = useState<ActiveModal>(null)
  const [scans, setScans] = useState<Record<string, TrackedScan>>({})
  const [starting, setStarting] = useState(false)
  const [startError, setStartError] = useState<string | null>(null)
  const [nowTick, setNowTick] = useState(() => Date.now())

  const titleRef = useRef<HTMLHeadingElement>(null)
  const notifiedRef = useRef<Set<string>>(new Set())
  const completedReportsRef = useRef<Map<string, VirusTotalReport>>(new Map())
  const pollerRef = useRef<ScanPollLoop | null>(null)
  const scansRef = useRef(scans)
  scansRef.current = scans
  const modalRef = useRef<ActiveModal>(null)
  modalRef.current = modal

  useSessionExpired(() => {
    setModal(null)
    setScans({})
    setStarting(false)
    setStartError(null)
    notifiedRef.current.clear()
    completedReportsRef.current.clear()
  })

  const openScan = useCallback((scanID: string) => {
    setStartError(null)
    setModal({ kind: 'scan', scanID })
    const existing = scansRef.current[scanID]
    if (!existing) return
    if (isScanActive(existing.scan.status)) {
      pollerRef.current?.triggerNow()
    } else if (!existing.dismissedPill) {
      setScans((prev) => {
        const current = prev[scanID]
        if (!current || current.dismissedPill) return prev
        return { ...prev, [scanID]: { ...current, dismissedPill: true } }
      })
    }
  }, [])

  const notifyFinishedScan = useCallback(
    (latest: VirusTotalScan) => {
      if (isScanActive(latest.status) || notifiedRef.current.has(latest.id)) return
      notifiedRef.current.add(latest.id)
      const viewingThis = modalRef.current?.kind === 'scan' && modalRef.current.scanID === latest.id
      if (viewingThis) return
      const name = latest.filename || 'file'
      if (latest.status === 'completed' && latest.report) {
        const s = scanStatsSummary(latest.report.stats)
        if (latest.report.verdict === 'malicious') {
          notify({
            message: `Antivirus: threats detected in ${name} (${s.flagged}/${s.scanned}). Avoid opening it.`,
            danger: true,
            duration: Infinity,
            action: { label: 'View result', onClick: () => openScan(latest.id) },
          })
        } else if (latest.report.verdict === 'suspicious') {
          notify({
            message: `Antivirus: ${name} flagged suspicious (${s.flagged}/${s.scanned}).`,
            warning: true,
            duration: 15_000,
            action: { label: 'View result', onClick: () => openScan(latest.id) },
          })
        } else if (latest.report.verdict === 'clean') {
          notify({
            message: `Antivirus: ${name} is clean (${s.flagged}/${s.scanned} detections).`,
            duration: 9_000,
            action: { label: 'View', onClick: () => openScan(latest.id) },
          })
        } else {
          notify({
            message: `Antivirus scan finished for ${name} (inconclusive).`,
            warning: true,
            duration: 10_000,
            action: { label: 'View', onClick: () => openScan(latest.id) },
          })
        }
      } else if (latest.status === 'unavailable' || latest.status === 'failed') {
        const verb = latest.status === 'failed' ? 'failed' : 'skipped'
        notify({
          message: `Antivirus scan ${verb} for ${name}: ${latest.message || 'Scan could not complete.'}`,
          warning: true,
          duration: 10_000,
          action: { label: 'Details', onClick: () => openScan(latest.id) },
        })
      }
    },
    [notify, openScan],
  )

  const promptDownload = useCallback((options: DownloadPromptOptions) => {
    setStartError(null)
    setStarting(false)
    const now = Date.now()
    setNowTick(now)
    const remembered = completedReportsRef.current.get(options.downloadURL)
    const cached = options.scan.cached_report
    const nextOptions =
      remembered && (!cached || remembered.scanned_at > cached.scanned_at)
        ? { ...options, scan: { ...options.scan, cached_report: remembered } }
        : options
    setModal({ kind: 'confirm', options: nextOptions, openedAt: now })
  }, [])

  // Live countdown for temporary per-minute rate limit in the confirm dialog.
  const needsCountdown = Boolean(
    modal?.kind === 'confirm' &&
    modal.options.scan.code === 'rate_limited' &&
    (modal.options.scan.retry_after_seconds ?? 0) > 0,
  )
  useEffect(() => {
    if (!needsCountdown) return
    const timer = window.setInterval(() => setNowTick(Date.now()), 1000)
    return () => window.clearInterval(timer)
  }, [needsCountdown])

  // Continuously poll all active scans until completion, even when minimized or switching pages.
  const activeIDs = useMemo(
    () =>
      Object.values(scans)
        .filter((entry) => isScanActive(entry.scan.status))
        .map((entry) => entry.scan.id)
        .sort()
        .join('|'),
    [scans],
  )

  useEffect(() => {
    if (!activeIDs) {
      pollerRef.current = null
      return
    }
    let cancelled = false
    const poller = createScanPollLoop({
      getStatuses: () => Object.values(scansRef.current).map((entry) => entry.scan.status),
      pollOnce: async () => {
        const snapshot = Object.values(scansRef.current).filter((entry) =>
          isScanActive(entry.scan.status),
        )
        const latestStatuses = new Map<string, VirusTotalScanStatus>()
        let refreshAdminStats = false
        await Promise.all(
          snapshot.map(async (entry) => {
            try {
              const latest = await api<VirusTotalScan>(toRelativeAPIPath(entry.statusURL), {
                cache: 'no-store',
              })
              if (cancelled) return
              latestStatuses.set(entry.scan.id, latest.status)
              if (
                entry.statusURL.startsWith('/api/security/') &&
                (entry.scan.status !== latest.status || !isScanActive(latest.status))
              ) {
                refreshAdminStats = true
              }
              if (latest.status === 'completed' && latest.report && entry.sourceDownloadURL) {
                completedReportsRef.current.set(entry.sourceDownloadURL, {
                  ...latest.report,
                  cached: true,
                })
              }
              const viewingThis =
                modalRef.current?.kind === 'scan' && modalRef.current.scanID === latest.id
              setScans((prev) => {
                const existing = prev[entry.scan.id]
                if (!existing) return prev
                return {
                  ...prev,
                  [entry.scan.id]: {
                    ...existing,
                    scan: latest,
                    dismissedPill:
                      existing.dismissedPill || (viewingThis && !isScanActive(latest.status)),
                  },
                }
              })
              if (!isScanActive(latest.status)) {
                notifyFinishedScan(latest)
              }
            } catch (error) {
              if (cancelled) return
              if (error instanceof ApiError && error.status === 404) {
                latestStatuses.set(entry.scan.id, 'failed')
                const expired: VirusTotalScan = {
                  ...entry.scan,
                  status: 'failed',
                  message: 'Scan status expired on the server.',
                  completed_at: new Date().toISOString(),
                }
                const viewingThis =
                  modalRef.current?.kind === 'scan' && modalRef.current.scanID === entry.scan.id
                setScans((prev) => {
                  const existing = prev[entry.scan.id]
                  if (!existing) return prev
                  return {
                    ...prev,
                    [entry.scan.id]: {
                      ...existing,
                      scan: expired,
                      dismissedPill: existing.dismissedPill || viewingThis,
                    },
                  }
                })
                notifyFinishedScan(expired)
              } else {
                latestStatuses.set(entry.scan.id, entry.scan.status)
              }
            }
          }),
        )
        if (!cancelled && refreshAdminStats) {
          void queryClient.invalidateQueries({ queryKey: QUERY_KEYS.virustotalSettings })
        }
        return Object.values(scansRef.current).map(
          (entry) => latestStatuses.get(entry.scan.id) ?? entry.scan.status,
        )
      },
      setTimer: (fn, ms) => window.setTimeout(fn, ms),
      clearTimer: (handle) => window.clearTimeout(handle),
    })
    pollerRef.current = poller
    poller.schedule()

    const handleResume = () => {
      if (document.visibilityState === 'visible') poller.triggerNow()
    }
    document.addEventListener('visibilitychange', handleResume)
    window.addEventListener('focus', handleResume)
    return () => {
      cancelled = true
      poller.stop()
      if (pollerRef.current === poller) pollerRef.current = null
      document.removeEventListener('visibilitychange', handleResume)
      window.removeEventListener('focus', handleResume)
    }
  }, [activeIDs, notifyFinishedScan])

  const handleDownloadOnly = (options: DownloadPromptOptions) => {
    const started = options.onStartDownload(options.downloadURL, {
      direct: options.delivery === 'direct',
    })
    setModal(null)
    notify(
      started
        ? 'Your download has started.'
        : options.archive
          ? 'The archive download is ready. Use Download archive to start it.'
          : 'The download link is ready. Use Download file to start it.',
    )
  }

  const handleDownloadAndScan = async (options: DownloadPromptOptions, forceRescan = false) => {
    if (starting) return
    setStarting(true)
    setStartError(null)
    try {
      const scanEndpoint = `${toRelativeAPIPath(options.downloadURL)}/scan`
      const result = await api<StartVirusTotalScanResponse>(scanEndpoint, {
        method: 'POST',
        body: JSON.stringify({ force_rescan: forceRescan }),
      })
      if (result.scan.status === 'completed' && result.scan.report) {
        completedReportsRef.current.set(options.downloadURL, {
          ...result.scan.report,
          cached: true,
        })
      }
      setScans((prev) => ({
        ...prev,
        [result.scan.id]: {
          scan: result.scan,
          statusURL: result.status_url,
          sourceDownloadURL: options.downloadURL,
          dismissedPill: !isScanActive(result.scan.status),
        },
      }))
      const started = options.onStartDownload(result.download_url, { direct: false })
      setModal({ kind: 'scan', scanID: result.scan.id })
      if (!started) {
        notify({
          message: 'Scan prepared, but the browser blocked the automatic download.',
          warning: true,
        })
      }
    } catch (error) {
      setStartError(error instanceof Error ? error.message : 'Could not start VirusTotal scan.')
    } finally {
      setStarting(false)
    }
  }

  const activeModalScan = modal?.kind === 'scan' ? scans[modal.scanID]?.scan : undefined
  const showDialog = modal?.kind === 'confirm' || Boolean(activeModalScan)

  // Keep a compact floating pill for minimized active scans and background results until viewed or dismissed.
  const floatingScans = useMemo(() => {
    const modalScanID = modal?.kind === 'scan' ? modal.scanID : undefined
    return Object.values(scans)
      .filter((entry) =>
        shouldShowScanPill(entry.scan, { dismissed: entry.dismissedPill, modalScanID }),
      )
      .sort((a, b) => b.scan.started_at.localeCompare(a.scan.started_at))
  }, [scans, modal])

  const value = useMemo<FileScanContextValue>(
    () => ({ promptDownload, openScan }),
    [promptDownload, openScan],
  )

  const confirmRemainingWait = useMemo(() => {
    if (modal?.kind !== 'confirm') return 0
    const initial = modal.options.scan.retry_after_seconds ?? 0
    if (initial <= 0 || modal.options.scan.code !== 'rate_limited') return 0
    const elapsed = Math.floor((nowTick - modal.openedAt) / 1000)
    return Math.max(0, initial - elapsed)
  }, [modal, nowTick])

  const confirmCanScan =
    modal?.kind === 'confirm' &&
    (modal.options.scan.available ||
      (modal.options.scan.code === 'rate_limited' && confirmRemainingWait === 0))

  const confirmTitle =
    modal?.kind === 'confirm'
      ? modal.options.scan.cached_report
        ? 'Antivirus check available'
        : confirmCanScan
          ? 'Scan with antivirus?'
          : modal.options.archive
            ? 'Download archive'
            : 'Download file'
      : ''

  const scanTitle = activeModalScan
    ? isScanActive(activeModalScan.status)
      ? 'Scanning while downloading'
      : activeModalScan.status === 'completed'
        ? 'Antivirus result'
        : activeModalScan.status === 'canceled'
          ? 'Scan canceled'
          : activeModalScan.status === 'failed'
            ? 'Scan failed'
            : 'Scan unavailable'
    : ''

  const safeModalReportURL =
    activeModalScan?.report && isSafeVirusTotalURL(activeModalScan.report.report_url)
      ? activeModalScan.report.report_url
      : undefined

  return (
    <FileScanContext.Provider value={value}>
      {children}

      {showDialog && modal && (
        <Dialog
          open
          onOpenChange={(open) => {
            if (!open && !starting) {
              setModal(null)
            }
          }}
        >
          <DialogContent
            className="sm:max-w-md"
            showCloseButton={!starting}
            onOpenAutoFocus={(event) => {
              event.preventDefault()
              titleRef.current?.focus({ preventScroll: true })
            }}
          >
            {modal.kind === 'confirm' ? (
              <>
                <DialogHeader>
                  <div className="flex min-w-0 items-center gap-1.5">
                    <DialogTitle ref={titleRef} tabIndex={-1} className="outline-none">
                      {confirmTitle}
                    </DialogTitle>
                    {confirmCanScan && (
                      <InfoTip label="Antivirus scanning">
                        Uploaded files are shared with the VirusTotal community.
                      </InfoTip>
                    )}
                  </div>
                  <DialogDescription className="break-words">
                    <span className="font-medium text-foreground">
                      {modal.options.filename || 'Download'}
                    </span>
                    {modal.options.fileCount && modal.options.fileCount > 1
                      ? ` · ${number(modal.options.fileCount)} files`
                      : ''}
                    {modal.options.size && modal.options.size > 0
                      ? ` · ${bytes(modal.options.size)}`
                      : ''}
                  </DialogDescription>
                </DialogHeader>

                <div className="space-y-3">
                  {modal.options.scan.cached_report && (
                    <VerdictBarCard report={modal.options.scan.cached_report} compact />
                  )}

                  {confirmCanScan ? (
                    <p className="text-sm leading-6 text-muted-foreground">
                      {modal.options.scan.cached_report
                        ? 'You can download immediately using this cached result, or rescan in parallel while downloading.'
                        : modal.options.archive
                          ? 'The entire ZIP is sent to VirusTotal as you download it. You’ll get one report for the archive.'
                          : 'Your download starts immediately while the file is streamed to VirusTotal in parallel.'}
                    </p>
                  ) : (
                    <p role="status" className="notice notice-warning notice-compact">
                      {modal.options.scan.code === 'rate_limited' && confirmRemainingWait > 0
                        ? `Antivirus per-minute limit reached. Scanning available again in ${confirmRemainingWait}s.`
                        : modal.options.scan.reason ||
                          'Antivirus scanning is unavailable for this file.'}
                    </p>
                  )}

                  {startError && (
                    <p role="alert" className="notice notice-error notice-compact">
                      {startError}
                    </p>
                  )}
                </div>

                <DialogFooter>
                  {modal.options.scan.cached_report ? (
                    <>
                      {confirmCanScan && (
                        <Button
                          type="button"
                          variant="outline"
                          disabled={starting}
                          onClick={() => void handleDownloadAndScan(modal.options, true)}
                        >
                          {starting ? (
                            <CircleNotchIcon
                              aria-hidden="true"
                              className="motion-safe:animate-spin"
                            />
                          ) : (
                            <ArrowClockwiseIcon aria-hidden="true" />
                          )}
                          Download &amp; rescan
                        </Button>
                      )}
                      <Button
                        type="button"
                        disabled={starting}
                        variant={
                          modal.options.scan.cached_report.verdict === 'malicious'
                            ? 'destructive'
                            : 'default'
                        }
                        onClick={() => handleDownloadOnly(modal.options)}
                      >
                        <DownloadSimpleIcon aria-hidden="true" />
                        {modal.options.scan.cached_report.verdict === 'malicious'
                          ? 'Download anyway'
                          : modal.options.archive
                            ? 'Download archive'
                            : 'Download file'}
                      </Button>
                    </>
                  ) : confirmCanScan ? (
                    <>
                      <Button
                        type="button"
                        variant="outline"
                        disabled={starting}
                        onClick={() => handleDownloadOnly(modal.options)}
                      >
                        <DownloadSimpleIcon aria-hidden="true" />
                        Download only
                      </Button>
                      <Button
                        type="button"
                        disabled={starting}
                        onClick={() => void handleDownloadAndScan(modal.options, false)}
                      >
                        {starting ? (
                          <CircleNotchIcon
                            aria-hidden="true"
                            className="motion-safe:animate-spin"
                          />
                        ) : (
                          <ShieldCheckIcon aria-hidden="true" />
                        )}
                        {starting ? 'Starting…' : 'Download & scan'}
                      </Button>
                    </>
                  ) : (
                    <Button type="button" onClick={() => handleDownloadOnly(modal.options)}>
                      <DownloadSimpleIcon aria-hidden="true" />
                      {modal.options.archive ? 'Download archive' : 'Download file'}
                    </Button>
                  )}
                </DialogFooter>
              </>
            ) : (
              activeModalScan && (
                <>
                  <DialogHeader>
                    <DialogTitle ref={titleRef} tabIndex={-1} className="outline-none">
                      {scanTitle}
                    </DialogTitle>
                    <DialogDescription className="break-words">
                      <span className="font-medium text-foreground">
                        {activeModalScan.filename || 'Download'}
                      </span>
                      {activeModalScan.file_size && activeModalScan.file_size > 0
                        ? ` · ${bytes(activeModalScan.file_size)}`
                        : ''}
                    </DialogDescription>
                  </DialogHeader>

                  <div className="space-y-3">
                    {isScanActive(activeModalScan.status) ? (
                      <>
                        <p className="text-sm leading-6 text-muted-foreground">
                          Your download has started. VirusTotal is scanning the file in parallel.
                        </p>
                        <div className="space-y-2.5 rounded-2xl bg-white/[0.04] p-4">
                          <div className="flex items-center justify-between gap-2 text-xs">
                            <span className="flex min-w-0 items-center gap-2 font-medium text-foreground">
                              <CircleNotchIcon
                                aria-hidden="true"
                                className="size-4 shrink-0 text-primary motion-safe:animate-spin"
                              />
                              <span className="truncate">
                                {activeModalScan.status === 'pending'
                                  ? 'Waiting for download stream…'
                                  : activeModalScan.status === 'uploading'
                                    ? 'Streaming to VirusTotal…'
                                    : activeModalScan.status === 'analyzing'
                                      ? 'Scanning with antivirus engines…'
                                      : 'Uploaded · queued on VirusTotal…'}
                              </span>
                            </span>
                            {activeModalScan.status === 'uploading' &&
                              (activeModalScan.file_size ?? 0) > 0 && (
                                <span className="shrink-0 font-mono tabular-nums text-muted-foreground">
                                  {uploadProgressPercent(activeModalScan)}%
                                </span>
                              )}
                          </div>
                          {activeModalScan.status === 'uploading' &&
                          (activeModalScan.file_size ?? 0) > 0 ? (
                            <ProgressMeter
                              value={activeModalScan.bytes_uploaded ?? 0}
                              total={activeModalScan.file_size ?? 1}
                              label="Antivirus upload progress"
                              formatValue={bytes}
                            />
                          ) : (
                            <div
                              role="progressbar"
                              aria-label="Antivirus scan in progress"
                              className="h-3 w-full overflow-hidden rounded-full"
                              style={{ backgroundColor: chartColors.track }}
                            >
                              <div className="h-full w-2/5 animate-pulse rounded-full bg-primary/70" />
                            </div>
                          )}
                          {activeModalScan.status === 'uploading' &&
                            (activeModalScan.file_size ?? 0) > 0 && (
                              <p className="text-xs tabular-nums text-muted-foreground">
                                {bytes(activeModalScan.bytes_uploaded ?? 0)} /{' '}
                                {bytes(activeModalScan.file_size ?? 0)}
                              </p>
                            )}
                        </div>
                        <p className="help">
                          You can close this popup — you’ll receive a notification when the result
                          is ready.
                        </p>
                      </>
                    ) : activeModalScan.status === 'completed' && activeModalScan.report ? (
                      <VerdictBarCard report={activeModalScan.report} />
                    ) : (
                      <p
                        role="status"
                        className={cn(
                          'notice notice-compact',
                          activeModalScan.status !== 'canceled' && 'notice-warning',
                        )}
                      >
                        {activeModalScan.message ||
                          'Antivirus scanning could not finish. Your download was not blocked.'}
                      </p>
                    )}
                  </div>

                  <DialogFooter className="flex-row flex-wrap items-center justify-between gap-2 sm:justify-between">
                    <div>
                      {safeModalReportURL && (
                        <a
                          href={safeModalReportURL}
                          target="_blank"
                          rel="noopener noreferrer"
                          className="inline-flex items-center gap-1 text-xs text-muted-foreground underline-offset-4 transition-colors hover:text-foreground hover:underline"
                        >
                          Full report
                          <ArrowSquareOutIcon aria-hidden="true" className="size-3.5 shrink-0" />
                        </a>
                      )}
                    </div>
                    <Button
                      type="button"
                      variant={isScanActive(activeModalScan.status) ? 'outline' : 'default'}
                      onClick={() => setModal(null)}
                    >
                      {isScanActive(activeModalScan.status) ? (
                        <>
                          <ArrowDownLeftIcon aria-hidden="true" />
                          Run in background
                        </>
                      ) : (
                        <>
                          <XIcon aria-hidden="true" />
                          Close
                        </>
                      )}
                    </Button>
                  </DialogFooter>
                </>
              )
            )}
          </DialogContent>
        </Dialog>
      )}

      {floatingScans.length > 0 &&
        typeof document !== 'undefined' &&
        createPortal(
          <div
            data-floating-scans
            aria-live="polite"
            aria-label="Antivirus scans"
            className="fixed bottom-[calc(1rem+var(--safe-bottom))] left-[calc(1rem+var(--safe-left))] z-(--layer-floating) flex max-w-[min(20rem,calc(100vw-2rem-var(--safe-left)-var(--safe-right)))] flex-col gap-2 lg:left-[calc(15rem+var(--shell-gap)+1rem+var(--safe-left))]"
          >
            {floatingScans.slice(0, 2).map((entry) => {
              const s = entry.scan
              const pill = scanPillPresentation(s)
              const PillIcon = pill.Icon
              return (
                <div
                  key={s.id}
                  className="flex min-w-0 items-center gap-1 rounded-full bg-chrome/94 py-1.5 pr-1.5 pl-3 text-xs text-card-foreground shadow-chrome backdrop-blur-xl"
                >
                  <button
                    type="button"
                    onClick={() => openScan(s.id)}
                    className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 border-0 bg-transparent p-0 text-left outline-none hover:text-primary focus-visible:underline"
                  >
                    <PillIcon
                      aria-hidden="true"
                      className={cn('size-3.5 shrink-0', pill.iconClass)}
                    />
                    <span className="min-w-0 truncate font-medium">
                      {s.filename || 'Scanning file'}
                    </span>
                    <span className={cn('shrink-0 text-[11px] tabular-nums', pill.detailClass)}>
                      {pill.detail}
                    </span>
                  </button>
                  <Button
                    type="button"
                    size="icon-xs"
                    variant="ghost"
                    className="size-7 min-h-0 rounded-full text-muted-foreground hover:text-foreground"
                    aria-label={`${isScanActive(s.status) ? 'Hide scan status' : 'Dismiss scan result'} for ${s.filename || 'file'}`}
                    onClick={() =>
                      setScans((prev) => {
                        const existing = prev[s.id]
                        if (!existing) return prev
                        return { ...prev, [s.id]: { ...existing, dismissedPill: true } }
                      })
                    }
                  >
                    <XIcon aria-hidden="true" />
                  </Button>
                </div>
              )
            })}
          </div>,
          document.body,
        )}
    </FileScanContext.Provider>
  )
}
