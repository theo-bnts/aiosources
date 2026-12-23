import {
  HTMLDetailSettings,
  HTMLMappingSettings,
  HTMLPaginationSettings,
} from '@/features/sources/components/source-html-fields'
import { TorznabFieldCapabilityButton } from '@/features/sources/components/torznab-capabilities'
import {
  FieldGrid,
  FieldSection,
  JSONField,
  MapField,
  OptionalSection,
  SelectField,
  StringArrayField,
  TextField,
  useSourceEditor,
} from '@/features/sources/components/source-editor-fields'
import { responseChecksHelp } from '@/features/sources/lib/source-adapters'

const fieldMappingSuggestions = [
  'title',
  'info_hash',
  'size',
  'published_at',
  'imdb_id',
  'tmdb_id',
  'igdb_id',
  'platform',
  'tvdb_id',
  'isbn',
  'author',
  'book_title',
  'book_format',
  'software_key',
  'winget_id',
  'homebrew_cask',
  'nvd_cpe',
  'vendor',
  'version',
  'architecture',
  'mbid',
  'artist',
  'album',
  'label',
  'barcode',
  'catno',
  'discogs_id',
  'wikidata_id',
  'category_name',
  'season',
  'episode',
  'audiolangs',
  'categories',
]

export function PaginationSettings() {
  const { document } = useSourceEditor()
  if (document.get('adapter') === 'html') return <HTMLPaginationSettings />
  const torznab = document.get('adapter') === 'torznab'
  const strategy = document.getIn(['pagination', 'type']) || 'none'
  const parameters = [
    {
      key: 'page_param',
      label: 'Page parameter',
      placeholder: 'page',
      active: strategy === 'page',
    },
    {
      key: 'offset_param',
      label: 'Offset parameter',
      placeholder: 'offset',
      active: strategy === 'offset',
    },
    {
      key: 'cursor_param',
      label: 'Cursor parameter',
      placeholder: 'cursor',
      active: strategy === 'cursor',
    },
    {
      key: 'size_param',
      label: 'Page-size parameter',
      placeholder: 'limit',
      active: strategy !== 'none',
    },
  ]
  const optionalSettings = (
    <div className="space-y-5">
      <OptionalSection
        title="Other pagination parameters"
        description="Changing strategy keeps these settings; it never removes fields from the definition."
      >
        <FieldGrid>
          <SelectField
            path={['pagination', 'in']}
            label="Parameter location"
            choices={['query', 'body']}
            fallback="Default · query"
            help="Body pagination requires POST."
          />
          {strategy !== 'page' && strategy !== 'offset' && (
            <JSONField
              path={['pagination', 'start']}
              label="Starting page or offset"
              integer
              placeholder="0"
            />
          )}
          {parameters
            .filter((field) => !field.active)
            .map((field) => (
              <TextField
                key={field.key}
                path={['pagination', field.key]}
                label={field.label}
                placeholder={field.placeholder}
              />
            ))}
        </FieldGrid>
      </OptionalSection>
      <OptionalSection
        title="Response checks"
        description={responseChecksHelp}
        configuredPaths={[
          ['pagination', 'current_path'],
          ['pagination', 'total_path'],
        ]}
      >
        <FieldGrid>
          <TextField
            path={['pagination', 'total_path']}
            label="Total pointer"
            placeholder="/meta/total"
          />
          <TextField
            path={['pagination', 'current_path']}
            label="Current page pointer"
            placeholder="/meta/current_page"
          />
        </FieldGrid>
      </OptionalSection>
    </div>
  )
  const fields = (
    <>
      <FieldSection title="Page strategy">
        <FieldGrid>
          <SelectField
            path={['pagination', 'type']}
            label="Pagination type"
            choices={['none', 'page', 'offset', 'cursor']}
            fallback="Default · none"
          />
          {(strategy === 'page' || strategy === 'offset') && (
            <JSONField
              path={['pagination', 'start']}
              label="Starting page or offset"
              integer
              placeholder={strategy === 'offset' ? '0' : '1'}
              help={
                strategy === 'offset'
                  ? 'Most APIs start offsets at 0.'
                  : 'Most APIs start pages at 1. Check your source’s convention.'
              }
            />
          )}
        </FieldGrid>
      </FieldSection>
      <FieldSection title="Request parameter names">
        <FieldGrid>
          {parameters
            .filter((field) => field.active)
            .map((field) => (
              <TextField
                key={field.key}
                path={['pagination', field.key]}
                label={field.label}
                placeholder={field.placeholder}
              />
            ))}
        </FieldGrid>
      </FieldSection>
      <FieldSection title="Response pointers">
        <FieldGrid>
          <TextField
            path={['pagination', 'next_path']}
            label="Next page / cursor pointer"
            placeholder="/meta/next"
            help="Use when the response supplies the next URL or cursor. Empty stops at an empty page."
          />
        </FieldGrid>
      </FieldSection>
    </>
  )
  return (
    <>
      <FieldSection title="Page size">
        <JSONField
          path={['page_size']}
          label="Page size"
          integer
          placeholder="100"
          help="Records requested per page. Use the maximum allowed by your source."
          action={
            torznab ? (
              <TorznabFieldCapabilityButton field="page_size" label="Page size" />
            ) : undefined
          }
        />
      </FieldSection>
      {torznab ? (
        <>
          <OptionalSection
            title="Pagination settings"
            description="Torznab reads pagination from its RSS response."
          >
            {fields}
          </OptionalSection>
          {optionalSettings}
        </>
      ) : (
        <>
          {fields}
          {optionalSettings}
        </>
      )}
    </>
  )
}

