import type { ReactNode } from 'react'
import { Disclosure } from '@/components/ui/disclosure'

export type ImportFilterProps<T> = {
  value: T
  onChange: (patch: Partial<T>) => void
  // An update or a reset is running: explained, unlike the short save below.
  busy: boolean
  saving: boolean
  footer?: ReactNode
}

export function ImportFilters({
  busy,
  saving,
  footer,
  help,
  children,
}: {
  busy: boolean
  saving: boolean
  footer?: ReactNode
  help: string
  children: ReactNode
}) {
  return (
    <Disclosure
      title="Catalog filters"
      help={
        <>
          <p>{help}</p>
          <p>
            A change is applied by the next update. When automatic updates are off, start it under
            Manual actions. Entries outside the selection are then removed, with their release
            alerts. Sources and other information catalogs are retained.
          </p>
        </>
      }
    >
      <fieldset disabled={saving} className="min-w-0 space-y-4">
        {children}
      </fieldset>
      {busy && (
        <p role="status" className="notice notice-warning">
          Wait for the current update or reset to finish before changing catalog filters.
        </p>
      )}
      {footer}
    </Disclosure>
  )
}
