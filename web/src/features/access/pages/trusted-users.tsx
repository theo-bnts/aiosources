import { QUERY_KEYS } from '@/lib/query-keys'
import { useTrustedUsers } from '@/lib/use-shared-queries'
import { FloppyDiskIcon, PencilSimpleIcon, PlusIcon, TrashIcon } from '@phosphor-icons/react'
import { useState } from 'react'
import { useMutation } from '@tanstack/react-query'

import { api, queryClient, isConflictError, ApiError } from '@/lib/api'
import { activeAlerts } from '@/lib/format'
import type { TrustedUser, Items } from '@/lib/types'
import { trustedPermissionControls } from '@/features/access/lib/trusted-users'
import {
  useSaveVirusTotal,
  useVirusTotalSettings,
} from '@/features/administration/lib/virustotal-settings'
import type { VirusTotalSettings } from '@/lib/virustotal-types'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { Disclosure } from '@/components/ui/disclosure'
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogFooter,
} from '@/components/ui/dialog'
import { ConfirmAction, Empty, ErrorNotice, Loading, ResultCount } from '@/components/common'
import { PageActions } from '@/components/page-actions'
import { AccessSwitch } from '@/features/access/components/access-switch'
import { AccessPermissions } from '@/features/access/components/access-permissions'
import { CredentialPolicyControls } from '@/features/connections/components/credential-policy-controls'
import {
  clearPublicCredentials,
  useRequestController,
} from '@/features/connections/components/public-connection-fields'
import { PublicAccessCard } from '@/features/access/components/public-access-settings'
import {
  PublicCatalogSettings,
  TrustedCatalogSettings,
} from '@/features/access/components/public-catalog-settings'
import { SettingsSections } from '@/features/settings/components/settings-sections'
import { rebaseDraft } from '@/lib/rebase-draft'
import { RevisionConflict } from '@/components/revision-form-footer'

const emptyUser: TrustedUser = {
  id: '',
  email: '',
  enabled: false,
  revision: 0,
  created_at: '',
  updated_at: '',
  trending_enabled: true,
  search_enabled: true,
  seeders_enabled: true,
  alerts_enabled: false,
  torznab_enabled: true,
  stremio_enabled: true,
  catalog_enabled: true,
  use_instance_debrid: true,
  use_instance_announces: true,
}

function isTrustedUserAntivirusAllowed(
  userID: string,
  settings: VirusTotalSettings | undefined,
): boolean {
  if (!settings) return false
  const override = userID ? settings.user_overrides[userID] : undefined
  if (override === 'allow') return true
  if (override === 'deny') return false
  return settings.allow_trusted
}

function summarizeUserPermissions(user: TrustedUser, allowAntivirus: boolean): string {
  const names = trustedPermissionControls
    .filter(([key]) => user[key])
    .map(([, label]) =>
      label
        .replace(/^Allow /, '')
        .replace(/ connections$/, '')
        .replace(/^./, (value) => value.toUpperCase()),
    )
  if (allowAntivirus) names.push('Antivirus')
  return names.join(' · ') || 'No features enabled'
}