export function MappingSettings() {
  const { document } = useSourceEditor()
  const torznab = document.get('adapter') === 'torznab'
  const html = document.get('adapter') === 'html'
  const recordSelection = (
    <FieldSection
      title={torznab ? 'JSON mappings' : 'Record selection'}
      description="JSON mappings use JSON Pointers (RFC 6901), relative to the response or each item as noted. Torznab uses its native RSS mapping."
    >
      <FieldGrid>
        <TextField
          path={['http', 'items_path']}
          label="Items pointer"
          placeholder="/data"
          help="Array of records in the response. Empty selects the response root."
        />
        <TextField
          path={['mapping', 'id']}
          label="Native source ID pointer"
          placeholder="/id"
          help="Stable identity within this source, independent from the torrent hash."
        />
      </FieldGrid>
      <MapField
        path={['mapping', 'fields']}
        label="Field mappings"
        strings
        suggestions={fieldMappingSuggestions}
        keyPlaceholder="Field name (e.g. title)"
        valuePlaceholder="/name"
        help="Map catalog field names to pointers relative to each item, such as title → /name."
      />
    </FieldSection>
  )
  return (
    <>
      {html ? <HTMLMappingSettings /> : <>{!torznab && recordSelection}</>}

      {torznab && (
        <OptionalSection
          title="Native identity"
          description="Torznab reads torrent fields from its native RSS format. Custom JSON field settings remain accessible below. These fields do not configure IMDb identification."
          configuredPaths={[
            ['options', 'id_source'],
            ['options', 'id_pattern'],
          ]}
        >
          <FieldGrid>
            <SelectField
              path={['options', 'id_source']}
              label="Native ID from"
              choices={['guid', 'link']}
              fallback="RSS identifier (default)"
              labels={{ guid: 'RSS identifier', link: 'Item link' }}
              help="Choose the field containing the source’s stable item identifier."
            />
            <TextField
              path={['options', 'id_pattern']}
              label="Native ID pattern"
              placeholder="/items/([0-9]+)"
              help="Optional regular expression with one capture group for the native ID. Requires an explicit ID field."
            />
          </FieldGrid>
        </OptionalSection>
      )}
      {torznab && <OptionalSection title="Record selection">{recordSelection}</OptionalSection>}
      {html && <HTMLDetailSettings />}
      <OptionalSection
        title="Output selection"
        configuredPaths={[['output', 'fields']]}
        description="Output fields control presentation. Storage → Settings → Torrent data controls which mapped fields and processing details are retained. Leave empty for the default output."
      >
        <StringArrayField
          path={['output', 'fields']}
          label="Output fields"
          placeholder="title"
          help="Use field names or attributes.NAME selectors."
        />
      </OptionalSection>
    </>
  )
}
