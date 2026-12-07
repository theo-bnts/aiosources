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
  ArrowSquareOutIcon,
  CheckCircleIcon,
  CircleNotchIcon,
  DownloadSimpleIcon,
  ShieldCheckIcon,
  WarningCircleIcon,
  XIcon,
} from '@phosphor-icons/react'
import { api, ApiError } from '@/lib/api'
import { bytes, number, percentage, useDate } from '@/lib/format'
import { useNotification } from '@/lib/notifications'
import { useSessionExpired } from '@/lib/session-events'
import { cn } from '@/lib/utils'
import {
  buildVerdictSegments,
  isSafeVirusTotalURL,
  isScanActive,
  reportCautionNote,
  scanStatsSummary,
  uploadProgressPercent,
  verdictPresentation,
  type StartVirusTotalScanResponse,
  type VirusTotalEligibility,
  type VirusTotalReport,
  type VirusTotalScan,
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

export type DownloadPromptOptions = {
  downloadURL: string
  filename: string
  size?: number
  delivery?: 'relay' | 'direct'
  scan: VirusTotalEligibility
  onStartDownload: (url: string, options?: { direct?: boolean }) => boolean
}

type TrackedScan = {
  scan: VirusTotalScan
  statusURL: string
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
        : ShieldCheckIcon
  const iconClass =
    report.verdict === 'clean'
      ? 'text-emerald-400'
      : report.verdict === 'malicious'
        ? 'text-destructive'
        : report.verdict === 'suspicious'
          ? 'text-warning-foreground'
          : 'text-muted-foreground'

  return (
    <div className="space-y-3 rounded-xl bg-white/[0.035] p-4 ring-1 ring-inset ring-white/[0.08]">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <Icon aria-hidden="true" className={`size-5 shrink-0 ${iconClass}`} />
          <span className="text-sm font-medium text-foreground">{presentation.headline}</span>
        </div>
        <div className="flex items-center gap-2">
          {report.cached && (
            <span
              className="text-[11px] text-muted-foreground"
              title={formatDate(report.scanned_at)}
            >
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
              className="flex flex-wrap items-center gap-x-4 gap-y-1 text-[11px] text-muted-foreground"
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

      {caution && <p className="text-[11px] leading-4 text-muted-foreground">{caution}</p>}

      {compact && safeLink && (
        <div className="flex justify-end pt-0.5">
          <a
            href={safeLink}
            target="_blank"
            rel="noopener noreferrer"
            className="inline-flex items-center gap-1 text-[11px] text-muted-foreground/80 underline-offset-4 transition-colors hover:text-foreground hover:underline"
          >
            VirusTotal report
            <ArrowSquareOutIcon aria-hidden="true" className="size-3" />
          </a>
        </div>
      )}
    </div>
  )
}

export function FileScanProvider({ children }: { children: ReactNode }) {
  const notify = useNotification()
  const [modal, setModal] = useState<ActiveModal>(null)
  const [scans, setScans] = useState<Record<string, TrackedScan>>({})
  const [starting, setStarting] = useState(false)
  const [startError, setStartError] = useState<string | null>(null)
  const [nowTick, setNowTick] = useState(() => Date.now())

  const notifiedRef = useRef<Set<string>>(new Set())
  const modalRef = useRef<ActiveModal>(null)
  modalRef.current = modal

  useSessionExpired(() => {
    setModal(null)
    setScans({})
    setStarting(false)
    setStartError(null)
    notifiedRef.current.clear()
  })

  const openScan = useCallback((scanID: string) => {
    setStartError(null)
    setModal({ kind: 'scan', scanID })
  }, [])

  const promptDownload = useCallback((options: DownloadPromptOptions) => {
    setStartError(null)
    setStarting(false)
    setNowTick(Date.now())
    setModal({ kind: 'confirm', options, openedAt: Date.now() })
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

  // Poll all active scans even when the modal is closed or user switches pages.
  const activeEntries = useMemo(
    () => Object.values(scans).filter((entry) => isScanActive(entry.scan.status)),
    [scans],
  )
  const fastPoll = activeEntries.some(
    (entry) => entry.scan.status === 'pending' || entry.scan.status === 'uploading',
  )
  const activeKey = activeEntries.map((entry) => `${entry.scan.id}:${entry.scan.status}`).join('|')

  useEffect(() => {
    if (!activeEntries.length) return
    let cancelled = false
    const intervalMs = fastPoll ? 1100 : 3500
    const poll = async () => {
      await Promise.all(
        activeEntries.map(async (entry) => {
          try {
            const latest = await api<VirusTotalScan>(toRelativeAPIPath(entry.statusURL), {
              cache: 'no-store',
            })
            if (cancelled) return
            setScans((prev) => {
              const existing = prev[entry.scan.id]
              if (!existing) return prev
              return { ...prev, [entry.scan.id]: { ...existing, scan: latest } }
            })
            if (!isScanActive(latest.status) && !notifiedRef.current.has(latest.id)) {
              notifiedRef.current.add(latest.id)
              const viewingThis =
                modalRef.current?.kind === 'scan' && modalRef.current.scanID === latest.id
              if (!viewingThis) {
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
                  notify({
                    message: `Antivirus scan skipped for ${name}: ${latest.message || 'Scan could not complete.'}`,
                    warning: true,
                    duration: 10_000,
                    action: { label: 'Details', onClick: () => openScan(latest.id) },
                  })
                }
              }
            }
          } catch (error) {
            if (cancelled) return
            if (error instanceof ApiError && error.status === 404) {
              setScans((prev) => {
                const existing = prev[entry.scan.id]
                if (!existing) return prev
                return {
                  ...prev,
                  [entry.scan.id]: {
                    ...existing,
                    scan: {
                      ...existing.scan,
                      status: 'failed',
                      message: 'Scan status expired on the server.',
                      completed_at: new Date().toISOString(),
                    },
                  },
                }
              })
            }
          }
        }),
      )
    }
    const timer = window.setTimeout(() => void poll(), intervalMs)
    return () => {
      cancelled = true
      window.clearTimeout(timer)
    }
  }, [activeKey, fastPoll, notify, openScan]) // eslint-disable-line react-hooks/exhaustive-deps

  const handleDownloadOnly = (options: DownloadPromptOptions) => {
    const started = options.onStartDownload(options.downloadURL, {
      direct: options.delivery === 'direct',
    })
    setModal(null)
    notify(
      started
        ? 'Your download has started.'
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
      setScans((prev) => ({
        ...prev,
        [result.scan.id]: {
          scan: result.scan,
          statusURL: result.status_url,
          dismissedPill: false,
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

  // Show a compact floating pill only for active scans when their dialog is minimized.
  const floatingScans = useMemo(
    () =>
      Object.values(scans)
        .filter((entry) => {
          if (entry.dismissedPill) return false
          if (modal?.kind === 'scan' && modal.scanID === entry.scan.id) return false
          return isScanActive(entry.scan.status)
        })
        .sort((a, b) => b.scan.started_at.localeCompare(a.scan.started_at)),
    [scans, modal],
  )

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

  const safeModalReportURL =
    activeModalScan?.report && isSafeVirusTotalURL(activeModalScan.report.report_url)
      ? activeModalScan.report.report_url
      : undefined

  return (
    <FileScanContext.Provider value={value}>
      {children}

      {modal && (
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
            aria-describedby={undefined}
          >
            {modal.kind === 'confirm' ? (
              <>
                <DialogHeader>
                  <DialogTitle className="flex items-center gap-2">
                    <ShieldCheckIcon aria-hidden="true" className="size-5 text-primary" />
                    {modal.options.scan.cached_report
                      ? 'Antivirus check available'
                      : confirmCanScan
                        ? 'Scan with antivirus?'
                        : 'Download file'}
                  </DialogTitle>
                  <DialogDescription className="break-words">
                    <span className="font-medium text-foreground">
                      {modal.options.filename || 'Download'}
                    </span>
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
                    <p className="text-sm leading-5 text-muted-foreground">
                      {modal.options.scan.cached_report
                        ? 'You can download immediately using this cached result, or rescan in parallel while downloading.'
                        : 'Your download starts immediately while the file is streamed to VirusTotal in parallel.'}{' '}
                      <span className="text-xs text-muted-foreground/80">
                        Uploaded files are shared with the VirusTotal community.
                      </span>
                    </p>
                  ) : (
                    <p role="status" className="notice notice-warning text-xs leading-5">
                      {modal.options.scan.code === 'rate_limited' && confirmRemainingWait > 0
                        ? `Antivirus per-minute limit reached. Scanning available again in ${confirmRemainingWait}s.`
                        : modal.options.scan.reason ||
                          'Antivirus scanning is unavailable for this file.'}
                    </p>
                  )}

                  {startError && (
                    <p role="alert" className="notice notice-danger text-xs leading-5">
                      {startError}
                    </p>
                  )}
                </div>

                <DialogFooter className="flex-col-reverse gap-2 sm:flex-row sm:justify-end">
                  {modal.options.scan.cached_report ? (
                    <>
                      {confirmCanScan && (
                        <Button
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
                          : 'Download file'}
                      </Button>
                    </>
                  ) : confirmCanScan ? (
                    <>
                      <Button
                        variant="outline"
                        disabled={starting}
                        onClick={() => handleDownloadOnly(modal.options)}
                      >
                        <DownloadSimpleIcon aria-hidden="true" />
                        Download only
                      </Button>
                      <Button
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
                    <>
                      <Button variant="ghost" onClick={() => setModal(null)}>
                        Cancel
                      </Button>
                      <Button onClick={() => handleDownloadOnly(modal.options)}>
                        <DownloadSimpleIcon aria-hidden="true" />
                        Download file
                      </Button>
                    </>
                  )}
                </DialogFooter>
              </>
            ) : (
              activeModalScan && (
                <>
                  <DialogHeader>
                    <DialogTitle className="flex items-center gap-2">
                      {isScanActive(activeModalScan.status) ? (
                        <CircleNotchIcon
                          aria-hidden="true"
                          className="size-5 text-primary motion-safe:animate-spin"
                        />
                      ) : activeModalScan.report?.verdict === 'clean' ? (
                        <CheckCircleIcon aria-hidden="true" className="size-5 text-emerald-400" />
                      ) : activeModalScan.report?.verdict === 'malicious' ? (
                        <WarningCircleIcon aria-hidden="true" className="size-5 text-destructive" />
                      ) : (
                        <ShieldCheckIcon
                          aria-hidden="true"
                          className="size-5 text-warning-foreground"
                        />
                      )}
                      {isScanActive(activeModalScan.status)
                        ? 'Scanning while downloading'
                        : activeModalScan.status === 'completed'
                          ? 'Antivirus result'
                          : activeModalScan.status === 'canceled'
                            ? 'Scan canceled'
                            : 'Scan unavailable'}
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
                        <p className="text-sm leading-5 text-muted-foreground">
                          Your download has started. VirusTotal is scanning the file in parallel.
                        </p>
                        <div className="space-y-2.5 rounded-xl bg-white/[0.035] p-4 ring-1 ring-inset ring-white/[0.08]">
                          <div className="flex items-center justify-between gap-2 text-xs">
                            <span className="font-medium text-foreground">
                              {activeModalScan.status === 'pending'
                                ? 'Waiting for download stream…'
                                : activeModalScan.status === 'uploading'
                                  ? 'Streaming to VirusTotal…'
                                  : activeModalScan.status === 'analyzing'
                                    ? 'Scanning with antivirus engines…'
                                    : 'Uploaded · queued on VirusTotal…'}
                            </span>
                            {activeModalScan.status === 'uploading' &&
                              (activeModalScan.file_size ?? 0) > 0 && (
                                <span className="font-mono tabular-nums text-muted-foreground">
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
                              <p className="text-[11px] tabular-nums text-muted-foreground">
                                {bytes(activeModalScan.bytes_uploaded ?? 0)} /{' '}
                                {bytes(activeModalScan.file_size ?? 0)}
                              </p>
                            )}
                        </div>
                        <p className="text-xs text-muted-foreground">
                          You can close this popup — you’ll receive a notification when the result
                          is ready.
                        </p>
                      </>
                    ) : activeModalScan.status === 'completed' && activeModalScan.report ? (
                      <VerdictBarCard report={activeModalScan.report} />
                    ) : (
                      <p
                        role="status"
                        className={`notice text-xs leading-5 ${
                          activeModalScan.status === 'canceled' ? 'notice-info' : 'notice-warning'
                        }`}
                      >
                        {activeModalScan.message ||
                          'Antivirus scanning could not finish. Your download was not blocked.'}
                      </p>
                    )}
                  </div>

                  <DialogFooter className="flex-row items-center justify-between gap-2 sm:justify-between">
                    <div>
                      {safeModalReportURL && (
                        <a
                          href={safeModalReportURL}
                          target="_blank"
                          rel="noopener noreferrer"
                          className="inline-flex items-center gap-1 text-xs text-muted-foreground/75 underline-offset-4 transition-colors hover:text-foreground hover:underline"
                        >
                          Full report
                          <ArrowSquareOutIcon aria-hidden="true" className="size-3.5" />
                        </a>
                      )}
                    </div>
                    <Button
                      variant={isScanActive(activeModalScan.status) ? 'outline' : 'default'}
                      onClick={() => setModal(null)}
                    >
                      {isScanActive(activeModalScan.status) ? 'Run in background' : 'Close'}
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
            aria-live="polite"
            aria-label="Active antivirus scans"
            className="fixed bottom-[calc(1rem+var(--safe-bottom))] left-[calc(1rem+var(--safe-left))] z-60 flex max-w-xs flex-col gap-2"
          >
            {floatingScans.slice(0, 2).map((entry) => {
              const s = entry.scan
              const detail =
                s.status === 'uploading' && (s.file_size ?? 0) > 0
                  ? `${uploadProgressPercent(s)}%`
                  : s.status === 'analyzing'
                    ? 'Analyzing…'
                    : s.status === 'queued'
                      ? 'Queued…'
                      : 'Starting…'
              return (
                <div
                  key={s.id}
                  className="flex items-center gap-1 rounded-full bg-popover/95 py-1.5 pr-1.5 pl-3 text-xs text-card-foreground shadow-chrome ring-1 ring-white/[0.1] backdrop-blur-xl"
                >
                  <button
                    type="button"
                    onClick={() => openScan(s.id)}
                    className="flex min-w-0 cursor-pointer items-center gap-2 border-0 bg-transparent p-0 text-left outline-none hover:text-primary focus-visible:underline"
                  >
                    <CircleNotchIcon
                      aria-hidden="true"
                      className="size-3.5 shrink-0 text-primary motion-safe:animate-spin"
                    />
                    <span className="max-w-36 truncate font-medium">
                      {s.filename || 'Scanning file'}
                    </span>
                    <span className="shrink-0 font-mono text-[11px] tabular-nums text-muted-foreground">
                      {detail}
                    </span>
                  </button>
                  <Button
                    size="icon-xs"
                    variant="ghost"
                    className="min-h-0 size-7 rounded-full"
                    aria-label={`Hide scan status for ${s.filename || 'file'}`}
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
