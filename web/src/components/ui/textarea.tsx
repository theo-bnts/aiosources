import * as React from 'react'
import { cn } from '@/lib/utils'

function Textarea({ className, ...props }: React.ComponentProps<'textarea'>) {
  return (
    <textarea
      data-slot="textarea"
      className={cn(
        'flex field-sizing-content min-h-16 w-full min-w-0 max-w-full resize-y rounded-2xl border border-transparent bg-black/32 px-3.5 py-2 text-base transition-[color,background-color,box-shadow] outline-none placeholder:text-muted-foreground hover:bg-black/44 focus-visible:ring-[2px] focus-visible:ring-ring/60 disabled:cursor-not-allowed disabled:opacity-50 aria-invalid:ring-[2px] aria-invalid:ring-destructive/45 md:text-sm',
        className,
      )}
      {...props}
    />
  )
}

export { Textarea }
