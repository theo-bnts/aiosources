import * as React from 'react'
import { cn } from '@/lib/utils'
import { Switch as SwitchPrimitive } from 'radix-ui'

function Switch({ className, ...props }: React.ComponentProps<typeof SwitchPrimitive.Root>) {
  // A confirmation trigger may supply its own open/closed data-state.
  // aria-checked remains the switch's authoritative visual state.
  return (
    <SwitchPrimitive.Root
      data-slot="switch"
      className={cn(
        'peer group/switch relative inline-flex size-(--control-height) shrink-0 items-center justify-center rounded-2xl outline-none transition-[color,box-shadow] focus-visible:ring-[2px] focus-visible:ring-ring/60 disabled:cursor-not-allowed disabled:opacity-50',
        className,
      )}
      {...props}
    >
      <span
        data-slot="switch-track"
        aria-hidden="true"
        className="pointer-events-none flex h-[1.15rem] w-8 shrink-0 items-center rounded-full border border-transparent transition-colors group-aria-[checked=true]/switch:bg-primary group-aria-[checked=false]/switch:bg-white/16"
      >
        <SwitchPrimitive.Thumb
          data-slot="switch-thumb"
          className="pointer-events-none block size-4 rounded-full bg-background ring-0 transition-transform data-[state=checked]:translate-x-[calc(100%-2px)] data-[state=unchecked]:translate-x-0 dark:data-[state=checked]:bg-primary-foreground dark:data-[state=unchecked]:bg-foreground"
        />
      </span>
    </SwitchPrimitive.Root>
  )
}

export { Switch }
