import { QUERY_KEYS } from '@/lib/query-keys'
import { serviceNames } from '@/lib/debrid-providers'
import { useEffect, useRef, useState } from 'react'
import { useMutation } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import {
  ArrowRightIcon,
  DownloadSimpleIcon,
  ListBulletsIcon,
  PlusIcon,
} from '@phosphor-icons/react'
import { api, ApiError, queryClient } from '@/lib/api'
import { usePublicSearch, visitorAPI } from '@/features/catalog/lib/public-search'
import { routes } from '@/app/navigation/routes'
import { bytes, number } from '@/lib/format'
import { useNotification } from '@/lib/notifications'
import { prepareBrowserDownload } from '@/lib/browser-download'
import {
  archiveDownloadTitle,
  buildCatalogDownloadRequest,
  resolveCatalogArchiveState,
  type CatalogArchiveFeedback,
  type CatalogDownloadActionKind,
  type CatalogDownloadIntent,
} from '@/features/catalog/lib/catalog-download'
import { useFileScan } from '@/components/file-scan-provider'
import { useListViewState } from '@/app/navigation/detail-navigation'
import type {
  CatalogRelease,
  CatalogSelection,
  CatalogAvailability,
  CatalogDownload,
} from '@/features/catalog/lib/catalog-search-types'
import { ErrorNotice } from '@/components/common'
import { useSessionExpired } from '@/lib/session-events'
import { useRequestController } from '@/lib/use-request-controller'
import { Label } from '@/components/ui/label'
import { Button } from '@/components/ui/button'
import { Badge } from '@/components/ui/badge'

const cacheLabels = {
  cached: 'Cached',
  uncached: 'Not cached',
  unknown: 'Cache unverified',
  unavailable: 'No matching file',
  invalid: 'No valid info hash',
}

