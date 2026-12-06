import { InfoTip } from '@/components/ui/info-tip'
import {
  ArrowClockwiseIcon,
  CheckIcon,
  FloppyDiskIcon,
  GearSixIcon,
  PencilSimpleIcon,
  PlusIcon,
  ShareNetworkIcon,
  TrashIcon,
} from '@phosphor-icons/react'
import { catalogEntitiesKey, type CatalogEntities } from '@/lib/catalog-types'
import {
  CatalogDataControls,
  CatalogPublishedFields,
  catalogEntitiesSummary,
} from '@/components/catalog-data-controls'
import { buildStremioInstallURL, parseHttpEndpoint } from '@/lib/connection-options'
import { ResultSorting } from '@/components/result-controls'
import { useSettingsEditor } from '@/lib/settings-navigation'
import { DateTimeInput, useDateTimeZoneLabel } from '@/components/date-time-input'
import { SourceFilter } from '@/components/source-filter'
import { ProgressMeter, SegmentedBar, TooltipMetric } from '@/components/charts'
import { StatisticGroup, StatisticItem } from '@/components/statistic'
import { chartColors } from '@/lib/charts'
import {
  Table,
  TableHeader,
  TableRow,
  TableHead,
  TableBody,
  TableCell,
} from '@/components/ui/table'
import { Switch } from '@/components/ui/switch'
import { Disclosure } from '@/components/ui/disclosure'
import { TorznabFilters } from '@/components/torznab-filters'
import {
  StremioConnectionFilters,
  defaultStremioPreferences,
  stremioPreferencesKey,
} from '@/components/stremio-connection-filters'
import { resolvedLanguage } from '@/lib/language-preferences'
import { torznabCachePreferences } from '@/lib/torznab-preferences'
import { ResultCount, ConfirmAction, Empty, ErrorNotice, Loading } from '@/components/common'
import { ListFilters, useListFilters } from '@/components/list-filters'
import { compareListNames } from '@/lib/list-view'
import { catalogFieldsSummary, catalogShareState, connectionSummary } from '@/lib/catalog-display'
import { useNotification } from '@/lib/notifications'
import { useUnsavedChanges } from '@/lib/unsaved-changes'
import { useRef, useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { routes } from '@/lib/routes'

import { api, ApiError, refreshData, AUTO_REFRESH_INTERVAL } from '@/lib/api'
import type {
  CatalogShare,
  CatalogShares,
  SharePassword,
  ConnectionFormat,
  TorznabPreferences,
} from '@/lib/catalog-types'
import { number, percentage, useDate } from '@/lib/format'
import { Button } from '@/components/ui/button'
import { PageActions } from '@/components/page-actions'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { CopyButton } from '@/components/copy-button'
import { FormStatus } from '@/components/form-status'
import { Badge } from '@/components/ui/badge'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
} from '@/components/ui/dialog'

function shareBody(share: CatalogShare) {
  return {
    format: share.format,
    catalog_entities: share.catalog_entities,
    media_types: share.media_types,
    stream_preferences: share.stream_preferences,
    torznab_preferences: share.torznab_preferences,
    name: share.name,
    enabled: share.enabled,
    scope: share.scope,
    source_ids: share.source_ids,
    fields: share.fields,
    revision: share.revision,
    expires_at: share.expires_at,
    requests_per_minute: share.requests_per_minute,
    max_concurrent_downloads: share.max_concurrent_downloads,
  }
}

function shareExpired(share: CatalogShare) {
  return catalogShareState(share) === 'expired'
}

const accessStates = [
  { value: 'enabled', label: 'Enabled' },
  { value: 'disabled', label: 'Disabled' },
  { value: 'expired', label: 'Expired' },
]

function matchesShareFilters(share: CatalogShare, filters: ReturnType<typeof useListFilters>) {
  return (
    filters.matchesItem(share.id, share.name, share.id) &&
    filters.matchesState(catalogShareState(share))
  )
}

