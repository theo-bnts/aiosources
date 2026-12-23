import { FileScanDialog, type DownloadPromptOptions, type ActiveModal } from './file-scan-dialog'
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
  CheckCircleIcon,
  CircleNotchIcon,
  InfoIcon,
  WarningCircleIcon,
  XIcon,
} from '@phosphor-icons/react'
import { api, ApiError, queryClient } from '@/lib/api'
import { useNotification } from '@/lib/notifications'
import { QUERY_KEYS } from '@/lib/query-keys'
import { useSessionExpired } from '@/lib/session-events'
import { cn } from '@/lib/utils'
import {
  createScanPollLoop,
  isScanActive,
  scanStatsSummary,
  shouldShowScanPill,
  uploadProgressPercent,
  verdictPresentation,
  type ScanPollLoop,
  type StartVirusTotalScanResponse,
  type VirusTotalReport,
  type VirusTotalScan,
  type VirusTotalScanStatus,
} from '@/lib/virustotal-types'
import { Button } from '@/components/ui/button'

type TrackedScan = {
  scan: VirusTotalScan
  statusURL: string
  sourceDownloadURL?: string
  dismissedPill?: boolean
}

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

const maxFloatingScans = 2

export function FileScanProvider({ children }: { children: ReactNode }) {
  const notify = useNotification()
  const [modal, setModal] = useState<ActiveModal>(null)
  const [scans, setScans] = useState<Record<string, TrackedScan>>({})
  const [starting, setStarting] = useState(false)
  const [startError, setStartError] = useState<unknown>(null)
  const [nowTick, setNowTick] = useState(() => Date.now())

  const notifiedRef = useRef<Set<string>>(new Set())
  const completedReportsRef = useRef<Map<string, VirusTotalReport>>(new Map())
  const pollFailuresRef = useRef<Map<string, number>>(new Map())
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
    pollFailuresRef.current.clear()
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
              pollFailuresRef.current.delete(entry.scan.id)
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
                pollFailuresRef.current.delete(entry.scan.id)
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
                const failures = (pollFailuresRef.current.get(entry.scan.id) ?? 0) + 1
                if (failures >= 15) {
                  pollFailuresRef.current.delete(entry.scan.id)
                  latestStatuses.set(entry.scan.id, 'failed')
                  const unreachable: VirusTotalScan = {
                    ...entry.scan,
                    status: 'failed',
                    message: 'Could not reach the server to check scan status.',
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
                        scan: unreachable,
                        dismissedPill: existing.dismissedPill || viewingThis,
                      },
                    }
                  })
                  notifyFinishedScan(unreachable)
                } else {
                  pollFailuresRef.current.set(entry.scan.id, failures)
                  latestStatuses.set(entry.scan.id, entry.scan.status)
                }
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
      setStartError(error)
    } finally {
      setStarting(false)
    }
  }

  const activeModalScan = modal?.kind === 'scan' ? scans[modal.scanID]?.scan : undefined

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

  return (
    <FileScanContext.Provider value={value}>
      {children}

      <FileScanDialog
        modal={modal}
        activeModalScan={activeModalScan}
        starting={starting}
        startError={startError}
        nowTick={nowTick}
        onClose={() => setModal(null)}
        handleDownloadAndScan={handleDownloadAndScan}
        handleDownloadOnly={handleDownloadOnly}
      />
      {floatingScans.length > 0 &&
        typeof document !== 'undefined' &&
        createPortal(
          <div
            data-floating-scans
            role="region"
            aria-label="Antivirus scans"
            className="fixed bottom-[calc(1rem+var(--safe-bottom))] left-[calc(1rem+var(--safe-left))] z-(--layer-floating) flex max-w-[min(20rem,calc(100vw-2rem-var(--safe-left)-var(--safe-right)))] flex-col gap-2 lg:left-[calc(15rem+var(--shell-gap)+1rem+var(--safe-left))]"
          >
            {floatingScans.slice(0, maxFloatingScans).map((entry) => {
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
            {floatingScans.length > maxFloatingScans && (
              <p className="w-fit rounded-full bg-chrome/94 px-3 py-1.5 text-xs text-muted-foreground shadow-chrome backdrop-blur-xl">
                +{floatingScans.length - maxFloatingScans} more
              </p>
            )}
          </div>,
          document.body,
        )}
    </FileScanContext.Provider>
  )
}
