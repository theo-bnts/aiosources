import { TrashIcon } from '@phosphor-icons/react'

import { Button } from '@/components/ui/button'
import { ConfirmAction } from '@/components/common'
import { SecretPicker } from '@/features/administration/components/secret-picker'
import { sourceCredentialPurpose } from '@/features/administration/lib/secret-reference'
import { torznabSearchModeOptionLabels } from '@/features/sources/lib/torznab-capabilities'
import { SourceHTMLCompatibility } from '@/features/sources/components/source-editor/source-html-fields'
import {
  TorznabCategoryPicker,
  TorznabFieldCapabilityButton,
  useTorznabCapabilities,
} from '@/features/sources/components/source-editor/torznab-capabilities'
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

export function IdentitySettings({ sourceID }: { sourceID?: string }) {
  const { document } = useSourceEditor()
  const torznab = document.get('adapter') === 'torznab'
  const jsonAdapter = document.get('adapter') === 'http_json' ? 'http_json' : 'json'
  return (
    <FieldSection title="Source identity">
      <FieldGrid>
        <TextField
          path={['name']}
          label="Display name"
          placeholder="Archive name"
          action={
            torznab ? <TorznabFieldCapabilityButton field="name" label="Display name" /> : undefined
          }
        />
        <TextField
          path={['id']}
          label="Source identifier"
          placeholder="archive-main"
          help={
            sourceID
              ? 'Keep this identifier stable. Invalid definitions can be repaired before saving.'
              : 'Use a unique, safe identifier such as archive-main.'
          }
          action={
            torznab && !sourceID ? (
              <TorznabFieldCapabilityButton field="id" label="Source identifier" />
            ) : undefined
          }
        />
        <SelectField
          path={['adapter']}
          label="Source type"
          required
          choices={['torznab', 'html', jsonAdapter]}
          labels={{ json: 'JSON', http_json: 'JSON', torznab: 'Torznab', html: 'HTML website' }}
        />
      </FieldGrid>
      <BooleanField
        path={['enabled']}
        label="Source enabled"
        required
        help="Allows manual and scheduled runs. Saving does not start collection."
      />
      <SourceHTMLCompatibility />
      <OptionalSection title="Definition format">
        <JSONField path={['version']} label="Definition version" integer placeholder="1" />
      </OptionalSection>
    </FieldSection>
  )
}

function SourceSecretField({ path, label }: { path: string[]; label: string }) {
  const { document, savedDocument, change, readOnly } = useSourceEditor()
  const current = document.getIn(path)
  const savedCurrent = savedDocument?.getIn(path)
  const service = document.get('id') || document.get('name') || 'source'
  const purpose = sourceCredentialPurpose(
    path.at(-1) ?? '',
    String(document.getIn(['auth', 'type']) ?? ''),
    String(document.getIn(['auth', 'name']) ?? ''),
  )
  return (
    <SecretPicker
      label={label}
      value={typeof current === 'string' ? current : ''}
      savedValue={typeof savedCurrent === 'string' ? savedCurrent : ''}
      prefix={`${service}_${purpose}`}
      addLabel={`Add ${label.replace(/ reference$/i, '').toLowerCase()}`}
      valueLabel={
        label === 'Secret reference' ? 'Credential value' : label.replace(/ reference$/i, '')
      }
      disabled={readOnly}
      onChange={(reference) =>
        change((next) => (reference ? next.setIn(path, reference) : next.deleteIn(path)))
      }
    />
  )
}

