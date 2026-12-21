import {
  ArrowClockwiseIcon,
  PencilSimpleIcon,
  PlusIcon,
  ShareNetworkIcon,
  TrashIcon,
} from '@phosphor-icons/react'
import { catalogEntitiesSummary } from '@/features/connections/components/catalog-data-controls'
import {
  catalogIncludesTorrents,
  hasAnyCatalogEntity,
} from '@/features/connections/lib/catalog-types'
import { useSettingsEditor } from '@/app/navigation/settings-navigation'
import { Switch } from '@/components/ui/switch'
import { ResultCount, ConfirmAction, Empty, ErrorNotice, Loading } from '@/components/common'
import { ListFilters, useListFilters } from '@/components/list-filters'
import { compareListNames } from '@/lib/list-view'
import { catalogFieldsSummary, connectionSummary } from '@/features/connections/lib/catalog-display'
import { useNotification } from '@/lib/notifications'
import { useRef, useState } from 'react'
import { api, refreshData } from '@/lib/api'
import type {
  CatalogShare,
  SharePassword,
  ConnectionFormat,
} from '@/features/connections/lib/catalog-types'
import { useDate } from '@/lib/format'
import { Button } from '@/components/ui/button'
import { PageActions } from '@/components/page-actions'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { CopyButton } from '@/components/copy-button'
import { Badge } from '@/components/ui/badge'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import {
  shareBody,
  shareExpired,
  accessStates,
  matchesShareFilters,
  connectionEndpoint,
  useShares,
} from '@/features/connections/lib/share-state'
import { ShareForm } from './share-form'
import { PasswordDialog } from './password-dialog'

