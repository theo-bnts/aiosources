import { createContext, useContext } from 'react'

export type NotificationAction = {
  label: string
  onClick: () => void
}

export type Notification = {
  message: string
  warning?: boolean
  danger?: boolean
  duration?: number
  action?: NotificationAction
}
export type Notify = (notice: string | Notification) => void

export const Notifications = createContext<Notify | null>(null)

export function useNotification(): Notify {
  const notify = useContext(Notifications)
  if (!notify) throw new Error('Notifications require NotificationProvider.')
  return notify
}
