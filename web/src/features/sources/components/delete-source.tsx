import type { ComponentProps } from 'react'
import { ConfirmAction } from '@/components/common'
import { api, refreshData } from '@/lib/api'
import { useNotification } from '@/lib/notifications'

export function DeleteSource({
  id,
  name,
  revision,
  remote = false,
  onDeleted,
  ...confirmation
}: {
  id: string
  name: string
  revision: string
  remote?: boolean
  onDeleted?: () => void
} & Pick<ComponentProps<typeof ConfirmAction>, 'title' | 'label' | 'trigger'>) {
  const notify = useNotification()
  return (
    <ConfirmAction
      {...confirmation}
      description={
        remote
          ? 'The connection, imported torrents, synchronization history, saved progress and local identifications will be permanently deleted. Secrets, shared metadata and debrid caches are kept. Access configured only for this source is revoked. This cannot be undone.'
          : 'The source, imported torrents, import history and identifications will be permanently deleted. Stored secrets and shared metadata and debrid caches are kept. Access configured only for this source is revoked. This cannot be undone.'
      }
      variant="destructive"
      action={async () => {
        await api<void>(`/providers/${encodeURIComponent(id)}`, {
          method: 'DELETE',
          body: JSON.stringify({ revision }),
        })
        notify(`${remote ? 'Remote catalog' : 'Source'} “${name}” deleted.`)
        onDeleted?.()
        await refreshData()
      }}
    />
  )
}
