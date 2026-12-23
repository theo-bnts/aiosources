import type { ComponentProps } from 'react'
import { ConfirmAction } from '@/components/common'
import { api, refreshData } from '@/lib/api'

export function DeleteSource({
  id,
  revision,
  onDeleted,
  ...confirmation
}: {
  id: string
  revision: string
  onDeleted?: () => void
} & Pick<ComponentProps<typeof ConfirmAction>, 'title' | 'label' | 'trigger'>) {
  return (
    <ConfirmAction
      {...confirmation}
      description="The source, imported torrents, import history and identifications will be permanently deleted. Stored secrets and shared metadata and debrid caches are kept. Access configured only for this source is revoked. This cannot be undone."
      variant="destructive"
      action={async () => {
        await api<void>(`/providers/${encodeURIComponent(id)}`, {
          method: 'DELETE',
          body: JSON.stringify({ revision }),
        })
        onDeleted?.()
        await refreshData()
      }}
    />
  )
}
