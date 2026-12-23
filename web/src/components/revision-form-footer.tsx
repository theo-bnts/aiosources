import type { ReactNode } from 'react'
import { ArrowClockwiseIcon, FloppyDiskIcon, XIcon } from '@phosphor-icons/react'
import { ErrorNotice } from '@/components/common'
import { FormStatus } from '@/components/form-status'
import { Button } from '@/components/ui/button'

// The two ways out of a conflict: always the same words, always saying what
// happens to the changes being edited.
export const reloadChoices = {
  discard: {
    label: 'Discard changes and reload',
    effect: 'Reloading replaces your changes with the saved version.',
    variant: 'warning',
    icon: XIcon,
  },
  keep: {
    label: 'Reload and keep my changes',
    effect: 'Reloading keeps your changes; review them before saving.',
    variant: 'outline',
    icon: ArrowClockwiseIcon,
  },
} as const

export type ReloadChoice = keyof typeof reloadChoices

export function RevisionConflict({
  subject,
  reload,
  reloading = false,
  disabled = false,
  onReload,
}: {
  subject: string
  reload: ReloadChoice
  reloading?: boolean
  disabled?: boolean
  onReload: () => void
}) {
  const { label, effect, variant, icon: Icon } = reloadChoices[reload]
  return (
    <div className="notice notice-warning space-y-3" role="status">
      <p>{`${subject} changed elsewhere. ${effect}`}</p>
      <Button
        type="button"
        variant={variant}
        disabled={disabled}
        loading={reloading}
        onClick={onReload}
      >
        <Icon aria-hidden="true" />
        {label}
      </Button>
    </div>
  )
}

export function RevisionFormFooter({
  conflict,
  subject,
  reload,
  reloading = false,
  onReload,
  error,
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
  subject: string
  reload: ReloadChoice
  reloading?: boolean
  onReload: () => void
  error?: unknown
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
      {conflict ? (
        <RevisionConflict
          subject={subject}
          reload={reload}
          reloading={reloading}
          disabled={busy}
          onReload={onReload}
        />
      ) : (
        <ErrorNotice error={error} />
      )}
      <div className="toolbar">
        <Button type="submit" disabled={!dirty || invalid || conflict || busy} loading={saving}>
          <FloppyDiskIcon aria-hidden="true" />
          Save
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
      </div>
    </>
  )
}
