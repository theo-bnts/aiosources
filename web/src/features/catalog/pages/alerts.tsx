import {
  BellIcon,
  MagnifyingGlassIcon,
  PaperPlaneTiltIcon,
  PencilSimpleIcon,
  PlusIcon,
  TrashIcon,
} from '@phosphor-icons/react'
import { useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { Link } from 'react-router-dom'

import { api, AUTO_REFRESH_INTERVAL, ConnectionError, queryClient } from '@/lib/api'
import { useListViewState } from '@/app/navigation/detail-navigation'
import { number } from '@/lib/format'
import { browserLanguage } from '@/lib/language-preferences'
import { compareListNames } from '@/lib/list-view'
import {
  alertCardMetric,
  alertCardSubtitle,
  alertCardSummary,
  groupAlertsByCategory,
  notificationChannelTypeLabel,
  type NotificationChannel,
  type NotificationChannelSummary,
} from '@/lib/notification-types'
import { useNotification } from '@/lib/notifications'
import { useReleaseAlerts } from '@/features/catalog/lib/use-release-alerts'
import { routes } from '@/app/navigation/routes'
import { useSourceNames } from '@/features/sources/lib/source-names'
import type { Items } from '@/lib/types'
import { CatalogPosterRail } from '@/features/catalog/components/catalog-poster-rail'
import { ConfirmAction, Empty, ErrorNotice, Loading, ResultCount } from '@/components/common'
import { PageActions } from '@/components/page-actions'
import type { PublicInfo } from '@/features/access/lib/public-types'
import {
  channelBody,
  ChannelEditorDialog,
} from '@/features/catalog/components/alerts/channel-editor-dialog'
import {
  ReleaseAlertDialog,
  type ReleaseAlertTarget,
} from '@/features/catalog/components/release-alert-dialog'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/switch'

function emptyChannel(): NotificationChannel {
  return {
    id: '',
    name: '',
    type: 'webhook',
    enabled: true,
    is_default: false,
    allow_trusted: true,
    config: {},
    secret_ref: '',
    header_secret_ref: '',
    revision: 0,
    created_at: '',
    updated_at: '',
  }
}

function channelSummaryLine(channel: NotificationChannel): string {
  switch (channel.type) {
    case 'discord':
      return [
        channel.config.username ? `Sender: ${channel.config.username}` : 'Discord webhook',
        channel.config.thread_id ? `Thread ${channel.config.thread_id}` : '',
      ]
        .filter(Boolean)
        .join(' · ')
    case 'ntfy':
      return `${channel.config.server_url || 'https://ntfy.sh'}/${channel.config.topic || ''}`
    case 'gotify':
      return channel.config.server_url || 'Gotify server'
    case 'telegram':
      return [
        channel.config.chat_id ? `Chat ${channel.config.chat_id}` : 'Telegram',
        channel.config.thread_id ? `Topic ${channel.config.thread_id}` : '',
      ]
        .filter(Boolean)
        .join(' · ')
    case 'slack':
      return 'Slack / Mattermost incoming webhook'
    case 'webhook':
      return channel.config.header_name
        ? `JSON POST · Header ${channel.config.header_name}`
        : 'JSON POST webhook'
  }
}

export function ActiveAlertsPage({
  trusted = false,
  trustedInfo,
}: {
  trusted?: boolean
  trustedInfo?: PublicInfo
}) {
  const language = browserLanguage()
  const listState = useListViewState()
  const sourceName = useSourceNames(!trusted, trusted ? (trustedInfo?.sources ?? []) : undefined)

  const channelsKey = trusted ? ['trusted-notification-channels'] : ['notification-channels']

  const alertsQuery = useReleaseAlerts({
    trusted,
    language,
    refetchInterval: AUTO_REFRESH_INTERVAL,
  })

  const channelsQuery = useQuery({
    queryKey: channelsKey,
    enabled: trusted,
    queryFn: ({ signal }) =>
      api<Items<NotificationChannel | NotificationChannelSummary>>(
        '/trusted/notifications/channels',
        { signal },
      ),
    refetchInterval: AUTO_REFRESH_INTERVAL,
  })

  const [editing, setEditing] = useState<ReleaseAlertTarget | null>(null)

  const items = alertsQuery.data?.items ?? []
  const sections = groupAlertsByCategory(items)
  const retryingCount = items.filter((item) => item.status === 'retrying').length
  const enabledChannels = (channelsQuery.data?.items ?? []).filter((ch) =>
    'enabled' in ch ? ch.enabled : true,
  )
  const noTrustedChannels = trusted && channelsQuery.isSuccess && enabledChannels.length === 0
  const searchPath = trusted ? routes.trusted.search : routes.browse.search

  return (
    <div className="page min-w-0">
      {noTrustedChannels && items.length > 0 && (
        <div className="notice notice-warning space-y-1" role="status">
          <p className="text-sm font-medium">No notification channels available</p>
          <p className="text-xs leading-5 text-warning-foreground/90">
            The administrator has not enabled any notification channels for trusted users yet.
          </p>
        </div>
      )}

      {trusted && enabledChannels.length > 0 && (
        <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
          <span>Available channels:</span>
          {enabledChannels.map((ch) => (
            <Badge key={ch.id} variant="outline">
              {ch.name} ({notificationChannelTypeLabel(ch.type)})
            </Badge>
          ))}
        </div>
      )}

      {retryingCount > 0 && (
        <p role="status" className="notice notice-warning">
          {retryingCount === 1
            ? '1 release alert failed to deliver and is retrying automatically. Select its poster to view the error or switch channels.'
            : `${number(retryingCount)} release alerts failed to deliver and are retrying automatically. Select a highlighted poster to view the error or switch channels.`}
        </p>
      )}

      <ErrorNotice error={alertsQuery.error} retry={() => void alertsQuery.refetch()} />
      {trusted && (
        <ErrorNotice error={channelsQuery.error} retry={() => void channelsQuery.refetch()} />
      )}

      {alertsQuery.isPending || (trusted && channelsQuery.isPending) ? (
        <Loading label="Loading release alerts" />
      ) : noTrustedChannels && items.length === 0 ? (
        <Empty
          icon={BellIcon}
          title="No notification channels available"
          description="The administrator has not enabled any notification channels for trusted users yet."
        />
      ) : (
        <>
          <ResultCount total={items.length} label="active alerts" />
          {sections.length === 0 ? (
            <Empty
              icon={BellIcon}
              title="No active release alerts"
              description="Search for a title with no source releases yet (enable “Include titles without releases” in Search filters) and select it to set an alert. Alerts are removed automatically once delivered."
              action={
                !trusted || trustedInfo?.search_enabled ? (
                  <Button asChild variant="outline">
                    <Link to={`${searchPath}?unavailable=true`}>
                      <MagnifyingGlassIcon aria-hidden="true" />
                      Search titles
                    </Link>
                  </Button>
                ) : undefined
              }
            />
          ) : (
            <div className="min-w-0 space-y-8">
              {sections.map((section, index) => (
                <CatalogPosterRail
                  key={section.category.id}
                  category={section.category}
                  items={section.items.map((alert) => {
                    const metric = alertCardMetric(alert, sourceName, !trusted)
                    return {
                      id: alert.work_id,
                      key: alert.id,
                      title: alert.title,
                      subtitle: alertCardSubtitle(alert),
                      cover: alert.cover,
                      summary: alertCardSummary(alert),
                      metric: metric.label,
                      metricTitle: metric.title,
                      to: `${searchPath}/${alert.work_id}`,
                      alertStatus: alert.status,
                      onSelect: () => setEditing({ mode: 'edit', alert }),
                    }
                  })}
                  loading={false}
                  loadingLabel={`Loading ${section.category.label.toLowerCase()} alerts`}
                  countLabel={number(section.items.length)}
                  eagerRow={index === 0}
                  listState={listState}
                  resetScrollKey="alerts"
                />
              ))}
            </div>
          )}
        </>
      )}

      <ReleaseAlertDialog
        open={editing !== null}
        onOpenChange={(next) => {
          if (!next) setEditing(null)
        }}
        target={editing}
        trusted={trusted}
        trustedSources={trustedInfo?.sources}
      />
    </div>
  )
}

export function NotificationChannelsPage() {
  const notify = useNotification()
  const query = useQuery({
    queryKey: ['notification-channels'],
    queryFn: ({ signal }) => api<Items<NotificationChannel>>('/notifications/channels', { signal }),
    refetchInterval: AUTO_REFRESH_INTERVAL,
  })
  const [editing, setEditing] = useState<NotificationChannel | null>(null)
  const refresh = () => queryClient.invalidateQueries({ queryKey: ['notification-channels'] })

  const toggle = useMutation({
    mutationFn: ({ channel, enabled }: { channel: NotificationChannel; enabled: boolean }) =>
      api<NotificationChannel>(`/notifications/channels/${encodeURIComponent(channel.id)}`, {
        method: 'PUT',
        body: channelBody(channel, enabled),
      }),
    onSuccess: refresh,
  })

  const testMutation = useMutation({
    mutationFn: (channel: NotificationChannel) =>
      api<{ status: string }>(`/notifications/channels/${encodeURIComponent(channel.id)}/test`, {
        method: 'POST',
      }),
    onSuccess: (_, channel) => {
      notify(`Test notification sent to “${channel.name}”.`)
    },
    onError: (error) => {
      if (!(error instanceof ConnectionError)) {
        notify({ message: error.message, warning: true })
      }
    },
  })

  const items = [...(query.data?.items ?? [])].sort((a, b) => {
    if (a.is_default !== b.is_default) return a.is_default ? -1 : 1
    return compareListNames(a, b)
  })

  return (
    <div className="page">
      <PageActions>
        <Button
          disabled={items.length >= 64}
          onClick={() =>
            setEditing({
              ...emptyChannel(),
              is_default: items.length === 0,
            })
          }
        >
          <PlusIcon aria-hidden="true" />
          Add channel
        </Button>
      </PageActions>

      <ErrorNotice error={toggle.error} scope="action" />
      <ErrorNotice
        error={testMutation.error instanceof ConnectionError ? testMutation.error : null}
        scope="action"
      />
      <ErrorNotice error={query.error} retry={() => void query.refetch()} />

      {query.isPending ? (
        <Loading label="Loading notification channels" />
      ) : (
        <>
          <ResultCount total={items.length} label="notification channels" />
          {items.length === 0 ? (
            <Empty
              icon={BellIcon}
              title="No notification channels"
              description="Configure a generic webhook or a Discord, Gotify, ntfy, Slack/Mattermost or Telegram channel to receive release alerts."
            />
          ) : (
            <div className="grid items-stretch gap-4 xl:grid-cols-2">
              {items.map((channel) => (
                <section
                  className="section-card flex flex-col justify-between gap-4"
                  key={channel.id}
                >
                  <div className="space-y-2">
                    <div className="flex min-w-0 items-center justify-between gap-3">
                      <div className="flex min-w-0 flex-wrap items-center gap-2">
                        <h2 className="section-title min-w-0 break-words">{channel.name}</h2>
                        <Badge variant="outline">
                          {notificationChannelTypeLabel(channel.type)}
                        </Badge>
                        {channel.is_default && <Badge variant="secondary">Default</Badge>}
                      </div>
                      <Switch
                        aria-label={`Enable ${channel.name}`}
                        checked={channel.enabled}
                        disabled={toggle.isPending}
                        onCheckedChange={(enabled) => toggle.mutate({ channel, enabled })}
                      />
                    </div>
                    <p className="help break-all">{channelSummaryLine(channel)}</p>
                    <p className="text-xs text-muted-foreground">
                      {channel.allow_trusted ? 'Available to trusted users' : 'Administrator only'}
                      {channel.active_alerts
                        ? ` · ${channel.active_alerts} active ${channel.active_alerts === 1 ? 'alert' : 'alerts'}`
                        : ''}
                    </p>
                  </div>

                  <div className="flex flex-wrap gap-2">
                    <Button
                      variant="outline"
                      size="sm"
                      disabled={testMutation.isPending}
                      loading={testMutation.isPending && testMutation.variables?.id === channel.id}
                      onClick={() => testMutation.mutate(channel)}
                    >
                      <PaperPlaneTiltIcon aria-hidden="true" />
                      Send test
                    </Button>
                    <Button variant="outline" size="sm" onClick={() => setEditing(channel)}>
                      <PencilSimpleIcon aria-hidden="true" />
                      Edit
                    </Button>
                    <ConfirmAction
                      title="Delete notification channel?"
                      description={
                        channel.active_alerts
                          ? `Deleting “${channel.name}” will also permanently remove ${channel.active_alerts} active ${channel.active_alerts === 1 ? 'alert' : 'alerts'} using this channel. Secrets in the vault are kept.`
                          : `Delete “${channel.name}”? Stored secrets in the vault are kept.`
                      }
                      label="Delete channel"
                      variant="destructive"
                      action={async () => {
                        await api<void>(
                          `/notifications/channels/${encodeURIComponent(channel.id)}`,
                          {
                            method: 'DELETE',
                            body: JSON.stringify({ revision: channel.revision }),
                          },
                        )
                        await refresh()
                        await queryClient.invalidateQueries({ queryKey: ['alerts'] })
                        notify('Notification channel deleted.')
                      }}
                      trigger={
                        <Button variant="destructive" size="sm">
                          <TrashIcon aria-hidden="true" />
                          Delete
                        </Button>
                      }
                    />
                  </div>
                </section>
              ))}
            </div>
          )}
        </>
      )}

      {editing && (
        <ChannelEditorDialog
          key={`${editing.id}:${editing.revision}`}
          original={editing}
          close={() => setEditing(null)}
          saved={async () => {
            await refresh()
            await queryClient.invalidateQueries({ queryKey: ['alerts'] })
          }}
        />
      )}
    </div>
  )
}
