import * as React from 'react'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '@/lib/utils'
import { Slot } from 'radix-ui'
import { Spinner } from '@/components/ui/spinner'
import { wrapTextNodes } from '@/lib/safe-text-children'

const buttonVariants = cva(
  "relative inline-flex min-h-(--control-height) shrink-0 items-center justify-center gap-2 rounded-2xl text-sm font-medium whitespace-nowrap transition-[color,background-color,border-color,box-shadow,opacity] outline-none focus-visible:ring-[2px] focus-visible:ring-ring/60 disabled:pointer-events-none disabled:opacity-50 aria-invalid:ring-destructive/30 [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
  {
    variants: {
      variant: {
        default: 'bg-primary text-primary-foreground hover:bg-primary/90',
        destructive:
          'bg-destructive/12 text-destructive hover:bg-destructive/20 focus-visible:ring-destructive/40',
        warning:
          'bg-warning/12 text-warning-foreground hover:bg-warning/20 focus-visible:ring-warning/40',
        outline: 'bg-white/[0.065] text-foreground hover:bg-white/[0.115]',
        secondary: 'bg-white/[0.08] text-secondary-foreground hover:bg-white/[0.13]',
        ghost: 'hover:bg-white/[0.075] hover:text-accent-foreground',
        link: 'text-primary underline-offset-4 hover:underline',
      },
      size: {
        default:
          'h-(--control-height) px-4 py-2 has-[>svg]:px-3 has-[>[data-slot=button-content]>svg]:px-3',
        xs: 'h-(--control-height) gap-1 px-2 has-[>svg]:px-1.5 has-[>[data-slot=button-content]>svg]:px-1.5',
        sm: 'h-(--control-height) gap-1.5 px-3 has-[>svg]:px-2.5 has-[>[data-slot=button-content]>svg]:px-2.5',
        lg: 'h-(--control-height) px-6 has-[>svg]:px-4 has-[>[data-slot=button-content]>svg]:px-4',
        icon: 'size-(--control-height)',
        'icon-xs': 'size-(--control-height)',
        'icon-sm': 'size-(--control-height)',
        'icon-lg': 'size-(--control-height)',
      },
    },
    defaultVariants: {
      variant: 'default',
      size: 'default',
    },
  },
)

function Button({
  className,
  variant = 'default',
  size = 'default',
  asChild = false,
  loading = false,
  children,
  ...props
}: React.ComponentProps<'button'> &
  VariantProps<typeof buttonVariants> & {
    asChild?: boolean
    loading?: boolean
  }) {
  if (asChild) {
    return (
      <Slot.Root
        data-slot="button"
        data-variant={variant}
        data-size={size}
        className={cn(buttonVariants({ variant, size, className }))}
        {...props}
      >
        {children}
      </Slot.Root>
    )
  }

  return (
    <button
      data-slot="button"
      data-variant={variant}
      data-size={size}
      className={cn(
        buttonVariants({ variant, size, className }),
        loading && 'min-w-(--control-height)',
      )}
      {...props}
      {...(loading && { disabled: true, 'aria-busy': true })}
    >
      <span
        data-slot="button-content"
        className={cn(
          'inline-flex min-w-0 w-full items-center [justify-content:inherit] [gap:inherit]',
          loading && 'opacity-0',
        )}
      >
        {wrapTextNodes(children)}
      </span>
      {loading && (
        <span
          aria-hidden="true"
          className="pointer-events-none absolute inset-0 inline-flex items-center justify-center"
        >
          <Spinner />
        </span>
      )}
    </button>
  )
}

export { Button, buttonVariants }
