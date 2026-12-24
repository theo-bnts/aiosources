import { Link } from 'react-router'
import type { Run } from '@/lib/types'
import { messageText, number, useDate } from '@/lib/format'
import { runDetailPath } from '@/app/navigation/routes'
import { RunStatusBadge } from '@/components/common'
import { InfoTip } from '@/components/ui/info-tip'

export function ImportLastRun({
  run,
  remote = false,
  next,
  state,
  hint,
  pendingDetails,
}: {
  run?: Run
  remote?: boolean
  next?: string
  state?: unknown
  hint?: string
  pendingDetails?: number
}) {
  const date = useDate()
  const error = run && ['failed', 'paused'].includes(run.status) ? run.error : undefined
  return (
    <div>
      <dt className="text-muted-foreground">Last run</dt>
      <dd className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-2">
        {run ? (
          <Link to={runDetailPath(run.id, remote)} state={state}>
            <RunStatusBadge run={run} />
          </Link>
        ) : (
          <span className="text-muted-foreground">No runs</span>
        )}
        {next && <span className="text-muted-foreground">Next: {date(next)}</span>}
      </dd>
      {error && (
        <p
          className={`notice notice-compact mt-1.5 break-words ${run?.status === 'failed' ? 'notice-error' : 'notice-warning'}`}
        >
          {messageText(error)}
        </p>
      )}
      {hint && <p className="help mt-1">{hint}</p>}
      {pendingDetails ? (
        <div className="help mt-1 flex flex-wrap items-center gap-1.5">
          <p>Source details · {number(pendingDetails)} left</p>
          <InfoTip label="Source details">
            Torrents whose details are still missing, fetched between imports from the newest to the
            oldest. Those that fail are tried again later.
          </InfoTip>
        </div>
      ) : null}
    </div>
  )
}
