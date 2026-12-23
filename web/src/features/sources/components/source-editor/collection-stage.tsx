import { GearSixIcon, TrashIcon } from '@phosphor-icons/react'

import { Button } from '@/components/ui/button'
import { DurationSelect } from '@/features/sources/components/source-editor/schedule-fields'
import {
  ArrayField,
  BooleanField,
  FieldGrid,
  FieldSection,
  JSONField,
  MapField,
  OptionalSection,
  SelectField,
  StringArrayField,
  TextField,
  useSourceEditor,
} from '@/features/sources/components/source-editor/source-editor-fields'
import { supportsMetadata } from '@/features/sources/lib/collection-types'
import type { Provider } from '@/lib/types'
import { isConfiguredPath } from './helpers'

function TraversalSettings() {
  const { document, change } = useSourceEditor()
  const configured = isConfiguredPath(document, ['traversal'])
  const metadataSupported = supportsMetadata(document.getIn([]) as Partial<Provider>)
  return (
    <OptionalSection
      title="Bounded traversal"
      configuredPaths={[['traversal']]}
      description="JSON collection across overlapping search windows. Configure only when a source has a bounded listing and advertised coverage totals."
    >
      {configured ? (
        <div className="space-y-6">
          <FieldSection title="Coverage & ordering">
            <FieldGrid>
              <JSONField
                path={['traversal', 'window_pages']}
                label="Window pages"
                integer
                placeholder="10"
              />
              <JSONField
                path={['traversal', 'minimum_total']}
                label="Minimum expected total"
                integer
                placeholder="0"
              />
              <SelectField
                path={['traversal', 'total_mode']}
                label="Coverage total mode"
                choices={['strict', 'at_least']}
                fallback="Default · strict"
              />
              <SelectField
                path={['traversal', 'incremental_order']}
                label="Update listing order"
                choices={['id', 'published_at']}
                fallback="Default · id"
                help="ID order is checked strictly. Publication-sorted listings use known source IDs as the stopping boundary and tolerate date reordering."
              />
            </FieldGrid>
            <StringArrayField
              path={['traversal', 'total_paths']}
              label="Total pointers"
              placeholder="/meta/total"
              help="Response pointers used to determine expected scope coverage."
            />
            <ArrayField
              path={['traversal', 'scopes']}
              label="Scopes"
              initial={{ id: '', match: {} }}
              help="Each matching scope tracks its own observed native IDs."
            >
              {(path) => (
                <>
                  <TextField path={[...path, 'id']} label="Scope identifier" placeholder="movies" />
                  <MapField path={[...path, 'query']} label="Scope query" />
                  <MapField
                    path={[...path, 'match']}
                    label="Mapped field matches"
                    help="Scalar values to match against mapped fields."
                  />
                </>
              )}
            </ArrayField>
            <Button
              variant="warning"
              size="sm"
              onClick={() => change((next) => next.delete('traversal'))}
            >
              <TrashIcon aria-hidden="true" />
              Remove traversal configuration
            </Button>
          </FieldSection>
          <FieldSection title="Query partitions">
            <ArrayField
              path={['traversal', 'partitions']}
              label="Partitions"
              initial={{ parameter: '', start: 0, end: 0 }}
              help="Inclusive ranges. Specify either an end value or an end-year offset, never both."
            >
              {(path) => (
                <FieldGrid>
                  <TextField
                    path={[...path, 'parameter']}
                    label="Partition parameter"
                    placeholder="year"
                  />
                  <JSONField
                    path={[...path, 'start']}
                    label="Partition start"
                    integer
                    placeholder="1990"
                  />
                  <JSONField
                    path={[...path, 'end']}
                    label="Partition end"
                    integer
                    placeholder="2026"
                    help="Clear when using an end-year offset."
                  />
                  <JSONField
                    path={[...path, 'end_year_offset']}
                    label="End-year offset"
                    integer
                    placeholder="1"
                    help="Clear when using an explicit end."
                  />
                </FieldGrid>
              )}
            </ArrayField>
            <ArrayField path={['traversal', 'query_variants']} label="Query variants" initial={{}}>
              {(path) => <MapField path={path} label="Variant parameters" />}
            </ArrayField>
          </FieldSection>
          <FieldSection title="Field enrichment">
            <StringArrayField
              path={['traversal', 'enrich_fields']}
              label="Source detail fields"
              placeholder="imdb_id"
              help="Fields filled by Fetch source details through ID recovery, not by discovery itself. An optional follow-up after an Update or (Re)build can fill these fields for newly inserted torrents only."
            />
            <BooleanField
              path={['traversal', 'metadata_after_incremental']}
              label="Fetch source details after imports"
              allowEnabled={metadataSupported}
              help={
                metadataSupported
                  ? 'Off by default. After a successful Update or Rebuild, queue a separate Metadata run only for newly inserted native torrents still missing configured fields. Existing torrents are excluded; no eligible new torrents means no follow-up.'
                  : 'Unavailable: requires a JSON source, ID recovery and configured metadata enrichment fields. Remote catalogs are not supported. Disable this option or configure these prerequisites; it will not enrich this source as configured.'
              }
            />
          </FieldSection>
          <TraversalOptions />
          <RecoverySettings />
        </div>
      ) : (
        <Button
          variant="outline"
          size="sm"
          onClick={() =>
            change((next) =>
              next.set('traversal', { window_pages: 10, total_paths: [], scopes: [] }),
            )
          }
        >
          <GearSixIcon aria-hidden="true" />
          Configure bounded traversal
        </Button>
      )}
    </OptionalSection>
  )
}

