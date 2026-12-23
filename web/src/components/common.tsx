import {
  ArrowClockwiseIcon,
  ArrowLeftIcon,
  ArrowRightIcon,
  CaretDoubleLeftIcon,
  CaretDoubleRightIcon,
  CheckIcon,
  DatabaseIcon,
  MagnifyingGlassIcon,
  WarningCircleIcon,
  XIcon,
  type Icon,
} from '@phosphor-icons/react'
import {
  createContext,
  useContext,
  useEffect,
  useId,
  useRef,
  useState,
  type ReactNode,
} from 'react'

import { useDocumentTitle } from '@/lib/document-title'
import { Link } from 'react-router-dom'
import { ApiError } from '@/lib/api'
import { RequestNotices } from '@/lib/request-notices'
import { messageText, number, statusLabels } from '@/lib/format'
import type { Run } from '@/lib/types'
import { Button } from '@/components/ui/button'
import { PageActions, PageActionsTarget } from '@/components/page-actions'
import { Badge } from '@/components/ui/badge'
import { Skeleton } from '@/components/ui/skeleton'
import { InfoTip } from '@/components/ui/info-tip'
import {
  AlertDialog,
  AlertDialogContent,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogCancel,
  AlertDialogTrigger,
} from '@/components/ui/alert-dialog'

export function PageHeader({
  title,
  description,
  help,
  actions,
  back,
}: {
  title: string
  description?: string
  help?: ReactNode
  actions?: ReactNode
  back?: { to: string; label: string; state?: unknown }
}) {
  const level = useContext(PageHeadingLevel)
  const visibility = useContext(PageHeaderVisibility)
  const actionsTarget = useContext(PageActionsTarget)
  useDocumentTitle('record', visibility.title ? title : undefined)
  const Heading = level === 1 ? 'h1' : 'h2'
  const showDescription = visibility.description && description
  if (actionsTarget && !visibility.title && !showDescription && !back)
    return actions ? <PageActions>{actions}</PageActions> : null
  if (!visibility.title && !showDescription && !actions && !back) return null
  return (
    <header className="space-y-4">
      {back && (
        <Link
          to={back.to}
          state={back.state}
          className="inline-flex items-center gap-2 text-sm text-muted-foreground hover:text-foreground"
        >
          <ArrowLeftIcon aria-hidden="true" className="size-4" />
          {back.label}
        </Link>
      )}
      <div className="page-heading">
        {(visibility.title || showDescription) && (
          <div className="min-w-0 flex-1 basis-full sm:basis-0">
            {visibility.title && (
              <div className="flex min-w-0 items-center gap-1.5">
                <Heading
                  className={`min-w-0 break-words ${level === 1 ? 'page-title' : 'section-title'}`}
                >
                  {title}
                </Heading>
                {help && <InfoTip label={title}>{help}</InfoTip>}
              </div>
            )}
            {showDescription && (
              <p
                className={
                  visibility.title
                    ? 'page-description break-words'
                    : 'max-w-3xl break-words text-sm leading-6 text-muted-foreground'
                }
              >
                {description}
              </p>
            )}
          </div>
        )}
        {actions && <PageActions>{actions}</PageActions>}
      </div>
    </header>
  )
}

export const PageHeadingLevel = createContext<1 | 2>(1)
export const PageHeaderVisibility = createContext({ title: true, description: true })

