import { CircleNotchIcon } from '@phosphor-icons/react'
import { cn } from '@/lib/utils'

export function Spinner({ label, className }: { label?: string; className?: string }) {
  return (
    <CircleNotchIcon
      role={label ? 'status' : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
      className={cn(
        'inline-block size-4 shrink-0',
        label ? 'animate-loading' : 'motion-safe:animate-spin',
        className,
      )}
    />
  )
}
