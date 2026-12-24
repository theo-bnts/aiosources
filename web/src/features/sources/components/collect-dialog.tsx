import { QUERY_KEYS } from '@/lib/query-keys'
import { useProviders } from '@/lib/use-shared-queries'
import { PlayIcon } from '@phosphor-icons/react'
import { useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { useNavigate } from 'react-router'

import { api, refreshData } from '@/lib/api'
import type { ProviderDocument, Run, RunMode, StartRun } from '@/lib/types'
import { supportsMetadata } from '@/features/sources/lib/collection-types'
import { importStatus } from '@/features/sources/lib/provider-state'
import { isWholeNumberString, modeLabels, remoteModeLabels } from '@/lib/format'
import { runDetailPath } from '@/app/navigation/routes'
import { useListViewState } from '@/app/navigation/detail-navigation'
import { Button } from '@/components/ui/button'
import { Spinner } from '@/components/ui/spinner'
import { Disclosure } from '@/components/ui/disclosure'
import { InfoTip } from '@/components/ui/info-tip'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Dialog,
  DialogTrigger,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogFooter,
} from '@/components/ui/dialog'
import { ErrorNotice, Loading } from '@/components/common'

type ManualRunMode = Exclude<RunMode, 'metadata'>

// Why this source cannot start an import now.
export function importBlockedReason(
  { valid, enabled, status }: { valid: boolean; enabled: boolean; status?: string },
  remote = false,
): string {
  const name = remote ? 'remote catalog' : 'source'
  if (!valid) return `Fix the configuration of this ${name} first.`
  if (!enabled) return `Enable this ${name} first.`
  if (status === 'queued' || status === 'running') return 'An import is already in progress.'
  return remote && status === 'paused' ? 'Resume or cancel the paused import in History first.' : ''
}

