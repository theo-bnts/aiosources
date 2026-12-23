import {
  CloudArrowDownIcon,
  MagnifyingGlassIcon,
  PencilSimpleIcon,
  PlusIcon,
  TrashIcon,
} from '@phosphor-icons/react'
import { ImportLastRun } from '@/features/sources/components/import-last-run'
import {
  catalogEntitiesSummary,
  type RemoteCatalog,
} from '@/features/connections/lib/catalog-types'
import { useSettingsEditor } from '@/app/navigation/settings-navigation'
import { toggleProvider } from '@/features/sources/lib/provider-state'
import { useNotification } from '@/lib/notifications'
import { useState } from 'react'
import { useMutation } from '@tanstack/react-query'
import { Link } from 'react-router-dom'

import { api, refreshData } from '@/lib/api'
import { messageText } from '@/lib/format'
import { minutesLabel } from '@/features/sources/lib/schedule-input'
import { useListViewState } from '@/app/navigation/detail-navigation'
import { filesExplorerPath } from '@/app/navigation/source-navigation'
import { ListFilters } from '@/components/list-filters'
import { CollectDialog, importBlockedReason } from '@/features/sources/components/collect-dialog'
import { Button } from '@/components/ui/button'
import { PageActions } from '@/components/page-actions'
import { Badge } from '@/components/ui/badge'
import { Switch } from '@/components/ui/switch'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { ConfirmAction, Empty, ErrorNotice, Loading, ResultCount } from '@/components/common'

import { useRemoteList, remoteStates } from '@/features/sources/lib/use-remote-list'
import { RemoteDocument } from '@/features/sources/components/remote-editor'