export function DownloadAction({
  workID,
  release,
  service,
  selection,
  operationID,
  preparing = false,
}: {
  workID: string
  release: CatalogRelease
  service: CatalogAvailability
  selection: CatalogSelection
  operationID?: string
  preparing?: boolean
}) {
  const visitor = usePublicSearch()
  const listState = useListViewState()
  const preparation = useRef('')
  const preparationOperation = useRef(operationID ?? '')
  const [ready, setReady] = useState<CatalogDownload | null>(null)
  const [prepared, setPrepared] = useState(false)
  const [bookFiles, setBookFiles] = useState<Array<{ path: string; size: number }>>([])
  const [archiveFeedback, setArchiveFeedback] = useState<CatalogArchiveFeedback>({})
  const [selectedFile, setSelectedFile] = useState(selection.file ?? '')
  const [pendingAction, setPendingAction] = useState<CatalogDownloadActionKind | null>(null)
  const [waiting, setWaiting] = useState(preparing)
  const prevPreparing = useRef(preparing)
  useEffect(() => {
    if (preparing) setWaiting(true)
    else if (prevPreparing.current && operationID) setWaiting(false)
    prevPreparing.current = preparing
  }, [operationID, preparing])
  const [notReady, setNotReady] = useState(false)
  const [operation, setOperation] = useState(operationID ?? '')
  const [checkVersion, setCheckVersion] = useState(0)
  const notify = useNotification()
  const { promptDownload } = useFileScan()
  const [attempts, setAttempts] = useState(0)
  const attemptsRef = useRef(0)
  const waitingRef = useRef(waiting)
  waitingRef.current = waiting
  const controller = useRequestController()
  const download = useRef<ReturnType<typeof prepareBrowserDownload> | null>(null)
  useEffect(
    () => () => {
      download.current?.cancel()
    },
    [],
  )
  useSessionExpired(() => {
    controller.current?.abort()
    download.current?.cancel()
    preparation.current = ''
    preparationOperation.current = ''
    setReady(null)
    setBookFiles([])
    setArchiveFeedback({})
    setPendingAction(null)
    setWaiting(false)
    setNotReady(false)
    setOperation('')
  })

  const reportRefusal = () =>
    notify({ message: 'The file could not be downloaded. Try again.', warning: true })

  const openReadyPrompt = (item: CatalogDownload) => {
    promptDownload({
      downloadURL: item.url!,
      filename: item.filename || service.filename || release.title,
      size: item.size || service.size || undefined,
      delivery: item.delivery,
      archive: Boolean(item.archive),
      fileCount: item.file_count,
      scan: item.scan!,
      onStartDownload: (url) => prepareBrowserDownload().start(url, reportRefusal),
    })
  }

  const mutation = useMutation({
    gcTime: 0,
    mutationFn: (intent: CatalogDownloadIntent) => {
      controller.current = new AbortController()
      const request = buildCatalogDownloadRequest({
        visitor: Boolean(visitor),
        workID,
        release,
        service: service.service,
        selection,
        operationID,
        preparationID: preparation.current,
        preparationOperationID: preparationOperation.current,
        intent,
      })
      if (visitor) {
        return visitorAPI<CatalogDownload>(request.path, visitor, {
          method: 'POST',
          signal: controller.current.signal,
          body: JSON.stringify(request.body),
        })
      }
      return api<CatalogDownload>(request.path, {
        method: 'POST',
        signal: controller.current.signal,
        body: JSON.stringify(request.body),
      })
    },
    onSuccess: (result, intent) => {
      preparation.current = result.preparation_id || ''
      preparationOperation.current = result.operation_id
      setOperation(result.operation_id)
      const pending = result.status === 'pending'
      const choosing = Boolean(result.files?.length)
      if (choosing) {
        setBookFiles(result.files!)
        if (result.archive_available !== undefined || result.archive_reason !== undefined) {
          setArchiveFeedback({
            available: result.archive_available,
            reason: result.archive_reason,
          })
        }
      }
      const stillWaiting = pending && !choosing && (intent.allowUncached || waitingRef.current)
      setWaiting(stillWaiting)
      setNotReady(pending && !choosing)
      if (!pending) {
        if (result.archive) {
          setSelectedFile('')
        }
        setReady(result)
        setPrepared(true)
        if (result.url && result.scan?.allowed) {
          download.current?.cancel()
          download.current = null
          openReadyPrompt(result)
        } else {
          const started = result.url && download.current?.start(result.url, reportRefusal)
          if (!started) download.current?.cancel()
          download.current = null
          notify(
            started
              ? result.archive
                ? 'The archive download is ready.'
                : 'The download link is ready.'
              : result.archive
                ? 'The archive download is ready. Use Download archive to start it.'
                : 'The download link is ready. Use Download file to start it.',
          )
        }
      } else if (!stillWaiting || attemptsRef.current >= 20) {
        download.current?.cancel()
        download.current = null
      }
      // Keep the temporary URL only in this view's expiring local state.
      mutation.reset()
      // A fast pending response can batch both mutation transitions into one
      // render. Schedule the next check even when its visible state is unchanged.
      setCheckVersion((version) => version + 1)
      if (!visitor)
        void queryClient.invalidateQueries({ queryKey: [...QUERY_KEYS.operationHistory, 'debrid'] })
      if (operationID) {
        void queryClient.invalidateQueries({ queryKey: QUERY_KEYS.operation(operationID) })
        void queryClient.invalidateQueries({ queryKey: QUERY_KEYS.operationEvents(operationID) })
      }
    },
    onError: (error) => {
      download.current?.cancel()
      download.current = null
      if (
        error instanceof ApiError &&
        (['not_found', 'not_cached'].includes(error.code || '') ||
          (error.status === 409 && (!error.code || error.code === 'busy')))
      ) {
        setWaiting(false)
        setNotReady(true)
        setPrepared(false)
        setReady(null)
        setBookFiles([])
        setArchiveFeedback({})
        preparation.current = ''
        // Keep the old history link, but never retry a removed preparation.
        preparationOperation.current = ''
      }
      if (!visitor)
        void queryClient.invalidateQueries({ queryKey: [...QUERY_KEYS.operationHistory, 'debrid'] })
      if (operationID) {
        void queryClient.invalidateQueries({ queryKey: QUERY_KEYS.operation(operationID) })
        void queryClient.invalidateQueries({ queryKey: QUERY_KEYS.operationEvents(operationID) })
      }
    },
    onSettled: () => {
      setPendingAction(null)
    },
  })
  const run = mutation.mutate
  useEffect(() => {
    if (!waiting || mutation.isPending || mutation.isError || attempts >= 20) return
    const timer = window.setTimeout(() => {
      attemptsRef.current += 1
      setAttempts(attemptsRef.current)
      setPendingAction('check')
      run({ allowUncached: false, file: selectedFile || undefined, action: 'check' })
    }, 15_000)
    return () => window.clearTimeout(timer)
  }, [waiting, mutation.isPending, mutation.isError, run, checkVersion, attempts, selectedFile])
  useEffect(() => {
    if (!ready) return
    const seconds = ready.url_valid_seconds ?? 600
    const delay = Number.isFinite(seconds) ? Math.max(0, Math.min(seconds, 3600) - 1) * 1000 : 0
    const timer = window.setTimeout(() => setReady(null), delay)
    return () => window.clearTimeout(timer)
  }, [ready])

  const startRequest = (intent: CatalogDownloadIntent) => {
    attemptsRef.current = 0
    setAttempts(0)
    setReady(null)
    setPendingAction(intent.action)
    download.current?.cancel()
    download.current = prepareBrowserDownload()
    mutation.mutate(intent)
  }

  const details = [service.filename, service.size ? bytes(service.size) : null]
    .filter(Boolean)
    .join(' · ')
  const chooseFile = bookFiles.length > 1
  const { fileCount, totalSize, archiveAvailable, archiveReason } = resolveCatalogArchiveState(
    service,
    bookFiles,
    archiveFeedback,
    ready,
  )
  const fileID = `book-file-${workID}-${release.occurrence_id}-${service.service}`
  const blocked = service.state === 'invalid' || service.state === 'unavailable'
  const checking = service.state === 'checking'
  // A prepared file stays ready after its link expires: another one is asked for.
  const cached = (service.state === 'cached' || prepared) && !notReady
  const serviceName = serviceNames[service.service] ?? service.service
  const canArchive =
    fileCount > 1 && archiveAvailable && !blocked && !checking && !waiting && (cached || chooseFile)
  const showingChooseLabel = Boolean(
    !waiting && cached && service.file_count && service.file_count > 1 && !selectedFile,
  )
  const isPendingArchive = mutation.isPending && pendingAction === 'archive'
  const isPendingPrimary = mutation.isPending && pendingAction !== 'archive'
  const archiveSize = totalSize || (ready?.archive ? (ready.size ?? 0) : 0)
  const archiveTitle = archiveDownloadTitle(fileCount, archiveSize)
  const displaySize = totalSize || (ready?.archive && ready.size ? ready.size : 0)

  return (
    <div className="w-full min-w-0 space-y-2 sm:min-w-48">
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-sm font-medium">{serviceName}</span>
        {service.state !== 'checking' && (
          <Badge variant={ready || cached ? 'success' : waiting ? 'info' : 'secondary'}>
            {ready
              ? 'Ready'
              : waiting
                ? 'Preparing'
                : notReady
                  ? 'Not ready'
                  : cacheLabels[prepared ? 'cached' : service.state]}
          </Badge>
        )}
        {fileCount > 1 && !notReady && (
          <span className="text-xs text-muted-foreground tabular-nums">
            {number(fileCount)} files
            {displaySize > 0 ? ` · ${bytes(displaySize)}` : ''}
          </span>
        )}
      </div>
      {chooseFile && (
        <div className="field min-w-0">
          <Label htmlFor={fileID}>File</Label>
          <select
            id={fileID}
            className="native-select w-full max-w-full"
            value={selectedFile}
            disabled={mutation.isPending || waiting}
            onChange={(event) => {
              setSelectedFile(event.target.value)
              setReady(null)
            }}
          >
            <option value="">Choose a file</option>
            {bookFiles.map((file) => (
              <option key={file.path} value={file.path}>
                {file.path}
                {file.size > 0 ? ` · ${bytes(file.size)}` : ''}
              </option>
            ))}
          </select>
        </div>
      )}
      <div className="flex flex-wrap items-center gap-2">
        {ready?.url && !mutation.isPending ? (
          <>
            <Button
              size="sm"
              title={ready.archive ? archiveTitle : details || undefined}
              onClick={() => {
                if (ready.scan?.allowed) {
                  openReadyPrompt(ready)
                  return
                }
                prepareBrowserDownload().start(ready.url!, reportRefusal)
              }}
            >
              <DownloadSimpleIcon aria-hidden="true" />
              {ready.archive ? 'Download archive' : 'Download file'}
            </Button>
            {ready.archive && fileCount > 1 && !chooseFile && (
              <Button
                size="sm"
                variant="outline"
                title="Inspect and download a single file"
                onClick={() =>
                  startRequest({ allowUncached: false, resetSelection: true, action: 'choose' })
                }
              >
                <ListBulletsIcon aria-hidden="true" />
                Choose file
              </Button>
            )}
            {!ready.archive && canArchive && (
              <Button
                size="sm"
                variant="outline"
                title={archiveTitle}
                onClick={() =>
                  startRequest({ allowUncached: false, allFiles: true, action: 'archive' })
                }
              >
                <DownloadSimpleIcon aria-hidden="true" />
                Download all
              </Button>
            )}
          </>
        ) : (
          <>
            {canArchive && !selectedFile && (
              <Button
                size="sm"
                variant="default"
                title={archiveTitle}
                disabled={mutation.isPending}
                loading={isPendingArchive}
                onClick={() =>
                  startRequest({ allowUncached: false, allFiles: true, action: 'archive' })
                }
              >
                <DownloadSimpleIcon aria-hidden="true" />
                Download all
              </Button>
            )}
            <Button
              size="sm"
              title={
                checking
                  ? `Checking cache on ${serviceName}…`
                  : showingChooseLabel
                    ? 'Inspect and download a single file'
                    : details || undefined
              }
              aria-label={checking ? `Checking ${serviceName}…` : undefined}
              variant={
                cached || (chooseFile && selectedFile)
                  ? canArchive && !selectedFile
                    ? 'outline'
                    : 'default'
                  : 'outline'
              }
              disabled={
                mutation.isPending ||
                (chooseFile && !selectedFile) ||
                blocked ||
                (!service.can_add && service.state === 'uncached' && !waiting)
              }
              loading={checking || isPendingPrimary}
              onClick={() => {
                const allowUncached =
                  !waiting &&
                  !cached &&
                  service.can_add &&
                  !preparation.current &&
                  !preparationOperation.current
                startRequest({
                  allowUncached,
                  file: selectedFile || undefined,
                  action: showingChooseLabel
                    ? 'choose'
                    : selectedFile
                      ? 'file'
                      : allowUncached
                        ? 'add'
                        : 'check',
                })
              }}
            >
              {checking ? null : (
                <>
                  {showingChooseLabel ? (
                    <ListBulletsIcon aria-hidden="true" />
                  ) : cached || waiting || chooseFile ? (
                    <DownloadSimpleIcon aria-hidden="true" />
                  ) : (
                    <PlusIcon aria-hidden="true" />
                  )}
                  {waiting
                    ? 'Check readiness'
                    : cached || chooseFile
                      ? showingChooseLabel
                        ? 'Choose file'
                        : 'Download'
                      : service.can_add
                        ? 'Add to debrid'
                        : 'Check cached file'}
                </>
              )}
            </Button>
            {canArchive && selectedFile && (
              <Button
                size="sm"
                variant="outline"
                title={archiveTitle}
                disabled={mutation.isPending}
                loading={isPendingArchive}
                onClick={() =>
                  startRequest({ allowUncached: false, allFiles: true, action: 'archive' })
                }
              >
                <DownloadSimpleIcon aria-hidden="true" />
                Download all
              </Button>
            )}
          </>
        )}
        {!visitor && operation && !operationID && (
          <Button asChild size="sm" variant="ghost">
            <Link
              to={`${routes.debrid.history}/${encodeURIComponent(operation)}`}
              state={listState}
            >
              View operation
              <ArrowRightIcon aria-hidden="true" />
            </Link>
          </Button>
        )}
      </div>
      {chooseFile && !archiveAvailable && archiveReason && !waiting && !notReady && (
        <p className="help max-w-80">{archiveReason}</p>
      )}
      {waiting && (
        <p className="help max-w-60">
          The debrid service is preparing this file.
          {attempts < 20 && !mutation.isError
            ? ' Readiness is checked automatically.'
            : ' Check readiness again later.'}
        </p>
      )}
      {notReady && !waiting && (
        <p className="help max-w-60">
          The file is not ready at this debrid service.
          {service.can_add
            ? ' You can add it to debrid.'
            : operationID
              ? ' Return to Search to choose an available version.'
              : ' Only cached files can be downloaded with this access.'}
        </p>
      )}
      <ErrorNotice error={mutation.error} scope="action" />
    </div>
  )
}
