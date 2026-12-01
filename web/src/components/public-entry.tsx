import { CloudCheckIcon, LinkIcon, PlusIcon } from '@phosphor-icons/react'
import { LanguageFilter } from '@/components/language-filter'
import {
  useLanguagePreferences,
  resolvedLanguage,
  preferenceManifest,
  preferenceManifestError,
} from '@/lib/language-preferences'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Link, Navigate, useLocation } from 'react-router-dom'
import { api, ApiError } from '@/lib/api'
import { serviceNames } from '@/lib/debrid'
import { visitorRoutes } from '@/lib/routes'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Empty, ErrorNotice, Loading } from '@/components/common'
import { CopyButton } from '@/components/copy-button'
import { Login } from '@/components/login'
import { buildStremioInstallURL } from '@/lib/connection-options'
import {
  hasVisitorDebridTab,
  pruneVisitorOptions,
  resolveVisitorSection,
  useRequestController,
  useSessionExpired,
  useVisitorConfig,
  type PublicInfo,
} from '@/components/public-connection-fields'
import { PublicDebridEntry } from '@/components/public-debrid-entry'
import { PublicSharedCatalogEntry } from '@/components/public-shared-catalog-entry'
import { PublicTorznabEntry } from '@/components/public-torznab-entry'
import { PublicSearchEntry } from '@/components/public-search-entry'
import {
  forgetPublicCredential,
  isCurrentPublicCredential,
  savePublicCredential,
  usePublicCredential,
  type PublicInstallation,
} from '@/lib/public-credentials'
import { InstallationFilters } from '@/components/installation-filters'
import { ConnectionSummaryPreview } from '@/components/connection-summary'
import type { InstallationOptions } from '@/lib/language-preferences'
import { ResultSorting } from '@/components/result-controls'

export function PublicEntry({
  layout = (content) => content,
}: {
  layout?: (content: ReactNode) => ReactNode
}) {
  const location = useLocation()
  const info = useVisitorConfig(false)
  if (info.isPending)
    return (
      <main className="mx-auto max-w-sm px-6 py-24">
        <Loading label="Checking public access" />
      </main>
    )
  if (info.error && !info.data)
    return (
      <main className="mx-auto max-w-md px-6 py-24">
        <ErrorNotice error={info.error} retry={() => void info.refetch()} />
      </main>
    )
  if (!info.data?.enabled) return <Login />
  const { section, available, validPath, fallbackTarget, canonicalPath } = resolveVisitorSection(
    info.data,
    location.pathname,
    '/public',
  )
  if (!validPath || !available) {
    return fallbackTarget ? <Navigate to={fallbackTarget} replace /> : <Login />
  }
  if (canonicalPath && canonicalPath !== location.pathname) {
    return (
      <Navigate
        to={`${canonicalPath}${location.search}${location.hash}`}
        state={location.state}
        replace
      />
    )
  }
  if (section === 'debrid') return layout(<PublicDebridEntry info={info.data} />)
  if (section === 'search' || section === 'trending')
    return layout(<PublicSearchEntry info={info.data} />)
  if (section === 'catalog')
    return layout(<PublicSharedCatalogEntry key={info.data.catalog_revision} info={info.data} />)
  if (section === 'torznab') return layout(<PublicTorznabEntry info={info.data} />)
  return layout(<PublicStremioEntry info={info.data} />)
}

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
        if (caught instanceof ApiError && caught.status === 401)
          forgetPublicCredential(credential?.credential, info.credential_scope)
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
          className="space-y-5"
          onSubmit={(event) => {
            event.preventDefault()
            void create()
          }}
        >
          <fieldset disabled={pending} className="space-y-5">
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
              <p className="text-sm text-destructive" role="alert">
                {manifestError}
              </p>
            )}
          </fieldset>
          <ErrorNotice error={error} />
          <div className="flex flex-wrap gap-3">
            <Button type="submit" disabled={pending || Boolean(manifestError)}>
              <LinkIcon aria-hidden="true" />
              {pending ? 'Creating link…' : 'Create installation link'}
            </Button>
          </div>
        </form>
      </section>
      {manifest && !manifestError && (
        <section className="section-card">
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
            />
          </div>
          <p className="help">
            This encrypted link gives access to your service configuration. Keep it private.
          </p>
          <div className="flex flex-wrap gap-3">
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
