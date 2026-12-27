import { cn } from '@/lib/utils'

function Skeleton({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="skeleton"
      className={cn('animate-skeleton rounded-2xl bg-white/[0.06]', className)}
      {...props}
    />
  )
}

export { Skeleton }
