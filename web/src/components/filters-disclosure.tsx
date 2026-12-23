import type { ComponentProps } from 'react'
import { Disclosure } from '@/components/ui/disclosure'

// Folded filters say how many of them narrow the list below.
export function FiltersDisclosure({
  active,
  ...props
}: Omit<ComponentProps<typeof Disclosure>, 'title' | 'helpLabel'> & { active: number }) {
  return (
    <Disclosure
      {...props}
      helpLabel="Filters"
      title={
        <span className="flex flex-wrap items-center gap-2">
          <span>Filters</span>
          {active > 0 && (
            <span className="text-xs font-normal text-muted-foreground">{active} active</span>
          )}
        </span>
      }
    />
  )
}
