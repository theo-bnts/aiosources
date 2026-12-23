import { QUERY_KEYS } from '@/lib/query-keys'
import { ArrowSquareOutIcon, FloppyDiskIcon, PencilSimpleIcon } from '@phosphor-icons/react'
import { useEffect, useRef, useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { Link, useLocation } from 'react-router-dom'
import { api, isRevisionConflict, LIVE_REFRESH_INTERVAL, queryClient } from '@/lib/api'
import { routes } from '@/app/navigation/routes'
import { useSettingDestination } from '@/app/navigation/settings-navigation'
import { trustedPermissionControls } from '@/features/access/lib/trusted-users'
import {
  useSaveVirusTotal,
  useVirusTotalSettings,
} from '@/features/administration/lib/virustotal-settings'
import { Button } from '@/components/ui/button'
import { InfoTip } from '@/components/ui/info-tip'
import { Switch } from '@/components/ui/switch'
import { Disclosure } from '@/components/ui/disclosure'
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { ErrorNotice, Loading } from '@/components/common'
import { AccessSwitch } from '@/features/access/components/access-switch'
import { AccessPermissions } from '@/features/access/components/access-permissions'
import { CredentialPolicyControls } from '@/features/connections/components/credential-policy-controls'

export type PublicAccess = {
  revision: number
  enabled: boolean
  trending_enabled: boolean
  search_enabled: boolean
  seeders_enabled: boolean
  stremio_enabled: boolean
  torznab_enabled: boolean
  catalog_enabled: boolean
  use_instance_debrid: boolean
  use_instance_announces: boolean
}

function samePublicAccess(a: PublicAccess, b: PublicAccess): boolean {
  return (
    a.enabled === b.enabled &&
    a.trending_enabled === b.trending_enabled &&
    a.search_enabled === b.search_enabled &&
    a.seeders_enabled === b.seeders_enabled &&
    a.stremio_enabled === b.stremio_enabled &&
    a.torznab_enabled === b.torznab_enabled &&
    a.catalog_enabled === b.catalog_enabled &&
    a.use_instance_debrid === b.use_instance_debrid &&
    a.use_instance_announces === b.use_instance_announces
  )
}

// Mirrors the generations changed by SetPublicAccess in internal/store/public_access.go.
function revokesPublicLinks(base: PublicAccess, value: PublicAccess): boolean {
  return (
    base.enabled &&
    (!value.enabled ||
      (base.stremio_enabled && !value.stremio_enabled) ||
      (base.torznab_enabled && !value.torznab_enabled) ||
      (base.catalog_enabled && !value.catalog_enabled) ||
      base.use_instance_debrid !== value.use_instance_debrid ||
      base.use_instance_announces !== value.use_instance_announces)
  )
}

function summarizePublicPermissions(access: PublicAccess, allowAntivirus: boolean): string {
  const names = trustedPermissionControls
    .filter(([key]) => key !== 'alerts_enabled' && access[key])
    .map(([, label]) =>
      label
        .replace(/^Allow /, '')
        .replace(/ connections$/, '')
        .replace(/^./, (value) => value.toUpperCase()),
    )
  if (allowAntivirus) names.push('Antivirus')
  return names.join(' · ') || 'No features enabled'
}

async function savePublicAccess(value: PublicAccess): Promise<PublicAccess> {
  await api('/public-access', { method: 'PUT', body: JSON.stringify(value) })
  const next = { ...value, revision: value.revision + 1 }
  queryClient.setQueryData(QUERY_KEYS.publicAccess, next)
  await Promise.all([
    queryClient.invalidateQueries({ queryKey: QUERY_KEYS.publicAccess }),
    queryClient.invalidateQueries({ queryKey: QUERY_KEYS.publicConfig }),
    queryClient.invalidateQueries({ queryKey: QUERY_KEYS.publicCatalogPolicy }),
  ])
  return next
}

export function PublicAccessCard() {
  const query = useQuery({
    queryKey: QUERY_KEYS.publicAccess,
    queryFn: ({ signal }) => api<PublicAccess>('/public-access', { signal }),
    refetchInterval: LIVE_REFRESH_INTERVAL,
  })
  const vtQuery = useVirusTotalSettings()
  const [editing, setEditing] = useState(false)
  const location = useLocation()
  const destination = useSettingDestination()
  const handledSetting = useRef<{ key: string; opened: boolean } | null>(null)
  const needsDialog = Boolean(
    destination &&
    destination.id.startsWith('public.') &&
    destination.id !== 'public.enabled' &&
    !destination.id.startsWith('public.catalog-'),
  )
  useEffect(() => {
    const navKey = `${location.key}:${location.hash}`
    if (handledSetting.current?.key === navKey) return
    if (!needsDialog) {
      const shouldClose = Boolean(handledSetting.current?.opened)
      handledSetting.current = { key: navKey, opened: false }
      if (shouldClose) setEditing(false)
      return
    }
    if (!query.data) return
    handledSetting.current = { key: navKey, opened: true }
    setEditing(true)
  }, [needsDialog, query.data, location.key, location.hash])

  const enable = useMutation({ mutationFn: savePublicAccess })

  const current = query.data
  const antivirus = vtQuery.data?.settings
  const allowAntivirus = Boolean(antivirus?.enabled && antivirus.allow_public)

  return (
    <>
      <ErrorNotice error={enable.error} scope="action" />
      <ErrorNotice error={query.error} retry={() => void query.refetch()} />
      {query.isPending ? (
        <Loading label="Loading public access" />
      ) : (
        current && (
          <div className="grid items-stretch gap-4 xl:grid-cols-2">
            <section className="section-card" aria-label="Public access">
              <div className="flex min-w-0 items-center justify-between gap-4">
                <div className="flex min-w-0 items-center gap-1.5">
                  <h2 className="section-title min-w-0">Public access</h2>
                  <InfoTip label="Public access">
                    Visitors can use the selected features without an account. While this is on,
                    search engines can also list the home page and public pages, without guarantee.
                    Personal links never appear there. Search engines take from a few days to
                    several weeks, sometimes longer, to follow a change.
                  </InfoTip>
                </div>
                <AccessSwitch
                  id="public-access-enabled"
                  label="Enable public access"
                  enabled={current.enabled}
                  pending={enable.isPending}
                  title="Disable public access?"
                  description="This revokes every public link. Enabling public access again does not restore them."
                  enable={() => enable.mutate({ ...current, enabled: true })}
                  disable={() => savePublicAccess({ ...current, enabled: false })}
                />
              </div>
              <p className="help">{summarizePublicPermissions(current, allowAntivirus)}</p>
              <div className="flex flex-wrap gap-2">
                <Button variant="outline" onClick={() => setEditing(true)}>
                  <PencilSimpleIcon aria-hidden="true" />
                  Edit
                </Button>
                {current.enabled && (
                  <Button variant="outline" asChild>
                    <Link to={routes.public.base}>
                      <ArrowSquareOutIcon aria-hidden="true" />
                      Open homepage
                    </Link>
                  </Button>
                )}
              </div>
            </section>
          </div>
        )
      )}
      {editing && current && (
        <PublicAccessEditor
          original={current}
          latestRevision={current.revision}
          close={() => setEditing(false)}
        />
      )}
    </>
  )
}

function PublicAccessEditor({
  original,
  latestRevision,
  close,
}: {
  original: PublicAccess
  latestRevision: number
  close: () => void
}) {
  const [base, setBase] = useState(original)
  const [value, setValue] = useState(original)
  const [pending, setPending] = useState(false)
  const [reloading, setReloading] = useState(false)
  const [error, setError] = useState<unknown>()
  const [vtError, setVTError] = useState<unknown>()
  const vtQuery = useVirusTotalSettings()
  const saveVT = useSaveVirusTotal()
  const savedAntivirus = Boolean(vtQuery.data?.settings.allow_public)
  const [antivirusDraft, setAntivirusDraft] = useState<boolean | null>(null)
  const currentAntivirus = antivirusDraft ?? savedAntivirus

  const coreChanged = !samePublicAccess(value, base)
  const vtChanged = antivirusDraft !== null && antivirusDraft !== savedAntivirus
  const dirty = coreChanged || vtChanged
  const conflict = isRevisionConflict(base.revision, latestRevision, error)

  async function reloadLatest() {
    if (pending || reloading) return
    setReloading(true)
    setError(undefined)
    setVTError(undefined)
    try {
      const latest = await api<PublicAccess>('/public-access')
      await queryClient.cancelQueries({ queryKey: QUERY_KEYS.publicAccess })
      queryClient.setQueryData(QUERY_KEYS.publicAccess, latest)
      void queryClient.invalidateQueries({ queryKey: QUERY_KEYS.virustotalSettings })
      setValue((prev) => ({
        ...latest,
        enabled: prev.enabled !== base.enabled ? prev.enabled : latest.enabled,
        trending_enabled:
          prev.trending_enabled !== base.trending_enabled
            ? prev.trending_enabled
            : latest.trending_enabled,
        seeders_enabled:
          prev.seeders_enabled !== base.seeders_enabled
            ? prev.seeders_enabled
            : latest.seeders_enabled,
        search_enabled:
          prev.search_enabled !== base.search_enabled ? prev.search_enabled : latest.search_enabled,
        stremio_enabled:
          prev.stremio_enabled !== base.stremio_enabled
            ? prev.stremio_enabled
            : latest.stremio_enabled,
        torznab_enabled:
          prev.torznab_enabled !== base.torznab_enabled
            ? prev.torznab_enabled
            : latest.torznab_enabled,
        catalog_enabled:
          prev.catalog_enabled !== base.catalog_enabled
            ? prev.catalog_enabled
            : latest.catalog_enabled,
        use_instance_debrid:
          prev.use_instance_debrid !== base.use_instance_debrid
            ? prev.use_instance_debrid
            : latest.use_instance_debrid,
        use_instance_announces:
          prev.use_instance_announces !== base.use_instance_announces
            ? prev.use_instance_announces
            : latest.use_instance_announces,
      }))
      setBase(latest)
    } catch (err) {
      setError(err)
    } finally {
      setReloading(false)
    }
  }

  async function submit() {
    if (pending || reloading || !dirty || conflict) return
    setPending(true)
    setError(undefined)
    setVTError(undefined)
    let savedCore = false
    try {
      if (coreChanged) {
        const latest = await savePublicAccess(value)
        if (latest) {
          setBase(latest)
          setValue(latest)
        }
        savedCore = true
      }
      if (vtChanged && vtQuery.data) {
        try {
          await saveVT.mutateAsync({ ...vtQuery.data.settings, allow_public: currentAntivirus })
        } catch (err) {
          setVTError(err)
          return
        }
      }
      close()
    } catch (err) {
      if (!savedCore) setError(err)
    } finally {
      setPending(false)
    }
  }

  return (
    <Dialog
      open
      unsavedChanges={{ dirty, label: 'Public access', pending }}
      onOpenChange={(open) => {
        if (!open && !pending) close()
      }}
    >
      <DialogContent
        aria-describedby={undefined}
        data-settings-editor="public-access"
        showCloseButton={!pending}
      >
        <DialogHeader>
          <div className="flex flex-wrap items-center justify-between gap-4">
            <DialogTitle>Edit public access</DialogTitle>
            <Switch
              aria-label="Enable public access"
              checked={value.enabled}
              disabled={pending || reloading}
              onCheckedChange={(enabled) => {
                if (error) setError(undefined)
                setValue({ ...value, enabled })
              }}
            />
          </div>
        </DialogHeader>
        <form
          className="space-y-4"
          onSubmit={(event) => {
            event.preventDefault()
            void submit()
          }}
        >
          <fieldset className="min-w-0 space-y-4" disabled={pending || reloading}>
            <Disclosure
              title="Permissions"
              help="Visitors can use these features without an account. Administration and source definitions stay protected."
            >
              <AccessPermissions
                id="public"
                value={value}
                onChange={(patch) => setValue({ ...value, ...patch })}
                disabled={!value.enabled}
                antivirus={
                  vtQuery.data
                    ? {
                        checked: currentAntivirus,
                        scanningEnabled: vtQuery.data.settings.enabled,
                        onChange: (checked) => setAntivirusDraft(checked),
                        help: 'Allow optional antivirus scanning on server-relayed downloads using this instance’s quota.',
                      }
                    : undefined
                }
              />
            </Disclosure>
            <Disclosure title="Credentials">
              <CredentialPolicyControls
                id="public-credentials"
                value={value}
                onChange={(patch) => setValue({ ...value, ...patch })}
                disabled={!value.enabled}
              />
            </Disclosure>
          </fieldset>
          {revokesPublicLinks(base, value) && (
            <p role="status" className="notice notice-warning">
              Saving revokes existing public links.
            </p>
          )}
          {conflict && (
            <p role="status" className="notice notice-warning">
              Public access changed elsewhere. Reload the latest settings to review before saving.
            </p>
          )}
          <ErrorNotice error={error} />
          <ErrorNotice error={vtError} />
          <DialogFooter>
            {conflict && (
              <Button
                type="button"
                variant="outline"
                disabled={pending}
                loading={reloading}
                onClick={() => void reloadLatest()}
              >
                Load latest settings
              </Button>
            )}
            <Button type="submit" disabled={reloading || !dirty || conflict} loading={pending}>
              <FloppyDiskIcon aria-hidden="true" />
              Save
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
