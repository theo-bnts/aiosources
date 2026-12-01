import { BellIcon, FloppyDiskIcon, GearSixIcon, TrashIcon } from '@phosphor-icons/react'
import { useId, useMemo, useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { useNavigate } from 'react-router-dom'

import { api, queryClient } from '@/lib/api'
import { catalogCardSubtitle, catalogCardSummary } from '@/lib/catalog-cards'
import type { CatalogTitle } from '@/lib/catalog-search-types'
import {
  browserLanguage,
  resolvedLanguage,
  type LanguagePreferences,
} from '@/lib/language-preferences'
import {
  formatAlertEpisode,
  formatAlertSizeInput,
  hasActiveAlertFilters,
  notificationChannelTypeLabel,
  parseAlertSizeInput,
  type NotificationChannel,
  type NotificationChannelSummary,
  type ReleaseAlert,
  type ReleaseAlertFilters,
} from '@/lib/notification-types'
import { useNotification } from '@/lib/notifications'
import { routes } from '@/lib/routes'
import type { Items, ProviderSummary } from '@/lib/types'
import { CatalogCover } from '@/components/catalog-cover'
import { ConfirmAction, ErrorNotice, Loading } from '@/components/common'
import { LanguageFilter } from '@/components/language-filter'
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

function initialLanguagePrefs(filters?: ReleaseAlertFilters): LanguagePreferences {
  if (!filters?.language_mode || filters.language_mode === 'all') {
    return { language: '', mode: 'all' }
  }
  return {
    language: filters.language ?? '',
    mode: filters.language_mode,
  }
}

function findMatchingAlert(
  target: ReleaseAlertTarget,
  existingAlerts: ReleaseAlert[] | undefined,
  season: number,
  episode: number,
): ReleaseAlert | undefined {
  if (target.mode !== 'create' || !existingAlerts?.length) return undefined
  return existingAlerts.find((item) => {
    if (item.work_id !== target.work.id) return false
    if (target.work.type === 'tv') {
      return item.season === season && item.episode === episode
    }
    return true
  })
}

export function ReleaseAlertDialog({
  open,
  onOpenChange,
  target,
  trusted = false,
  trustedSources,
  existingAlerts,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  target: ReleaseAlertTarget | null
  trusted?: boolean
  trustedSources?: { id: string; name: string }[]
  existingAlerts?: ReleaseAlert[]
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
      trustedSources={trustedSources}
      existingAlerts={existingAlerts}
      onClose={() => onOpenChange(false)}
    />
  )
}

function ReleaseAlertForm({
  target,
  trusted,
  trustedSources,
  existingAlerts,
  onClose,
}: {
  target: ReleaseAlertTarget
  trusted: boolean
  trustedSources?: { id: string; name: string }[]
  existingAlerts?: ReleaseAlert[]
  onClose: () => void
}) {
  const idPrefix = useId()
  const navigate = useNavigate()
  const notify = useNotification()
  const channelsKey = trusted ? ['trusted-notification-channels'] : ['notification-channels']
  const alertsKey = trusted ? ['trusted-alerts'] : ['alerts']

  const channelsQuery = useQuery({
    queryKey: channelsKey,
    queryFn: ({ signal }) =>
      api<Items<NotificationChannel | NotificationChannelSummary>>(
        trusted ? '/trusted/notifications/channels' : '/notifications/channels',
        { signal },
      ),
  })

  const sourcesQuery = useQuery({
    queryKey: ['providers'],
    enabled: !trusted,
    queryFn: ({ signal }) => api<Items<ProviderSummary>>('/providers', { signal }),
  })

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
        ? (trustedSources ?? []).map((s) => ({ value: s.id, label: s.name }))
        : (sourcesQuery.data?.items ?? []).map((s) => ({ value: s.id, label: s.name || s.id })),
    [trusted, trustedSources, sourcesQuery.data],
  )

  const initialSeason = target.mode === 'edit' ? (target.alert.season ?? 1) : (target.season ?? 1)
  const initialEpisode =
    target.mode === 'edit' ? (target.alert.episode ?? 1) : (target.episode ?? 1)
  const initialAlert =
    target.mode === 'edit'
      ? target.alert
      : findMatchingAlert(target, existingAlerts, initialSeason, initialEpisode)

  const [seasonText, setSeasonText] = useState(String(initialSeason))
  const [episodeText, setEpisodeText] = useState(String(initialEpisode))
  const [channelID, setChannelID] = useState(initialAlert?.channel_id ?? '')
  const [selectedSources, setSelectedSources] = useState<string[]>(
    initialAlert?.filters?.providers ?? [],
  )
  const [languagePrefs, setLanguagePrefs] = useState<LanguagePreferences>(() =>
    initialLanguagePrefs(initialAlert?.filters),
  )
  const [minSizeText, setMinSizeText] = useState(() =>
    formatAlertSizeInput(initialAlert?.filters?.min_size),
  )
  const [maxSizeText, setMaxSizeText] = useState(() =>
    formatAlertSizeInput(initialAlert?.filters?.max_size),
  )
  const [cachedOnly, setCachedOnly] = useState(() => Boolean(initialAlert?.filters?.cached_only))
  const [filtersEdited, setFiltersEdited] = useState(false)
  const [validationError, setValidationError] = useState<string | null>(null)

  const mediaType = target.mode === 'edit' ? target.alert.media_type : target.work.type
  const isTV = mediaType === 'tv'

  const parsedSeason = /^\d+$/.test(seasonText.trim()) ? Number(seasonText.trim()) : NaN
  const parsedEpisode = /^\d+$/.test(episodeText.trim()) ? Number(episodeText.trim()) : NaN

  // Detect if the user already has an active alert for this exact work/episode
  // when opened in create mode so they can update or remove it directly.
  const matchedExisting = useMemo(
    () => findMatchingAlert(target, existingAlerts, parsedSeason, parsedEpisode),
    [target, existingAlerts, parsedSeason, parsedEpisode],
  )

  const editingAlert = target.mode === 'edit' ? target.alert : matchedExisting
  const effectiveChannelID = channelID || defaultChannelID

  function syncEpisodeTarget(nextSeasonText: string, nextEpisodeText: string) {
    if (filtersEdited || target.mode !== 'create') return
    const nextSeason = /^\d+$/.test(nextSeasonText.trim()) ? Number(nextSeasonText.trim()) : NaN
    const nextEpisode = /^\d+$/.test(nextEpisodeText.trim()) ? Number(nextEpisodeText.trim()) : NaN
    const matched = findMatchingAlert(target, existingAlerts, nextSeason, nextEpisode)
    setChannelID(matched?.channel_id ?? '')
    setSelectedSources(matched?.filters?.providers ?? [])
    setLanguagePrefs(initialLanguagePrefs(matched?.filters))
    setMinSizeText(formatAlertSizeInput(matched?.filters?.min_size))
    setMaxSizeText(formatAlertSizeInput(matched?.filters?.max_size))
    setCachedOnly(Boolean(matched?.filters?.cached_only))
  }

  const minParsed = parseAlertSizeInput(minSizeText)
  const maxParsed = parseAlertSizeInput(maxSizeText)
  const sizeOrderError =
    !minParsed.error &&
    !maxParsed.error &&
    minParsed.bytes !== undefined &&
    maxParsed.bytes !== undefined &&
    minParsed.bytes > maxParsed.bytes
      ? 'Minimum size must not exceed maximum size.'
      : null

  const draftFilters: ReleaseAlertFilters = {
    ...(selectedSources.length ? { providers: selectedSources } : {}),
    ...(languagePrefs.mode !== 'all'
      ? { language: resolvedLanguage(languagePrefs), language_mode: languagePrefs.mode }
      : {}),
    ...(minParsed.bytes ? { min_size: minParsed.bytes } : {}),
    ...(maxParsed.bytes ? { max_size: maxParsed.bytes } : {}),
    ...(cachedOnly ? { cached_only: true } : {}),
  }
  const hasFilters = hasActiveAlertFilters(draftFilters)
  const dirty =
    filtersEdited ||
    (isTV &&
      target.mode === 'create' &&
      (seasonText !== String(initialSeason) || episodeText !== String(initialEpisode)))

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
      if (minParsed.error) throw new Error(minParsed.error)
      if (maxParsed.error) throw new Error(maxParsed.error)
      if (sizeOrderError) throw new Error(sizeOrderError)

      const base = trusted ? '/trusted/alerts' : '/alerts'
      const lang = encodeURIComponent(browserLanguage())
      if (editingAlert) {
        return api<ReleaseAlert>(
          `${base}/${encodeURIComponent(editingAlert.id)}?language=${lang}`,
          {
            method: 'PUT',
            body: JSON.stringify({
              channel_id: activeChannel,
              filters: draftFilters,
              revision: editingAlert.revision,
            }),
          },
        )
      }
      const workID = target.mode === 'create' ? target.work.id : target.alert.work_id
      return api<ReleaseAlert>(`${base}?language=${lang}`, {
        method: 'POST',
        body: JSON.stringify({
          work_id: workID,
          ...(isTV ? { season: parsedSeason, episode: parsedEpisode } : {}),
          channel_id: activeChannel,
          filters: draftFilters,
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

  const deleteMutation = useMutation({
    mutationFn: async (alert: ReleaseAlert) => {
      const base = trusted ? '/trusted/alerts' : '/alerts'
      await api<void>(`${base}/${encodeURIComponent(alert.id)}`, {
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
  const busy = saveMutation.isPending || deleteMutation.isPending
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

        <div className="flex items-center gap-3 rounded-md border border-border bg-muted/30 p-3">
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
              {summary}
              {episodeBadge ? ` · ${episodeBadge}` : ''}
              {!trusted &&
                editingAlert?.owner_type === 'trusted' &&
                editingAlert.owner_email &&
                ` · ${editingAlert.owner_email}`}
            </p>
          </div>
        </div>

        {editingAlert?.status === 'retrying' && editingAlert.last_error && (
          <p role="status" className="notice notice-warning text-xs">
            Last delivery attempt failed: {editingAlert.last_error}. Delivery will retry
            automatically, or you can select another channel.
          </p>
        )}

        <ErrorNotice error={channelsQuery.error} retry={() => void channelsQuery.refetch()} />

        {channelsQuery.isPending ? (
          <Loading label="Loading notification channels" />
        ) : noChannels ? (
          <div className="space-y-4">
            <div className="notice space-y-2">
              <p className="text-sm font-medium">No notification channel available</p>
              <p className="help">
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
              setValidationError(null)
              if (minParsed.error) {
                setValidationError(minParsed.error)
                return
              }
              if (maxParsed.error) {
                setValidationError(maxParsed.error)
                return
              }
              if (sizeOrderError) {
                setValidationError(sizeOrderError)
                return
              }
              saveMutation.mutate()
            }}
          >
            <fieldset className="min-w-0 space-y-4" disabled={busy}>
              {isTV && target.mode === 'create' && (
                <div className="grid grid-cols-2 gap-3">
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
                  onChange={(event) => {
                    setChannelID(event.target.value)
                    setFiltersEdited(true)
                  }}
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
                    {hasFilters && (
                      <span className="text-xs font-normal text-muted-foreground">Configured</span>
                    )}
                  </span>
                }
                help="Optional criteria. Leave unset to be notified on the first available source release."
              >
                {sourceOptions.length > 0 && (
                  <div className="field">
                    <Label htmlFor={`${idPrefix}-sources`}>Sources</Label>
                    <SourceMultiSelect
                      id={`${idPrefix}-sources`}
                      value={selectedSources}
                      options={sourceOptions}
                      onChange={(next) => {
                        setSelectedSources(next)
                        setFiltersEdited(true)
                      }}
                    />
                  </div>
                )}

                <LanguageFilter
                  layout="stacked"
                  value={languagePrefs}
                  onChange={(next) => {
                    setLanguagePrefs(next)
                    setFiltersEdited(true)
                  }}
                />

                <div className="grid gap-3 sm:grid-cols-2">
                  <div className="field">
                    <Label
                      htmlFor={`${idPrefix}-min-size`}
                      help="Optional minimum size, e.g. 1 GB, 700 MB, or bytes."
                    >
                      Minimum size
                    </Label>
                    <Input
                      id={`${idPrefix}-min-size`}
                      value={minSizeText}
                      placeholder="e.g. 1 GB"
                      aria-invalid={Boolean(minParsed.error || sizeOrderError)}
                      onChange={(event) => {
                        setMinSizeText(event.target.value)
                        setFiltersEdited(true)
                        setValidationError(null)
                      }}
                    />
                    {minParsed.error && (
                      <p role="alert" className="text-xs text-destructive">
                        {minParsed.error}
                      </p>
                    )}
                  </div>
                  <div className="field">
                    <Label
                      htmlFor={`${idPrefix}-max-size`}
                      help="Optional maximum size, e.g. 20 GB."
                    >
                      Maximum size
                    </Label>
                    <Input
                      id={`${idPrefix}-max-size`}
                      value={maxSizeText}
                      placeholder="No maximum"
                      aria-invalid={Boolean(maxParsed.error || sizeOrderError)}
                      onChange={(event) => {
                        setMaxSizeText(event.target.value)
                        setFiltersEdited(true)
                        setValidationError(null)
                      }}
                    />
                    {maxParsed.error && (
                      <p role="alert" className="text-xs text-destructive">
                        {maxParsed.error}
                      </p>
                    )}
                  </div>
                </div>
                {sizeOrderError && (
                  <p role="alert" className="text-xs text-destructive">
                    {sizeOrderError}
                  </p>
                )}

                <div className="flex items-center justify-between gap-3">
                  <Label
                    htmlFor={`${idPrefix}-cached`}
                    help="Wait until a matching release is cached on a configured debrid service before sending the notification."
                  >
                    Cached results only
                  </Label>
                  <Switch
                    id={`${idPrefix}-cached`}
                    checked={cachedOnly}
                    onCheckedChange={(checked) => {
                      setCachedOnly(checked)
                      setFiltersEdited(true)
                    }}
                  />
                </div>
              </Disclosure>
            </fieldset>

            {validationError && <ErrorNotice error={new Error(validationError)} />}
            <ErrorNotice error={saveMutation.error} />
            <ErrorNotice error={deleteMutation.error} />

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
              <Button type="submit" disabled={busy}>
                {editingAlert ? (
                  <>
                    <FloppyDiskIcon aria-hidden="true" />
                    {saveMutation.isPending ? 'Saving…' : 'Save alert'}
                  </>
                ) : (
                  <>
                    <BellIcon aria-hidden="true" />
                    {saveMutation.isPending ? 'Creating…' : 'Create alert'}
                  </>
                )}
              </Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  )
}