export function ErrorNotice({
  error,
  retry,
  retryLabel = 'Try again',
  presentation = 'inline',
  scope = 'form',
}: {
  error: unknown
  retry?: () => void
  retryLabel?: string
  presentation?: 'inline' | 'notification'
  scope?: 'form' | 'action' | 'blocking'
}) {
  const register = useContext(RequestNotices)
  const id = useId()
  const retryRef = useRef(retry)
  retryRef.current = retry
  const hasRetry = Boolean(retry)
  const notification =
    register &&
    presentation === 'inline' &&
    scope !== 'blocking' &&
    Boolean(error) &&
    (scope === 'action' ||
      (error instanceof ApiError &&
        (error.status === 0 || error.status === 408 || error.status >= 500)))
  useEffect(() => {
    if (notification)
      return register(id, {
        error,
        retry: hasRetry ? () => retryRef.current?.() : undefined,
        retryLabel,
      })
  }, [notification, register, id, error, hasRetry, retryLabel])
  if (!error || notification) return null
  return (
    <div
      role={presentation === 'notification' ? 'presentation' : 'alert'}
      className={`rounded-2xl bg-destructive/12 p-4 text-card-foreground shadow-glass ${presentation === 'notification' ? 'pr-12' : ''}`}
    >
      <div className="flex items-start gap-3">
        <WarningCircleIcon
          size={20}
          className="mt-0.5 shrink-0 text-destructive"
          aria-hidden="true"
        />
        <div className="min-w-0 flex-1 space-y-2">
          <p className="break-words text-sm">
            {error instanceof Error
              ? messageText(error.message)
              : typeof error === 'string' && error.trim()
                ? messageText(error)
                : 'An unexpected error occurred.'}
          </p>
          {error instanceof ApiError && error.details.length > 0 && (
            <ul className="list-disc space-y-1 pl-4 text-xs text-muted-foreground">
              {error.details.map((issue, i) => (
                <li key={`${issue}-${i}`}>{issue}</li>
              ))}
            </ul>
          )}
          {retry && (
            <Button type="button" size="sm" variant="outline" onClick={retry}>
              <ArrowClockwiseIcon aria-hidden="true" />
              {retryLabel}
            </Button>
          )}
        </div>
      </div>
    </div>
  )
}

export function Loading({ label = 'Loading data' }: { label?: string }) {
  return (
    <div role="status" aria-label={label} className="space-y-3 py-3">
      <span className="sr-only">{label}</span>
      <Skeleton className="h-9 w-full" />
      <Skeleton className="h-12 w-full" />
      <Skeleton className="h-12 w-full" />
      <Skeleton className="h-12 w-3/4" />
    </div>
  )
}

export function Empty({
  title,
  description,
  action,
  icon: EmptyIcon = DatabaseIcon,
}: {
  title: string
  description?: string
  action?: ReactNode
  icon?: Icon
}) {
  return (
    <div className="glass-surface flex flex-col items-start gap-3 rounded-2xl px-6 py-12">
      <EmptyIcon aria-hidden="true" className="size-6 text-muted-foreground" />
      <div>
        <h2 className="section-title">{title}</h2>
        {description && (
          <p className="mt-1 max-w-xl text-sm leading-6 text-muted-foreground">{description}</p>
        )}
      </div>
      {action}
    </div>
  )
}

export function ResultCount({
  total,
  shown,
  first = false,
  label = 'results',
  help,
}: {
  total: number
  shown?: number
  // The list stops at a limit: more results may exist.
  first?: boolean
  label?: string
  help?: ReactNode
}) {
  const singular = label
    .replace(/entries$/, 'entry')
    .replace(/categories$/, 'category')
    .replace(/proxies$/, 'proxy')
    .replace(/s$/, '')
  const content = (
    <p className="help" role="status" data-result-count>
      {`${first ? 'First ' : ''}${shown !== undefined ? `Showing ${number(shown)} of ` : ''}${number(total)} ${total === 1 ? singular : label}`}
    </p>
  )
  return help ? (
    <div className="flex min-w-0 items-center gap-1.5">
      {content}
      <InfoTip label={`${label} count`}>{help}</InfoTip>
    </div>
  ) : (
    content
  )
}

export function Pager({
  total,
  limit,
  offset,
  onChange,
  busy = false,
}: {
  total: number
  limit: number
  offset: number
  onChange: (offset: number) => void
  busy?: boolean
}) {
  const lastOffset = Math.max(0, Math.ceil(total / limit) - 1) * limit
  return (
    <nav aria-label="Pagination" className="flex flex-wrap items-center justify-between gap-3 py-3">
      <p className="text-xs text-muted-foreground" aria-live="polite">
        {total === 0
          ? 'No results'
          : offset >= total
            ? `No results on this page · ${number(total)} total`
            : `${number(offset + 1)}–${number(Math.min(offset + limit, total))} of ${number(total)}`}
      </p>
      <div className="flex flex-wrap gap-2">
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={busy || offset === 0}
          onClick={() => onChange(0)}
        >
          <CaretDoubleLeftIcon aria-hidden="true" />
          First
        </Button>
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={busy || offset === 0}
          onClick={() => onChange(Math.max(0, Math.min(lastOffset, offset - limit)))}
        >
          <ArrowLeftIcon aria-hidden="true" />
          Previous
        </Button>
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={busy || offset + limit >= total}
          onClick={() => onChange(offset + limit)}
        >
          Next
          <ArrowRightIcon aria-hidden="true" />
        </Button>
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={busy || total === 0 || offset === lastOffset}
          onClick={() => onChange(lastOffset)}
        >
          Last
          <CaretDoubleRightIcon aria-hidden="true" />
        </Button>
      </div>
    </nav>
  )
}