function connectionEndpoint(format: ConnectionFormat) {
  return format === 'stremio'
    ? '/stremio/connections'
    : format === 'torznab'
      ? '/torznab/endpoints'
      : '/shares'
}

function useShares(format: ConnectionFormat) {
  const endpoint = connectionEndpoint(format)
  return useQuery({
    queryKey: ['shares', format],
    queryFn: ({ signal }) => api<CatalogShares>(endpoint, { signal }),
    refetchInterval: AUTO_REFRESH_INTERVAL,
  })
}

export function SharedCatalogStatisticsPage() {
  const filters = useListFilters()
  const [activeStatus, setActiveStatus] = useState<string | null>(null)
  const query = useShares('catalog')
  const date = useDate()
  const items = [...(query.data?.items ?? [])].sort(
    (a, b) =>
      (b.last_access_at ?? '').localeCompare(a.last_access_at ?? '') ||
      a.name.localeCompare(b.name),
  )
  const activeCount = items.filter((share) => share.enabled && !shareExpired(share)).length
  const expiredCount = items.filter(shareExpired).length
  const disabledCount = Math.max(0, items.length - activeCount - expiredCount)
  const downloadedCount = items.filter((share) => share.last_sync_at).length
  const visible = items.filter((share) => matchesShareFilters(share, filters))
  const filtered = Boolean(filters.query || filters.selection || filters.state)
  return (
    <div className="page">
      <ErrorNotice error={query.error} retry={() => void query.refetch()} />
      {query.isPending ? (
        <Loading />
      ) : (
        query.data && (
          <>
            <div className="grid gap-4 lg:grid-cols-3">
              <StatisticGroup
                title="Share status"
                columns={disabledCount > 0 ? 4 : 3}
                className="lg:col-span-2"
                footer={
                  items.length > 0 ? (
                    <SegmentedBar
                      size="sm"
                      tooltipSide="bottom"
                      label="Catalog share status breakdown"
                      total={items.length}
                      activeId={activeStatus}
                      onActiveChange={setActiveStatus}
                      segments={[
                        {
                          id: 'active',
                          label: 'Active',
                          value: activeCount,
                          color: chartColors.positive,
                          detail: `of ${number(items.length)} shares`,
                        },
                        {
                          id: 'expired',
                          label: 'Expired',
                          value: expiredCount,
                          color: chartColors.warning,
                          detail: `of ${number(items.length)} shares`,
                        },
                        {
                          id: 'disabled',
                          label: 'Disabled',
                          value: disabledCount,
                          color: chartColors.neutral,
                          detail: `of ${number(items.length)} shares`,
                        },
                      ]}
                    />
                  ) : undefined
                }
              >
                <StatisticItem label="Total shares" value={items.length} />
                <StatisticItem
                  label="Active"
                  value={activeCount}
                  indicator={items.length > 0 ? chartColors.positive : undefined}
                  dimmed={activeStatus !== null && activeStatus !== 'active'}
                  onHighlight={
                    activeCount > 0
                      ? (active) => setActiveStatus(active ? 'active' : null)
                      : undefined
                  }
                  tooltip={
                    items.length > 0 ? (
                      <TooltipMetric
                        color={chartColors.positive}
                        label="Active"
                        value={number(activeCount)}
                        share={percentage(activeCount, items.length)}
                        detail={`of ${number(items.length)} shares`}
                      />
                    ) : undefined
                  }
                />
                <StatisticItem
                  label="Expired"
                  value={expiredCount}
                  indicator={items.length > 0 ? chartColors.warning : undefined}
                  dimmed={activeStatus !== null && activeStatus !== 'expired'}
                  onHighlight={
                    expiredCount > 0
                      ? (active) => setActiveStatus(active ? 'expired' : null)
                      : undefined
                  }
                  tooltip={
                    items.length > 0 ? (
                      <TooltipMetric
                        color={chartColors.warning}
                        label="Expired"
                        value={number(expiredCount)}
                        share={percentage(expiredCount, items.length)}
                        detail={`of ${number(items.length)} shares`}
                      />
                    ) : undefined
                  }
                />
                {disabledCount > 0 && (
                  <StatisticItem
                    label="Disabled"
                    value={disabledCount}
                    indicator={chartColors.neutral}
                    dimmed={activeStatus !== null && activeStatus !== 'disabled'}
                    onHighlight={(active) => setActiveStatus(active ? 'disabled' : null)}
                    tooltip={
                      <TooltipMetric
                        color={chartColors.neutral}
                        label="Disabled"
                        value={number(disabledCount)}
                        share={percentage(disabledCount, items.length)}
                        detail={`of ${number(items.length)} shares`}
                      />
                    }
                  />
                )}
              </StatisticGroup>
              <StatisticGroup
                title="Activity"
                columns={1}
                footer={
                  items.length > 0 ? (
                    <ProgressMeter
                      label="Shares downloaded"
                      value={downloadedCount}
                      total={items.length}
                      color={chartColors.accent}
                    />
                  ) : undefined
                }
              >
                <StatisticItem
                  label="Shares downloaded"
                  value={downloadedCount}
                  size="hero"
                  tooltip={
                    items.length > 0 ? (
                      <TooltipMetric
                        color={chartColors.accent}
                        label="Shares downloaded"
                        value={`${number(downloadedCount)} / ${number(items.length)}`}
                        share={percentage(downloadedCount, items.length)}
                      />
                    ) : undefined
                  }
                />
              </StatisticGroup>
            </div>
            {items.length || filtered ? (
              <ListFilters
                kind="share"
                filters={filters}
                entries={items}
                states={accessStates}
                count={visible.length}
                total={items.length}
              />
            ) : (
              <ResultCount total={0} label="shares" />
            )}
            {visible.length ? (
              <div className="table-frame">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>Recipient</TableHead>
                      <TableHead>Status</TableHead>
                      <TableHead>Last access</TableHead>
                      <TableHead>
                        <span className="inline-flex items-center gap-1.5">
                          Last completed download
                          <InfoTip label="Completed downloads">
                            A completed download means the final page was delivered; the recipient
                            confirms its own import separately.
                          </InfoTip>
                        </span>
                      </TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {visible.map((share) => (
                      <TableRow key={share.id}>
                        <TableCell className="font-medium whitespace-normal">
                          {share.name}
                        </TableCell>
                        <TableCell>
                          <Badge
                            variant={
                              shareExpired(share)
                                ? 'warning'
                                : share.enabled
                                  ? 'success'
                                  : 'secondary'
                            }
                          >
                            {shareExpired(share)
                              ? 'Expired'
                              : share.enabled
                                ? 'Enabled'
                                : 'Disabled'}
                          </Badge>
                        </TableCell>
                        <TableCell>
                          {share.last_access_at ? date(share.last_access_at) : 'Never accessed'}
                        </TableCell>
                        <TableCell>
                          {share.last_sync_at ? date(share.last_sync_at) : 'Never completed'}
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>
            ) : (
              <Empty
                icon={ShareNetworkIcon}
                title={filtered ? 'No shares match these filters' : 'No shared catalogs'}
                description={
                  filtered
                    ? 'Clear the filters to see your other shares.'
                    : 'Create a share in Settings to grant access to your published torrents.'
                }
                action={
                  !filtered ? (
                    <Button asChild variant="outline">
                      <Link to={routes.connections.sharedCatalogs.settings}>
                        <GearSixIcon aria-hidden="true" />
                        Open Settings
                      </Link>
                    </Button>
                  ) : undefined
                }
              />
            )}
          </>
        )
      )}
    </div>
  )
}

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
                              : `This password will grant read-only access to ${share.scope === 'all' ? 'all current and future sources' : 'the selected sources'}, limited to: ${catalogFieldsSummary(share.fields)}.`
                      }
                      label={share.enabled ? 'Disable access' : 'Enable access'}
                      variant={share.enabled ? 'warning' : 'default'}
                      trigger={
                        <Switch
                          checked={share.enabled}
                          aria-label={`${share.enabled ? 'Disable' : 'Enable'} ${share.name}`}
                          disabled={
                            !share.enabled &&
                            (!originReady || shareExpired(share) || share.fields.length === 0)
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
                      {connection ? 'Filters' : 'Published fields'}
                    </dt>
                    <dd className="mt-1 break-words">
                      {connection ? (
                        summary?.filters || 'All results'
                      ) : (
                        <>
                          {catalogFieldsSummary(share.fields)}
                          {Object.values(share.catalog_entities ?? {}).some(Boolean) && (
                            <span className="mt-1 block text-muted-foreground">
                              {catalogEntitiesSummary(share.catalog_entities)}
                            </span>
                          )}
                        </>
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
                  ? 'Create an access key, choose its sources and filters, then enable it and install the manifest in Stremio or AIOStreams.'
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

function ShareForm({
  format,
  services,
  share,
  data,
  onSaving,
  onSaved,
}: {
  format: ConnectionFormat
  services: { id: string; name: string }[]
  share?: CatalogShare
  data: CatalogShares
  onSaving: (saving: boolean) => void
  onSaved: (credential?: SharePassword) => void
}) {
  const torznab = format === 'torznab'
  const stremio = format === 'stremio'
  const connection = format !== 'catalog'
  const endpoint = connectionEndpoint(format)
  const [mediaTypes, setMediaTypes] = useState(share?.media_types ?? [])
  const [streamPreferences, setStreamPreferences] = useState(
    share?.stream_preferences ?? defaultStremioPreferences(),
  )
  const [torznabPreferences, setTorznabPreferences] = useState<TorznabPreferences>(
    torznabCachePreferences(share?.torznab_preferences ?? {}),
  )
  const [original, setOriginal] = useState(share)
  const [name, setName] = useState(share?.name ?? '')
  const defaultScope = 'all'
  const requestsDefault = connection ? 0 : 120
  const concurrentDefault = connection ? 0 : 2
  const limitValue = (value: number | undefined, fallback: number) =>
    connection && (value ?? fallback) === 0 ? '' : String(value ?? fallback)
  const [scope, setScope] = useState<CatalogShare['scope']>(share?.scope ?? defaultScope)
  const [sourceIDs, setSourceIDs] = useState(share?.source_ids ?? [])
  const [fields, setFields] = useState(share?.fields ?? data.fields)
  const [catalogEntities, setCatalogEntities] = useState<CatalogEntities>(
    share?.catalog_entities ?? {},
  )
  const dateZone = useDateTimeZoneLabel()
  const [expiresAt, setExpiresAt] = useState(share?.expires_at ?? '')
  const [requestsPerMinute, setRequestsPerMinute] = useState(
    limitValue(share?.requests_per_minute, requestsDefault),
  )
  const [maxConcurrentDownloads, setMaxConcurrentDownloads] = useState(
    limitValue(share?.max_concurrent_downloads, concurrentDefault),
  )
  const [reloaded, setReloaded] = useState(false)
  const save = useMutation({
    gcTime: 0,
    mutationFn: async () => {
      if (scope === 'selected' && sourceIDs.length === 0)
        throw new Error('Select at least one source.')
      if (!fields.length) throw new Error('Select at least one safe field.')
      const requests = Number(requestsPerMinute)
      const concurrent = Number(maxConcurrentDownloads)
      if (!Number.isInteger(requests) || requests < (connection ? 0 : 1) || requests > 3600)
        throw new Error(
          `Requests per minute must be a whole number between ${connection ? 0 : 1} and 3600.`,
        )
      if (!Number.isInteger(concurrent) || concurrent < (connection ? 0 : 1) || concurrent > 16)
        throw new Error(
          `Concurrent ${connection ? 'requests' : 'downloads'} must be a whole number between ${connection ? 0 : 1} and 16.`,
        )
      if (expiresAt && !Number.isFinite(new Date(expiresAt).getTime()))
        throw new Error('Choose a valid expiration date and time.')
      const body = {
        format,
        ...(!connection ? { catalog_entities: catalogEntities } : {}),
        media_types: torznab ? mediaTypes : [],
        ...(torznab ? { torznab_preferences: torznabPreferences } : {}),
        ...(stremio
          ? {
              stream_preferences: {
                ...streamPreferences,
                language: resolvedLanguage(streamPreferences),
              },
            }
          : {}),
        name: name.trim(),
        enabled: original?.enabled ?? false,
        scope,
        source_ids: scope === 'all' ? [] : sourceIDs,
        fields,
        expires_at: expiresAt || null,
        requests_per_minute: requests,
        max_concurrent_downloads: concurrent,
        ...(original ? { revision: original.revision } : {}),
      }
      if (original) {
        await api<CatalogShare>(`${endpoint}/${encodeURIComponent(original.id)}`, {
          method: 'PUT',
          body: JSON.stringify(body),
        })
        await refreshData()
        onSaved()
      } else {
        const result = await api<SharePassword>(endpoint, {
          method: 'POST',
          body: JSON.stringify(body),
        })
        await refreshData()
        onSaved(result)
      }
    },
    onMutate: () => onSaving(true),
    onSettled: () => onSaving(false),
  })
  const reload = useMutation({
    mutationFn: async () => {
      const latest = await api<CatalogShares>(endpoint)
      const current = latest.items?.find((item) => item.id === original?.id)
      if (!current)
        throw new Error(
          'This share was revoked. Close this draft and create a new share if needed.',
        )
      return current
    },
    onSuccess: (current) => {
      if (original) {
        if (name === original.name) setName(current.name)
        if (scope === original.scope) setScope(current.scope)
        if (JSON.stringify(sourceIDs) === JSON.stringify(original.source_ids))
          setSourceIDs(current.source_ids)
        if ([...fields].sort().join(',') === [...original.fields].sort().join(','))
          setFields(current.fields)
        if (catalogEntitiesKey(catalogEntities) === catalogEntitiesKey(original.catalog_entities))
          setCatalogEntities(current.catalog_entities ?? {})
        if (expiresAt === (original.expires_at ?? '')) setExpiresAt(current.expires_at ?? '')
        const normalizeLimit = (val: string) => (connection && val.trim() === '0' ? '' : val)
        if (
          normalizeLimit(requestsPerMinute) ===
          limitValue(original.requests_per_minute, requestsDefault)
        )
          setRequestsPerMinute(limitValue(current.requests_per_minute, requestsDefault))
        if (
          normalizeLimit(maxConcurrentDownloads) ===
          limitValue(original.max_concurrent_downloads, concurrentDefault)
        )
          setMaxConcurrentDownloads(limitValue(current.max_concurrent_downloads, concurrentDefault))
        if (JSON.stringify(mediaTypes) === JSON.stringify(original.media_types ?? []))
          setMediaTypes(current.media_types ?? [])
        if (
          stremio &&
          stremioPreferencesKey(streamPreferences) ===
            stremioPreferencesKey(original.stream_preferences ?? defaultStremioPreferences())
        )
          setStreamPreferences(current.stream_preferences ?? defaultStremioPreferences())
        if (
          torznab &&
          JSON.stringify(torznabPreferences) ===
            JSON.stringify(torznabCachePreferences(original.torznab_preferences ?? {}))
        )
          setTorznabPreferences(torznabCachePreferences(current.torznab_preferences ?? {}))
      }
      setOriginal(current)
      setReloaded(true)
      save.reset()
    },
  })
  const conflict = save.error instanceof ApiError && save.error.status === 409
  const busy = save.isPending || reload.isPending
  const dirty =
    (torznab &&
      JSON.stringify(torznabPreferences) !==
        JSON.stringify(torznabCachePreferences(original?.torznab_preferences ?? {}))) ||
    (stremio &&
      stremioPreferencesKey(streamPreferences) !==
        stremioPreferencesKey(original?.stream_preferences ?? defaultStremioPreferences())) ||
    JSON.stringify(mediaTypes) !== JSON.stringify(original?.media_types ?? []) ||
    name !== (original?.name ?? '') ||
    scope !== (original?.scope ?? defaultScope) ||
    JSON.stringify(sourceIDs) !== JSON.stringify(original?.source_ids ?? []) ||
    (!connection &&
      catalogEntitiesKey(catalogEntities) !== catalogEntitiesKey(original?.catalog_entities)) ||
    [...fields].sort().join(',') !== [...(original?.fields ?? data.fields)].sort().join(',') ||
    expiresAt !== (original?.expires_at ?? '') ||
    (connection && requestsPerMinute.trim() === '0' ? '' : requestsPerMinute) !==
      limitValue(original?.requests_per_minute, requestsDefault) ||
    (connection && maxConcurrentDownloads.trim() === '0' ? '' : maxConcurrentDownloads) !==
      limitValue(original?.max_concurrent_downloads, concurrentDefault)
  useUnsavedChanges(
    dirty,
    stremio ? 'Stremio access' : torznab ? 'Torznab access' : 'catalog sharing',
    busy,
  )
  const unavailable = sourceIDs.filter((id) => !data.sources.some((source) => source.id === id))
  const sourceOptions = [
    ...data.sources,
    ...unavailable.map((id) => ({ id, name: `${id} (unavailable)` })),
  ]
  const selectSources = (ids: string[]) => {
    setSourceIDs(ids)
    setScope(ids.length ? 'selected' : 'all')
  }
  const expiration = (
    <div className="field">
      <Label htmlFor="share-expires">Expires at ({dateZone})</Label>
      <DateTimeInput
        id="share-expires"
        precision="seconds"
        value={expiresAt}
        onValueChange={setExpiresAt}
      />

      {expiresAt && new Date(expiresAt).getTime() <= Date.now() && (
        <p className="notice notice-warning notice-compact" role="alert">
          This date is in the past. Access will remain blocked.
        </p>
      )}
    </div>
  )
  const requestLimits = (
    <fieldset className="min-w-0 space-y-4">
      <div className="form-grid">
        <div className="field">
          <Label htmlFor="share-request-limit">Requests per minute</Label>
          <Input
            id="share-request-limit"
            type="number"
            required={!connection}
            placeholder={connection ? 'No limit' : '120'}
            min={connection ? 0 : 1}
            max="3600"
            step="1"
            value={requestsPerMinute}
            onChange={(event) => setRequestsPerMinute(event.target.value)}
          />
        </div>
        <div className="field">
          <Label htmlFor="share-concurrent-limit">
            {connection ? 'Concurrent requests' : 'Concurrent downloads'}
          </Label>
          <Input
            id="share-concurrent-limit"
            type="number"
            required={!connection}
            placeholder={connection ? 'No limit' : '2'}
            min={connection ? 0 : 1}
            max="16"
            step="1"
            value={maxConcurrentDownloads}
            onChange={(event) => setMaxConcurrentDownloads(event.target.value)}
          />
        </div>
      </div>
    </fieldset>
  )
  return (
    <form
      className="space-y-4"
      onSubmit={(event) => {
        event.preventDefault()
        if (!busy && !conflict && (!original || dirty)) save.mutate()
      }}
    >
      <fieldset className="min-w-0 space-y-4" disabled={busy}>
        <div className="field">
          <Label htmlFor="share-name">
            {connection ? 'Access name' : 'Recipient / share name'}
          </Label>
          <Input
            id="share-name"
            required
            maxLength={120}
            placeholder={
              stremio
                ? 'e.g. Living room TV'
                : format === 'torznab'
                  ? 'e.g. Prowlarr'
                  : 'e.g. Friend catalog'
            }
            value={name}
            onChange={(event) => setName(event.target.value)}
          />
        </div>
        {stremio ? (
          <StremioConnectionFilters
            value={streamPreferences}
            onChange={setStreamPreferences}
            services={services}
            sources={sourceOptions}
            sourceIDs={sourceIDs}
            onSourceIDsChange={selectSources}
          />
        ) : torznab ? (
          <>
            <Disclosure title="Filters">
              <TorznabFilters
                value={{ ...torznabPreferences, media: mediaTypes, sources: sourceIDs }}
                onChange={({ media, sources, ...options }) => {
                  setMediaTypes(media ?? [])
                  selectSources(sources ?? [])
                  setTorznabPreferences(torznabCachePreferences(options))
                }}
                sources={sourceOptions}
                showSources
              />
            </Disclosure>
            <ResultSorting
              value={torznabPreferences.sorting}
              onChange={(sorting) => setTorznabPreferences({ ...torznabPreferences, sorting })}
              defaultOrder="newest first"
            />
          </>
        ) : (
          <Disclosure title="Filters">
            <SourceFilter
              id="share-sources"
              value={sourceIDs}
              sources={sourceOptions}
              onChange={selectSources}
            />
          </Disclosure>
        )}
        {!connection && (
          <CatalogDataControls
            id="share-data"
            value={catalogEntities}
            onChange={setCatalogEntities}
            allowAvailability={fields.includes('info_hash')}
            publishedFields={
              <CatalogPublishedFields
                id="share-fields"
                value={fields}
                fields={data.fields}
                onChange={(next) => {
                  setFields(next)
                  if (!next.includes('info_hash'))
                    setCatalogEntities((current) => ({ ...current, availability: false }))
                }}
              />
            }
          />
        )}
        <Disclosure
          title="Request limits"
          help={
            <>
              {connection
                ? 'Leave empty or enter 0 for no limit. Limits apply to all clients using this access key.'
                : 'Limits apply across all clients using this access key and all server instances. Every authenticated request counts toward a rolling minute. Clients exceeding a limit receive HTTP 429 with a retry delay.'}
            </>
          }
        >
          {requestLimits}
        </Disclosure>
        <Disclosure title="Expiration">{expiration}</Disclosure>
      </fieldset>
      <div className="flex flex-wrap items-center gap-1.5">
        <Badge
          variant={
            original && shareExpired(original)
              ? 'warning'
              : original?.enabled
                ? 'success'
                : 'secondary'
          }
        >
          {original
            ? `Access ${shareExpired(original) ? 'expired' : original.enabled ? 'enabled' : 'disabled'}`
            : 'Access starts disabled'}
        </Badge>
        <InfoTip label="Access settings">
          {original
            ? `Settings apply to every new request${stremio ? ' without reinstalling' : ', including saved cursors'}. Expired access stays blocked until its expiration is changed.`
            : `Access starts disabled. Save the generated ${stremio ? 'manifest URL' : connection ? 'API key' : 'password'} securely; enable access separately when ready.`}
        </InfoTip>
      </div>
      <ErrorNotice error={save.error} />
      <ErrorNotice error={reload.error} />
      {conflict && (
        <div className="notice notice-warning space-y-3" role="status">
          <p>
            This {connection ? 'access' : 'share'} changed on the server. Your settings draft is
            preserved. Reload its current revision, then review before saving. Its current enabled
            state will be kept.
          </p>
          <Button type="button" variant="outline" disabled={busy} onClick={() => reload.mutate()}>
            <ArrowClockwiseIcon aria-hidden="true" />
            Reload revision, keep draft
          </Button>
        </div>
      )}
      {reloaded && !conflict && (
        <p className="notice" role="status">
          Current revision loaded. Review your settings draft before saving.
        </p>
      )}
      <FormStatus dirty={dirty} saving={save.isPending} />
      <DialogFooter>
        <Button
          type="submit"
          disabled={
            busy ||
            Boolean(original && !dirty) ||
            conflict ||
            !name.trim() ||
            fields.length === 0 ||
            (scope === 'selected' && sourceIDs.length === 0)
          }
        >
          {original ? <FloppyDiskIcon aria-hidden="true" /> : <PlusIcon aria-hidden="true" />}
          {save.isPending
            ? 'Saving…'
            : original
              ? 'Save'
              : connection
                ? 'Create access'
                : 'Create share'}
        </Button>
      </DialogFooter>
    </form>
  )
}

function PasswordDialog({
  credential,
  onClose,
}: {
  credential: SharePassword
  onClose: () => void
}) {
  const stremio = credential.share.format === 'stremio'
  const torznab = credential.share.format === 'torznab'
  const kind = stremio ? 'manifest URL' : torznab ? 'API key' : 'password'
  const manifest =
    stremio && credential.share.url
      ? (parseHttpEndpoint(
          `${credential.share.url}.${credential.password}/manifest.json`,
        )?.toString() ?? '')
      : ''
  const installURL = buildStremioInstallURL(manifest)
  const secret = stremio ? manifest : credential.password
  return (
    <Dialog
      open
      unsavedChanges={{ dirty: true, label: `${credential.share.format || 'catalog'} ${kind}` }}
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
    >
      <DialogContent className="sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>Save this {kind} now</DialogTitle>
          <DialogDescription>
            This is the only time the {kind} for “{credential.share.name}” is shown. Closing this
            dialog clears it from the page. The server cannot retrieve it later.
          </DialogDescription>
        </DialogHeader>
        <div className="field">
          <Label htmlFor="created-share-password">
            {stremio ? 'Manifest URL' : torznab ? 'Torznab API key' : 'Sharing password'}
          </Label>
          <Input
            id="created-share-password"
            type="password"
            revealLabel={kind}
            readOnly
            autoComplete="off"
            spellCheck={false}
            value={secret}
            className="font-mono text-xs"
          />
        </div>
        <div className="toolbar items-start">
          <CopyButton
            value={secret}
            label={`Copy ${kind}`}
            manualCopyMessage={`Clipboard access is unavailable. Reveal the ${kind} and copy it manually.`}
            successMessage="Copied to your clipboard. Keep it private."
          />
          {stremio && installURL && (
            <Button asChild variant="outline">
              <a href={installURL}>
                <PlusIcon aria-hidden="true" />
                Install in Stremio
              </a>
            </Button>
          )}
        </div>
        <p
          className={
            shareExpired(credential.share) || !credential.share.enabled
              ? 'notice notice-warning'
              : 'notice'
          }
        >
          {shareExpired(credential.share)
            ? 'This access has expired; update its expiration before using it.'
            : credential.share.enabled
              ? 'This access is enabled.'
              : 'This access is disabled; enable it separately.'}{' '}
          {stremio
            ? 'Install this manifest in Stremio or AIOStreams. Keep the link private.'
            : torznab
              ? 'Enter the URL and API key in your Torznab client. Keep the key private.'
              : 'Send the catalog URL and password securely. Never append the password to the URL.'}
        </p>
        {!stremio && credential.share.url && (
          <div className="field">
            <Label htmlFor="created-share-url">{torznab ? 'Torznab URL' : 'Catalog URL'}</Label>
            <Input
              id="created-share-url"
              readOnly
              value={credential.share.url}
              className="font-mono text-xs"
            />
            <CopyButton
              value={credential.share.url}
              label={torznab ? 'Copy Torznab URL' : 'Copy catalog URL'}
            />
          </div>
        )}
        <DialogFooter>
          <Button onClick={onClose}>
            <CheckIcon aria-hidden="true" />I have saved the {kind}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
