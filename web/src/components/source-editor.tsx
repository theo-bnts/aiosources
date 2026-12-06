import {
  ArrowsLeftRightIcon,
  BracketsCurlyIcon,
  CalendarIcon,
  FingerprintIcon,
  FlowArrowIcon,
  GlobeIcon,
  RowsIcon,
  TimerIcon,
} from '@phosphor-icons/react'
import { useCallback, useEffect, useId, useMemo, useState, type ReactNode } from 'react'
import { useLocation } from 'react-router-dom'

import { CodeEditor } from '@/components/lazy-code-editor'
import { SourceEditorContext } from '@/components/source-editor-fields'
import { CollectionSettings } from '@/components/source-editor/collection-stage'
import {
  ConnectionSettings,
  IdentitySettings,
} from '@/components/source-editor/identity-connection-stage'
import {
  MappingSettings,
  PaginationSettings,
} from '@/components/source-editor/pagination-mapping-stage'
import { SourceScheduleSettings } from '@/components/source-editor/schedules-stage'
import {
  TorznabCapabilitiesErrorNotice,
  TorznabCapabilitiesProvider,
} from '@/components/torznab-capabilities'
import { InfoTip } from '@/components/ui/info-tip'
import {
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  tabsListVariants,
  tabsTriggerClassName,
} from '@/components/ui/tabs'
import { useNotification } from '@/lib/notifications'
import { parseProviderJSON, type ProviderJSON } from '@/lib/provider-json'
import { useSettingDestination } from '@/lib/settings-navigation'

const stages = [
  {
    id: 'identity',
    label: 'Identity',
    icon: FingerprintIcon,
  },
  {
    id: 'connection',
    label: 'Connection',
    icon: GlobeIcon,
  },
  {
    id: 'pagination',
    label: 'Pagination',
    icon: RowsIcon,
  },
  {
    id: 'mapping',
    label: 'Source fields',
    icon: ArrowsLeftRightIcon,
  },
  {
    id: 'collection',
    label: 'Imports',
    icon: TimerIcon,
  },
  {
    id: 'schedules',
    label: 'Schedules',
    icon: CalendarIcon,
  },
] as const

const remoteStages = stages.filter((stage) => stage.id !== 'schedules')

