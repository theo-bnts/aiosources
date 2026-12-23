import { useState, type ComponentProps, type ReactNode } from 'react'
import { CaretRightIcon } from '@phosphor-icons/react'
import { cn } from '@/lib/utils'
import { InfoTip } from '@/components/ui/info-tip'

type DisclosureProps = Omit<ComponentProps<'details'>, 'title' | 'children'> & {
  title: ReactNode
  children: ReactNode
  variant?: 'card' | 'inline'
  onOpenChange?: (open: boolean) => void
  help?: ReactNode
  helpLabel?: string
  /** Defer mounting disclosure content until opened. Only use for read-only panels, never filter forms. */
  lazy?: boolean
}

export function Disclosure({
  title,
  children,
  variant = 'card',
  className,
  onOpenChange,
  onToggle,
  help,
  helpLabel,
  lazy = false,
  ...props
}: DisclosureProps) {
  const inline = variant === 'inline'
  const [uncontrolledOpen, setUncontrolledOpen] = useState(Boolean(props.open))
  const isOpen = props.open !== undefined ? Boolean(props.open) : uncontrolledOpen
  const shouldRenderContent = !lazy || isOpen
  return (
    <details
      {...props}
      onToggle={(event) => {
        if (props.open === undefined) {
          setUncontrolledOpen(event.currentTarget.open)
        }
        onToggle?.(event)
      }}
      // The browser refuses to submit a form without a word when the invalid field
      // is folded away: unfold it so that the field and its message can be seen.
      onInvalidCapture={(event) => {
        if (event.currentTarget.open) return
        if (onOpenChange) onOpenChange(true)
        else event.currentTarget.open = true
      }}
      data-slot="disclosure"
      data-variant={variant}
      className={cn(
        '[&[open]>summary>svg]:rotate-90',
        inline ? '' : 'glass-surface rounded-2xl border border-transparent',
        className,
      )}
    >
      <summary
        onClick={
          onOpenChange
            ? (event) => {
                event.preventDefault()
                onOpenChange(!props.open)
              }
            : undefined
        }
        data-slot="disclosure-trigger"
        className={cn(
          'flex cursor-pointer list-none items-center gap-2 font-medium [&::-webkit-details-marker]:hidden',
          'text-sm leading-5',
          inline ? 'min-h-(--control-height)' : 'min-h-[calc(var(--control-height)-2px)] px-4 py-2',
        )}
      >
        <CaretRightIcon aria-hidden="true" className="size-3 shrink-0 transition-transform" />
        <span className="flex min-w-0 flex-1 items-center gap-1.5">
          <span className="min-w-0 break-words">{title}</span>
          {help && (
            <InfoTip label={helpLabel ?? (typeof title === 'string' ? title : 'this section')}>
              {help}
            </InfoTip>
          )}
        </span>
      </summary>
      {shouldRenderContent && (
        <div
          data-slot="disclosure-content"
          className={cn(
            'min-w-0',
            inline ? 'space-y-3 pt-3' : 'space-y-4 border-t border-white/[0.05] p-4',
          )}
        >
          {children}
        </div>
      )}
    </details>
  )
}
