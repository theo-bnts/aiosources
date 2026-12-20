import type { ReactNode } from 'react'
import { Disclosure } from '@/components/ui/disclosure'

export type ImportFilterProps<T> = {
  value: T
  onChange: (patch: Partial<T>) => void
  busy: boolean
  footer?: ReactNode
}

export function ImportFilters({
  busy,
  footer,
  help,
  children,
}: {
  busy: boolean
  footer?: ReactNode
  help: string
  children: ReactNode
}) {
  return (
    <Disclosure title="Catalog filters" help={help}>
      <div className="min-w-0 space-y-4">{children}</div>
      {busy && (
        <p role="status" className="notice notice-warning">
          Wait for the current update or reset to finish before changing catalog filters.
        </p>
      )}
      {footer}
    </Disclosure>
  )
}
