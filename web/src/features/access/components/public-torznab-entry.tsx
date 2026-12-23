import { InfoTip } from '@/components/ui/info-tip'
import { LinkIcon } from '@phosphor-icons/react'
import { useEffect, useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { api } from '@/lib/api'
import {
  usePublicCredential,
  savePublicCredential,
  forgetPublicCredential,
  forgetRejectedCredential,
  isCurrentPublicCredential,
  type PublicCredential,
} from '@/features/connections/lib/public-credentials'
import { parseHttpEndpoint } from '@/features/connections/lib/connection-options'
import { visitorRoutes } from '@/app/navigation/routes'
import {
  torznabPreferenceKey,
  torznabPreferenceError,
} from '@/features/connections/lib/torznab-preferences'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { CopyButton } from '@/components/copy-button'
import { Disclosure } from '@/components/ui/disclosure'
import { ErrorNotice } from '@/components/common'
import {
  TorznabFilters,
  type TorznabOptions,
} from '@/features/connections/components/torznab-filters'
import {
  ConnectionAddressNotice,
  connectionReady,
} from '@/features/access/components/connection-address-notice'
import { ConnectionSummaryPreview } from '@/features/connections/components/connection-summary'
import { ResultSorting } from '@/components/result-controls'
import {
  hasVisitorPersonalAnnounces,
  pruneVisitorOptions,
  useRequestController,
  useSessionExpired,
  type PublicInfo,
} from '@/features/connections/components/public-connection-fields'

export function PublicTorznabEntry({ info }: { info: PublicInfo }) {
  const saved = usePublicCredential(info.credential_scope)
  const [options, setOptions] = useState<TorznabOptions>({})
  const [connection, setConnection] = useState<{ url: string; api_key: string }>()
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>()
  const request = useRequestController()
  const connectionCredential = useRef('')
  const r = visitorRoutes(info.trusted ? '/trusted' : '/public')
  const showAnnounceLink = hasVisitorPersonalAnnounces(info)
  useSessionExpired(() => {
    request.current?.abort()
    setPending(false)
    setConnection(undefined)
  })
  useEffect(() => {
    if ((saved?.credential ?? '') !== connectionCredential.current) setConnection(undefined)
  }, [saved])
  useEffect(() => {
    if (!info.torznab_enabled) {
      setConnection(undefined)
      request.current?.abort()
      setPending(false)
    }
  }, [info.torznab_enabled, request])
  useEffect(() => {
    const next = pruneVisitorOptions(
      options,
      info.sources ?? info.private_sources,
      Boolean(info.sources),
    )
    if (next) setOptions(next)
  }, [info.sources, info.private_sources, options])
  async function create() {
    if (request.current) return
    const controller = new AbortController()
    request.current = controller
    setPending(true)
    setError(undefined)
    setConnection(undefined)
    try {
      const result = await api<PublicCredential & { url: string; api_key: string }>(
        `/${info.trusted ? 'trusted' : 'public'}/torznab/install`,
        {
          method: 'POST',
          cache: 'no-store',
          body: JSON.stringify({
            options,
            announces: {},
            ...(saved ? { credential: saved.credential } : {}),
          }),
          signal: controller.signal,
        },
      )
      if (
        !controller.signal.aborted &&
        isCurrentPublicCredential(saved?.credential, info.credential_scope)
      ) {
        connectionCredential.current = result.credential
        if (result.credential) savePublicCredential(result, info.credential_scope)
        else forgetPublicCredential(undefined, info.credential_scope)
        setConnection(result)
      }
    } catch (e) {
      if (
        !controller.signal.aborted &&
        isCurrentPublicCredential(saved?.credential, info.credential_scope)
      ) {
        forgetRejectedCredential(e, saved?.credential, info)
        setError(e)
      }
    } finally {
      if (request.current === controller) request.current = null
      if (!controller.signal.aborted) setPending(false)
    }
  }
  const credential = connection ? torznabPreferenceKey(connection.api_key, options) : ''
  const preferenceError = torznabPreferenceError(connection?.api_key ?? '', options)
  const endpoint = connection ? parseHttpEndpoint(connection.url) : null
  const full =
    endpoint && connection ? `${connection.url}?apikey=${encodeURIComponent(credential)}` : ''
  return (
    <div className="page">
      <ConnectionAddressNotice info={info} />
      <section className="section-card">
        <h2 className="section-title">Create a Torznab connection</h2>
        <ConnectionSummaryPreview
          format="torznab"
          config={{
            format: 'torznab',
            media_types: options.media,
            torznab_preferences: options,
          }}
          sources={info.sources}
          selectedSourceIDs={options.sources}
          showSources={Boolean(info.sources)}
        />
        <form
          aria-label="Create a Torznab connection"
          className="space-y-5"
          onSubmit={(e) => {
            e.preventDefault()
            void create()
          }}
        >
          <fieldset disabled={pending} className="min-w-0 space-y-5">
            <Disclosure title="Filters">
              <TorznabFilters
                value={options}
                onChange={setOptions}
                sources={info.sources ?? info.private_sources ?? []}
                showSources={Boolean(info.sources)}
                id="public-torznab"
              />
            </Disclosure>
            <ResultSorting
              value={options.sorting}
              onChange={(sorting) => setOptions({ ...options, sorting })}
              sources={Boolean(info.sources)}
              defaultOrder="newest first"
            />
          </fieldset>
          {(info.use_instance_announces || saved?.announces?.length || showAnnounceLink) && (
            <div className="flex items-start gap-1.5 text-sm text-muted-foreground">
              <p>
                {info.use_instance_announces
                  ? 'Private downloads use the instance’s announce URLs.'
                  : saved?.announces?.length
                    ? `Using ${saved.announces.length} private ${saved.announces.length === 1 ? 'announce' : 'announces'}.`
                    : 'Private sources without your own announce URL are limited to known cached results.'}
                {showAnnounceLink && (
                  <>
                    {' '}
                    <Link className="data-link" to={r.debrid}>
                      Manage in Debrid
                    </Link>
                  </>
                )}
              </p>
              <InfoTip label="Cache services">
                Availability uses the shared cache already known by this instance. Configure debrid
                accounts in your download client.
              </InfoTip>
            </div>
          )}
          <ErrorNotice error={error} />
          {preferenceError && (
            <p className="notice notice-error" role="alert">
              {preferenceError}
            </p>
          )}
          <div className="flex flex-wrap gap-3">
            <Button
              type="submit"
              disabled={Boolean(preferenceError) || !connectionReady(info)}
              loading={pending}
            >
              <LinkIcon aria-hidden="true" />
              Create connection link
            </Button>
          </div>
        </form>
      </section>
      {connection && !preferenceError && (
        <section className="section-card">
          <div className="flex min-w-0 items-center gap-1.5">
            <h2 className="section-title">Connect your client</h2>
            <InfoTip label="Connect your client">
              <p>
                In Prowlarr, choose Generic Torznab and enter these values. Keep the API key
                private.
              </p>
              <p>
                The connection key carries your URL filters and encrypted personal announce URLs.
                Changing filters updates this link without changing existing connections. No visitor
                profile is saved.
              </p>
              <p>
                Creating another connection does not revoke this one. If its key leaks, ask the
                administrator to revoke it, or replace your announce URLs at the tracker.
              </p>
            </InfoTip>
          </div>
          <div className="form-grid">
            <div className="field">
              <Label htmlFor="public-torznab-url">URL</Label>
              <Input
                id="public-torznab-url"
                readOnly
                value={endpoint?.origin ?? ''}
                className="font-mono text-xs"
              />
              <CopyButton value={endpoint?.origin ?? ''} label="Copy URL" />
            </div>
            <div className="field">
              <Label htmlFor="public-torznab-path">API path</Label>
              <Input
                id="public-torznab-path"
                readOnly
                value={endpoint?.pathname ?? ''}
                className="font-mono text-xs"
              />
              <CopyButton value={endpoint?.pathname ?? ''} label="Copy API path" />
            </div>
          </div>
          <div className="field">
            <Label htmlFor="public-torznab-key">API key</Label>
            <Input
              id="public-torznab-key"
              type="password"
              revealLabel="API key"
              autoComplete="off"
              readOnly
              value={credential}
              className="font-mono text-xs"
            />
            <CopyButton
              value={credential}
              label="Copy API key"
              manualCopyMessage="Clipboard access is unavailable. Reveal the API key and copy it manually."
              successMessage="Copied to your clipboard. Keep it private."
            />
          </div>
          <Disclosure title="Full endpoint URL">
            <div className="field">
              <Label htmlFor="public-torznab-full">Endpoint URL</Label>
              <Input
                id="public-torznab-full"
                type="password"
                revealLabel="endpoint URL"
                autoComplete="off"
                spellCheck={false}
                readOnly
                value={full}
                className="font-mono text-xs"
              />
              <CopyButton
                value={full}
                label="Copy endpoint URL"
                manualCopyMessage="Clipboard access is unavailable. Reveal the endpoint URL and copy it manually."
                successMessage="Copied to your clipboard. Keep it private."
              />
            </div>
          </Disclosure>
        </section>
      )}
    </div>
  )
}
