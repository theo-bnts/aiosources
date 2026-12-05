import * as React from 'react'
import { cn } from '@/lib/utils'
import { EyeIcon, EyeSlashIcon } from '@phosphor-icons/react'

function Input({
  className,
  type,
  revealLabel = 'password',
  ref,
  ...props
}: React.ComponentProps<'input'> & { revealLabel?: string }) {
  const [visible, setVisible] = React.useState(false)
  const inputRef = React.useRef<HTMLInputElement | null>(null)
  const sensitive = type === 'password'
  React.useEffect(() => {
    if (sensitive && props.value === '') setVisible(false)
  }, [sensitive, props.value])
  React.useEffect(() => {
    const element = inputRef.current
    if (!sensitive || !element) return
    const reset = () => setVisible(false)
    element.addEventListener('reset-sensitive', reset)
    return () => element.removeEventListener('reset-sensitive', reset)
  }, [sensitive])
  const input = (
    <input
      ref={(node) => {
        inputRef.current = node
        if (typeof ref === 'function') ref(node)
        else if (ref) ref.current = node
      }}
      type={sensitive && visible ? 'text' : type}
      data-sensitive={sensitive || undefined}
      data-slot="input"
      className={cn(
        'h-(--control-height) min-h-(--control-height) w-full min-w-0 appearance-none rounded-2xl border border-transparent bg-black/32 px-3.5 py-1 text-base transition-[color,background-color,box-shadow] outline-none selection:bg-primary selection:text-primary-foreground hover:bg-black/44 file:inline-flex file:h-[calc(var(--control-height)-0.5rem)] file:border-0 file:bg-transparent file:text-sm file:font-medium file:text-foreground placeholder:text-muted-foreground disabled:pointer-events-none disabled:cursor-not-allowed disabled:opacity-50 md:text-sm',
        'focus-visible:ring-[2px] focus-visible:ring-ring/60',
        'aria-invalid:ring-[2px] aria-invalid:ring-destructive/45',
        sensitive && 'pr-11',
        (type === 'date' || type === 'datetime-local' || type === 'time') &&
          'max-w-full appearance-none [&::-webkit-date-and-time-value]:min-w-0 [&::-webkit-datetime-edit]:min-w-0 [&::-webkit-datetime-edit-fields-wrapper]:min-w-0',
        className,
      )}
      {...props}
    />
  )
  if (!sensitive) return input
  return (
    <div className="relative min-w-0 flex-1">
      {input}
      <button
        type="button"
        disabled={props.disabled}
        aria-label={`${visible ? 'Hide' : 'Reveal'} ${revealLabel}`}
        aria-pressed={visible}
        aria-controls={props.id}
        onPointerDown={(event) => event.preventDefault()}
        onClick={() => setVisible(!visible)}
        className="absolute inset-y-0 right-0 flex w-(--control-height) items-center justify-center rounded-r-2xl text-muted-foreground hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-50"
      >
        {visible ? (
          <EyeSlashIcon className="size-4" aria-hidden="true" />
        ) : (
          <EyeIcon className="size-4" aria-hidden="true" />
        )}
      </button>
    </div>
  )
}

export { Input }
