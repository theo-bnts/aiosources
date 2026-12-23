import { QUERY_KEYS } from '@/lib/query-keys'
import {
  ArrowLeftIcon,
  ArrowRightIcon,
  CaretDownIcon,
  MagnifyingGlassIcon,
  PlusIcon,
} from '@phosphor-icons/react'

import { useEffect, useId, useMemo, useRef, useState, type RefObject } from 'react'
import { useLocation, useNavigate } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { useMediaQuery } from '@/lib/use-media-query'

import { api } from '@/lib/api'
import { catalogEntitiesKey } from '@/features/connections/lib/catalog-types'
import { randomID } from '@/lib/random-id'
import { useDiscardChanges } from '@/lib/unsaved-changes'
import {
  createSettingsIndex,
  normalizeSettingQuery,
  searchSettings,
  settingURL,
  visibleSettings,
  type Setting,
  type SettingsEntity,
  type SettingsVisibility,
} from '@/features/settings/lib/settings-catalog'
import { fetchProviders } from '@/lib/use-shared-queries'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { ErrorNotice, Loading } from '@/components/common'

type Entity = { id: string; name: string; adapter?: string }
type SearchRow =
  | { kind: 'entity'; id: string; label: string; group: string }
  | { kind: 'setting'; id: string; label: string; group: string; setting: Setting }
const entityNames: Record<SettingsEntity, [string, string]> = {
  source: ['source', 'Add source'],
  remote: ['remote catalog', 'Add remote catalog'],
  stremio: ['Stremio access', 'Create access'],
  torznab: ['Torznab access', 'Create access'],
  share: ['shared catalog', 'Create share'],
  proxy: ['proxy', 'Add proxy'],
  tracker: ['source', ''],
  'source-route': ['source', ''],
}
async function loadEntities(entity: SettingsEntity, signal: AbortSignal): Promise<Entity[]> {
  if (['source', 'tracker', 'source-route'].includes(entity)) {
    const result = await fetchProviders(signal)
    return (result.items ?? []).filter((source) => !source.remote_catalog || entity !== 'source')
  }
  if (entity === 'proxy') {
    const result = await api<{ proxies: Entity[] }>('/settings/network', { signal })
    return result.proxies
  }
  const endpoint = {
    remote: '/remotes',
    stremio: '/stremio/connections',
    torznab: '/torznab/endpoints',
    share: '/shares',
  }[entity as 'remote' | 'stremio' | 'torznab' | 'share']
  const result = await api<{ items: Entity[] }>(endpoint, { signal })
  return result.items ?? []
}

function isApplePlatform(): boolean {
  if (typeof navigator === 'undefined') return false
  const platform =
    (navigator as Navigator & { userAgentData?: { platform?: string } }).userAgentData?.platform ||
    navigator.platform ||
    navigator.userAgent
  return /mac|iphone|ipad|ipod/i.test(platform)
}

export function SettingsSearchTrigger({
  onClick,
  ref,
}: {
  onClick: () => void
  ref?: RefObject<HTMLButtonElement | null>
}) {
  const hasKeyboard = useMediaQuery('(hover: hover) and (pointer: fine)', false)
  const shortcut = isApplePlatform() ? '⌘ K' : 'Ctrl K'
  return (
    <Button
      ref={ref}
      data-input-like
      variant="outline"
      className="w-full min-w-0 justify-start gap-2 rounded-2xl bg-black/28 px-3 text-base font-normal text-muted-foreground hover:bg-black/42 md:text-sm"
      onClick={onClick}
      aria-label="Search settings"
      aria-haspopup="dialog"
    >
      <MagnifyingGlassIcon className="shrink-0" aria-hidden="true" />
      <span className="truncate">Search…</span>
      {hasKeyboard && (
        <kbd
          className="ml-auto shrink-0 rounded-xs bg-white/[0.07] px-1.5 py-0.5 text-xs"
          aria-hidden="true"
        >
          {shortcut}
        </kbd>
      )}
    </Button>
  )
}