export default function TrustedUsersPage() {
  const query = useTrustedUsers()
  const vtQuery = useVirusTotalSettings()
  const [editing, setEditing] = useState<TrustedUser | null>(null)
  const refresh = () => queryClient.invalidateQueries({ queryKey: QUERY_KEYS.trustedUsers })
  const setEnabled = async (user: TrustedUser, enabled: boolean) => {
    await api(`/trusted-users/${encodeURIComponent(user.id)}`, {
      method: 'PUT',
      body: JSON.stringify({ ...user, enabled }),
    })
    await refresh()
  }
  const enable = useMutation({ mutationFn: (user: TrustedUser) => setEnabled(user, true) })
  return (
    <div className="page">
      <PageActions>
        <Button onClick={() => setEditing({ ...emptyUser })}>
          <PlusIcon aria-hidden="true" />
          Add user
        </Button>
      </PageActions>
      <PublicAccessCard />
      <ErrorNotice error={enable.error} scope="action" />
      <ErrorNotice error={query.error} retry={() => void query.refetch()} />
      {query.isPending ? (
        <Loading label="Loading trusted users" />
      ) : (
        query.data && (
          <>
            <ResultCount total={query.data.items.length} label="trusted users" />
            {!query.data.items.length ? (
              <Empty
                title="No trusted users"
                description="Create an account to let someone use your catalog and debrid services without administration access."
              />
            ) : (
              <div className="grid items-stretch gap-4 xl:grid-cols-2">
                {query.data.items.map((user) => {
                  const antivirus = vtQuery.data?.settings
                  const allowAntivirus = Boolean(
                    antivirus?.enabled && isTrustedUserAntivirusAllowed(user.id, antivirus),
                  )
                  return (
                    <section className="section-card" key={user.id}>
                      <div className="flex min-w-0 items-center justify-between gap-4">
                        <h2 className="section-title min-w-0 break-all">{user.email}</h2>
                        <AccessSwitch
                          label={`Enable ${user.email}`}
                          enabled={user.enabled}
                          pending={enable.isPending}
                          title="Disable trusted user?"
                          description="This signs the user out and revokes their links and saved keys. Enabling the account again does not restore them."
                          enable={() => enable.mutate(user)}
                          disable={() => setEnabled(user, false)}
                        />
                      </div>
                      <p className="help">{summarizeUserPermissions(user, allowAntivirus)}</p>
                      <div className="flex flex-wrap gap-2">
                        <Button variant="outline" onClick={() => setEditing(user)}>
                          <PencilSimpleIcon aria-hidden="true" />
                          Edit
                        </Button>
                        <ConfirmAction
                          title="Delete trusted user?"
                          description={`This permanently deletes the account${user.active_alerts ? ` with its ${activeAlerts(user.active_alerts)}` : ''} and revokes its sessions and connection links. Instance credentials and catalog data are retained.`}
                          label="Delete user"
                          variant="destructive"
                          action={async () => {
                            await api(`/trusted-users/${encodeURIComponent(user.id)}`, {
                              method: 'DELETE',
                              body: JSON.stringify({ revision: user.revision }),
                            })
                            await refresh()
                          }}
                          trigger={
                            <Button variant="destructive">
                              <TrashIcon aria-hidden="true" />
                              Delete
                            </Button>
                          }
                        />
                      </div>
                    </section>
                  )
                })}
              </div>
            )}
          </>
        )
      )}
      <SettingsSections>
        <PublicCatalogSettings />
        <TrustedCatalogSettings />
      </SettingsSections>
      {editing && (
        <UserEditor
          key={`${editing.id}:${editing.revision}`}
          original={editing}
          close={() => setEditing(null)}
          saved={refresh}
        />
      )}
    </div>
  )
}