function TraversalOptions() {
  const { document, change } = useSourceEditor()
  const configured = isConfiguredPath(document, ['traversal', 'options'])
  return (
    <FieldSection
      title="Discovered filter options"
      description="Read available filters from an endpoint and use them to refine bounded queries. URL placeholders may reference scope query names."
    >
      {configured ? (
        <>
          <Button
            variant="warning"
            size="sm"
            onClick={() => change((next) => next.deleteIn(['traversal', 'options']))}
          >
            <TrashIcon aria-hidden="true" />
            Remove discovered options
          </Button>
          <TextField
            path={['traversal', 'options', 'url']}
            label="Options URL"
            placeholder="https://archive.example/api/filters"
          />
          <FieldGrid>
            <TextField
              path={['traversal', 'options', 'groups_path']}
              label="Groups pointer"
              placeholder="/groups"
            />
            <TextField
              path={['traversal', 'options', 'values_path']}
              label="Values pointer"
              placeholder="/values"
            />
            <TextField
              path={['traversal', 'options', 'value_path']}
              label="Value pointer"
              placeholder="/id"
            />
            <TextField
              path={['traversal', 'options', 'query_param']}
              label="Query parameter"
              placeholder="genre"
            />
            <TextField
              path={['traversal', 'options', 'priority_path']}
              label="Priority pointer"
              placeholder="/priority"
            />
          </FieldGrid>
        </>
      ) : (
        <Button
          variant="outline"
          size="sm"
          onClick={() =>
            change((next) =>
              next.setIn(['traversal', 'options'], {
                url: '',
                groups_path: '',
                values_path: '',
                value_path: '',
                query_param: '',
              }),
            )
          }
        >
          <GearSixIcon aria-hidden="true" />
          Configure discovered options
        </Button>
      )}
    </FieldSection>
  )
}

function RecoverySettings() {
  const { document, change } = useSourceEditor()
  const base = ['traversal', 'id_recovery']
  const configured = isConfiguredPath(document, base)
  return (
    <FieldSection
      title="ID recovery & detail mapping"
      description="Recover finite native-ID ranges and resolve same-origin detail URLs. These settings configure the existing recovery engine; no custom code is executed."
    >
      {configured ? (
        <>
          <Button variant="warning" size="sm" onClick={() => change((next) => next.deleteIn(base))}>
            <TrashIcon aria-hidden="true" />
            Remove ID recovery
          </Button>
          <MapField path={[...base, 'discovery_query']} label="Discovery query" />
          <FieldGrid>
            <JSONField path={[...base, 'first']} label="First native ID" integer placeholder="1" />
            <TextField
              path={[...base, 'resolve_url']}
              label="Resolve URL"
              placeholder="https://archive.example/items/{id}"
              help="Use {id} for the requested numeric ID."
            />
            <TextField
              path={[...base, 'resolve_pattern']}
              label="Resolve path pattern"
              placeholder="^[0-9]+-[a-z0-9-]+$"
            />
            <TextField
              path={[...base, 'detail_url']}
              label="Detail URL"
              placeholder="https://archive.example/api/items/{value}"
              help="Use {value} for the resolved last path segment."
            />
            <TextField
              path={[...base, 'detail_path']}
              label="Detail record pointer"
              placeholder="/data"
            />
            <TextField
              path={[...base, 'mapping', 'id']}
              label="Detail native ID pointer"
              placeholder="/id"
            />
          </FieldGrid>
          <MapField
            path={[...base, 'mapping', 'fields']}
            label="Detail field mappings"
            strings
            keyPlaceholder="Field name (e.g. title)"
            valuePlaceholder="/name"
          />
        </>
      ) : (
        <Button
          variant="outline"
          size="sm"
          onClick={() =>
            change((next) =>
              next.setIn(base, {
                discovery_query: {},
                first: 1,
                resolve_url: '',
                resolve_pattern: '',
                detail_url: '',
                detail_path: '',
                mapping: { id: '', fields: {} },
              }),
            )
          }
        >
          <GearSixIcon aria-hidden="true" />
          Configure ID recovery
        </Button>
      )}
    </FieldSection>
  )
}

