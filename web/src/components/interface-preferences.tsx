import { useEffect, useRef, useState, type RefObject } from 'react'
import { useLocation } from 'react-router-dom'
import { highlightSetting, useSettingDestination } from '@/lib/settings-navigation'
import { GearSixIcon, ShuffleIcon } from '@phosphor-icons/react'
import { accentPresets } from '@/lib/accent-colors'
import {
  rerollRandomAccentColor,
  saveBrowserPreferences,
  useActiveAccentPreset,
  useBrowserPreferences,
  type BrowserPreferences,
} from '@/lib/browser-preferences'
import { AutomaticSeeders } from '@/components/automatic-seeders'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from '@/components/ui/dialog'

export function InterfacePreferencesTrigger({
  active = false,
  onClick,
  className,
  ref,
}: {
  active?: boolean
  onClick?: () => void
  className?: string
  ref?: RefObject<HTMLButtonElement | null>
}) {
  return (
    <Button
      ref={ref}
      variant="outline"
      size="icon"
      onClick={onClick}
      data-active={active ? 'true' : undefined}
      aria-expanded={active}
      className={`rounded-2xl ${active ? 'bg-primary/13 text-primary hover:bg-primary/20 hover:text-primary' : 'bg-black/25 hover:bg-white/10'} ${className ?? ''}`}
      aria-label="Interface preferences"
      title="Interface preferences"
    >
      <GearSixIcon aria-hidden="true" />
    </Button>
  )
}

