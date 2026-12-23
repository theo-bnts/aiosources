import { useEffect, useRef, useState } from 'react'
import { CheckIcon, CopyIcon } from '@phosphor-icons/react'
import { Button } from '@/components/ui/button'

export function CopyButton({
  value,
  label,
  manualCopyMessage = 'Clipboard access is unavailable. Select the text and copy it manually.',
  successMessage = 'Copied to your clipboard.',
  variant = 'outline',
}: {
  value: string
  label: string
  manualCopyMessage?: string
  successMessage?: string
  variant?: 'default' | 'outline'
}) {
  const [feedback, setFeedback] = useState<'idle' | 'copied' | 'failed'>('idle')
  const [copying, setCopying] = useState(false)
  const pending = useRef(false)
  const generation = useRef(0)
  useEffect(() => {
    generation.current++
    pending.current = false
    setCopying(false)
    setFeedback('idle')
    return () => {
      // A counter, not an element: its latest value is the right one.
      // oxlint-disable-next-line react/exhaustive-deps
      generation.current++
    }
  }, [value])
  async function copy() {
    if (pending.current) return
    pending.current = true
    setCopying(true)
    setFeedback('idle')
    const attempt = generation.current
    try {
      if (!navigator.clipboard?.writeText) throw new Error('Clipboard unavailable')
      await navigator.clipboard.writeText(value)
      if (generation.current === attempt) setFeedback('copied')
    } catch {
      if (generation.current === attempt) setFeedback('failed')
    } finally {
      if (generation.current === attempt) {
        pending.current = false
        setCopying(false)
      }
    }
  }
  return (
    <div className="space-y-2">
      <Button
        type="button"
        variant={variant}
        aria-label={label}
        disabled={!value}
        loading={copying}
        onClick={() => void copy()}
      >
        {feedback === 'copied' ? <CheckIcon aria-hidden="true" /> : <CopyIcon aria-hidden="true" />}
        {feedback === 'copied' ? 'Copied' : label}
      </Button>
      {feedback === 'copied' && (
        <p className="help" role="status">
          {successMessage}
        </p>
      )}
      {feedback === 'failed' && (
        <p className="notice notice-error notice-compact" role="alert">
          {manualCopyMessage}
        </p>
      )}
    </div>
  )
}