function UserEditor({
  original,
  close,
  saved,
}: {
  original: TrustedUser
  close: () => void
  saved: () => Promise<unknown>
}) {
  const [base, setBase] = useState(original)
  const [value, setValue] = useState(original)
  const [password, setPassword] = useState('')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>()
  const request = useRequestController()
  const vtQuery = useVirusTotalSettings()
  const saveVT = useSaveVirusTotal()
  const vtSettings = vtQuery.data?.settings
  const savedAntivirus = isTrustedUserAntivirusAllowed(value.id, vtSettings)
  const [antivirusDraft, setAntivirusDraft] = useState<boolean | null>(null)
  const currentAntivirus = antivirusDraft ?? savedAntivirus

  const coreChanged = password !== '' || JSON.stringify(value) !== JSON.stringify(base)
  const vtChanged = Boolean(
    vtSettings && antivirusDraft !== null && antivirusDraft !== savedAntivirus,
  )
  const dirty = !value.id || coreChanged || vtChanged
  const changed = coreChanged || vtChanged
  const conflict = isConflictError(error)
  const reload = useMutation({
    mutationFn: async () => {
      const { items } = await api<Items<TrustedUser>>('/trusted-users')
      const latest = items?.find((user) => user.id === value.id)
      if (!latest) throw new ApiError(404, 'This account no longer exists.')
      return latest
    },
    onSuccess: async (latest) => {
      await queryClient.invalidateQueries({ queryKey: QUERY_KEYS.virustotalSettings })
      setValue((draft) => rebaseDraft(draft, base, latest))
      setBase(latest)
      setError(undefined)
    },
  })
  const busy = pending || reload.isPending
  async function save(formElement: HTMLFormElement) {
    if (busy) return
    const form = new FormData(formElement)
    const controller = new AbortController()
    request.current = controller
    setPending(true)
    setError(undefined)
    try {
      // Native form values support password managers. Credentials never enter
      // the query/mutation cache or browser storage.
      const proof = String(form.get('password') ?? '')
      let savedUserID = value.id
      if (!value.id || coreChanged) {
        const result = await api<TrustedUser>(
          `/trusted-users${value.id ? '/' + encodeURIComponent(value.id) : ''}`,
          {
            method: value.id ? 'PUT' : 'POST',
            signal: controller.signal,
            body: JSON.stringify({
              email: String(form.get('email') ?? ''),
              enabled: value.enabled,
              revision: value.revision,
              trending_enabled: value.trending_enabled,
              search_enabled: value.search_enabled,
              seeders_enabled: value.seeders_enabled,
              alerts_enabled: value.alerts_enabled,
              stremio_enabled: value.stremio_enabled,
              torznab_enabled: value.torznab_enabled,
              catalog_enabled: value.catalog_enabled,
              use_instance_debrid: value.use_instance_debrid,
              use_instance_announces: value.use_instance_announces,
              ...(proof ? { password: proof } : {}),
            }),
          },
        )
        savedUserID = result.id
        clearPublicCredentials(formElement)
        setPassword('')
        setBase(result)
        setValue(result)
        await saved()
      }
      if (vtChanged && vtSettings && savedUserID) {
        const nextOverrides = { ...vtSettings.user_overrides }
        if (currentAntivirus === vtSettings.allow_trusted) {
          delete nextOverrides[savedUserID]
        } else {
          nextOverrides[savedUserID] = currentAntivirus ? 'allow' : 'deny'
        }
        await saveVT.mutateAsync({ ...vtSettings, user_overrides: nextOverrides })
      }
      if (controller.signal.aborted) return
      close()
    } catch (error) {
      if (!controller.signal.aborted) setError(error)
    } finally {
      form.delete('password')
      if (!controller.signal.aborted) setPending(false)
    }
  }
  return (
    <Dialog
      open
      unsavedChanges={{ dirty: changed, label: 'Trusted user', pending }}
      onOpenChange={(open) => {
        if (!open && !pending) close()
      }}
    >
      <DialogContent aria-describedby={undefined} showCloseButton={!pending}>
        <DialogHeader>
          <div className="flex flex-wrap items-center justify-between gap-4">
            <DialogTitle>{value.id ? 'Edit trusted user' : 'Add trusted user'}</DialogTitle>
            <Switch
              aria-label="Enable account"
              checked={value.enabled}
              disabled={pending}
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
            void save(event.currentTarget)
          }}
        >
          <fieldset className="min-w-0 space-y-4" disabled={busy}>
            <div className="field">
              <Label htmlFor="trusted-email">Email</Label>
              <Input
                id="trusted-email"
                type="email"
                name="email"
                autoComplete="off"
                required
                maxLength={254}
                placeholder="user@example.com"
                value={value.email}
                onChange={(e) => {
                  if (error) setError(undefined)
                  setValue({ ...value, email: e.target.value })
                }}
              />
            </div>
            <div className="field">
              <Label
                htmlFor="trusted-password"
                help={
                  value.id
                    ? 'Leave empty to keep the current password. Replacing it revokes all sessions and connection links. There is no email recovery; the administrator sets a new password here.'
                    : 'Use at least 12 characters. Share the credentials with the user yourself; no email is sent.'
                }
              >
                {value.id ? 'Replace password' : 'Password'}
              </Label>
              <Input
                id="trusted-password"
                name="password"
                type="password"
                revealLabel="user password"
                autoComplete="new-password"
                required={!value.id}
                minLength={12}
                maxLength={1024}
                placeholder={
                  value.id ? 'Leave empty to keep current password' : 'At least 12 characters'
                }
                value={password}
                onChange={(e) => {
                  if (error) setError(undefined)
                  setPassword(e.target.value)
                }}
              />
            </div>
            <Disclosure
              title="Permissions"
              help="Accounts never have administration access. Antivirus scanning changes keep existing sessions and links."
            >
              <AccessPermissions
                id="trusted"
                value={value}
                includeAlerts
                onChange={(change) => setValue({ ...value, ...change })}
                antivirus={
                  vtSettings
                    ? {
                        checked: currentAntivirus,
                        scanningEnabled: vtSettings.enabled,
                        onChange: (checked) => setAntivirusDraft(checked),
                        help: 'Offer optional antivirus scanning on server-relayed downloads using this instance’s configured provider and quota.',
                      }
                    : undefined
                }
              />
            </Disclosure>
            <Disclosure title="Credentials">
              <CredentialPolicyControls
                id="trusted-credentials"
                value={value}
                onChange={(change) => setValue({ ...value, ...change })}
              />
            </Disclosure>
          </fieldset>
          {base.id && base.enabled && coreChanged && (
            <p role="status" className="notice notice-warning">
              Saving signs this user out and revokes their links and saved keys.
            </p>
          )}
          <ErrorNotice error={reload.error} />
          {conflict ? (
            <RevisionConflict
              subject="This account"
              reload="keep"
              reloading={reload.isPending}
              onReload={() => reload.mutate()}
            />
          ) : (
            <ErrorNotice error={error} />
          )}
          <DialogFooter>
            <Button
              type="submit"
              disabled={!dirty || conflict || reload.isPending}
              loading={pending}
            >
              <FloppyDiskIcon aria-hidden="true" />
              {value.id ? 'Save' : 'Create user'}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
