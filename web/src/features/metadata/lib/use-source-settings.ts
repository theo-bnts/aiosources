import { useUnsavedChanges } from '@/lib/unsaved-changes'
import { useEffect, useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { useLocation } from 'react-router-dom'
import {
  api,
  ApiError,
  commitRevisionQueryData,
  isRevisionConflict,
  queryClient,
  refreshData,
  LIVE_REFRESH_INTERVAL,
} from '@/lib/api'
import type { Items, SecretInfo, ProviderSummary } from '@/lib/types'
import type { Config, Controls, Tracker } from '@/features/metadata/lib/types'
import { metadataSections, type MetadataSection } from '@/app/navigation/metadata-navigation'

export type MainScope = MetadataSection | 'debrid' | 'search'
export type FormScope =
  | MainScope
  | 'trackers'
  | 'software-catalog'
  | 'book-catalog'
  | 'music-catalog'
  | 'cache-availability'
  | 'videos-updates'
  | 'software-updates'
  | 'books-updates'
  | 'music-updates'
  | 'identification-updates'
  | 'games-updates'
  | 'games-requests'
  | 'videos-requests'
const sectionForms: Record<MainScope, FormScope[]> = {
  videos: ['videos', 'videos-updates', 'videos-requests'],
  games: ['games', 'games-updates', 'games-requests'],
  software: ['software', 'software-catalog', 'software-updates'],
  music: ['music', 'music-catalog', 'music-updates'],
  books: ['books', 'book-catalog', 'books-updates'],
  identification: ['identification', 'identification-updates'],
  debrid: ['debrid', 'cache-availability'],
  search: ['search'],
}
type Changes = Partial<Omit<Config, 'revision' | 'trackers'>> & {
  trackers?: Record<string, Partial<Tracker>>
}
type Draft = { base: Config; changes: Changes }
const resetScopes = {
  'reset-games': 'games',
  'reset-software': 'software',
  'reset-books': 'books',
  'reset-music': 'music',
  'reset-videos': 'videos',
  'reset-metadata': 'metadata',
  'reset-mapping': 'mapping',
  'reset-cache': 'cache',
} as const

export function applyChanges(base: Config, changes: Changes): Config {
  const { trackers, ...settings } = changes
  const value = { ...base, ...settings, trackers: { ...base.trackers } }
  for (const [id, patch] of Object.entries(trackers ?? {})) {
    value.trackers[id] = {
      ...(value.trackers[id] ?? { private: true, announce_secret: '' }),
      ...patch,
    }
  }
  return value
}
export function useSourceSettings(section: MainScope | 'stremio') {
  const location = useLocation()
  const usesSecrets =
    section === 'games' ||
    section === 'software' ||
    section === 'videos' ||
    section === 'music' ||
    section === 'debrid'
  const usesProviders = section === 'debrid'
  const [maintenanceOpen, setMaintenanceOpen] = useState(location.hash === '#maintenance')
  const [manualActionsOpen, setManualActionsOpen] = useState(location.hash === '#maintenance')
  useEffect(() => {
    if (location.hash === '#maintenance') {
      setMaintenanceOpen(true)
      setManualActionsOpen(true)
    }
  }, [location.hash])
  const query = useQuery({
    queryKey: ['aiosource', 'controls'],
    queryFn: ({ signal }) => api<Controls>('/aiosource/controls', { signal }),
    refetchInterval: LIVE_REFRESH_INTERVAL,
  })
  const secrets = useQuery({
    queryKey: ['secrets'],
    queryFn: ({ signal }) => api<Items<SecretInfo>>('/secrets', { signal }),
    enabled: usesSecrets,
  })
  const providers = useQuery({
    queryKey: ['providers'],
    queryFn: ({ signal }) => api<Items<ProviderSummary>>('/providers', { signal }),
    enabled: usesProviders,
  })
  const [drafts, setDrafts] = useState<Partial<Record<FormScope, Draft>>>({})
  const [feedback, setFeedback] = useState<
    Partial<Record<FormScope, { error?: unknown; saved?: boolean }>>
  >({})
  const metadata =
    section === 'debrid' || section === 'search' || section === 'stremio'
      ? undefined
      : metadataSections[section]
  const scope = section === 'stremio' ? 'debrid' : section
  const formConfig = (form: FormScope) => {
    const draft = drafts[form]
    return draft ? applyChanges(draft.base, draft.changes) : query.data?.config
  }
  const config = formConfig(scope)
  const forms = sectionForms[scope]
  const dirty = forms.some((form) => Boolean(drafts[form]))
  const automaticScope =
    section === 'games'
      ? 'games-updates'
      : section === 'software'
        ? 'software-updates'
        : section === 'books'
          ? 'books-updates'
          : section === 'music'
            ? 'music-updates'
            : section === 'identification'
              ? 'identification-updates'
              : 'videos-updates'
  const trackersDraft = drafts.trackers
  const trackersConfig = trackersDraft
    ? applyChanges(trackersDraft.base, trackersDraft.changes)
    : query.data?.config
  const save = useMutation({
    mutationFn: ({ value }: { scope: FormScope; value: Config }) =>
      api('/aiosource/config', { method: 'PUT', body: JSON.stringify(value) }),
    onMutate: () => queryClient.cancelQueries({ queryKey: ['aiosource'] }),
    onSuccess: async (_, savedForm) => {
      await queryClient.invalidateQueries({ queryKey: ['aiosource'] })
      let saved = queryClient.getQueryData<Controls>(['aiosource', 'controls'])?.config
      if (!saved || saved.revision < savedForm.value.revision + 1) {
        saved = { ...savedForm.value, revision: savedForm.value.revision + 1 }
        queryClient.setQueryData<Controls>(['aiosource', 'controls'], (current) =>
          current ? { ...current, config: saved! } : current,
        )
      }
      setDrafts((current) => {
        const next = { ...current }
        delete next[savedForm.scope]
        // Rebase other local edits after our own successful save. Keep their
        // changed fields while adopting the new revision and untouched values.
        if (saved && saved.revision === savedForm.value.revision + 1) {
          for (const key of Object.keys(next) as FormScope[]) {
            if (next[key]!.base.revision === savedForm.value.revision) {
              next[key] = { ...next[key]!, base: saved }
            }
          }
        }
        return next
      })
      setFeedback((current) => ({ ...current, [savedForm.scope]: { saved: true } }))
    },
    onError: (error, failedForm) => {
      setFeedback((current) => ({ ...current, [failedForm.scope]: { error } }))
      if (error instanceof ApiError && error.status === 409)
        void queryClient.invalidateQueries({ queryKey: ['aiosource'] })
    },
  })
  const review = useMutation({
    mutationFn: (_form: FormScope) => api<Controls>('/aiosource/controls'),
    onSuccess: async (latest, form) => {
      const effective = await commitRevisionQueryData(
        ['aiosource', 'controls'],
        latest,
        (value) => value.config.revision,
      )
      setDrafts((drafts) => {
        if (!drafts[form]) return drafts
        const next = { ...drafts }
        const merged = applyChanges(effective.config, drafts[form].changes)
        if (JSON.stringify(merged) === JSON.stringify(effective.config)) delete next[form]
        else next[form] = { ...drafts[form], base: effective.config }
        return next
      })
      clearFeedback(form)
    },
  })
  const conflict = (form: FormScope) =>
    Boolean(
      drafts[form] &&
      isRevisionConflict(
        drafts[form].base.revision,
        query.data?.config.revision,
        feedback[form]?.error,
      ),
    )
  useUnsavedChanges(
    dirty,
    metadata
      ? `${metadata.label.toLowerCase()} settings`
      : section === 'search'
        ? 'search settings'
        : 'debrid settings',
    save.isPending && forms.includes(save.variables?.scope),
  )
  useUnsavedChanges(
    Boolean(
      trackersDraft &&
      JSON.stringify(applyChanges(trackersDraft.base, trackersDraft.changes)) !==
        JSON.stringify(trackersDraft.base),
    ),
    'private source playback',
    save.isPending && save.variables?.scope === 'trackers',
  )
  const action = useMutation({
    mutationFn: (name: string) => api(`/aiosource/${name}`, { method: 'POST' }),
    onSuccess: async (_, name) => {
      const resetScope = resetScopes[name as keyof typeof resetScopes]
      if (
        resetScope ||
        name === 'sync' ||
        name === 'match' ||
        name === 'recompute-correspondences' ||
        name === 'sync-books' ||
        name === 'sync-games' ||
        name === 'sync-software' ||
        name === 'sync-music'
      ) {
        await queryClient.cancelQueries({ queryKey: ['aiosource', 'controls'], exact: true })
        queryClient.setQueryData<Controls>(['aiosource', 'controls'], (current) => {
          if (!current) return current
          if (resetScope)
            return {
              ...current,
              maintenance: {
                scope: resetScope,
                status: 'running',
                phase:
                  resetScope !== 'cache' &&
                  (current.syncing ||
                    current.matching ||
                    current.books?.running ||
                    current.games?.running ||
                    current.software?.running ||
                    current.music?.running)
                    ? 'stopping'
                    : 'resetting',
              },
            }
          if (name === 'sync-games')
            return current.games
              ? { ...current, games: { ...current.games, running: true } }
              : current
          if (name === 'sync-software')
            return current.software
              ? { ...current, software: { ...current.software, running: true } }
              : current
          if (name === 'sync-music')
            return current.music
              ? { ...current, music: { ...current.music, running: true } }
              : current
          if (name === 'sync') return { ...current, syncing: true }
          if (name === 'match' || name === 'recompute-correspondences')
            return { ...current, matching: true }
          return current.books
            ? { ...current, books: { ...current.books, running: true } }
            : current
        })
      }
      // Admission is acknowledged by the write. A slow status/statistics read
      // must not keep Stop pending or keep the reset confirmation open.
      void refreshData()
    },
  })
  const update = (form: FormScope, patch: Changes) => {
    if (!query.data) return
    clearFeedback(form)
    const base = query.data.config
    setDrafts((current) => {
      const previous = current[form]
      const changes = { ...previous?.changes, ...patch }
      if (patch.trackers) {
        changes.trackers = { ...previous?.changes.trackers }
        for (const [id, value] of Object.entries(patch.trackers)) {
          changes.trackers[id] = { ...changes.trackers[id], ...value }
        }
      }
      const draft = { base: previous?.base ?? base, changes }
      const next = { ...current }
      if (JSON.stringify(applyChanges(draft.base, changes)) === JSON.stringify(draft.base)) {
        delete next[form]
      } else {
        next[form] = draft
      }
      return next
    })
  }
  const clearFeedback = (form: FormScope) => {
    if (review.variables === form) review.reset()
    setFeedback((current) => {
      const next = { ...current }
      delete next[form]
      return next
    })
  }
  return {
    usesSecrets,
    usesProviders,
    maintenanceOpen,
    setMaintenanceOpen,
    manualActionsOpen,
    setManualActionsOpen,
    query,
    secrets,
    providers,
    drafts,
    feedback,
    metadata,
    scope,
    formConfig,
    config,
    dirty,
    automaticScope,
    trackersConfig,
    save,
    review,
    conflict,
    action,
    update,
  } as const
}
