import { CloudCheckIcon, LinkIcon, PlusIcon } from '@phosphor-icons/react'
import { useEffect, useRef, useState } from 'react'
import { Link, useLocation } from 'react-router-dom'
import { api } from '@/lib/api'
import { buildStremioInstallURL } from '@/features/connections/lib/connection-options'
import { serviceNames } from '@/lib/debrid-providers'
import {
  preferenceManifest,
  preferenceManifestError,
  resolvedLanguage,
  useLanguagePreferences,
  type InstallationOptions,
} from '@/lib/language-preferences'
import {
  forgetRejectedCredential,
  isCurrentPublicCredential,
  savePublicCredential,
  usePublicCredential,
  type PublicInstallation,
} from '@/features/connections/lib/public-credentials'
import {
  hasVisitorDebridTab,
  pruneVisitorOptions,
  type PublicInfo,
} from '@/features/connections/lib/public-types'
import { visitorRoutes } from '@/app/navigation/routes'
import { useSessionExpired } from '@/lib/session-events'
import { useRequestController } from '@/lib/use-request-controller'
import { Empty, ErrorNotice } from '@/components/common'
import {
  ConnectionAddressNotice,
  connectionReady,
} from '@/features/access/components/connection-address-notice'
import { ConnectionSummaryPreview } from '@/features/connections/components/connection-summary'
import { CopyButton } from '@/components/copy-button'
import { InstallationFilters } from '@/features/connections/components/installation-filters'
import { LanguageFilter } from '@/components/language-filter'
import { ResultSorting } from '@/components/result-controls'
import { Button } from '@/components/ui/button'
import { InfoTip } from '@/components/ui/info-tip'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