export function CollectDialog({
  providerId,
  disabled = false,
  blocked = '',
  size,
  remote = false,
}: {
  providerId: string
  disabled?: boolean
  // The reason shown beside the button while an import cannot start.
  blocked?: string
  size?: 'sm'
  remote?: boolean
}) {
  const [open, setOpen] = useState(false)
  const provider = providerId
  const [mode, setMode] = useState<ManualRunMode>(remote ? 'incremental' : 'preview')
  const [maxPages, setMaxPages] = useState('')
  const [maxDuration, setMaxDuration] = useState('')
  const [knownPages, setKnownPages] = useState('')
  const navigate = useNavigate()
  const returnView = useListViewState()
  const sources = useProviders(open)
  const definition = useQuery({
    queryKey: QUERY_KEYS.provider(provider),
    queryFn: ({ signal }) =>
      api<ProviderDocument>(`/providers/${encodeURIComponent(provider)}`, { signal }),
    enabled: open && Boolean(provider),
  })
  const definitionReady = Boolean(definition.data) && !definition.isPending && !definition.isError
  const fetchesDetails =
    !remote &&
    definitionReady &&
    supportsMetadata(definition.data?.provider) &&
    definition.data?.provider.traversal?.metadata_after_incremental === true
  const defaultKnownPages = definition.data?.provider.schedule?.known_pages ?? 0
  const defaultPages = definitionReady
    ? mode === 'preview'
      ? 3
      : (definition.data?.provider.schedule?.max_pages ?? 0)
    : undefined
  const invalidPages = maxPages !== '' && !isWholeNumberString(maxPages, 0, 10000)
  const invalidKnownPages =
    !remote &&
    mode === 'incremental' &&
    knownPages !== '' &&
    !isWholeNumberString(knownPages, 0, 10000)
  const invalidDuration = maxDuration !== '' && !isWholeNumberString(maxDuration, 0, 604800)
  const mutation = useMutation({
    mutationFn: (request: StartRun) =>
      api<Run>('/runs', { method: 'POST', body: JSON.stringify(request) }),
    onSuccess: (run) => {
      setOpen(false)
      navigate(runDetailPath(run.id, Boolean(run.remote_catalog)), {
        state: returnView,
      })
      void refreshData()
    },
  })
  const items = sources.data?.items?.filter((item) => Boolean(item.remote_catalog) === remote)
  const selected = items?.find((item) => item.id === provider)
  const actions: Record<ManualRunMode, string> = remote
    ? {
        preview: modeLabels.preview,
        incremental: remoteModeLabels.incremental,
        full: remoteModeLabels.full,
      }
    : {
        preview: modeLabels.preview,
        incremental: modeLabels.incremental,
        full: modeLabels.full,
      }
  const ineligible = selected
    ? importBlockedReason(
        {
          valid: selected.valid,
          enabled: selected.enabled,
          status: importStatus(selected.last_run),
        },
        remote,
      )
    : ''
  const eligible = Boolean(selected) && !ineligible
  return (
    <Dialog
      open={open}
      onOpenChange={(value) => {
        if (!mutation.isPending) {
          setOpen(value)
          mutation.reset()
          if (!value) {
            setMode(remote ? 'incremental' : 'preview')
            setMaxPages('')
            setMaxDuration('')
            setKnownPages('')
          }
        }
      }}
    >
      <div className="inline-flex items-center gap-1.5">
        <DialogTrigger asChild>
          <Button size={size} disabled={disabled || Boolean(blocked)}>
            <PlayIcon aria-hidden="true" />
            Run manual import
          </Button>
        </DialogTrigger>
        {blocked && <InfoTip label="Run manual import">{blocked}</InfoTip>}
      </div>
      <DialogContent aria-describedby={undefined} showCloseButton={!mutation.isPending}>
        <DialogHeader>
          <DialogTitle>Run manual import</DialogTitle>
        </DialogHeader>
        <form
          className="space-y-4"
          onSubmit={(event) => {
            event.preventDefault()
            if (
              eligible &&
              definitionReady &&
              !invalidPages &&
              !invalidDuration &&
              !invalidKnownPages &&
              !mutation.isPending
            )
              mutation.mutate({
                provider_id: provider,
                mode,
                ...(maxPages === '' ? {} : { max_pages: Number(maxPages) }),
                ...(maxDuration === '' ? {} : { max_duration_seconds: Number(maxDuration) }),
                ...(!remote && mode === 'incremental' && knownPages !== ''
                  ? { known_pages: Number(knownPages) }
                  : {}),
              })
          }}
        >
          {sources.isPending && (
            <Loading label={remote ? 'Loading remote catalogs' : 'Loading sources'} />
          )}
          <ErrorNotice error={sources.error} retry={() => void sources.refetch()} />
          <ErrorNotice error={definition.error} retry={() => void definition.refetch()} />
          <div className="field">
            <span className="text-sm text-muted-foreground">
              {remote ? 'Remote catalog' : 'Source'}
            </span>
            <p id="collect-provider" className="break-words text-sm font-medium">
              {selected?.name || definition.data?.provider.name || provider}
            </p>
            {ineligible && <p className="help">{ineligible}</p>}
          </div>
          <div className="field">
            <Label
              htmlFor="collect-mode"
              help={
                <>
                  <p>
                    {remote
                      ? 'Preview inspects a sample without adding torrents to the catalog. Sync changes imports changes; the first sync downloads the complete catalog. Full sync replaces this remote catalog’s local copy only after successful completion. Other sources are preserved.'
                      : 'Preview inspects a sample without adding torrents to the catalog. Update imports new torrents; the first import builds a complete catalog. (Re)build builds or replaces this source’s published catalog only after successful completion. Other sources are preserved.'}
                  </p>
                  {(mode === 'incremental' || mode === 'full') && fetchesDetails && (
                    <p>
                      After successful completion, a separate run fetches the configured fields
                      still missing from its new torrents, newest first, until the next import. The
                      limits below do not apply to it.
                    </p>
                  )}
                </>
              }
            >
              Action
            </Label>
            <select
              id="collect-mode"
              className="native-select"
              value={mode}
              disabled={mutation.isPending}
              onChange={(event) => {
                setMode(event.target.value as ManualRunMode)
                setMaxPages('')
              }}
            >
              {Object.entries(actions).map(([value, text]) => (
                <option key={value} value={value}>
                  {text}
                </option>
              ))}
            </select>
          </div>
          <Disclosure title="Import limits">
            <div className="form-grid">
              {!remote && mode === 'incremental' && (
                <div className="field">
                  <Label
                    htmlFor="collect-known-pages"
                    helpLabel="Known-page boundary"
                    help={
                      <>
                        Empty = source schedule default
                        {definition.data
                          ? ` (${defaultKnownPages === 0 ? 'off' : defaultKnownPages})`
                          : ''}
                        . Stop each scope after this many consecutive entirely known pages. 0
                        disables early stopping. Applies only to this run; the source configuration
                        is unchanged.
                      </>
                    }
                  >
                    Known-page boundary
                    {definition.isPending && <Spinner label="Loading source default" />}
                  </Label>
                  <Input
                    id="collect-known-pages"
                    type="number"
                    min={0}
                    max={10000}
                    step={1}
                    value={knownPages}
                    placeholder={definition.data ? String(defaultKnownPages) : undefined}
                    aria-invalid={invalidKnownPages}
                    aria-describedby={invalidKnownPages ? 'collect-known-error' : undefined}
                    disabled={mutation.isPending}
                    onChange={(event) => setKnownPages(event.target.value)}
                  />

                  {invalidKnownPages && (
                    <p
                      id="collect-known-error"
                      role="alert"
                      className="notice notice-error notice-compact"
                    >
                      Enter a whole number from 0 to 10000, or leave empty to use the source
                      default.
                    </p>
                  )}
                </div>
              )}
              <div className="field">
                <Label
                  htmlFor="collect-budget"
                  helpLabel="Page budget per attempt"
                  help={
                    <>
                      Empty = {remote ? 'remote catalog' : 'source'} limit
                      {defaultPages === undefined
                        ? ''
                        : ` (${defaultPages === 0 ? 'unlimited' : `${defaultPages} pages`})`}
                      . 0 explicitly selects unlimited. Imports pause when their budget is reached,
                      never as a false success.
                    </>
                  }
                >
                  Page budget per attempt
                  {definition.isPending && <Spinner label="Loading source limit" />}
                </Label>
                <Input
                  id="collect-budget"
                  type="number"
                  min={0}
                  max={10000}
                  step={1}
                  value={maxPages}
                  placeholder={defaultPages === undefined ? undefined : String(defaultPages)}
                  aria-invalid={invalidPages}
                  aria-describedby={invalidPages ? 'collect-budget-error' : undefined}
                  disabled={mutation.isPending}
                  onChange={(event) => setMaxPages(event.target.value)}
                />

                {invalidPages && (
                  <p
                    id="collect-budget-error"
                    role="alert"
                    className="notice notice-error notice-compact"
                  >
                    Enter a whole number from 0 to 10000, or leave empty to use the source limit.
                  </p>
                )}
              </div>
              <div className="field">
                <Label
                  htmlFor="collect-duration"
                  help={
                    <>
                      Empty or 0 = unlimited duration. Each attempt completes at least one page,
                      then pauses at a safe response boundary. It can also pause during a cooldown
                      wait, but never interrupts the publication of a complete catalog.
                    </>
                  }
                >
                  Duration budget per attempt (seconds)
                </Label>
                <Input
                  id="collect-duration"
                  type="number"
                  min={0}
                  max={604800}
                  step={1}
                  value={maxDuration}
                  placeholder="0"
                  disabled={mutation.isPending}
                  aria-invalid={invalidDuration}
                  aria-describedby={invalidDuration ? 'collect-duration-error' : undefined}
                  onChange={(event) => setMaxDuration(event.target.value)}
                />

                {invalidDuration && (
                  <p
                    id="collect-duration-error"
                    role="alert"
                    className="notice notice-error notice-compact"
                  >
                    Enter a whole number from 0 to 604800, or leave empty for unlimited duration.
                  </p>
                )}
              </div>
            </div>
          </Disclosure>
          <ErrorNotice error={mutation.error} />
          <DialogFooter>
            <Button
              type="submit"
              disabled={
                !eligible ||
                !definitionReady ||
                invalidPages ||
                invalidDuration ||
                invalidKnownPages
              }
              loading={mutation.isPending}
            >
              <PlayIcon aria-hidden="true" />
              Run manual import
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
