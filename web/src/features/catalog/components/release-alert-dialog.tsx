import { QUERY_KEYS } from '@/lib/query-keys'
import { useNotificationChannels, useProviders } from '@/lib/use-shared-queries'
import { BellIcon, FloppyDiskIcon, GearSixIcon, TrashIcon } from '@phosphor-icons/react'
import { useId, useMemo, useState } from 'react'
import { useMutation } from '@tanstack/react-query'
import { useNavigate } from 'react-router'

import { api, ApiError, isConflictError, queryClient } from '@/lib/api'
import { catalogCardSubtitle, catalogCardSummary } from '@/lib/catalog-cards'
import type { CatalogTitle } from '@/features/catalog/lib/catalog-search-types'
import {
  browserLanguage,
  resolvedLanguage,
  type LanguagePreferences,
} from '@/lib/language-preferences'
import {
  findAlert,
  formatAlertEpisode,
  formatAlertSize,
  hasActiveAlertFilters,
  notificationChannelTypeLabel,
  parseAlertSizeInput,
  type ReleaseAlert,
  type ReleaseAlertFilters,
} from '@/lib/alerts'
import { everyOption } from '@/lib/every-option'
import { useNotification } from '@/lib/notifications'
import { rebaseDraft } from '@/lib/rebase-draft'
import type { Items } from '@/lib/types'
import type { PublicInfo } from '@/features/connections/lib/public-types'
import { routes } from '@/app/navigation/routes'
import { CatalogCover } from '@/features/catalog/components/catalog-cover'
import { ConfirmAction, ErrorNotice, Loading } from '@/components/common'
import { LanguageFilter } from '@/components/language-filter'
import { RevisionConflict } from '@/components/revision-form-footer'
import { SourceMultiSelect } from '@/components/source-multi-select'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Disclosure } from '@/components/ui/disclosure'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'

export type ReleaseAlertTarget =
  | {
      mode: 'create'
      work: CatalogTitle
      season?: number
      episode?: number
      unavailableNotice?: boolean
    }
  | {
      mode: 'edit'
      alert: ReleaseAlert
    }

// Sizes stay as typed until the alert is saved.
type AlertDraft = {
  channelID: string
  sources: string[]
  language: LanguagePreferences
  minSize: string
  maxSize: string
  cachedOnly: boolean
}

function alertDraft(alert?: ReleaseAlert): AlertDraft {
  const filters = alert?.filters
  const mode = filters?.language_mode || 'all'
  return {
    channelID: alert?.channel_id ?? '',
    sources: filters?.providers ?? [],
    language: { language: mode === 'all' ? '' : (filters?.language ?? ''), mode },
    minSize: formatAlertSize(filters?.min_size),
    maxSize: formatAlertSize(filters?.max_size),
    cachedOnly: Boolean(filters?.cached_only),
  }
}

function draftFilters(draft: AlertDraft): ReleaseAlertFilters {
  const minimum = parseAlertSizeInput(draft.minSize).bytes
  const maximum = parseAlertSizeInput(draft.maxSize).bytes
  return {
    ...(draft.sources.length ? { providers: [...draft.sources].sort() } : {}),
    ...(draft.language.mode !== 'all'
      ? { language: resolvedLanguage(draft.language), language_mode: draft.language.mode }
      : {}),
    ...(minimum ? { min_size: minimum } : {}),
    ...(maximum ? { max_size: maximum } : {}),
    ...(draft.cachedOnly ? { cached_only: true } : {}),
  }
}

export function ReleaseAlertDialog({
  open,
  onOpenChange,
  target,
  trusted = false,
  trustedInfo,
  ownAlerts = [],
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  target: ReleaseAlertTarget | null
  trusted?: boolean
  trustedInfo?: PublicInfo
  ownAlerts?: ReleaseAlert[]
}) {
  if (!open || !target) return null
  const sessionKey =
    target.mode === 'edit'
      ? `edit:${target.alert.id}`
      : `create:${target.work.id}:${target.season ?? ''}:${target.episode ?? ''}`
  return (
    <ReleaseAlertForm
      key={sessionKey}
      target={target}
      trusted={trusted}
      trustedInfo={trustedInfo}
      ownAlerts={ownAlerts}
      onClose={() => onOpenChange(false)}
    />
  )
}