export function InterfacePreferences({
  open: controlledOpen,
  onOpenChange,
  hideTrigger = false,
  returnFocusRef,
}: {
  open?: boolean
  onOpenChange?: (open: boolean) => void
  hideTrigger?: boolean
  returnFocusRef?: RefObject<HTMLButtonElement | null>
} = {}) {
  const preferences = useBrowserPreferences()
  const activeAccent = useActiveAccentPreset()
  const setting = useSettingDestination()
  const location = useLocation()
  const [uncontrolledOpen, setUncontrolledOpen] = useState(false)
  const open = controlledOpen ?? uncontrolledOpen
  const setOpen = (next: boolean) => {
    if (controlledOpen === undefined) setUncontrolledOpen(next)
    onOpenChange?.(next)
  }
  const title = useRef<HTMLHeadingElement>(null)
  useEffect(() => {
    if (setting?.public !== 'interface') return
    setOpen(true)
    let cleanup: (() => void) | undefined
    let frame = requestAnimationFrame(() => {
      frame = requestAnimationFrame(() => {
        const control = document.getElementById(setting.control!)
        if (control) cleanup = highlightSetting(control)
      })
    })
    return () => {
      cancelAnimationFrame(frame)
      cleanup?.()
    }
  }, [setting, location.key])
  function change<K extends keyof BrowserPreferences>(key: K, value: BrowserPreferences[K]) {
    saveBrowserPreferences({ ...preferences, [key]: value })
  }
  const randomSelected = preferences.accentColor === 'random'
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      {!hideTrigger && (
        <DialogTrigger asChild>
          <Button
            variant="outline"
            size="icon"
            className="rounded-2xl bg-black/25 hover:bg-white/10"
            aria-label="Interface preferences"
            title="Interface preferences"
          >
            <GearSixIcon aria-hidden="true" />
          </Button>
        </DialogTrigger>
      )}
      <DialogContent
        aria-describedby={undefined}
        onOpenAutoFocus={(event) => {
          event.preventDefault()
          title.current?.focus({ preventScroll: true })
        }}
        onCloseAutoFocus={
          hideTrigger && returnFocusRef
            ? (event) => {
                event.preventDefault()
                returnFocusRef.current?.focus({ preventScroll: true })
              }
            : undefined
        }
      >
        <DialogHeader>
          <DialogTitle ref={title} tabIndex={-1} className="outline-none">
            Interface preferences
          </DialogTitle>
        </DialogHeader>
        <div className="form-grid">
          <div className="field">
            <Label htmlFor="interface-page-size">Rows per page</Label>
            <select
              id="interface-page-size"
              className="native-select w-full"
              value={preferences.pageSize}
              onChange={(event) =>
                change('pageSize', Number(event.target.value) as BrowserPreferences['pageSize'])
              }
            >
              {[25, 50, 100].map((size) => (
                <option key={size} value={size}>
                  {size}
                </option>
              ))}
            </select>
          </div>
          <div className="field">
            <Label
              htmlFor="interface-refresh"
              help="Reduced activity refreshes lists and progress three times less often. Server schedules and background work are unchanged."
            >
              Automatic refresh
            </Label>
            <select
              id="interface-refresh"
              className="native-select w-full"
              value={preferences.refresh}
              onChange={(event) =>
                change('refresh', event.target.value as BrowserPreferences['refresh'])
              }
            >
              <option value="normal">Normal</option>
              <option value="reduced">Reduced activity</option>
            </select>
          </div>
          <div className="field">
            <Label htmlFor="interface-date-format">Date format</Label>
            <select
              id="interface-date-format"
              className="native-select w-full"
              value={preferences.dateFormat}
              onChange={(event) =>
                change('dateFormat', event.target.value as BrowserPreferences['dateFormat'])
              }
            >
              <option value="browser">Browser language</option>
              <option value="english">English (UK)</option>
            </select>
          </div>
          <div className="field">
            <Label htmlFor="interface-time-zone">Time zone</Label>
            <select
              id="interface-time-zone"
              className="native-select w-full"
              value={preferences.timeZone}
              onChange={(event) =>
                change('timeZone', event.target.value as BrowserPreferences['timeZone'])
              }
            >
              <option value="browser">Browser time zone</option>
              <option value="utc">UTC</option>
            </select>
          </div>
          <AutomaticSeeders id="interface-automatic-seeders" />
          <div className="min-w-0 space-y-2.5 sm:col-span-2">
            <div className="flex items-center justify-between gap-2">
              <span id="interface-accent-color-label" className="text-sm leading-none font-medium">
                Accent color
              </span>
              <span className="text-xs text-muted-foreground">
                {randomSelected ? `Random · ${activeAccent.label}` : activeAccent.label}
              </span>
            </div>
            <div
              id="interface-accent-color"
              role="radiogroup"
              aria-labelledby="interface-accent-color-label"
              className="grid grid-cols-2 gap-2"
            >
              {accentPresets.map((preset) => {
                const selected = !randomSelected && preferences.accentColor === preset.id
                return (
                  <button
                    key={preset.id}
                    type="button"
                    role="radio"
                    aria-checked={selected}
                    onClick={() => change('accentColor', preset.id)}
                    className={`flex min-h-(--control-height) items-center gap-2.5 rounded-2xl px-3 py-2 text-left text-sm transition-colors outline-none focus-visible:ring-[2px] focus-visible:ring-ring/60 ${
                      selected
                        ? 'bg-primary/14 font-medium text-foreground ring-[1.5px] ring-inset ring-primary'
                        : 'bg-black/28 text-foreground/90 hover:bg-white/[0.08]'
                    }`}
                  >
                    <span
                      aria-hidden="true"
                      className="size-4 shrink-0 rounded-full shadow-xs"
                      style={{ backgroundColor: preset.primary }}
                    />
                    <span className="min-w-0 truncate">{preset.label}</span>
                  </button>
                )
              })}
              <button
                type="button"
                role="radio"
                aria-checked={randomSelected}
                onClick={() => rerollRandomAccentColor()}
                title={
                  randomSelected
                    ? `Random (${activeAccent.label}) — click again to pick another`
                    : 'Pick a random preset on each visit'
                }
                className={`flex min-h-(--control-height) items-center gap-2.5 rounded-2xl px-3 py-2 text-left text-sm transition-colors outline-none focus-visible:ring-[2px] focus-visible:ring-ring/60 ${
                  randomSelected
                    ? 'bg-primary/14 font-medium text-foreground ring-[1.5px] ring-inset ring-primary'
                    : 'bg-black/28 text-foreground/90 hover:bg-white/[0.08]'
                }`}
              >
                <span
                  aria-hidden="true"
                  className="flex size-4 shrink-0 items-center justify-center rounded-full text-black"
                  style={{
                    background:
                      'conic-gradient(#b2d3f0, #f2bfa0, #efe0a3, #f0bccb, #cbbbf2, #f0b3a8, #87cabc, #b2d3f0)',
                  }}
                >
                  <ShuffleIcon size={11} aria-hidden="true" />
                </span>
                <span className="min-w-0 truncate">Random</span>
              </button>
            </div>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  )
}
