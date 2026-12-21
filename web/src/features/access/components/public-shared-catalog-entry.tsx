import { InfoTip } from '@/components/ui/info-tip'
import { LinkIcon } from '@phosphor-icons/react'
import { useEffect, useState } from 'react'
import { api } from '@/lib/api'
import {
  catalogIncludesTorrents,
  hasAnyCatalogEntity,
  normalizeCatalogEntities,
  type CatalogEntities,
} from '@/features/connections/lib/catalog-types'
import {
  pruneVisitorOptions,
  useRequestController,
  useSessionExpired,
  type PublicInfo,
} from '@/features/connections/components/public-connection-fields'
import {
  CatalogDataControls,
  CatalogPublishedFields,
} from '@/features/connections/components/catalog-data-controls'
import { ConnectionSummaryPreview } from '@/features/connections/components/connection-summary'
import { SourceFilter } from '@/components/source-filter'
import { Disclosure } from '@/components/ui/disclosure'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Button } from '@/components/ui/button'
import { CopyButton } from '@/components/copy-button'
import { ErrorNotice } from '@/components/common'

type Options = { sources?: string[]; fields?: string[]; catalog_entities?: CatalogEntities }
type Connection = { url: string; password: string }

function initialCatalogOptions(allowed?: CatalogEntities): Options {
  if (!allowed || catalogIncludesTorrents(allowed)) return {}
  return {
    catalog_entities: {
      torrents: false,
      ...(allowed.metadata ? { metadata: true } : {}),
      ...(allowed.availability ? { availability: true } : {}),
    },
  }
}