function AuthenticationSettings({ other = false }: { other?: boolean }) {
  const { document, change } = useSourceEditor()
  const type = document.getIn(['auth', 'type']) || 'none'
  const fields = [
    { key: 'secret_ref', label: 'Secret reference', active: type !== 'basic' && type !== 'none' },
    { key: 'username_ref', label: 'Username reference', active: type === 'basic' },
    { key: 'password_ref', label: 'Password reference', active: type === 'basic' },
  ]
  const placement = (
    <SelectField
      path={['auth', 'in']}
      label="Credential placement"
      choices={['header', 'query', 'bearer', 'cookie']}
      help="API keys require header or query. Keep other placement settings only when required by your source."
    />
  )
  const placementValue = document.getIn(['auth', 'in'])
  const name = (
    <TextField
      path={['auth', 'name']}
      label="Credential parameter name"
      placeholder={type === 'header' || placementValue === 'header' ? 'X-API-Key' : 'apikey'}
      help="Parameter or header name expected by this source."
    />
  )
  const named = type === 'query' || type === 'header' || type === 'api_key'
  const incompatible = fields
    .filter((field) => !field.active && document.getIn(['auth', field.key]))
    .map((field) => field.key)
  if (
    placementValue &&
    (type === 'none' || type === 'basic' || (type !== 'api_key' && placementValue !== type))
  )
    incompatible.push('in')
  if (!named && document.getIn(['auth', 'name'])) incompatible.push('name')
  if (other)
    return (
      <OptionalSection
        title="Other authentication settings"
        description="Settings for other authentication types are retained. Editing the type never clears these values."
      >
        <FieldGrid>
          {fields
            .filter((field) => !field.active)
            .map((field) => (
              <SourceSecretField key={field.key} path={['auth', field.key]} label={field.label} />
            ))}
          {type !== 'api_key' && placement}
          {!named && name}
        </FieldGrid>
      </OptionalSection>
    )
  return (
    <FieldSection
      title="Authentication"
      description="Choose how this source authenticates, then select or add its credentials. Values are encrypted in Secrets; only references are saved in the source definition."
    >
      <FieldGrid>
        <SelectField
          path={['auth', 'type']}
          label="Authentication type"
          choices={['none', 'basic', 'bearer', 'cookie', 'query', 'header', 'api_key']}
          labels={{
            none: 'No authentication',
            basic: 'Username & password',
            bearer: 'Bearer token',
            cookie: 'Cookie',
            query: 'URL parameter',
            header: 'HTTP header',
            api_key: 'API key',
          }}
          fallback="No authentication (default)"
        />
        {fields
          .filter((field) => field.active)
          .map((field) => (
            <SourceSecretField key={field.key} path={['auth', field.key]} label={field.label} />
          ))}
        {type === 'api_key' && placement}
        {named && name}
      </FieldGrid>
      {incompatible.length > 0 && (
        <div className="notice notice-warning space-y-3" role="status">
          <p>
            Settings from another authentication type remain in this draft. Clear incompatible
            fields explicitly, or edit them in Other authentication settings before saving.
          </p>
          <ConfirmAction
            title="Clear incompatible authentication fields?"
            description="Only incompatible authentication fields are removed from this draft. Credentials remain in Secrets. Save the source to apply the change."
            label="Clear incompatible fields"
            variant="warning"
            trigger={
              <Button type="button" variant="warning">
                <TrashIcon aria-hidden="true" />
                Clear incompatible fields
              </Button>
            }
            action={async () =>
              change((next) => {
                for (const key of incompatible) next.deleteIn(['auth', key])
              })
            }
          />
        </div>
      )}
    </FieldSection>
  )
}

