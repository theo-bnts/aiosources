import { PauseIcon, PlayIcon, StopIcon, TrashIcon } from '@phosphor-icons/react'
import { ConfirmAction } from '@/components/common'

import type { Run } from '@/lib/types'
import { Button } from '@/components/ui/button'
import { InfoTip } from '@/components/ui/info-tip'

import { type RunAction } from '@/features/sources/lib/use-run-actions'

export function requiresManualResume(run: Run) {
  return run.pause_requested || ['manual', 'quota', 'no_progress'].includes(run.pause_reason ?? '')
}

export function RunControls({
  run,
  pending,
  onAction,
}: {
  run: Run
  pending?: RunAction
  onAction: (action: RunAction) => Promise<Run>
}) {
  const active = run.status === 'running' || run.status === 'queued'
  const resumable = ['paused', 'failed', 'cancelled'].includes(run.status)
  const pausing = run.pause_requested || pending === 'pause'
  const cancelling = run.cancel_requested || pending === 'cancel'
  const canHold =
    (run.status === 'paused' || (run.status === 'failed' && run.retry_failed)) &&
    !requiresManualResume(run) &&
    (run.trigger === 'scheduled' || run.pause_reason === 'interrupted')
  return (
    <>
      {(active || canHold || (run.status === 'paused' && pending === 'pause')) && (
        <span className="inline-flex items-center gap-1.5">
          <Button
            variant="warning"
            disabled={pausing || cancelling || pending === 'resume'}
            loading={pending === 'pause'}
            onClick={() => void onAction('pause').catch(() => undefined)}
          >
            <PauseIcon aria-hidden="true" />
            {run.pause_requested ? 'Pausing…' : canHold ? 'Keep paused' : 'Pause'}
          </Button>
          <InfoTip label={canHold ? 'Keep paused' : 'Pause'}>
            {canHold
              ? 'Prevents the schedule from continuing this run until you resume it.'
              : 'Finishes and saves the current page, then waits for you to resume.'}
          </InfoTip>
        </span>
      )}
      {(active ||
        run.status === 'paused' ||
        (run.status === 'failed' && (run.pause_requested || run.retry_failed))) && (
        <ConfirmAction
          title={
            active
              ? 'Cancel this run?'
              : run.status === 'failed'
                ? 'Cancel this scheduled retry?'
                : 'Cancel this held run?'
          }
          description={
            active
              ? `The current request will be interrupted. Validated pages and the resume point will be preserved. Cancellation becomes final when the worker confirms it.${
                  run.mode === 'metadata'
                    ? ' The torrents left wait for the next import that fetches source details.'
                    : ''
                }`
              : 'The saved resume point and prepared catalog data are preserved. Cancelling releases this run’s hold, allowing future scheduled runs to use the current source configuration.'
          }
          label={active ? 'Request cancellation' : 'Cancel run'}
          variant="destructive"
          trigger={
            <Button
              variant="destructive"
              disabled={cancelling || pending === 'resume'}
              loading={pending === 'cancel'}
            >
              <StopIcon aria-hidden="true" />
              {run.cancel_requested ? 'Cancellation requested' : 'Cancel'}
            </Button>
          }
          action={() => onAction('cancel')}
        />
      )}
      {resumable && (
        <ConfirmAction
          title="Resume this run?"
          description="Resuming clears any manual hold, starts from the last validated point and adds a new page budget. It uses the original source snapshot, not later JSON changes. The current source must still be valid and enabled."
          label="Resume run"
          trigger={
            <Button disabled={Boolean(pending)} loading={pending === 'resume'}>
              <PlayIcon aria-hidden="true" />
              Resume
            </Button>
          }
          action={() => onAction('resume')}
        />
      )}
      {resumable && run.has_prepared_data && (
        <ConfirmAction
          title="Discard prepared data?"
          description="Prepared catalog records and resume data for this import will be removed, and it will no longer appear as awaiting import completion. Published torrents are not affected."
          label="Discard prepared data"
          variant="destructive"
          trigger={
            <Button
              variant="outline"
              disabled={Boolean(pending)}
              loading={pending === 'discard-preparation'}
            >
              <TrashIcon aria-hidden="true" />
              Discard prepared data
            </Button>
          }
          action={() => onAction('discard-preparation')}
        />
      )}
    </>
  )
}
