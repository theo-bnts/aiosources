import { messageText } from '@/lib/format'
import { ConnectionError } from '@/lib/api'
import { useCallback, useMemo, useRef, useState, type ReactNode } from 'react'
import { CheckCircleIcon, WarningCircleIcon, XIcon } from '@phosphor-icons/react'
import { createPortal } from 'react-dom'
import { Toast } from 'radix-ui'
import { RequestNotices, type RequestIssue } from '@/lib/request-notices'
import { Notifications, type Notification, type Notify } from '@/lib/notifications'
import { ErrorNotice } from '@/components/common'
import { useSessionExpired } from '@/lib/session-events'
import { Button } from '@/components/ui/button'

export function NotificationProvider({ children }: { children: ReactNode }) {
  const [issues, setIssues] = useState<Map<string, RequestIssue>>(() => new Map())
  const [dismissed, setDismissed] = useState<Set<unknown>>(() => new Set())
  const [messages, setMessages] = useState<Array<Notification & { id: number }>>([])
  const nextID = useRef(0)
  useSessionExpired(() => {
    setMessages([])
    setIssues(new Map())
    setDismissed(new Set())
  })
  const notify = useCallback<Notify>((notice) => {
    const message = typeof notice === 'string' ? { message: notice } : notice
    if (!message.message) return
    const id = ++nextID.current
    setMessages((current) => [...current.slice(-2), { ...message, id }])
  }, [])
  const register = useCallback((id: string, issue: RequestIssue) => {
    setIssues((current) => new Map(current).set(id, issue))
    return () => {
      setIssues((current) => {
        if (!current.has(id)) return current
        const next = new Map(current)
        next.delete(id)
        return next
      })
    }
  }, [])
  const issue = useMemo(
    () => [...issues.values()].reverse().find((item) => !dismissed.has(item.error)),
    [issues, dismissed],
  )
  const connection = issue?.error instanceof ConnectionError
  return (
    <Toast.Provider duration={8000}>
      <Notifications.Provider value={notify}>
        <RequestNotices.Provider value={register}>
          {children}
          {issue && (
            <Toast.Root
              data-request-notice
              data-connection-notice={connection || undefined}
              duration={Infinity}
              role="alert"
              aria-live="off"
              open={!dismissed.has(issue.error)}
              onOpenChange={(open) => {
                if (!open) {
                  setDismissed((current) => {
                    const active = new Set<unknown>()
                    for (const item of issues.values()) {
                      if (current.has(item.error)) active.add(item.error)
                    }
                    active.add(issue.error)
                    return active
                  })
                }
              }}
              className="relative rounded-2xl bg-popover shadow-chrome outline-none"
            >
              <ErrorNotice
                error={issue.error}
                retry={issue.retry}
                retryLabel={issue.retryLabel}
                presentation="notification"
              />
              <Toast.Close asChild>
                <Button
                  variant="ghost"
                  size="icon-sm"
                  className="absolute top-2 right-2"
                  aria-label={
                    connection ? 'Dismiss connection notification' : 'Dismiss notification'
                  }
                >
                  <XIcon aria-hidden="true" />
                </Button>
              </Toast.Close>
            </Toast.Root>
          )}
          {messages.map((notice) => {
            const Icon = notice.danger || notice.warning ? WarningCircleIcon : CheckCircleIcon
            const iconClass = notice.danger
              ? 'text-destructive'
              : notice.warning
                ? 'text-warning-foreground'
                : 'text-primary'
            return (
              <Toast.Root
                key={notice.id}
                data-notification
                duration={notice.duration}
                role={notice.danger ? 'alert' : 'status'}
                aria-live="off"
                defaultOpen
                onOpenChange={(open) => {
                  if (!open)
                    setMessages((current) => current.filter((item) => item.id !== notice.id))
                }}
                className="relative flex items-start gap-3 rounded-2xl bg-popover p-4 pr-12 text-card-foreground shadow-chrome outline-none"
              >
                <Icon aria-hidden="true" className={`mt-0.5 size-5 shrink-0 ${iconClass}`} />
                <div className="min-w-0 flex-1 space-y-2">
                  <Toast.Description className="min-w-0 break-words text-sm leading-6">
                    {messageText(notice.message)}
                  </Toast.Description>
                  {notice.action && (
                    <div>
                      <Button
                        size="sm"
                        variant={notice.danger ? 'destructive' : 'outline'}
                        onClick={() => {
                          notice.action?.onClick()
                          setMessages((current) => current.filter((item) => item.id !== notice.id))
                        }}
                      >
                        {notice.action.label}
                      </Button>
                    </div>
                  )}
                </div>
                <Toast.Close asChild>
                  <Button
                    variant="ghost"
                    size="icon-sm"
                    className="absolute top-2 right-2"
                    aria-label="Dismiss notification"
                  >
                    <XIcon aria-hidden="true" />
                  </Button>
                </Toast.Close>
              </Toast.Root>
            )
          })}
          {createPortal(
            <Toast.Viewport
              aria-live="polite"
              className="fixed right-[calc(1rem+var(--safe-right)+var(--removed-body-scroll-bar-size,0px))] bottom-[calc(1rem+var(--safe-bottom))] z-70 flex w-[calc(100%-2rem-var(--safe-left)-var(--safe-right))] max-w-md list-none flex-col gap-3 outline-none"
            />,
            document.body,
          )}
        </RequestNotices.Provider>
      </Notifications.Provider>
    </Toast.Provider>
  )
}