export function PublicSharedCatalogEntry({
  info,
  trusted = false,
}: {
  info: PublicInfo
  trusted?: boolean
}) {
  const [options, setOptions] = useState<Options>(() =>
    initialCatalogOptions(info.catalog_entities),
  )
  const [connection, setConnection] = useState<Connection>()
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>()
  const request = useRequestController()
  useSessionExpired(() => {
    request.current?.abort()
    setPending(false)
    setConnection(undefined)
  })
  useEffect(() => {
    let next = pruneVisitorOptions(options, info.catalog_sources ?? info.sources)
    const allowedServices = info.catalog_entities?.availability_services
    const selectedServices = options.catalog_entities?.availability_services
    if (allowedServices?.length && selectedServices?.length) {
      const prunedServices = selectedServices.filter((service) => allowedServices.includes(service))
      if (prunedServices.length !== selectedServices.length) {
        const base = next ?? options
        next = {
          ...base,
          catalog_entities: {
            ...base.catalog_entities,
            availability_services: prunedServices.length ? prunedServices : undefined,
          },
        }
      }
    }
    if (next) setOptions(next)
  }, [info.catalog_entities?.availability_services, info.catalog_sources, info.sources, options])
  function change(next: Options) {
    setOptions(next)
    setConnection(undefined)
    setError(undefined)
  }
  const fields = info.catalog_fields ?? []
  const currentEntities =
    options.catalog_entities ?? initialCatalogOptions(info.catalog_entities).catalog_entities ?? {}
  const torrentsEnabled = catalogIncludesTorrents(currentEntities)
  const selectedFields = options.fields ?? fields
  const canCreate =
    hasAnyCatalogEntity(currentEntities) && (!torrentsEnabled || selectedFields.length > 0)
  async function create() {
    if (request.current || !canCreate) return
    const controller = new AbortController()
    request.current = controller
    setPending(true)
    setError(undefined)
    setConnection(undefined)
    try {
      const normalized = normalizeCatalogEntities(currentEntities)
      const payload: Options = {
        ...(options.sources?.length ? { sources: options.sources } : {}),
        ...(catalogIncludesTorrents(normalized) && options.fields?.length
          ? { fields: options.fields }
          : {}),
        ...(Object.keys(normalized).length ? { catalog_entities: normalized } : {}),
      }
      const result = await api<Connection>(
        trusted ? '/trusted/connections/catalog' : '/public/catalogs/install',
        {
          method: 'POST',
          cache: 'no-store',
          body: JSON.stringify(trusted ? { catalog: payload } : payload),
          signal: controller.signal,
        },
      )
      if (!controller.signal.aborted) setConnection(result)
    } catch (error) {
      if (!controller.signal.aborted) setError(error)
    } finally {
      if (request.current === controller) request.current = null
      if (!controller.signal.aborted) setPending(false)
    }
  }
  return (
    <div className="page">
      <section className="section-card">
        <div className="flex min-w-0 items-center gap-1.5">
          <h2 className="section-title">Connect another AIOSources instance</h2>
          <InfoTip label="Connect another AIOSources instance">
            Copy the selected catalog data to your own instance and keep it up to date
            automatically. Playback uses the receiving instance’s accounts and private-source
            announce URLs. No service key or announce URL is shared.
          </InfoTip>
        </div>
        <ConnectionSummaryPreview
          format="catalog"
          sources={info.catalog_sources}
          selectedSourceIDs={options.sources}
          showSources={Boolean(info.catalog_sources?.length)}
          fields={selectedFields}
          catalogEntities={currentEntities}
        />
        <form
          aria-label="Connect another AIOSources instance"
          className="space-y-5"
          onSubmit={(event) => {
            event.preventDefault()
            void create()
          }}
        >
          <fieldset disabled={pending} className="min-w-0 space-y-5">
            <Disclosure title="Filters">
              <SourceFilter
                id="public-catalog-sources"
                value={options.sources ?? []}
                sources={info.catalog_sources ?? []}
                onChange={(sources) => change({ ...options, sources })}
              />
            </Disclosure>
            <CatalogDataControls
              id="public-catalog-data"
              value={currentEntities}
              allowed={info.catalog_entities ?? {}}
              onChange={(catalog_entities) =>
                change({
                  ...options,
                  catalog_entities,
                  ...(catalogIncludesTorrents(catalog_entities) ? {} : { fields: undefined }),
                })
              }
              publishedFields={
                <CatalogPublishedFields
                  id="public-catalog-fields"
                  fields={fields}
                  value={selectedFields}
                  onChange={(fields) => change({ ...options, fields })}
                />
              }
            />
          </fieldset>

          <ErrorNotice error={error} />
          <Button type="submit" disabled={!canCreate} loading={pending}>
            <LinkIcon aria-hidden="true" />
            Create connection link
          </Button>
        </form>
      </section>
      {connection && (
        <section className="section-card">
          <div className="flex min-w-0 items-center gap-1.5">
            <h2 className="section-title">Connect your instance</h2>
            <InfoTip label="Connect your instance">
              <p>
                On your instance, open Sources → Remote catalogs → Add remote catalog. Enter these
                values and enable the connection.
              </p>
              <p>
                Save the sharing password in Secrets when adding the remote catalog. Changing data
                choices creates a separate connection.{' '}
                {trusted
                  ? 'Disabling your account or revoking shared catalog access revokes existing links.'
                  : 'Turning off public sharing revokes existing links.'}
              </p>
            </InfoTip>
          </div>
          <div className="form-grid">
            <div className="field">
              <Label htmlFor="public-catalog-url">Catalog URL</Label>
              <Input
                id="public-catalog-url"
                value={connection.url}
                readOnly
                autoComplete="off"
                spellCheck={false}
                className="font-mono text-xs"
              />
              <CopyButton value={connection.url} label="Copy catalog URL" />
            </div>
            <div className="field">
              <Label
                htmlFor="public-catalog-password"
                help="Keep the password private with its matching URL."
              >
                Sharing password
              </Label>
              <Input
                id="public-catalog-password"
                value={connection.password}
                readOnly
                type="password"
                revealLabel="sharing password"
                autoComplete="off"
                spellCheck={false}
                className="font-mono text-xs"
              />
              <CopyButton
                value={connection.password}
                label="Copy sharing password"
                manualCopyMessage="Clipboard access is unavailable. Reveal the sharing password and copy it manually."
                successMessage="Copied to your clipboard. Keep it private."
              />
            </div>
          </div>
        </section>
      )}
    </div>
  )
}