export function ConnectionSettings() {
  const { document } = useSourceEditor()
  const { capabilities } = useTorznabCapabilities()
  const torznab = document.get('adapter') === 'torznab'
  const html = document.get('adapter') === 'html'
  return (
    <>
      <FieldSection
        title="Endpoint"
        description="Use credential-free URLs. Secrets are resolved from the vault when a run starts."
      >
        <TextField
          path={['url']}
          label="Source URL"
          placeholder={
            html
              ? 'https://archive.example/catalog'
              : torznab
                ? 'https://indexer.example/api'
                : 'https://archive.example/api/items'
          }
          action={
            torznab ? <TorznabFieldCapabilityButton field="url" label="Source URL" /> : undefined
          }
        />
        {!torznab && (
          <SelectField
            path={['http', 'method']}
            label="HTTP method"
            choices={['GET', 'POST']}
            fallback="Default · GET"
          />
        )}
      </FieldSection>
      <AuthenticationSettings />
      {!torznab && (
        <FieldSection title="Request parameters">
          <MapField
            path={['http', 'query']}
            label="Base query · all imports"
            help="Shared filters and (Re)build ordering. Values are strict JSON, including strings in quotes."
          />
          {document.getIn(['http', 'method']) === 'POST' ? (
            <JSONField
              path={['http', 'body']}
              label={html ? 'Form values · JSON object' : 'Request body · JSON'}
              placeholder={html ? '{"search": "", "sort": "newest"}' : '{"query": ""}'}
              help={
                html
                  ? 'Form field names and values, for example {"search": "", "sort": "newest"}. Sent as an HTML form, not JSON.'
                  : 'Optional POST body. Leave empty to omit. Arbitrary JSON and numeric precision are preserved.'
              }
              multiline
            />
          ) : null}
        </FieldSection>
      )}
      {torznab && (
        <FieldSection title="Search scope">
          <FieldGrid>
            <SelectField
              path={['options', 'search_mode']}
              label="Search mode"
              choices={['search', 'tvsearch', 'movie', 'music', 'book']}
              fallback="General search (default)"
              labels={torznabSearchModeOptionLabels(capabilities)}
              action={<TorznabFieldCapabilityButton field="search_mode" label="Search mode" />}
            />
            <SelectField
              path={['options', 'category_scope']}
              label="Category requests"
              choices={['combined', 'each', 'advertised']}
              fallback="Combined (default)"
              labels={{
                combined: 'Combine selected categories',
                each: 'Import each category separately',
                advertised: 'Use categories advertised by the source',
              }}
              help="Use separate requests when the source limits each category independently."
            />
          </FieldGrid>
          <TextField
            path={['search', 'query']}
            label="Search query"
            placeholder="Leave empty for all releases"
          />
          <TorznabCategoryPicker
            fallback={
              <ArrayField
                path={['search', 'categories']}
                label="Categories"
                initial={0}
                help="Numeric category identifiers, especially for Torznab."
              >
                {(path, index) => (
                  <JSONField
                    path={path}
                    label={`Category ${index + 1}`}
                    integer
                    placeholder="2000"
                  />
                )}
              </ArrayField>
            }
          />
        </FieldSection>
      )}

      {!torznab && (
        <OptionalSection title="Additional listings" configuredPaths={[['http', 'listing_paths']]}>
          <StringArrayField
            path={['http', 'listing_paths']}
            label="Additional listing paths"
            placeholder="/catalog/audio"
            help="Paths on the same source, such as /catalog/audio. Imported after Source URL with the same fields and request settings. Each listing keeps its own pagination and update boundary."
          />
        </OptionalSection>
      )}
      <AuthenticationSettings other />
      {!torznab && (
        <>
          <OptionalSection
            title="Update ordering"
            configuredPaths={[['http', 'incremental_query']]}
          >
            <MapField
              path={['http', 'incremental_query']}
              label="Update query overrides"
              help="Applied only during an Update. Configure its newest-first ordering here, independently from a (Re)build."
            />
          </OptionalSection>
          {document.getIn(['http', 'method']) !== 'POST' && (
            <OptionalSection title="Request body">
              <JSONField
                path={['http', 'body']}
                label="Request body · JSON"
                placeholder='{"query": ""}'
                multiline
                help="Used for POST requests. Existing values are retained when the HTTP method changes."
              />
            </OptionalSection>
          )}
        </>
      )}
      <OptionalSection
        title={html ? 'Headers' : 'Headers & search'}
        configuredPaths={[
          ['http', 'headers'],
          ['http', 'secret_headers'],
          ...(!torznab && !html ? [['search']] : []),
        ]}
        description="Ordinary headers contain non-secret values. Secret headers map a header name to a vault reference."
      >
        <MapField
          path={['http', 'headers']}
          label="HTTP headers"
          strings
          keyPlaceholder="Header name (e.g. Accept)"
          valuePlaceholder="application/json"
        />
        <MapField
          path={['http', 'secret_headers']}
          label="Secret header references"
          strings
          keyPlaceholder="Header name (e.g. X-API-Key)"
          valuePlaceholder="secret_ref_name"
        />
        {!torznab && !html && (
          <TextField
            path={['search', 'query']}
            label="Search query"
            placeholder="Leave empty for all releases"
          />
        )}
        {!torznab && !html && (
          <ArrayField path={['search', 'categories']} label="Categories" initial={0}>
            {(path, index) => (
              <JSONField path={path} label={`Category ${index + 1}`} integer placeholder="2000" />
            )}
          </ArrayField>
        )}
      </OptionalSection>
      {!html && (
        <OptionalSection title="Adapter compatibility">
          {torznab && (
            <SelectField
              path={['http', 'method']}
              label="HTTP method"
              choices={['GET', 'POST']}
              fallback="Default · GET"
            />
          )}
          <BooleanField
            path={['http', 'catalog']}
            label="Normalized catalog"
            help="Enable only for a compatible catalog endpoint."
          />
          {torznab && <MapField path={['http', 'query']} label="Base query · all imports" />}
          {torznab && (
            <MapField path={['http', 'incremental_query']} label="Update query overrides" />
          )}
          {torznab && (
            <JSONField
              path={['http', 'body']}
              label="Request body · JSON"
              placeholder='{"query": ""}'
              multiline
            />
          )}
        </OptionalSection>
      )}
    </>
  )
}