export function SourceEditor({
  value,
  savedValue,
  onChange,
  readOnly,
  sourceID,
  onBlockedChange,
  initialStage,
  mode: requestedMode,
  onModeChange,
  jsonActions,
  limitKiB = 128,
}: {
  value: string
  savedValue?: string
  onChange: (value: string) => void
  readOnly: boolean
  sourceID?: string
  onBlockedChange: (blocked: boolean) => void
  initialStage?: string
  mode: 'visual' | 'json'
  onModeChange: (mode: 'visual' | 'json') => void
  jsonActions?: ReactNode
  limitKiB?: number
}) {
  const document = useMemo(() => parseProviderJSON(value), [value])
  const savedDocument = useMemo(
    () => (savedValue ? parseProviderJSON(savedValue) : undefined),
    [savedValue],
  )
  const sourceStages = document.getIn(['http', 'catalog']) === true ? remoteStages : stages
  const mode = document.errors.length ? 'json' : requestedMode
  const [selectedIndex, setSelected] = useState(() =>
    Math.max(
      0,
      stages.findIndex((stage) => stage.id === initialStage),
    ),
  )
  const selected = Math.min(selectedIndex, sourceStages.length - 1)
  useEffect(() => {
    if (!initialStage) return
    const index = sourceStages.findIndex((stage) => stage.id === initialStage)
    if (index >= 0) setSelected(index)
  }, [initialStage])
  useEffect(() => {
    setSelected((previous) => Math.min(previous, sourceStages.length - 1))
  }, [sourceStages.length])
  const [editError, setEditError] = useState('')
  const [drafts, setDrafts] = useState<Set<string>>(() => new Set())
  const destination = useSettingDestination()
  const location = useLocation()
  const notify = useNotification()
  useEffect(() => {
    if (destination?.entity !== 'source') return
    const stage = sourceStages.findIndex((stage) => stage.id === destination.stage)
    if (stage < 0) return
    if (drafts.size > 0 || document.errors.length > 0) {
      if (location.state?.resetSourceEditor) return
      notify({
        message: 'Finish or discard the pending field draft before opening another source stage.',
        warning: true,
      })
      return
    }
    setSelected(stage)
    onModeChange('visual')
    // Run once per requested destination; normal stage clicks keep their behavior.
  }, [destination, location.key])
  const id = useId()
  const reportDraft = useCallback((key: string, invalid: boolean) => {
    setDrafts((previous) => {
      if (previous.has(key) === invalid) return previous
      const next = new Set(previous)
      if (invalid) next.add(key)
      else next.delete(key)
      return next
    })
  }, [])
  useEffect(() => {
    onBlockedChange(drafts.size > 0 || Boolean(editError))
  }, [drafts, editError, onBlockedChange])
  const change = useCallback(
    (edit: (document: ProviderJSON) => void) => {
      if (readOnly) return
      try {
        const next = parseProviderJSON(value)
        edit(next)
        onChange(next.toString())
        setEditError('')
      } catch {
        setEditError(
          'This field cannot be changed safely. Repair its containing value in the JSON definition.',
        )
      }
    },
    [value, onChange, readOnly],
  )
  const text = (path: string[], fallback: string) => {
    const entry = document.getIn(path)
    return typeof entry === 'string' && entry ? entry : fallback
  }
  let endpoint = 'No endpoint configured'
  try {
    endpoint = new URL(text(['url'], '')).hostname
  } catch {
    /* Invalid endpoints remain editable. */
  }
  const summaries = [
    `${text(['adapter'], 'Choose adapter')} · ${document.get('enabled') === true ? 'enabled' : 'disabled'}`,
    `${text(['http', 'method'], 'GET')} · ${endpoint}`,
    document.get('adapter') === 'html' && !document.getIn(['pagination', 'size_param'])
      ? text(['pagination', 'type'], 'next')
      : `${text(['pagination', 'type'], document.get('adapter') === 'html' ? 'next' : 'none')} · ${document.rawIn(['page_size']) || 'default'} records`,
    document.get('adapter') === 'html'
      ? `${document.keysIn(['html', 'fields']).length} listing fields · CSS selectors`
      : `${document.keysIn(['mapping', 'fields']).length} fields · ${text(['http', 'items_path'], 'root items')}`,
    `${text(['request_interval'], '1s')} between requests`,
    text(['schedule', 'every'], text(['schedule', 'cron'], 'Manual only')),
  ]
  const current = sourceStages[selected]
  const jumpToStage = useCallback(
    (stageID: 'identity' | 'connection' | 'pagination') => {
      if (drafts.size > 0 || document.errors.length > 0) return
      const index = sourceStages.findIndex((stage) => stage.id === stageID)
      if (index >= 0) {
        setSelected(index)
        onModeChange('visual')
      }
    },
    [drafts.size, document.errors.length, sourceStages, onModeChange],
  )
  const editorContext = useMemo(
    () => ({ document, savedDocument, change, reportDraft, readOnly }),
    [document, savedDocument, change, reportDraft, readOnly],
  )
  return (
    <SourceEditorContext.Provider value={editorContext}>
      <TorznabCapabilitiesProvider
        rawJSON={value}
        sourceID={sourceID}
        blocked={drafts.size > 0 || Boolean(editError) || document.errors.length > 0}
        onJumpToStage={jumpToStage}
      >
        <div
          data-settings-editor="source"
          data-settings-draft={
            drafts.size > 0 || Boolean(editError) || document.errors.length > 0 || undefined
          }
          className="space-y-4"
        >
          <div className="flex min-w-0 flex-wrap items-center gap-3">
            <div className="min-w-[180px] max-w-full flex-1 touch-pan-x overflow-x-auto overflow-y-hidden">
              <div
                data-slot="tabs-list"
                data-variant="default"
                className={tabsListVariants({ variant: 'default' })}
                role="group"
                aria-label="Definition editor mode"
              >
                <button
                  type="button"
                  data-slot="tabs-trigger"
                  data-state={mode === 'visual' ? 'active' : 'inactive'}
                  aria-pressed={mode === 'visual'}
                  disabled={document.errors.length > 0 || drafts.size > 0}
                  className={tabsTriggerClassName}
                  onClick={() => onModeChange('visual')}
                >
                  <FlowArrowIcon aria-hidden="true" />
                  Visual stages
                </button>
                <button
                  type="button"
                  data-slot="tabs-trigger"
                  data-state={mode === 'json' ? 'active' : 'inactive'}
                  aria-pressed={mode === 'json'}
                  disabled={drafts.size > 0}
                  className={tabsTriggerClassName}
                  onClick={() => onModeChange('json')}
                >
                  <BracketsCurlyIcon aria-hidden="true" />
                  JSON
                </button>
              </div>
            </div>
            {mode === 'json' && jsonActions && (
              <div className="flex shrink-0 flex-wrap gap-2">{jsonActions}</div>
            )}
          </div>
          {drafts.size > 0 && (
            <p className="notice notice-warning" role="status">
              Finish or discard the pending field draft before switching stages, validating,
              importing or saving.
            </p>
          )}
          {editError && (
            <p className="notice notice-error" role="alert">
              {editError}
            </p>
          )}
          {document.errors.length > 0 && (sourceID || value.trim() !== '') && (
            <div className="notice notice-error" role="alert">
              <p className="font-medium">Repair the JSON to enable visual editing and saving.</p>
              <ul className="mt-2 list-inside list-disc">
                {document.errors.map((error, index) => (
                  <li key={`${error}-${index}`}>{error}</li>
                ))}
              </ul>
            </div>
          )}
          {mode === 'json' || document.errors.length > 0 ? (
            <CodeEditor
              value={value}
              onChange={(next) => {
                setEditError('')
                onChange(next)
              }}
              label="Source JSON definition"
              placeholder={'{\n  "version": 1,\n  "id": "archive-main"\n}'}
              help={
                <>
                  Strict JSON object · no comments, duplicate keys or trailing commas · {limitKiB}{' '}
                  KiB maximum. Untouched numeric values retain their exact representation.
                </>
              }
              height="620px"
              readOnly={readOnly}
            />
          ) : (
            <>
              <TorznabCapabilitiesErrorNotice currentStage={current.id} />
              <Tabs
                value={current.id}
                onValueChange={(value) => {
                  if (drafts.size === 0)
                    setSelected(sourceStages.findIndex((stage) => stage.id === value))
                }}
                className="min-w-0 gap-4"
              >
                <TabsList aria-label="Source configuration stages">
                  {sourceStages.map((stage, index) => {
                    const Icon = stage.icon
                    return (
                      <TabsTrigger
                        key={stage.id}
                        value={stage.id}
                        id={`${id}-${stage.id}`}
                        aria-controls={`${id}-panel`}
                        disabled={drafts.size > 0 && selected !== index}
                      >
                        <Icon aria-hidden="true" />
                        {stage.label}
                      </TabsTrigger>
                    )
                  })}
                </TabsList>
                <TabsContent
                  value={current.id}
                  id={`${id}-panel`}
                  aria-labelledby={`${id}-${current.id}`}
                  className="section-card min-w-0 p-4 sm:p-6"
                >
                  <div className="mb-5 flex items-center gap-2 text-xs text-muted-foreground">
                    <span className="mono">
                      {String(selected + 1).padStart(2, '0')} /{' '}
                      {String(sourceStages.length).padStart(2, '0')}
                    </span>
                    <InfoTip label={`${current.label} stage`}>{summaries[selected]}</InfoTip>
                  </div>
                  <fieldset disabled={readOnly} className="min-w-0 space-y-7 disabled:opacity-60">
                    <legend className="sr-only">{current.label} settings</legend>
                    {selected === 0 && <IdentitySettings sourceID={sourceID} />}
                    {selected === 1 && <ConnectionSettings />}
                    {selected === 2 && <PaginationSettings />}
                    {selected === 3 && <MappingSettings />}
                    {selected === 4 && <CollectionSettings />}
                    {selected === 5 && <SourceScheduleSettings />}
                  </fieldset>
                </TabsContent>
              </Tabs>
            </>
          )}
        </div>
      </TorznabCapabilitiesProvider>
    </SourceEditorContext.Provider>
  )
}