export function PublicStremioEntry({ info }: { info: PublicInfo }) {
  const location = useLocation()
  const credential = usePublicCredential(info.credential_scope)
  const [preferences, setPreferences] = useLanguagePreferences()
  const [installationOptions, setInstallationOptions] = useState<InstallationOptions>({})
  const [manifest, setManifest] = useState('')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const request = useRequestController()
  const manifestCredential = useRef('')
  const r = visitorRoutes(info.trusted ? '/trusted' : '/public')
  const needsDebrid = !info.use_instance_debrid && !credential?.services.length
  const showDebridLink = hasVisitorDebridTab(info)
  const availableServices =
    info.use_instance_debrid || !credential?.services.length
      ? (info.providers ?? [])
      : (info.providers ?? []).filter((provider) => credential.services.includes(provider.id))
  const manifestError = preferenceManifestError(manifest, installationOptions, preferences)
  useEffect(() => {
    setManifest('')
  }, [location.pathname])
  useSessionExpired(() => {
    request.current?.abort()
    setPending(false)
    setError(null)
    setManifest('')
  })
  useEffect(() => {
    if (credential?.credential !== manifestCredential.current) setManifest('')
  }, [credential])
  useEffect(() => {
    const next = pruneVisitorOptions(
      installationOptions,
      info.sources ?? info.private_sources,
      Boolean(info.sources),
    )
    if (next) {
      setInstallationOptions(next)
      setManifest((current) => (current ? preferenceManifest(current, preferences, next) : ''))
    }
  }, [info, installationOptions, preferences])
  async function create() {
    if (request.current || needsDebrid) return
    const controller = new AbortController()
    request.current = controller
    setPending(true)
    setError(null)
    setManifest('')
    try {
      const result = await api<PublicInstallation>(
        `/${info.trusted ? 'trusted' : 'public'}/install`,
        {
          method: 'POST',
          cache: 'no-store',
          signal: controller.signal,
          body: JSON.stringify({
            services: {},
            ...(credential ? { credential: credential.credential } : {}),
            preferences: {
              ...preferences,
              language: resolvedLanguage(preferences),
              ...installationOptions,
            },
          }),
        },
      )
      if (
        !controller.signal.aborted &&
        isCurrentPublicCredential(credential?.credential, info.credential_scope)
      ) {
        manifestCredential.current = result.credential
        savePublicCredential(result, info.credential_scope)
        setManifest(result.manifest_url)
      }
    } catch (caught) {
      if (
        !controller.signal.aborted &&
        isCurrentPublicCredential(credential?.credential, info.credential_scope)
      ) {
        forgetRejectedCredential(caught, credential?.credential, info)
        setError(caught)
      }
    } finally {
      if (request.current === controller) request.current = null
      if (!controller.signal.aborted) setPending(false)
    }
  }
  const installURL = buildStremioInstallURL(manifest)
  if (needsDebrid)
    return (
      <div className="page">
        <ConnectionAddressNotice info={info} />
        {error ? <ErrorNotice error={error} /> : null}
        <Empty
          icon={CloudCheckIcon}
          title="Connect your debrid services"
          description="Connect at least one debrid service first to create a Stremio installation link. Your keys are stored only on this browser and reused across tabs."
          action={
            <Button asChild variant="outline">
              <Link to={r.debrid}>
                <CloudCheckIcon aria-hidden="true" />
                Configure Debrid
              </Link>
            </Button>
          }
        />
      </div>
    )
  return (
    <div className="page">
      <ConnectionAddressNotice info={info} />
      <section className="section-card">
        <h2 className="section-title">Create installation link</h2>
        <ConnectionSummaryPreview
          format="stremio"
          config={{
            format: 'stremio',
            stream_preferences: {
              ...preferences,
              language: resolvedLanguage(preferences),
              ...installationOptions,
            },
          }}
          sources={info.sources}
          selectedSourceIDs={installationOptions.sources}
          showSources={Boolean(info.sources)}
        />
        <form
          aria-label="Create installation link"
          className="space-y-5"
          onSubmit={(event) => {
            event.preventDefault()
            void create()
          }}
        >
          <fieldset disabled={pending} className="min-w-0 space-y-5">
            <InstallationFilters
              value={installationOptions}
              onChange={(next) => {
                setInstallationOptions(next)
                setManifest((current) =>
                  current ? preferenceManifest(current, preferences, next) : '',
                )
              }}
              sources={info.sources ?? info.private_sources ?? []}
              services={availableServices}
              showSources={Boolean(info.sources)}
            >
              <LanguageFilter
                layout="stacked"
                value={preferences}
                sorting={installationOptions.sorting?.some((rule) => rule.field === 'language')}
                onChange={(next) => {
                  setPreferences(next)
                  setManifest((current) =>
                    current ? preferenceManifest(current, next, installationOptions) : '',
                  )
                }}
              />
            </InstallationFilters>
            <ResultSorting
              value={installationOptions.sorting}
              language
              sources={Boolean(info.sources)}
              onChange={(sorting) => {
                const next = { ...installationOptions, sorting }
                setInstallationOptions(next)
                setManifest((current) =>
                  current ? preferenceManifest(current, preferences, next) : '',
                )
              }}
            />
            {showDebridLink && (
              <p className="text-sm text-muted-foreground">
                {!info.use_instance_debrid && credential?.services.length
                  ? `Using ${credential.services.map((id) => serviceNames[id] ?? id).join(', ')}${
                      credential.announces?.length
                        ? ` · ${credential.announces.length} private ${credential.announces.length === 1 ? 'announce' : 'announces'}`
                        : ''
                    }. `
                  : credential?.announces?.length
                    ? `Using ${credential.announces.length} private ${credential.announces.length === 1 ? 'announce' : 'announces'}. `
                    : 'Private sources without your own announce URL are limited to known cached results. '}
                <Link className="data-link" to={r.debrid}>
                  Manage in Debrid
                </Link>
              </p>
            )}
            {manifestError && (
              <p className="notice notice-error" role="alert">
                {manifestError}
              </p>
            )}
          </fieldset>
          <ErrorNotice error={error} />
          <div className="flex flex-wrap gap-3">
            <Button
              type="submit"
              disabled={Boolean(manifestError) || !connectionReady(info)}
              loading={pending}
            >
              <LinkIcon aria-hidden="true" />
              Create installation link
            </Button>
          </div>
        </form>
      </section>
      {manifest && !manifestError && (
        <section className="section-card">
          <div className="flex min-w-0 items-center gap-1.5">
            <h2 className="section-title">Connect your client</h2>
            <InfoTip label="Connect your client">
              <p>
                Install this manifest in Stremio, Nuvio, or AIOStreams. This encrypted link gives
                access to your service configuration. Keep it private.
              </p>
              <p>
                Creating another link does not revoke this one. If it leaks, ask the administrator
                to revoke it, or replace your key at the debrid service.
              </p>
            </InfoTip>
          </div>
          <div className="field">
            <Label htmlFor="public-manifest">Manifest URL</Label>
            <Input
              id="public-manifest"
              value={manifest}
              type="password"
              revealLabel="manifest URL"
              autoComplete="off"
              spellCheck={false}
              readOnly
              className="font-mono text-xs"
            />
          </div>
          <div className="toolbar items-start">
            <CopyButton
              value={manifest}
              label="Copy manifest URL"
              variant="default"
              manualCopyMessage="Clipboard access is unavailable. Reveal the manifest URL and copy it manually."
              successMessage="Copied to your clipboard. Keep it private."
            />
            {installURL && (
              <Button variant="outline" asChild>
                <a href={installURL}>
                  <PlusIcon aria-hidden="true" />
                  Install in Stremio
                </a>
              </Button>
            )}
          </div>
        </section>
      )}
    </div>
  )
}
