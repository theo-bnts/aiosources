import * as React from 'react'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '@/lib/utils'
import { wrapTextNodes } from '@/lib/safe-text-children'

const badgeVariants = cva(
  'inline-flex w-fit shrink-0 items-center justify-center gap-1 overflow-hidden rounded-full border border-transparent px-2.5 py-0.5 text-xs font-medium whitespace-nowrap transition-[color,background-color,box-shadow] focus-visible:ring-[2px] focus-visible:ring-ring/60 aria-invalid:ring-destructive/40 [&>svg]:pointer-events-none [&>svg]:size-3',
  {
    variants: {
      variant: {
        default: 'bg-primary text-primary-foreground',
        secondary: 'bg-white/[0.08] text-secondary-foreground',
        success: 'bg-emerald-500/12 text-emerald-300',
        warning: 'bg-warning/12 text-warning-foreground',
        info: 'bg-sky-500/12 text-sky-300',
        destructive: 'bg-destructive/13 text-destructive focus-visible:ring-destructive/40',
        outline: 'bg-white/[0.07] text-foreground',
      },
    },
    defaultVariants: {
      variant: 'default',
    },
  },
)

function Badge({
  className,
  variant = 'default',
  children,
  ...props
}: React.ComponentProps<'span'> & VariantProps<typeof badgeVariants>) {
  return (
    <span
      data-slot="badge"
      data-variant={variant}
      className={cn(badgeVariants({ variant }), className)}
      {...props}
    >
      {wrapTextNodes(children)}
    </span>
  )
}

export { Badge }
