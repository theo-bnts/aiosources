import { ConfirmAction } from '@/components/common'
import { Switch } from '@/components/ui/switch'

/** Turning access on takes one click. Turning it off revokes links for good, so it asks first. */
export function AccessSwitch({
  id,
  label,
  enabled,
  pending,
  title,
  description,
  enable,
  disable,
}: {
  id?: string
  label: string
  enabled: boolean
  pending: boolean
  title: string
  description: string
  enable: () => void
  disable: () => Promise<unknown>
}) {
  return (
    <ConfirmAction
      title={title}
      description={description}
      label="Disable access"
      variant="warning"
      action={disable}
      trigger={
        <Switch
          id={id}
          aria-label={label}
          checked={enabled}
          disabled={pending}
          onClick={(event) => {
            if (enabled) return
            // Keeps the confirmation closed.
            event.preventDefault()
            enable()
          }}
        />
      }
    />
  )
}
