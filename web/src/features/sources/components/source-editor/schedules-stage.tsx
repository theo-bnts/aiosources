import { TrashIcon } from '@phosphor-icons/react'
import { useCallback, useEffect, useId, useState } from 'react'

import { modeLabels } from '@/lib/format'

import { Button } from '@/components/ui/button'
import {
  DurationSelect,
  ScheduleTimingFields,
} from '@/features/sources/components/source-editor/schedule-fields'
import { timingMode, type TimingMode } from '@/features/sources/lib/schedule-input'
import { Switch } from '@/components/ui/switch'
import { MultiSelect } from '@/components/ui/multi-select'
import { metadataIdentificationOptions } from '@/features/sources/lib/metadata-filters'
import { Label } from '@/components/ui/label'
import {
  BooleanField,
  FieldGrid,
  FieldSection,
  JSONField,
  OptionalSection,
  SelectField,
  StringArrayField,
  useSourceEditor,
} from '@/features/sources/components/source-editor/source-editor-fields'
import { supportsMetadata } from '@/features/sources/lib/collection-types'
import type { Provider } from '@/lib/types'
import { isConfiguredPath } from './helpers'

export function SourceScheduleSettings() {
  const { document, savedDocument, change, reportDraft } = useSourceEditor()
  const id = useId()
  const text = (key: string) => {
    const value = document.getIn(['schedule', key])
    return typeof value === 'string' ? value : ''
  }
  const every = text('every'),
    cron = text('cron'),
    fullEvery = text('full_every')
  // The choice made here holds until another saved definition is loaded.
  const [selected, setSelected] = useState<{ timing: TimingMode; saved: unknown } | null>(null)
  const timing =
    selected && selected.saved === savedDocument ? selected.timing : timingMode(every, cron)
  const configured = Boolean(every || cron)
  const storedEnabled = document.getIn(['schedule', 'enabled'])
  const enabled = typeof storedEnabled === 'boolean' ? storedEnabled : configured
  const mode = text('mode') || 'incremental'
  const metadataSupported = supportsMetadata(document.getIn([]) as Partial<Provider>)
  const hasMetadataFilters = isConfiguredPath(document, ['schedule', 'metadata_filters'])
  const rawStatuses = document.getIn(['schedule', 'metadata_filters', 'identification_statuses'])
  const selectedStatuses = Array.isArray(rawStatuses)
    ? rawStatuses.filter((item): item is string => typeof item === 'string')
    : []
  const invalidPolicy =
    (mode === 'metadata' && !metadataSupported) ||
    Boolean(fullEvery && (mode !== 'incremental' || timing === 'manual')) ||
    Boolean(hasMetadataFilters && mode !== 'metadata')
  const reportTiming = useCallback(
    (invalid: boolean) => reportDraft(id + '-timing', invalid),
    [id, reportDraft],
  )
  useEffect(() => {
    reportDraft(id + '-policy', invalidPolicy)
    return () => reportDraft(id + '-policy', false)
  }, [id, invalidPolicy, reportDraft])
  return (
    <>
      <FieldSection
        title="Automatic imports"
        description="These settings are saved with this source. Both the source and its schedule must be enabled. The server runs imports even when this page is closed. A started import takes new settings from its next page: it continues, or starts over when the address, filters or fields change. Missed ticks do not create catch-up bursts."
      >
        <div className="flex items-center justify-between gap-4 rounded-2xl bg-white/[0.035] p-3.5">
          <div>
            <Label
              htmlFor={id}
              help={<> Disabling keeps the frequency and does not stop an existing run. </>}
            >
              Schedule enabled
            </Label>
          </div>
          <Switch
            id={id}
            checked={enabled}
            onCheckedChange={(value) =>
              change((next) => next.setIn(['schedule', 'enabled'], value))
            }
          />
        </div>
        <ScheduleTimingFields
          timing={timing}
          every={every}
          cron={cron}
          timezone={text('timezone')}
          onValidityChange={reportTiming}
          onChange={(patch) => {
            setSelected({ timing: patch.timing ?? timing, saved: savedDocument })
            change((next) => {
              for (const key of ['every', 'cron', 'timezone'] as const) {
                const value = patch[key]
                if (value !== undefined)
                  value ? next.setIn(['schedule', key], value) : next.deleteIn(['schedule', key])
              }
            })
          }}
        />
        <SelectField
          path={['schedule', 'mode']}
          label="Collection mode"
          fallback="Update (default)"
          choices={
            metadataSupported ? ['incremental', 'full', 'metadata'] : ['incremental', 'full']
          }
          labels={{
            incremental: modeLabels.incremental,
            full: modeLabels.full,
            metadata: modeLabels.metadata,
          }}
          help="Updates start with a complete import until a successful baseline exists. Rebuilds publish only after the complete collection succeeds. Source details enrich existing torrents without discovering or removing them."
        />
        {invalidPolicy && (
          <p className="notice notice-error notice-compact" role="alert">
            Source details require configured metadata enrichment. Detail filters require Fetch
            source details mode. A periodic rebuild requires an automatic Update schedule. Review
            the collection mode, Detail filters and Collection policy before saving.
          </p>
        )}
      </FieldSection>
      {(mode === 'metadata' || hasMetadataFilters) && (
        <OptionalSection
          title="Detail filters"
          description="Optional filters for scheduled Fetch source details runs. Narrow candidates by current identification status and/or exact source categories."
          configuredPaths={[['schedule', 'metadata_filters']]}
        >
          {hasMetadataFilters && mode !== 'metadata' && (
            <Button
              type="button"
              variant="warning"
              size="sm"
              onClick={() => change((next) => next.deleteIn(['schedule', 'metadata_filters']))}
            >
              <TrashIcon aria-hidden="true" />
              Clear detail filters
            </Button>
          )}
          <div className="field">
            <Label
              htmlFor={`${id}-metadata-statuses`}
              help="Leave unset to process all torrents missing configured source detail fields. Select Not identified and Needs review to focus on unresolved releases."
            >
              Identification status
            </Label>
            <MultiSelect
              id={`${id}-metadata-statuses`}
              label="Identification status"
              allLabel="All identification statuses"
              value={selectedStatuses}
              options={metadataIdentificationOptions}
              onChange={(values) =>
                change((next) => {
                  if (values.length > 0) {
                    next.setIn(['schedule', 'metadata_filters', 'identification_statuses'], values)
                    return
                  }
                  next.deleteIn(['schedule', 'metadata_filters', 'identification_statuses'])
                  if (next.lengthIn(['schedule', 'metadata_filters', 'categories']) === 0) {
                    next.deleteIn(['schedule', 'metadata_filters'])
                  }
                })
              }
            />
          </div>
          <StringArrayField
            path={['schedule', 'metadata_filters', 'categories']}
            label="Categories"
            placeholder="2000"
            help="Exact source categories, ignoring case. Leave empty to include all categories."
          />
        </OptionalSection>
      )}
      <OptionalSection title="Collection policy">
        <DurationSelect
          label="Rebuild whole source periodically"
          help="Updates never remove torrents deleted from the source. A rebuild does."
          value={fullEvery}
          placeholder="168h"
          emptyLabel="Disabled"
          onChange={(value) =>
            change((next) =>
              value
                ? next.setIn(['schedule', 'full_every'], value)
                : next.deleteIn(['schedule', 'full_every']),
            )
          }
        />
        <FieldGrid>
          <JSONField
            path={['schedule', 'max_pages']}
            label="Page budget per tick"
            integer
            placeholder="0"
            help="0 = unlimited. A budget-limited scheduled run continues on the next tick. Manual imports and source details fetched after an import are not limited."
          />
          <JSONField
            path={['schedule', 'known_pages']}
            label="Known-page boundary"
            integer
            placeholder="0"
            help="Update only: stop after this many consecutive entirely known pages per scope. 0 = off."
          />
        </FieldGrid>
        <BooleanField
          path={['schedule', 'retry_failed']}
          label="Retry failed scheduled imports"
          help="On the next scheduled tick, continue a failed import from its last saved page instead of starting over. Permanent errors still need attention. Manual holds and cancelled imports are not resumed. Disabled by default."
        />
      </OptionalSection>
    </>
  )
}
