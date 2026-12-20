import * as React from 'react'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '@/lib/utils'
import { Slot } from 'radix-ui'
import { wrapTextNodes } from '@/lib/safe-text-children'

const badgeVariants = cva(
  'inline-flex w-fit shrink-0 items-center justify-center gap-1 overflow-hidden rounded-full border border-transparent px-2.5 py-0.5 text-xs font-medium whitespace-nowrap transition-[color,background-color,box-shadow] focus-visible:ring-[2px] focus-visible:ring-ring/60 aria-invalid:ring-destructive/40 [&>svg]:pointer-events-none [&>svg]:size-3',
  {
    variants: {
      variant: {
        default: 'bg-primary text-primary-foreground [a&]:hover:bg-primary/90',
        secondary: 'bg-white/[0.08] text-secondary-foreground [a&]:hover:bg-white/[0.13]',
        success: 'bg-emerald-500/12 text-emerald-300',
        warning: 'bg-warning/12 text-warning-foreground',
        info: 'bg-sky-500/12 text-sky-300',
        destructive: 'bg-destructive/13 text-destructive focus-visible:ring-destructive/40',
        outline:
          'bg-white/[0.07] text-foreground [a&]:hover:bg-white/[0.12] [a&]:hover:text-accent-foreground',
        ghost: '[a&]:hover:bg-white/[0.08] [a&]:hover:text-accent-foreground',
        link: 'text-primary underline-offset-4 [a&]:hover:underline',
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
  asChild = false,
  children,
  ...props
}: React.ComponentProps<'span'> & VariantProps<typeof badgeVariants> & { asChild?: boolean }) {
  if (asChild) {
    return (
      <Slot.Root
        data-slot="badge"
        data-variant={variant}
        className={cn(badgeVariants({ variant }), className)}
        {...props}
      >
        {children}
      </Slot.Root>
    )
  }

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

export { Badge, badgeVariants }