export default function RemotesPage() {
  const listState = useListViewState()
  const { remotes, filters, items, visible, filtered } = useRemoteList()
  const [editing, setEditing] = useState<RemoteCatalog | 'new' | null>(null)
  const [saving, setSaving] = useState(false)
  const notify = useNotification()
  useSettingsEditor(
    'remote',
    remotes.data ? (remotes.data.items ?? []) : undefined,
    (remote) => setEditing(remote),
    () => setEditing(null),
    editing === 'new' ? 'new' : (editing?.id ?? null),
  )
  const toggle = useMutation({ mutationFn: toggleProvider, onSuccess: refreshData })
  return (
    <div className="page">
      <PageActions>
        <Button onClick={() => setEditing('new')}>
          <PlusIcon aria-hidden="true" />
          Add remote catalog
        </Button>
      </PageActions>
      {remotes.data && (items.length > 0 || filtered) && (
        <ListFilters
          kind="remote"
          filters={filters}
          entries={items}
          states={remoteStates}
          count={visible.length}
          total={items.length}
        />
      )}
      {remotes.data && !items.length && !filtered && (
        <ResultCount total={0} label="remote catalogs" />
      )}
      <ErrorNotice
        error={toggle.error}
        retryLabel="Reload remote catalogs"
        retry={() => {
          void remotes.refetch().then((result) => {
            if (!result.isError) toggle.reset()
          })
        }}
      />
      <ErrorNotice error={remotes.error} retry={() => void remotes.refetch()} />
      {remotes.isPending ? (
        <Loading />
      ) : visible.length ? (
        <div className="space-y-4">
          {visible.map((remote) => {
            return (
              <section
                key={remote.id}
                className="section-card"
                aria-label={`Remote catalog ${remote.name || remote.id}`}
              >
                <div className="flex items-center justify-between gap-3">
                  <div className="min-w-0 flex-1">
                    <h2 className="section-title break-words">{remote.name || remote.id}</h2>
                    <p className="mono mt-1 break-all text-muted-foreground">{remote.url}</p>
                  </div>
                  <div className="flex shrink-0 items-center gap-3">
                    {!remote.valid && <Badge variant="warning">Needs fixing</Badge>}
                    <Switch
                      checked={remote.enabled}
                      aria-label={`${remote.enabled ? 'Disable' : 'Enable'} ${remote.name || remote.id}`}
                      disabled={!remote.valid || toggle.isPending}
                      onCheckedChange={() => toggle.mutate(remote)}
                    />
                  </div>
                </div>
                <dl className="grid gap-4 text-sm md:grid-cols-2">
                  <div>
                    <dt className="text-muted-foreground">Schedule</dt>
                    <dd className="mt-1">
                      {remote.sync.enabled
                        ? `Every ${minutesLabel(remote.sync.interval_minutes)}`
                        : 'Manual only'}
                    </dd>
                    {remote.sync_error &&
                      (!remote.last_run ||
                        !['failed', 'paused'].includes(remote.last_run.status) ||
                        messageText(remote.sync_error) !==
                          messageText(remote.last_run.error || '')) && (
                        <p className="notice notice-error notice-compact mt-1.5 break-words">
                          {messageText(remote.sync_error)}
                        </p>
                      )}
                  </div>
                  <ImportLastRun
                    run={remote.last_run}
                    remote
                    state={listState}
                    next={
                      remote.enabled &&
                      remote.valid &&
                      remote.sync.enabled &&
                      ['waiting', 'paused'].includes(remote.sync_state) &&
                      !['queued', 'running'].includes(remote.last_run?.status ?? '')
                        ? remote.next_sync_at
                        : undefined
                    }
                    hint={
                      remote.last_run?.status === 'paused'
                        ? remote.enabled && remote.sync.enabled && remote.sync_state === 'paused'
                          ? 'This import will resume at the next automatic sync, keeping its saved progress. You can also resume it now from run details.'
                          : 'A paused run has unpublished progress. Resume or cancel it from run details before starting another sync.'
                        : undefined
                    }
                  />
                  <div>
                    <dt className="text-muted-foreground">Data received</dt>
                    <dd className="mt-1">
                      {remote.has_checkpoint
                        ? catalogEntitiesSummary(remote.received_entities)
                        : 'Not synchronized yet'}
                    </dd>
                  </div>
                </dl>
                <div className="card-actions">
                  <CollectDialog
                    providerId={remote.id}
                    remote
                    size="sm"
                    blocked={importBlockedReason(
                      {
                        valid: remote.valid,
                        enabled: remote.enabled,
                        status: remote.last_run?.status,
                      },
                      true,
                    )}
                  />
                  <Button size="sm" variant="outline" onClick={() => setEditing(remote)}>
                    <PencilSimpleIcon aria-hidden="true" />
                    Edit
                  </Button>
                  {!(remote.has_checkpoint && remote.received_entities?.torrents === false) && (
                    <Button size="sm" variant="outline" asChild>
                      <Link
                        to={`${filesExplorerPath}?provider=${encodeURIComponent(remote.id)}`}
                        state={listState}
                      >
                        <MagnifyingGlassIcon aria-hidden="true" />
                        View imported data
                      </Link>
                    </Button>
                  )}
                  <ConfirmAction
                    title={`Delete remote catalog “${remote.name || remote.id}”?`}
                    description="The connection, imported torrents, synchronization history, saved progress and local identifications will be permanently deleted. Secrets, shared metadata and debrid caches are kept. Access configured only for this source is revoked. This cannot be undone."
                    label="Delete remote catalog"
                    variant="destructive"
                    trigger={
                      <Button
                        size="sm"
                        variant="destructive"
                        disabled={['queued', 'running'].includes(remote.last_run?.status ?? '')}
                      >
                        <TrashIcon aria-hidden="true" />
                        Delete
                      </Button>
                    }
                    action={async () => {
                      await api<void>(`/providers/${encodeURIComponent(remote.id)}`, {
                        method: 'DELETE',
                        body: JSON.stringify({ revision: remote.revision }),
                      })
                      await refreshData()
                    }}
                  />
                </div>
              </section>
            )
          })}
        </div>
      ) : (
        !remotes.isError && (
          <Empty
            icon={filtered ? MagnifyingGlassIcon : CloudArrowDownIcon}
            title={filtered ? 'No remote catalogs match these filters' : 'No remote catalogs'}
            description={
              filtered
                ? 'Clear the filters to see your other remote catalogs.'
                : 'Add a shared HTTPS catalog URL and select or store its password in Secrets.'
            }
          />
        )
      )}
      <Dialog
        open={editing !== null}
        onOpenChange={(open) => {
          if (!open && !saving) setEditing(null)
        }}
      >
        <DialogContent
          aria-describedby={undefined}
          data-settings-editor="remote"
          data-settings-entity={editing === 'new' ? 'new' : editing?.id}
          className="sm:max-w-2xl"
          showCloseButton={!saving}
        >
          <DialogHeader>
            <DialogTitle>
              {editing === 'new' ? 'Add remote catalog' : 'Edit remote catalog'}
            </DialogTitle>
          </DialogHeader>
          {editing && (
            <RemoteDocument
              key={editing === 'new' ? 'new' : editing.id}
              remote={editing === 'new' ? undefined : editing}
              onSaving={setSaving}
              onSaved={() => {
                setEditing(null)
                notify('Remote catalog settings saved.')
              }}
            />
          )}
        </DialogContent>
      </Dialog>
    </div>
  )
}