function RequestLimitsSettings() {
  const { document, change } = useSourceEditor()
  return (
    <OptionalSection
      title="Rolling request budgets"
      configuredPaths={[['request_limits']]}
      description="Optional limits shared by all runs of this source, including retries. Each rolling window counts recent requests, not calendar resets. Request spacing still applies. Use whole numbers up to 1,000,000. Keep at least one positive limit, or remove all budgets."
    >
      <FieldGrid>
        <JSONField
          path={['request_limits', 'per_minute']}
          label="Requests per minute"
          integer
          placeholder="0"
        />
        <JSONField
          path={['request_limits', 'per_hour']}
          label="Requests per hour"
          integer
          placeholder="0"
        />
        <JSONField
          path={['request_limits', 'per_day']}
          label="Requests per day"
          integer
          placeholder="0"
        />
      </FieldGrid>

      {document.kindIn(['request_limits']) !== undefined && (
        <Button
          variant="warning"
          size="sm"
          onClick={() => change((next) => next.delete('request_limits'))}
        >
          <TrashIcon aria-hidden="true" />
          Remove all request budgets
        </Button>
      )}
    </OptionalSection>
  )
}

function SourceDurationField({
  path,
  label,
  choices,
  placeholder,
}: {
  path: string[]
  label: string
  choices: ReadonlyArray<readonly [string, string]>
  placeholder?: string
}) {
  const { document, change } = useSourceEditor()
  const value = document.getIn(path)
  return (
    <DurationSelect
      label={label}
      value={typeof value === 'string' ? value : ''}
      choices={choices}
      placeholder={placeholder}
      emptyLabel="Use default"
      onChange={(duration) =>
        change((next) => (duration ? next.setIn(path, duration) : next.deleteIn(path)))
      }
    />
  )
}

export function CollectionSettings() {
  const { document } = useSourceEditor()
  const torznab = document.get('adapter') === 'torznab'
  return (
    <>
      <FieldSection
        title="Request pacing"
        description="Source-level settings apply to future runs. Existing run snapshots keep their original configuration."
      >
        <FieldGrid>
          <SourceDurationField
            path={['request_interval']}
            label="Request interval"
            placeholder="1s"
            choices={[
              ['500ms', 'Half a second'],
              ['1s', '1 second'],
              ['2s', '2 seconds'],
              ['5s', '5 seconds'],
              ['10s', '10 seconds'],
            ]}
          />
          <SourceDurationField
            path={['request_timeout']}
            label="Request timeout"
            placeholder="30s"
            choices={[
              ['10s', '10 seconds'],
              ['30s', '30 seconds'],
              ['60s', '1 minute'],
              ['120s', '2 minutes'],
            ]}
          />
        </FieldGrid>
      </FieldSection>

      <OptionalSection title="Rate-limit headers" configuredPaths={[['rate_limit_reset']]}>
        <SelectField
          path={['rate_limit_reset']}
          label="Rate-limit reset interpretation"
          choices={['epoch', 'relative']}
          fallback="Default · epoch"
        />
      </OptionalSection>
      <RequestLimitsSettings />
      <OptionalSection
        title="Adapter options"
        configuredPaths={[['options']]}
        description="Adapter-specific options are preserved as arbitrary JSON. Configure only options supported by the selected adapter."
      >
        {torznab && (
          <BooleanField
            path={['options', 'replace_invalid_xml_controls']}
            label="Replace invalid XML control characters"
            help="Torznab only: replace forbidden control characters with spaces when reading search responses. Other XML and pagination checks remain active. Disabled by default."
          />
        )}
        <MapField
          path={['options']}
          label="Options"
          help={
            torznab ? (
              <ul className="list-disc space-y-1 pl-4">
                <li>
                  total_mode: &quot;advisory&quot; ignores a wrong advertised total. A rebuild then
                  removes every torrent missing from the listing.
                </li>
                <li>search_queries: a list of searches to run one after another.</li>
                <li>local_categories: a list of category IDs to keep, applied after download.</li>
                <li>
                  published_at_unit: &quot;seconds&quot; or &quot;milliseconds&quot; for numeric
                  publication dates.
                </li>
              </ul>
            ) : undefined
          }
          excludeKeys={
            torznab
              ? [
                  'search_mode',
                  'category_scope',
                  'id_source',
                  'id_pattern',
                  'replace_invalid_xml_controls',
                ]
              : []
          }
        />
      </OptionalSection>
      {document.get('adapter') !== 'html' && <TraversalSettings />}
    </>
  )
}
