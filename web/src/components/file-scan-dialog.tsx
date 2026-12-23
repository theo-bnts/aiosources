import { useMemo, useRef } from 'react'
import {
  ArrowClockwiseIcon,
  ArrowDownLeftIcon,
  ArrowSquareOutIcon,
  CircleNotchIcon,
  DownloadSimpleIcon,
  ShieldCheckIcon,
  XIcon,
} from '@phosphor-icons/react'
import { bytes, number } from '@/lib/format'
import { cn } from '@/lib/utils'
import {
  isSafeVirusTotalURL,
  isScanActive,
  uploadProgressPercent,
  type VirusTotalEligibility,
  type VirusTotalScan,
} from '@/lib/virustotal-types'
import { chartColors } from '@/lib/charts'
import { ProgressMeter } from '@/components/charts'
import { ErrorNotice } from '@/components/common'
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

import { VerdictBarCard } from './scan-verdict'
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

export type ActiveModal =
  | { kind: 'confirm'; options: DownloadPromptOptions; openedAt: number }
  | { kind: 'scan'; scanID: string }
  | null

export function FileScanDialog({
  modal,
  activeModalScan,
  starting,
  startError,
  nowTick,
  onClose,
  handleDownloadAndScan,
  handleDownloadOnly,
}: {
  modal: ActiveModal
  activeModalScan?: VirusTotalScan
  starting: boolean
  startError: unknown
  nowTick: number
  onClose: () => void
  handleDownloadAndScan: (options: DownloadPromptOptions, forceRescan?: boolean) => Promise<void>
  handleDownloadOnly: (options: DownloadPromptOptions) => void
}) {
  const titleRef = useRef<HTMLHeadingElement>(null)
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
          ? 'Scan cancelled'
          : activeModalScan.status === 'failed'
            ? 'Scan failed'
            : 'Scan unavailable'
    : ''

  const safeModalReportURL =
    activeModalScan?.report && isSafeVirusTotalURL(activeModalScan.report.report_url)
      ? activeModalScan.report.report_url
      : undefined

  if (!modal || (modal.kind === 'scan' && !activeModalScan)) return null
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !starting) {
          onClose()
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
                    Uploaded files are shared with the VirusTotal community. A scanned download goes
                    no faster than this server can upload the file.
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
                  {modal.options.scan.code === 'rate_limited' && confirmRemainingWait > 0 ? (
                    <>
                      Antivirus per-minute limit reached. Scanning will be available again shortly.{' '}
                      <span aria-hidden="true">({confirmRemainingWait}s)</span>
                    </>
                  ) : (
                    modal.options.scan.reason || 'Antivirus scanning is unavailable for this file.'
                  )}
                </p>
              )}

              <ErrorNotice error={startError} />
            </div>

            <DialogFooter>
              {modal.options.scan.cached_report ? (
                <>
                  {confirmCanScan && (
                    <Button
                      type="button"
                      variant="outline"
                      loading={starting}
                      onClick={() => void handleDownloadAndScan(modal.options, true)}
                    >
                      <ArrowClockwiseIcon aria-hidden="true" />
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
                    loading={starting}
                    onClick={() => void handleDownloadAndScan(modal.options, false)}
                  >
                    <ShieldCheckIcon aria-hidden="true" />
                    Download &amp; scan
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
                      You can close this popup — you’ll receive a notification when the result is
                      ready.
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
                  onClick={() => onClose()}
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
  )
}