export function SettingsSearch({
  visibility,
  trusted = false,
  open: controlledOpen,
  onOpenChange,
  hideTrigger = false,
  returnFocusRef,
}: {
  visibility: SettingsVisibility
  trusted?: boolean
  open?: boolean
  onOpenChange?: (open: boolean) => void
  hideTrigger?: boolean
  returnFocusRef?: RefObject<HTMLButtonElement | null>
}) {
  const [uncontrolledOpen, setUncontrolledOpen] = useState(false)
  const open = controlledOpen ?? uncontrolledOpen
  const setOpen = (next: boolean) => {
    if (controlledOpen === undefined) setUncontrolledOpen(next)
    onOpenChange?.(next)
  }
  const setOpenRef = useRef(setOpen)
  setOpenRef.current = setOpen
  const [query, setQuery] = useState('')
  const [selected, setSelected] = useState<Setting | null>(null)
  const previousQuery = useRef('')
  const [active, setActive] = useState(0)
  const [shown, setShown] = useState(50)
  const input = useRef<HTMLInputElement>(null)
  const trigger = useRef<HTMLButtonElement>(null)
  const results = useRef<HTMLDivElement>(null)
  const keyboardSelection = useRef(false)
  const navigating = useRef(false)
  const navigate = useNavigate()
  const location = useLocation()
  const discard = useDiscardChanges('all')
  const id = useId()
  // Only static labels enter the index, and indexing is deferred until the
  // search dialog is opened so normal page mounts avoid indexing work.
  const index = useMemo(
    () => (open ? createSettingsIndex(visibleSettings(visibility)) : []),
    [
      open,
      visibility.admin,
      visibility.debrid,
      visibility.trending,
      visibility.search,
      visibility.stremio,
      visibility.torznab,
      visibility.catalog,
      catalogEntitiesKey(visibility.catalogEntities),
      visibility.sources,
      visibility.announces,
      visibility.services?.join(','),
      trusted,
    ],
  )
  const matches = useMemo(() => (open ? searchSettings(index, query) : []), [open, index, query])
  const entities = useQuery({
    queryKey: [...QUERY_KEYS.settingsSearchEntities, selected?.entity],
    enabled: open && visibility.admin && Boolean(selected?.entity),
    queryFn: ({ signal }) => loadEntities(selected!.entity!, signal),
    staleTime: 0,
    gcTime: 0,
  })
  const choices = (entities.data ?? []).filter(
    (entity) =>
      (!selected?.adapters || (entity.adapter && selected.adapters.includes(entity.adapter))) &&
      normalizeSettingQuery(`${entity.name ?? ''} ${entity.id}`).includes(
        normalizeSettingQuery(query),
      ),
  )
  const rows: SearchRow[] = selected
    ? choices.map((entity) => ({
        kind: 'entity',
        id: entity.id,
        label: entity.name || entity.id,
        group: selected.group,
      }))
    : matches.map((setting) => ({
        kind: 'setting',
        id: setting.id,
        label: setting.title,
        group: setting.group,
        setting,
      }))
  const visible = rows.slice(0, shown)
  const canCreate =
    Boolean(selected?.entity && entityNames[selected.entity][1]) &&
    !entities.isPending &&
    !entities.isError &&
    !selected?.adapters
  const count = visible.length + (canCreate ? 1 : 0)
  useEffect(() => {
    if (!open) return
    navigating.current = false
    setQuery('')
    setSelected(null)
    setActive(0)
    setShown(50)
    const frame = requestAnimationFrame(() => input.current?.focus())
    return () => cancelAnimationFrame(frame)
  }, [open])
  function show() {
    setOpen(true)
  }
  useEffect(() => {
    const keyboard = (event: KeyboardEvent) => {
      if (
        (event.ctrlKey || event.metaKey) &&
        event.key.toLowerCase() === 'k' &&
        !event.altKey &&
        !event.repeat
      ) {
        event.preventDefault()
        event.stopPropagation()
        setOpenRef.current(true)
      }
    }
    window.addEventListener('keydown', keyboard, true)
    return () => window.removeEventListener('keydown', keyboard, true)
  }, [])
  useEffect(() => {
    if (open) {
      navigating.current = true
      setOpen(false)
    }
    // Navigation, session changes and the Back button close stale search results.
  }, [location.key, visibility.admin])
  useEffect(() => {
    if (!open || !keyboardSelection.current) return
    document.getElementById(`${id}-result-${active}`)?.scrollIntoView({ block: 'nearest' })
  }, [active, open, id])
  useEffect(() => {
    if (results.current) results.current.scrollTop = 0
  }, [query, selected])
  function go(setting: Setting, entity?: string, create = false) {
    let target =
      setting.public === 'interface'
        ? `${location.pathname}${location.search}${settingURL(setting).slice(1)}`
        : settingURL(setting, entity, create)
    if (trusted) target = target.replace(/^\/public(?=\/|#|\?|$)/, '/trusted')
    const resetSourceEditor =
      setting.entity === 'source' &&
      Boolean(document.querySelector('[data-settings-editor="source"][data-settings-draft="true"]'))
    const proceed = () => {
      navigating.current = true
      setOpen(false)
      const samePage = new URL(target, window.location.origin).pathname === location.pathname
      navigate(target, {
        state: {
          ...(samePage ? location.state : undefined),
          settingsNavigation: true,
          settingsNavigationId: randomID(),
          resetSourceEditor,
        },
      })
    }
    // Source drafts can explicitly reset on the same route. Connection editor
    // changes, including browser history, use the shared navigation guard.
    if (
      resetSourceEditor &&
      location.pathname === new URL(target, window.location.origin).pathname
    ) {
      // Return to the underlying editor if the user chooses Keep editing.
      navigating.current = true
      setOpen(false)
      discard(proceed)
    } else proceed()
  }
  function choose(index: number) {
    if (selected) {
      const entity = visible[index]
      if (index === visible.length && canCreate) go(selected, 'new', true)
      else if (entity) go(selected, entity.id)
    } else {
      const setting = matches[index]
      if (!setting) return
      if (setting.entity) {
        previousQuery.current = query
        setSelected(setting)
        setQuery('')
        setActive(0)
        setShown(50)
        input.current?.focus()
      } else go(setting)
    }
  }
  const hasQuery = Boolean(normalizeSettingQuery(query))
  const showResults = Boolean(selected || hasQuery)
  const activeID = count ? `${id}-result-${Math.min(active, count - 1)}` : undefined
  return (
    <>
      {!hideTrigger && <SettingsSearchTrigger ref={trigger} onClick={show} />}
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent
          data-settings-search
          aria-describedby={selected ? `${id}-description` : undefined}
          className="max-h-[calc(100dvh-2rem)] grid-rows-[auto_auto_minmax(0,1fr)_auto] gap-0 overflow-hidden p-0 sm:max-w-2xl"
          onOpenAutoFocus={(event) => {
            event.preventDefault()
            input.current?.focus()
          }}
          onCloseAutoFocus={(event) => {
            event.preventDefault()
            if (!navigating.current)
              (returnFocusRef?.current ?? trigger.current)?.focus({ preventScroll: true })
          }}
        >
          <DialogHeader className="px-5 pt-5 pr-12 pb-4">
            <DialogTitle>
              {selected ? `Choose ${entityNames[selected.entity!][0]}` : 'Search settings'}
            </DialogTitle>
            {selected && (
              <DialogDescription id={`${id}-description`}>{selected.title}</DialogDescription>
            )}
          </DialogHeader>
          <div className="flex items-center gap-2 border-t border-white/[0.06] px-4 py-3">
            {selected ? (
              <Button
                size="icon"
                variant="ghost"
                aria-label="Back to settings results"
                onClick={() => {
                  setSelected(null)
                  setQuery(previousQuery.current)
                  setActive(0)
                  input.current?.focus()
                }}
              >
                <ArrowLeftIcon aria-hidden="true" />
              </Button>
            ) : (
              <MagnifyingGlassIcon className="shrink-0 text-muted-foreground" aria-hidden="true" />
            )}
            <Input
              ref={input}
              aria-describedby={`${id}-keyboard-help`}
              className="min-w-0 border-0 bg-transparent shadow-none focus-visible:ring-0"
              role="combobox"
              aria-label={selected ? `Find ${entityNames[selected.entity!][0]}` : 'Find a setting'}
              aria-expanded={showResults}
              aria-autocomplete="list"
              aria-controls={`${id}-results`}
              aria-activedescendant={activeID}
              placeholder={
                selected ? 'Filter by name…' : 'Search settings, e.g. cache, timeout, language…'
              }
              autoComplete="off"
              autoCapitalize="off"
              spellCheck={false}
              maxLength={160}
              value={query}
              onChange={(event) => {
                setQuery(event.target.value)
                setActive(0)
                setShown(50)
              }}
              onKeyDown={(event) => {
                if (event.nativeEvent.isComposing) return
                if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
                  event.preventDefault()
                  keyboardSelection.current = true
                  setActive((current) =>
                    count ? (current + (event.key === 'ArrowDown' ? 1 : count - 1)) % count : 0,
                  )
                } else if (event.key === 'Enter') {
                  event.preventDefault()
                  choose(Math.min(active, count - 1))
                }
              }}
            />
            <span id={`${id}-keyboard-help`} className="sr-only">
              Use the up and down arrow keys and Enter to choose a result.
            </span>
          </div>
          <div
            ref={results}
            className={
              showResults
                ? 'max-h-[55dvh] min-h-0 overflow-y-auto overscroll-contain border-t border-white/[0.06] p-2'
                : 'min-h-0 overflow-hidden p-0'
            }
          >
            {selected && (
              <>
                <ErrorNotice error={entities.error} retry={() => void entities.refetch()} />
                {entities.isPending && <Loading label="Loading available configurations" />}
              </>
            )}
            <div
              role="listbox"
              id={`${id}-results`}
              aria-label={selected ? 'Configurations' : 'Settings results'}
            >
              {visible.map((row, index) => (
                <button
                  type="button"
                  role="option"
                  id={`${id}-result-${index}`}
                  key={row.id}
                  aria-selected={active === index}
                  tabIndex={-1}
                  className={`flex min-h-(--control-height) w-full min-w-0 items-center gap-3 rounded-[10px] px-3 py-3 text-left text-base md:text-sm ${active === index ? 'bg-white/[0.09] text-accent-foreground' : 'hover:bg-white/[0.05]'}`}
                  onPointerMove={(event) => {
                    if (event.pointerType === 'mouse') {
                      keyboardSelection.current = false
                      setActive(index)
                    }
                  }}
                  onMouseDown={(event) => event.preventDefault()}
                  onClick={() => choose(index)}
                >
                  <span className="min-w-0 flex-1">
                    <span className="block break-words font-medium">{row.label}</span>
                    <span className="mt-1 block break-words text-xs text-muted-foreground">
                      {row.group}
                    </span>
                  </span>
                  <ArrowRightIcon
                    aria-hidden="true"
                    className="size-4 shrink-0 text-muted-foreground"
                  />
                </button>
              ))}
              {canCreate && (
                <button
                  type="button"
                  role="option"
                  id={`${id}-result-${visible.length}`}
                  aria-selected={active === visible.length}
                  tabIndex={-1}
                  className={`flex min-h-(--control-height) w-full items-center gap-2 rounded-[10px] px-3 py-2 text-left text-base font-medium md:text-sm ${active === visible.length ? 'bg-white/[0.09]' : 'hover:bg-white/[0.05]'}`}
                  onMouseDown={(event) => event.preventDefault()}
                  onPointerMove={(event) => {
                    if (event.pointerType === 'mouse') {
                      keyboardSelection.current = false
                      setActive(visible.length)
                    }
                  }}
                  onClick={() => choose(visible.length)}
                >
                  <PlusIcon aria-hidden="true" className="size-4 shrink-0" />
                  {entityNames[selected!.entity!][1]}…
                </button>
              )}
            </div>
            {!visible.length &&
              (selected
                ? !entities.isPending && !entities.isError
                : Boolean(normalizeSettingQuery(query))) && (
                <p role="status" className="p-4 text-sm text-muted-foreground">
                  {selected
                    ? 'No matching configurations.'
                    : 'No settings match. Try a shorter name or another keyword.'}
                </p>
              )}
            {rows.length > shown && (
              <Button
                className="mt-2 w-full"
                variant="ghost"
                onClick={() => setShown((value) => value + 50)}
              >
                <CaretDownIcon aria-hidden="true" />
                Show more results
              </Button>
            )}
          </div>
          <p
            role="status"
            aria-live="polite"
            className="border-t border-white/[0.06] px-5 py-3 text-xs text-muted-foreground"
          >
            {selected
              ? `${choices.length} configuration${choices.length === 1 ? '' : 's'}`
              : hasQuery
                ? `${matches.length} setting${matches.length === 1 ? '' : 's'}`
                : `Type to search ${index.length} settings`}
            {showResults && rows.length > shown ? ` · ${shown} shown` : ''}
          </p>
        </DialogContent>
      </Dialog>
    </>
  )
}