export default function SharingPage({
  format = 'catalog',
  services = [],
}: {
  format?: ConnectionFormat
  services?: { id: string; name: string }[]
}) {
  const torznab = format === 'torznab'
  const stremio = format === 'stremio'
  const connection = format !== 'catalog'
  const endpoint = connectionEndpoint(format)
  const date = useDate()
  const returnFocus = useRef<HTMLElement | null>(null)
  const [editing, setEditing] = useState<CatalogShare | 'new' | null>(null)
  const [saving, setSaving] = useState(false)
  const [credential, setCredential] = useState<SharePassword | null>(null)
  const notify = useNotification()
  const shares = useShares(format)
  const filters = useListFilters()
  const items = [...(shares.data?.items ?? [])].sort(compareListNames)
  const visible = items.filter((share) => matchesShareFilters(share, filters))
  const filtered = Boolean(filters.query || filters.selection || filters.state)
  useSettingsEditor(
    format === 'catalog' ? 'share' : format,
    shares.data ? (shares.data.items ?? []) : undefined,
    (share) => openEditor(share),
    () => setEditing(null),
    editing === 'new' ? 'new' : (editing?.id ?? null),
  )
  const originReady =
    stremio ||
    Boolean(
      shares.data?.public_url.startsWith('https://') ||
      (torznab && shares.data?.public_url.startsWith('http://')),
    )
  function rememberFocus() {
    returnFocus.current =
      document.activeElement instanceof HTMLElement ? document.activeElement : null
  }
  function openEditor(share: CatalogShare | 'new') {
    rememberFocus()
    setEditing(share)
  }
  return (
    <div className={format === 'catalog' ? 'page' : 'space-y-5'}>
      <PageActions>
        <Button disabled={!shares.data} onClick={() => openEditor('new')}>
          <PlusIcon aria-hidden="true" />
          {connection ? 'Create access' : 'Create share'}
        </Button>
      </PageActions>
      {shares.data && !originReady && (
        <section role="status" className="notice notice-warning space-y-1">
          <h2 className="font-medium">
            {torznab ? 'Connection address required' : 'HTTPS public address required'}
          </h2>
          <p>
            {torznab ? (
              <>
                Set <code className="mono">PUBLIC_URL</code> to this instance’s HTTP or HTTPS origin
                used by your clients. Access keys cannot be enabled until it is configured.
              </>
            ) : (
              <>
                Set <code className="mono">PUBLIC_URL</code> to this instance’s HTTPS public origin
                and configure a trusted TLS certificate or HTTPS reverse proxy. Shares cannot be
                enabled without it. The browser’s address does not establish this configuration.
              </>
            )}
          </p>
        </section>
      )}
      <ErrorNotice error={shares.error} retry={() => void shares.refetch()} />
      {shares.data &&
        (items.length || filtered ? (
          <ListFilters
            kind={connection ? 'access' : 'share'}
            filters={filters}
            entries={items}
            states={accessStates}
            count={visible.length}
            total={items.length}
          />
        ) : (
          <ResultCount total={0} label={connection ? 'access keys' : 'shares'} />
        ))}
      {shares.isPending ? (
        <Loading />
      ) : visible.length ? (
        <div className="space-y-4">
          {visible.map((share) => {
            const summary = connectionSummary(share, format)
            return (
              <section
                key={share.id}
                className="section-card"
                aria-label={`${connection ? 'Access' : 'Share'} ${share.name}`}
              >
                <div className="flex items-center justify-between gap-3">
                  <div className="min-w-0 flex-1">
                    <h2 className="section-title break-words">{share.name}</h2>
                    <p className="mono mt-1 break-all text-muted-foreground">{share.id}</p>
                  </div>
                  <div className="flex shrink-0 items-center gap-3">
                    {shareExpired(share) && <Badge variant="warning">Expired</Badge>}
                    <ConfirmAction
                      title={`${share.enabled ? 'Disable' : 'Enable'} “${share.name}”?`}
                      description={
                        share.enabled
                          ? 'New requests will be denied immediately. Existing downloaded copies cannot be recalled. You can enable this access again later.'
                          : stremio
                            ? 'This installation grants Stremio access to the selected sources and playback services. Its saved filters apply immediately to every new request.'
                            : torznab
                              ? `This API key grants read-only access to published titles, verified identifiers and tracker-free magnets from ${share.scope === 'all' ? 'all current and future sources' : 'the selected sources'}.`
                              : `This password will grant read-only access to ${share.scope === 'all' ? 'all current and future sources' : 'the selected sources'}, limited to: ${catalogIncludesTorrents(share.catalog_entities) ? catalogFieldsSummary(share.fields) : catalogEntitiesSummary(share.catalog_entities)}.`
                      }
                      label={share.enabled ? 'Disable access' : 'Enable access'}
                      variant={share.enabled ? 'warning' : 'default'}
                      trigger={
                        <Switch
                          checked={share.enabled}
                          aria-label={`${share.enabled ? 'Disable' : 'Enable'} ${share.name}`}
                          disabled={
                            !share.enabled &&
                            (!originReady ||
                              shareExpired(share) ||
                              (connection
                                ? share.fields.length === 0
                                : !hasAnyCatalogEntity(share.catalog_entities) ||
                                  (catalogIncludesTorrents(share.catalog_entities) &&
                                    share.fields.length === 0)))
                          }
                        />
                      }
                      action={async () => {
                        await api<CatalogShare>(`${endpoint}/${encodeURIComponent(share.id)}`, {
                          method: 'PUT',
                          body: JSON.stringify({ ...shareBody(share), enabled: !share.enabled }),
                        })
                        notify(
                          `Access ${share.enabled ? 'disabled' : 'enabled'} for “${share.name}”.`,
                        )
                        await refreshData()
                      }}
                    />
                  </div>
                </div>
                <dl className="grid gap-4 text-sm md:grid-cols-2">
                  <div>
                    <dt className="text-muted-foreground">Sources</dt>
                    <dd className="mt-1 break-words">
                      {share.scope === 'all'
                        ? 'All current and future sources'
                        : share.source_ids
                            .map(
                              (id) =>
                                shares.data?.sources.find((source) => source.id === id)?.name || id,
                            )
                            .join(', ')}
                    </dd>
                  </div>
                  <div>
                    <dt className="text-muted-foreground">
                      {connection
                        ? 'Filters'
                        : catalogIncludesTorrents(share.catalog_entities)
                          ? 'Published fields'
                          : 'Shared data'}
                    </dt>
                    <dd className="mt-1 break-words">
                      {connection ? (
                        <span>{summary?.filters || 'All results'}</span>
                      ) : catalogIncludesTorrents(share.catalog_entities) ? (
                        <>
                          <span>{catalogFieldsSummary(share.fields)}</span>
                          {Object.values(share.catalog_entities ?? {}).some(Boolean) && (
                            <span className="mt-1 block text-muted-foreground">
                              {catalogEntitiesSummary(share.catalog_entities)}
                            </span>
                          )}
                        </>
                      ) : (
                        <span>{catalogEntitiesSummary(share.catalog_entities)}</span>
                      )}
                    </dd>
                  </div>
                  {summary?.sorting && (
                    <div>
                      <dt className="text-muted-foreground">Sorting</dt>
                      <dd className="mt-1 break-words">{summary.sorting}</dd>
                    </div>
                  )}
                  {summary?.limits && (
                    <div>
                      <dt className="text-muted-foreground">Result limits</dt>
                      <dd className="mt-1 break-words">{summary.limits}</dd>
                    </div>
                  )}
                  {summary?.response && (
                    <div>
                      <dt className="text-muted-foreground">
                        {stremio ? 'Stream response timeout' : 'Response timeout'}
                      </dt>
                      <dd className="mt-1">{summary.response}</dd>
                    </div>
                  )}
                  {connection && (
                    <div>
                      <dt className="text-muted-foreground">
                        {torznab ? 'Last search' : 'Last access'}
                      </dt>
                      <dd className="mt-1">
                        {share.last_access_at ? date(share.last_access_at) : 'No access recorded'}
                      </dd>
                    </div>
                  )}
                  {share.expires_at && (
                    <div>
                      <dt className="text-muted-foreground">Expiration</dt>
                      <dd className="mt-1">
                        {share.expires_at ? date(share.expires_at) : 'No expiration'}
                      </dd>
                      {shareExpired(share) && (
                        <p className="notice notice-warning notice-compact mt-1.5" role="status">
                          Access is blocked. Edit the expiration to restore access.
                        </p>
                      )}
                    </div>
                  )}
                  {(!connection ||
                    share.requests_per_minute > 0 ||
                    share.max_concurrent_downloads > 0) && (
                    <div>
                      <dt className="text-muted-foreground">Request limits</dt>
                      <dd className="mt-1">
                        {share.requests_per_minute
                          ? `${share.requests_per_minute} requests per minute`
                          : 'No request limit'}{' '}
                        ·{' '}
                        {share.max_concurrent_downloads
                          ? `${share.max_concurrent_downloads} concurrent`
                          : 'No concurrency limit'}
                      </dd>
                    </div>
                  )}
                </dl>
                {!stremio && (
                  <div className="field">
                    <Label
                      htmlFor={`share-url-${share.id}`}
                      help={torznab ? 'No API key included.' : 'No password included.'}
                    >
                      {torznab ? 'Torznab URL' : 'Catalog URL'}
                    </Label>
                    <Input
                      id={`share-url-${share.id}`}
                      readOnly
                      value={share.url}
                      placeholder={
                        torznab
                          ? 'Available after the connection address is configured'
                          : 'Available after HTTPS public origin is configured'
                      }
                      className="font-mono text-xs"
                    />
                    <CopyButton
                      value={share.url}
                      label={torznab ? 'Copy Torznab URL' : 'Copy catalog URL'}
                    />
                  </div>
                )}
                <div className="card-actions">
                  <Button variant="outline" size="sm" onClick={() => openEditor(share)}>
                    <PencilSimpleIcon aria-hidden="true" />
                    Edit
                  </Button>
                  <ConfirmAction
                    title={`Replace ${stremio ? 'installation key' : torznab ? 'API key' : 'password'} for “${share.name}”?`}
                    description={
                      stremio
                        ? 'The previous manifest and playback URLs will stop working. Reinstall using the replacement manifest URL. Settings and enabled state are unchanged.'
                        : `The previous ${torznab ? 'API key' : 'password'} will stop working immediately. Give the replacement to the recipient through a secure channel. Permissions and enabled state are unchanged.`
                    }
                    label={
                      stremio
                        ? 'Replace installation key'
                        : torznab
                          ? 'Replace API key'
                          : 'Replace password'
                    }
                    variant="warning"
                    trigger={
                      <Button variant="warning" size="sm">
                        <ArrowClockwiseIcon aria-hidden="true" />
                        {stremio
                          ? 'Replace installation key'
                          : torznab
                            ? 'Replace API key'
                            : 'Replace password'}
                      </Button>
                    }
                    action={async () => {
                      rememberFocus()
                      const result = await api<SharePassword>(
                        `${endpoint}/${encodeURIComponent(share.id)}/rotate`,
                        { method: 'POST', body: JSON.stringify({ revision: share.revision }) },
                      )
                      setCredential(result)
                      await refreshData()
                    }}
                  />
                  <ConfirmAction
                    title={`Delete “${share.name}” permanently?`}
                    description={
                      stremio
                        ? 'This installation and all its playback URLs will stop working. Other installations are unaffected. Create a new access to install it again.'
                        : torznab
                          ? 'This access and its API key will stop working. Other access keys are unaffected. Create a new access to connect again.'
                          : 'This share and its password will stop working. The recipient’s existing downloaded data is not deleted. Create a new share if you want to grant access again.'
                    }
                    label={connection ? 'Delete access' : 'Delete share'}
                    variant="destructive"
                    trigger={
                      <Button variant="destructive" size="sm">
                        <TrashIcon aria-hidden="true" />
                        Delete
                      </Button>
                    }
                    action={async () => {
                      await api<void>(`${endpoint}/${encodeURIComponent(share.id)}`, {
                        method: 'DELETE',
                        body: JSON.stringify({ revision: share.revision }),
                      })
                      notify(`${connection ? 'Access' : 'Share'} “${share.name}” deleted.`)
                      await refreshData()
                    }}
                  />
                </div>
              </section>
            )
          })}
        </div>
      ) : (
        !shares.isError && (
          <Empty
            icon={ShareNetworkIcon}
            title={
              filtered
                ? connection
                  ? 'No access keys match these filters'
                  : 'No shares match these filters'
                : stremio
                  ? 'No Stremio access'
                  : torznab
                    ? 'No Torznab access'
                    : 'No catalog shares'
            }
            description={
              filtered
                ? `Clear the filters to see your other ${connection ? 'access keys' : 'shares'}.`
                : stremio
                  ? 'Create an access key, choose its sources and filters, then enable it and install the manifest in Stremio, Nuvio, or AIOStreams.'
                  : torznab
                    ? 'Create an access key, choose the allowed sources and media, then enable it for your client.'
                    : 'Create a disabled share, choose its source permissions and safe fields, then enable it when you are ready.'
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
          data-settings-editor={format === 'catalog' ? 'share' : format}
          data-settings-entity={editing === 'new' ? 'new' : editing?.id}
          className="sm:max-w-2xl"
          showCloseButton={!saving}
          onCloseAutoFocus={(event) => {
            event.preventDefault()
            if (!credential) returnFocus.current?.focus()
          }}
        >
          <DialogHeader>
            <DialogTitle>
              {editing === 'new'
                ? connection
                  ? 'Create access'
                  : 'Create share'
                : connection
                  ? 'Edit access'
                  : 'Edit share'}
            </DialogTitle>
          </DialogHeader>
          {editing && shares.data && (
            <ShareForm
              format={format}
              services={services}
              key={editing === 'new' ? 'new' : editing.id}
              share={editing === 'new' ? undefined : editing}
              data={shares.data}
              onSaving={setSaving}
              onSaved={(result) => {
                setEditing(null)
                if (result) setCredential(result)
                else notify(connection ? 'Access settings saved.' : 'Share settings saved.')
              }}
            />
          )}
        </DialogContent>
      </Dialog>
      {credential && (
        <PasswordDialog
          credential={credential}
          onClose={() => {
            setCredential(null)
            returnFocus.current?.focus()
          }}
        />
      )}
    </div>
  )
}
