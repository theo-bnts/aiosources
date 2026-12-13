import type { ReactNode } from 'react'
import { ArrowClockwiseIcon, FloppyDiskIcon, XIcon } from '@phosphor-icons/react'
import { ErrorNotice } from '@/components/common'
import { FormStatus } from '@/components/form-status'
import { Button } from '@/components/ui/button'

export function RevisionFormFooter({
  conflict,
  conflictMessage,
  reloadLabel = 'Reload saved value',
  reloading = false,
  onReload,
  reloadInToolbar = false,
  error,
  hideErrorOnConflict = false,
  dirty,
  invalid = false,
  invalidMessage,
  saving,
  saved,
  busy = saving || reloading,
  showStatusAlways = true,
  extraActions,
}: {
  conflict: boolean
  conflictMessage: string
  reloadLabel?: string
  reloading?: boolean
  onReload: () => void
  reloadInToolbar?: boolean
  error?: unknown
  hideErrorOnConflict?: boolean
  dirty: boolean
  invalid?: boolean
  invalidMessage?: string
  saving: boolean
  saved: boolean
  busy?: boolean
  showStatusAlways?: boolean
  extraActions?: ReactNode
}) {
  return (
    <>
      {conflict && (
        <div className="notice notice-warning space-y-3" role="status">
          <p>{conflictMessage}</p>
          {!reloadInToolbar && (
            <Button
              type="button"
              variant="outline"
              disabled={busy}
              loading={reloading}
              onClick={onReload}
            >
              <ArrowClockwiseIcon aria-hidden="true" />
              {reloadLabel}
            </Button>
          )}
        </div>
      )}
      {!(hideErrorOnConflict && conflict) && <ErrorNotice error={error} />}
      <div className="toolbar">
        <Button type="submit" disabled={!dirty || invalid || conflict || busy}>
          <FloppyDiskIcon aria-hidden="true" />
          {saving ? 'Saving…' : 'Save'}
        </Button>
        {extraActions}
        {(showStatusAlways || dirty || saving || saved) && (
          <FormStatus
            dirty={dirty}
            saving={saving}
            saved={saved}
            message={dirty && invalid ? invalidMessage : undefined}
          />
        )}
        {conflict && reloadInToolbar && (
          <Button
            type="button"
            variant="warning"
            disabled={busy}
            loading={reloading}
            onClick={onReload}
          >
            <XIcon aria-hidden="true" />
            {reloadLabel}
          </Button>
        )}
      </div>
    </>
  )
}