function ReleaseAlertForm({
  target,
  trusted,
  trustedInfo,
  ownAlerts,
  onClose,
}: {
  target: ReleaseAlertTarget
  trusted: boolean
  trustedInfo?: PublicInfo
  ownAlerts: ReleaseAlert[]
  onClose: () => void
}) {
  const idPrefix = useId()
  const navigate = useNavigate()
  const notify = useNotification()
  const channelsKey = trusted
    ? QUERY_KEYS.trustedNotificationChannels
    : QUERY_KEYS.notificationChannels
  const alertsKey = trusted ? QUERY_KEYS.trustedAlerts : QUERY_KEYS.alerts
  const alertsPath = trusted ? '/trusted/alerts' : '/alerts'
  const languageQuery = `?language=${encodeURIComponent(browserLanguage())}`

  const channelsQuery = useNotificationChannels({ trusted })

  const sourcesQuery = useProviders(!trusted)

  const availableChannels = useMemo(() => {
    const raw = channelsQuery.data?.items ?? []
    return raw.filter((ch) => ('enabled' in ch ? ch.enabled : true))
  }, [channelsQuery.data])

  const defaultChannelID = useMemo(() => {
    const def = availableChannels.find((ch) => ch.is_default)
    return def?.id ?? availableChannels[0]?.id ?? ''
  }, [availableChannels])

  const sourceOptions = useMemo(
    () =>
      trusted
        ? (trustedInfo?.sources ?? []).map((s) => ({ value: s.id, label: s.name }))
        : (sourcesQuery.data?.items ?? []).map((s) => ({ value: s.id, label: s.name || s.id })),
    [trusted, trustedInfo?.sources, sourcesQuery.data],
  )

  // The alert as the form shows it. A newer list never replaces it: saving over
  // another change must answer a conflict instead of overwriting it.
  const [initialAlert] = useState(() =>
    target.mode === 'edit'
      ? target.alert
      : findAlert(ownAlerts, target.work, target.season, target.episode),
  )
  const [editingAlert, setEditingAlert] = useState(initialAlert)
  const requested = target.mode === 'create' ? target : undefined
  const initialSeason = requested?.season ?? initialAlert?.season ?? 1
  const initialEpisode = requested?.episode ?? initialAlert?.episode ?? 1

  const [seasonText, setSeasonText] = useState(String(initialSeason))
  const [episodeText, setEpisodeText] = useState(String(initialEpisode))
  const [draft, setDraft] = useState(() => alertDraft(initialAlert))

  const mediaType = target.mode === 'edit' ? target.alert.media_type : target.work.type
  const isTV = mediaType === 'tv'

  const parsedSeason = /^\d+$/.test(seasonText.trim()) ? Number(seasonText.trim()) : NaN
  const parsedEpisode = /^\d+$/.test(episodeText.trim()) ? Number(episodeText.trim()) : NaN

  const effectiveChannelID = draft.channelID || defaultChannelID
  const minError = parseAlertSizeInput(draft.minSize).error
  const maxError = parseAlertSizeInput(draft.maxSize).error
  const filters = draftFilters(draft)
  const sizeOrderError =
    filters.min_size && filters.max_size && filters.min_size > filters.max_size
      ? 'Minimum size must not exceed maximum size.'
      : undefined

  // What saving would send, compared with the alert being edited.
  const savedDraft = alertDraft(editingAlert)
  const changed =
    Boolean(minError || maxError) ||
    effectiveChannelID !== (savedDraft.channelID || defaultChannelID) ||
    JSON.stringify(filters) !== JSON.stringify(draftFilters(savedDraft))
  const dirty =
    changed ||
    (isTV &&
      target.mode === 'create' &&
      (seasonText !== String(initialSeason) || episodeText !== String(initialEpisode)))

  // Cached results are checked with the instance's debrid accounts only: a
  // personal key never leaves the browser of its owner.
  const cachedAllowed = !trusted || Boolean(trustedInfo?.use_instance_debrid)

  function syncEpisodeTarget(nextSeasonText: string, nextEpisodeText: string) {
    if (target.mode !== 'create') return
    const nextSeason = /^\d+$/.test(nextSeasonText.trim()) ? Number(nextSeasonText.trim()) : NaN
    const nextEpisode = /^\d+$/.test(nextEpisodeText.trim()) ? Number(nextEpisodeText.trim()) : NaN
    const matched = findAlert(ownAlerts, target.work, nextSeason, nextEpisode)
    setEditingAlert(matched)
    saveMutation.reset()
    if (!changed) setDraft(alertDraft(matched))
  }

  const saveMutation = useMutation({
    mutationFn: async () => {
      const activeChannel = effectiveChannelID
      if (!activeChannel) throw new Error('Select a notification channel.')
      if (isTV) {
        if (!Number.isInteger(parsedSeason) || parsedSeason < 0 || parsedSeason > 999) {
          throw new Error('Enter a valid season number (0–999).')
        }
        if (!Number.isInteger(parsedEpisode) || parsedEpisode < 1 || parsedEpisode > 9999) {
          throw new Error('Enter a valid episode number (1–9999).')
        }
      }
      const sizeError = minError ?? maxError ?? sizeOrderError
      if (sizeError) throw new Error(sizeError)
      const savedFilters = everyOption(filters, {
        providers: true,
        language: true,
        language_mode: true,
        min_size: true,
        max_size: true,
        cached_only: true,
      })

      if (editingAlert) {
        return api<ReleaseAlert>(
          `${alertsPath}/${encodeURIComponent(editingAlert.id)}${languageQuery}`,
          {
            method: 'PUT',
            body: JSON.stringify({
              channel_id: activeChannel,
              filters: savedFilters,
              revision: editingAlert.revision,
            }),
          },
        )
      }
      const workID = target.mode === 'create' ? target.work.id : target.alert.work_id
      return api<ReleaseAlert>(`${alertsPath}${languageQuery}`, {
        method: 'POST',
        body: JSON.stringify({
          work_id: workID,
          ...(isTV ? { season: parsedSeason, episode: parsedEpisode } : {}),
          channel_id: activeChannel,
          filters: savedFilters,
        }),
      })
    },
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: alertsKey })
      await queryClient.invalidateQueries({ queryKey: channelsKey })
      notify(editingAlert ? 'Release alert updated.' : 'Release alert created.')
      onClose()
    },
  })

  const conflict = Boolean(editingAlert) && isConflictError(saveMutation.error)
  const reload = useMutation({
    mutationFn: async () => {
      const { items } = await api<Items<ReleaseAlert>>(`${alertsPath}${languageQuery}`)
      const latest = items?.find((alert) => alert.id === editingAlert?.id)
      if (!latest) throw new ApiError(404, 'This alert no longer exists.')
      return latest
    },
    onSuccess: (latest) => {
      setDraft((current) => rebaseDraft(current, savedDraft, alertDraft(latest)))
      setEditingAlert(latest)
      saveMutation.reset()
    },
  })

  function edit(patch: Partial<AlertDraft>) {
    setDraft((current) => ({ ...current, ...patch }))
    if (!conflict) saveMutation.reset()
  }

  const deleteMutation = useMutation({
    mutationFn: async (alert: ReleaseAlert) => {
      await api<void>(`${alertsPath}/${encodeURIComponent(alert.id)}`, {
        method: 'DELETE',
        body: JSON.stringify({ revision: alert.revision }),
      })
    },
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: alertsKey })
      await queryClient.invalidateQueries({ queryKey: channelsKey })
      notify('Release alert removed.')
      onClose()
    },
  })

  const title = target.mode === 'edit' ? target.alert.title : target.work.title
  const subtitle =
    target.mode === 'edit'
      ? catalogCardSubtitle({
          type: target.alert.media_type,
          artists: target.alert.artists,
          authors: target.alert.authors,
        })
      : catalogCardSubtitle(target.work)
  const cover = target.mode === 'edit' ? target.alert.cover : target.work.cover
  const summary =
    target.mode === 'edit'
      ? catalogCardSummary({
          type: target.alert.media_type,
          music_type: target.alert.music_type,
          years: target.alert.years,
          vendor: target.alert.vendor,
          artists: target.alert.artists,
          authors: target.alert.authors,
        })
      : catalogCardSummary(target.work)
  const unavailableNotice = target.mode === 'create' && Boolean(target.unavailableNotice)
  const episodeBadge =
    target.mode === 'edit' ? formatAlertEpisode(target.alert.season, target.alert.episode) : ''
  const busy = saveMutation.isPending || deleteMutation.isPending || reload.isPending
  const noChannels = channelsQuery.isSuccess && availableChannels.length === 0

  return (
    <Dialog
      open
      unsavedChanges={{ dirty, label: 'Release alert', pending: busy }}
      onOpenChange={(next) => {
        if (!busy && !next) onClose()
      }}
    >
      <DialogContent showCloseButton={!busy}>
        <DialogHeader>
          <DialogTitle>
            {editingAlert
              ? 'Release alert'
              : unavailableNotice
                ? 'No source releases available'
                : 'Set release alert'}
          </DialogTitle>
          <DialogDescription>
            {editingAlert
              ? 'An alert is already active for this target. Update its channel or filters, or remove it.'
              : unavailableNotice
                ? `No source releases are currently available for “${title}”. Set an alert to be notified when a matching release becomes available.`
                : `Receive a notification when a matching release becomes available for “${title}”. The alert is removed automatically after delivery.`}
          </DialogDescription>
        </DialogHeader>

        <div className="flex items-center gap-3 rounded-2xl bg-white/[0.04] p-3">
          <CatalogCover
            src={cover}
            book={mediaType === 'book'}
            game={mediaType === 'game'}
            software={mediaType === 'software'}
            music={mediaType === 'music'}
          />
          <div className="min-w-0">
            <p className="truncate text-sm font-medium">{title}</p>
            {subtitle && (
              <p title={subtitle} className="truncate text-xs text-foreground/80">
                {subtitle}
              </p>
            )}
            <p className="help truncate">
              {[
                summary,
                episodeBadge || null,
                !trusted && editingAlert?.owner_type === 'trusted'
                  ? editingAlert.owner_email
                  : null,
              ]
                .filter(Boolean)
                .join(' · ')}
            </p>
          </div>
        </div>

        {editingAlert?.status === 'retrying' && editingAlert.last_error && (
          <p role="status" className="notice notice-warning text-xs">
            Last delivery attempt failed: {editingAlert.last_error}. Delivery will retry
            automatically, or you can select another channel.
          </p>
        )}

        {draft.cachedOnly && !cachedAllowed && (
          <p role="status" className="notice notice-warning text-xs">
            This alert is paused: your account can no longer check cached results with the
            instance’s debrid accounts. Turn off “Cached results only” to receive it.
          </p>
        )}

        <ErrorNotice error={channelsQuery.error} retry={() => void channelsQuery.refetch()} />

        {channelsQuery.isPending ? (
          <Loading label="Loading notification channels" />
        ) : channelsQuery.error && !channelsQuery.data ? (
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose}>
              Close
            </Button>
          </DialogFooter>
        ) : noChannels ? (
          <div className="space-y-4">
            <div className="notice notice-warning space-y-2" role="status">
              <p className="text-sm font-medium">No notification channel available</p>
              <p className="text-xs leading-5 text-warning-foreground/90">
                {trusted
                  ? 'Ask the administrator to enable a notification channel before creating release alerts.'
                  : 'Configure and enable at least one notification channel (Discord, ntfy, Gotify, Telegram, Slack or webhook) before creating release alerts.'}
              </p>
            </div>
            <DialogFooter>
              <Button type="button" variant="outline" onClick={onClose}>
                Close
              </Button>
              {!trusted && (
                <Button
                  type="button"
                  onClick={() => {
                    onClose()
                    navigate(routes.connections.alerts.settings)
                  }}
                >
                  <GearSixIcon aria-hidden="true" />
                  Configure channels
                </Button>
              )}
            </DialogFooter>
          </div>
        ) : (
          <form
            className="space-y-4"
            onSubmit={(event) => {
              event.preventDefault()
              saveMutation.mutate()
            }}
          >
            <fieldset className="min-w-0 space-y-4" disabled={busy}>
              {isTV && target.mode === 'create' && (
                <div className="form-grid">
                  <div className="field">
                    <Label
                      htmlFor={`${idPrefix}-season`}
                      help="Series alerts watch a specific episode. Season 1 Episode 1 is selected by default when a series has no releases yet."
                    >
                      Season
                    </Label>
                    <Input
                      id={`${idPrefix}-season`}
                      type="number"
                      min={0}
                      max={999}
                      step={1}
                      required
                      placeholder="1"
                      value={seasonText}
                      onChange={(event) => {
                        setSeasonText(event.target.value)
                        syncEpisodeTarget(event.target.value, episodeText)
                      }}
                    />
                  </div>
                  <div className="field">
                    <Label htmlFor={`${idPrefix}-episode`}>Episode</Label>
                    <Input
                      id={`${idPrefix}-episode`}
                      type="number"
                      min={1}
                      max={9999}
                      step={1}
                      required
                      placeholder="1"
                      value={episodeText}
                      onChange={(event) => {
                        setEpisodeText(event.target.value)
                        syncEpisodeTarget(seasonText, event.target.value)
                      }}
                    />
                  </div>
                </div>
              )}

              <div className="field">
                <Label htmlFor={`${idPrefix}-channel`}>Notification channel</Label>
                <select
                  id={`${idPrefix}-channel`}
                  className="native-select"
                  value={effectiveChannelID}
                  required
                  onChange={(event) => edit({ channelID: event.target.value })}
                >
                  {!availableChannels.some((ch) => ch.id === effectiveChannelID) &&
                    effectiveChannelID && (
                      <option value={effectiveChannelID}>Unavailable channel</option>
                    )}
                  {availableChannels.map((ch) => (
                    <option key={ch.id} value={ch.id}>
                      {ch.name} ({notificationChannelTypeLabel(ch.type)})
                      {ch.is_default ? ' · Default' : ''}
                    </option>
                  ))}
                </select>
              </div>

              <Disclosure
                title={
                  <span className="flex flex-wrap items-center justify-between gap-2">
                    <span>Release filters</span>
                    {hasActiveAlertFilters(filters) && (
                      <span className="text-xs font-normal text-muted-foreground">Configured</span>
                    )}
                  </span>
                }
              >
                {sourceOptions.length > 0 && (
                  <div className="field">
                    <Label htmlFor={`${idPrefix}-sources`}>Sources</Label>
                    <SourceMultiSelect
                      id={`${idPrefix}-sources`}
                      value={draft.sources}
                      options={sourceOptions}
                      onChange={(sources) => edit({ sources })}
                    />
                  </div>
                )}

                <LanguageFilter
                  value={draft.language}
                  onChange={(language) => edit({ language })}
                />

                <div className="form-grid">
                  <div className="field">
                    <Label htmlFor={`${idPrefix}-min-size`}>Minimum size</Label>
                    <Input
                      id={`${idPrefix}-min-size`}
                      value={draft.minSize}
                      placeholder="e.g. 1 GB"
                      aria-invalid={Boolean(minError || sizeOrderError)}
                      onChange={(event) => edit({ minSize: event.target.value })}
                    />
                    {minError && (
                      <p role="alert" className="notice notice-error notice-compact">
                        {minError}
                      </p>
                    )}
                  </div>
                  <div className="field">
                    <Label htmlFor={`${idPrefix}-max-size`}>Maximum size</Label>
                    <Input
                      id={`${idPrefix}-max-size`}
                      value={draft.maxSize}
                      placeholder="No maximum"
                      aria-invalid={Boolean(maxError || sizeOrderError)}
                      onChange={(event) => edit({ maxSize: event.target.value })}
                    />
                    {maxError && (
                      <p role="alert" className="notice notice-error notice-compact">
                        {maxError}
                      </p>
                    )}
                  </div>
                </div>
                {sizeOrderError && (
                  <p role="alert" className="notice notice-error notice-compact">
                    {sizeOrderError}
                  </p>
                )}

                {(cachedAllowed || draft.cachedOnly || savedDraft.cachedOnly) && (
                  <div className="switch-row">
                    <Label
                      htmlFor={`${idPrefix}-cached`}
                      help="Wait until a matching release is cached on a configured debrid service before sending the notification."
                    >
                      Cached results only
                    </Label>
                    <Switch
                      id={`${idPrefix}-cached`}
                      checked={draft.cachedOnly}
                      onCheckedChange={(cachedOnly) => edit({ cachedOnly })}
                    />
                  </div>
                )}
              </Disclosure>
            </fieldset>

            <ErrorNotice error={reload.error} />
            {conflict ? (
              <RevisionConflict
                subject="This alert"
                reload="keep"
                reloading={reload.isPending}
                onReload={() => reload.mutate()}
              />
            ) : (
              <ErrorNotice error={saveMutation.error} />
            )}

            <DialogFooter>
              {editingAlert && (
                <ConfirmAction
                  title="Remove release alert?"
                  description="You will no longer be notified when this release becomes available."
                  label="Remove alert"
                  variant="destructive"
                  action={() => deleteMutation.mutateAsync(editingAlert)}
                  trigger={
                    <Button type="button" variant="destructive" disabled={busy}>
                      <TrashIcon aria-hidden="true" />
                      Remove
                    </Button>
                  }
                />
              )}
              <Button
                type="submit"
                disabled={(Boolean(editingAlert) && !changed) || conflict || busy}
                loading={saveMutation.isPending}
              >
                {editingAlert ? (
                  <FloppyDiskIcon aria-hidden="true" />
                ) : (
                  <BellIcon aria-hidden="true" />
                )}
                {editingAlert ? 'Save' : 'Create alert'}
              </Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  )
}