export function ClearFiltersButton({
  active = true,
  onClear,
}: {
  active?: boolean
  onClear: () => void
}) {
  return (
    <Button
      type="button"
      variant="outline"
      disabled={!active}
      onClick={(event) => {
        const form = event.currentTarget.form
        form?.reset()
        form?.querySelector<HTMLInputElement>('input[name="q"]')?.focus({ preventScroll: true })
        onClear()
      }}
    >
      <XIcon aria-hidden="true" />
      Clear filters
    </Button>
  )
}

export function ListEmpty({
  title,
  description,
  filtered = false,
  offset = 0,
  onFirstPage,
  action,
}: {
  title: string
  description?: string
  filtered?: boolean
  offset?: number
  onFirstPage: () => void
  action?: ReactNode
}) {
  return (
    <Empty
      icon={filtered ? MagnifyingGlassIcon : undefined}
      title={offset > 0 ? 'No results on this page' : title}
      description={
        offset > 0
          ? 'This page has no results. Return to the first page to check the current view.'
          : filtered
            ? 'No results match these filters. Clear them to broaden the search.'
            : description
      }
      action={
        offset > 0 ? (
          <Button type="button" variant="outline" onClick={onFirstPage}>
            <CaretDoubleLeftIcon aria-hidden="true" />
            Return to first page
          </Button>
        ) : (
          action
        )
      }
    />
  )
}

export function RunStatusBadge({
  run,
}: {
  run: Pick<Run, 'status' | 'cancel_requested' | 'pause_requested'>
}) {
  const active = run.status === 'queued' || run.status === 'running'
  const pausing = active && run.pause_requested && !run.cancel_requested
  const label =
    active && run.cancel_requested
      ? 'Cancellation requested'
      : pausing
        ? 'Pausing…'
        : statusLabels[run.status]
  return (
    <Badge
      variant={
        run.status === 'failed' || (active && run.cancel_requested)
          ? 'destructive'
          : run.status === 'paused' || pausing
            ? 'warning'
            : run.status === 'succeeded'
              ? 'success'
              : run.status === 'running'
                ? 'info'
                : 'secondary'
      }
    >
      {active && <span aria-hidden="true" className="size-1.5 rounded-full bg-current" />}
      {label}
    </Badge>
  )
}

export function ConfirmAction({
  trigger,
  title,
  description,
  label = 'Confirm',
  action,
  variant = 'default',
}: {
  trigger: ReactNode
  title: string
  description: ReactNode
  label?: string
  action: () => Promise<unknown>
  variant?: 'default' | 'warning' | 'destructive'
}) {
  const [open, setOpen] = useState(false)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const confirming = useRef(false)
  // Keep the visible decision and the captured write on the same revision while
  // live reads update the underlying list. Reopening reviews the latest values.
  const [selected, setSelected] = useState({ action, title, description, label, variant })
  async function confirm() {
    if (confirming.current) return
    confirming.current = true
    setPending(true)
    setError(null)
    try {
      await selected.action()
      setOpen(false)
    } catch (caught) {
      setError(caught)
    } finally {
      confirming.current = false
      setPending(false)
    }
  }
  return (
    <AlertDialog
      open={open}
      onOpenChange={(value) => {
        if (!confirming.current) {
          if (value) setSelected({ action, title, description, label, variant })
          setOpen(value)
          setError(null)
        }
      }}
    >
      <AlertDialogTrigger asChild>{trigger}</AlertDialogTrigger>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{selected.title}</AlertDialogTitle>
          <AlertDialogDescription asChild>
            <div className="text-sm leading-6 text-muted-foreground">{selected.description}</div>
          </AlertDialogDescription>
        </AlertDialogHeader>
        <ErrorNotice error={error} />
        <AlertDialogFooter>
          <AlertDialogCancel disabled={pending}>
            <ArrowLeftIcon aria-hidden="true" />
            Back
          </AlertDialogCancel>
          <Button variant={selected.variant} loading={pending} onClick={() => void confirm()}>
            <CheckIcon aria-hidden="true" />
            {selected.label}
          </Button>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
