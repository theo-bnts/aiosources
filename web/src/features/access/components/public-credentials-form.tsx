import { EraserIcon, FloppyDiskIcon, TrashIcon } from '@phosphor-icons/react'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { api } from '@/lib/api'
import { debridProviders, serviceNames } from '@/lib/debrid-providers'
import {
  forgetPublicCredential,
  forgetRejectedCredential,
  isCurrentPublicCredential,
  savePublicCredential,
  usePublicCredential,
  type PublicInstallation,
  clearPublicCredentials,
} from '@/features/connections/lib/public-credentials'
import { useUnsavedChanges } from '@/lib/unsaved-changes'
import type { PublicInfo } from '@/features/connections/lib/public-types'
import { useSessionExpired } from '@/lib/session-events'
import { useRequestController } from '@/lib/use-request-controller'
import { ConfirmAction, ErrorNotice } from '@/components/common'
import { connectionReady } from '@/features/access/components/connection-address-notice'
import { CredentialPageLink } from '@/features/connections/components/credential-page-link'
import { FormStatus } from '@/components/form-status'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { InfoTip } from '@/components/ui/info-tip'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

type CredentialCardProps = {
  info: PublicInfo
  saving: boolean
  busy: boolean
  showForget: boolean
  resetNonce: number
  onPendingChange: (pending: boolean) => void
  onForget: () => void
}

const emptyIDs: readonly string[] = []

function hasDraftSensitiveValue(form: HTMLFormElement | null): boolean {
  if (!form) return false
  for (const input of form.querySelectorAll<HTMLInputElement>('input[data-sensitive][name]')) {
    if (input.value.trim() !== '') return true
  }
  return false
}

function VisitorCredentialCard({
  mode,
  info,
  sectionId,
  formLabel,
  title,
  help,
  badges,
  items,
  savedIDs,
  saving,
  busy,
  emptyError,
  removalNotice,
  unsavedLabel,
  showForget,
  resetNonce,
  onPendingChange,
  onForget,
  renderField,
}: CredentialCardProps & {
  mode: 'debrid' | 'announces'
  sectionId?: string
  formLabel: string
  title: string
  help: ReactNode
  badges?: ReactNode
  items: readonly { id: string; name: string }[]
  savedIDs: readonly string[]
  emptyError: string
  removalNotice: string
  unsavedLabel: string
  renderField: (
    item: { id: string; name: string },
    state: { retained: boolean; removed: boolean; onRemove: () => void },
  ) => ReactNode
}) {
  const saved = usePublicCredential(info.credential_scope)
  const [removed, setRemoved] = useState<string[]>([])
  const [hasDraft, setHasDraft] = useState(false)
  const [savedFeedback, setSavedFeedback] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const request = useRequestController()
  const formRef = useRef<HTMLFormElement>(null)
  const lastReset = useRef(resetNonce)
  const isDirty = hasDraft || removed.length > 0
  const releaseUnsaved = useUnsavedChanges(isDirty, unsavedLabel, saving)

  const syncDraft = () => {
    const next = hasDraftSensitiveValue(formRef.current)
    setHasDraft(next)
    if (next && savedFeedback) setSavedFeedback(false)
    if (next && error) setError(null)
  }

  useSessionExpired(() => {
    request.current?.abort()
    onPendingChange(false)
    setHasDraft(false)
    setRemoved([])
    setSavedFeedback(false)
    setError(null)
    releaseUnsaved()
    if (formRef.current) clearPublicCredentials(formRef.current)
  })

  useEffect(() => {
    setRemoved((ids) => {
      const next = ids.filter((id) => savedIDs.includes(id))
      return next.length === ids.length ? ids : next
    })
  }, [saved, savedIDs])

  useEffect(() => {
    setHasDraft(hasDraftSensitiveValue(formRef.current))
  }, [removed])

  useEffect(() => {
    if (lastReset.current === resetNonce) return
    lastReset.current = resetNonce
    if (formRef.current) clearPublicCredentials(formRef.current)
    setHasDraft(false)
    setRemoved([])
    setSavedFeedback(false)
    setError(null)
    releaseUnsaved()
  }, [resetNonce, releaseUnsaved])

  async function submit(form: HTMLFormElement) {
    if (request.current || busy) return
    const values = new FormData(form)
    const entries: Record<string, string> = {}
    for (const item of items) {
      const fieldName = mode === 'debrid' ? item.id : `announce:${item.id}`
      const raw = String(values.get(fieldName) ?? '').trim()
      if (raw) entries[item.id] = raw
    }
    const removedIDs = removed.filter((id) => !entries[id])
    if (!Object.keys(entries).length && !removedIDs.length) {
      setError(new Error(emptyError))
      return
    }
    const remainingOwn =
      Object.keys(entries).length +
      savedIDs.filter((id) => !removedIDs.includes(id) && !entries[id]).length
    const remainingOther =
      mode === 'debrid' ? (saved?.announces?.length ?? 0) : (saved?.services.length ?? 0)
    if (remainingOwn === 0 && remainingOther === 0) {
      for (const key of Object.keys(entries)) delete entries[key]
      for (const key of [...values.keys()]) values.delete(key)
      clearPublicCredentials(form)
      if (saved) {
        forgetPublicCredential(saved.credential, info.credential_scope)
        setHasDraft(false)
        setRemoved([])
        setError(null)
        setSavedFeedback(true)
        releaseUnsaved()
      } else {
        setError(new Error(emptyError))
      }
      return
    }
    const controller = new AbortController()
    request.current = controller
    onPendingChange(true)
    setSavedFeedback(false)
    setError(null)
    try {
      const result = await api<PublicInstallation>(
        `/${info.trusted ? 'trusted' : 'public'}/credentials`,
        {
          method: 'POST',
          cache: 'no-store',
          signal: controller.signal,
          body: JSON.stringify({
            services: mode === 'debrid' ? entries : {},
            ...(saved ? { credential: saved.credential } : {}),
            ...(mode === 'debrid' && removedIDs.length ? { remove_services: removedIDs } : {}),
            ...(mode === 'announces' && removedIDs.length ? { remove_announces: removedIDs } : {}),
            ...(mode === 'announces' && Object.keys(entries).length ? { announces: entries } : {}),
          }),
        },
      )
      if (
        !controller.signal.aborted &&
        isCurrentPublicCredential(saved?.credential, info.credential_scope)
      ) {
        savePublicCredential(result, info.credential_scope)
        clearPublicCredentials(form)
        setHasDraft(false)
        setRemoved([])
        setSavedFeedback(true)
        releaseUnsaved()
      }
    } catch (caught) {
      if (
        !controller.signal.aborted &&
        isCurrentPublicCredential(saved?.credential, info.credential_scope)
      ) {
        forgetRejectedCredential(caught, saved?.credential, info)
        setError(caught)
      }
    } finally {
      for (const key of Object.keys(entries)) delete entries[key]
      for (const key of [...values.keys()]) values.delete(key)
      if (request.current === controller) request.current = null
      if (!controller.signal.aborted) onPendingChange(false)
    }
  }

  return (
    <form
      ref={formRef}
      aria-label={formLabel}
      onInput={syncDraft}
      onChange={syncDraft}
      onSubmit={(event) => {
        event.preventDefault()
        void submit(event.currentTarget)
      }}
    >
      <fieldset disabled={busy} className="min-w-0 space-y-5">
        <section id={sectionId} className="section-card">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex min-w-0 items-center gap-1.5">
              <h2 className="section-title">{title}</h2>
              <InfoTip label={title}>{help}</InfoTip>
            </div>
            {badges}
          </div>
          <div className="form-grid-wide">
            {items.map((item) => {
              const isRemoved = removed.includes(item.id)
              const retained = savedIDs.includes(item.id) && !isRemoved
              return renderField(item, {
                retained,
                removed: isRemoved,
                onRemove: () => {
                  setSavedFeedback(false)
                  setError(null)
                  setRemoved((ids) => (ids.includes(item.id) ? ids : [...ids, item.id]))
                },
              })
            })}
          </div>
          {removed.length > 0 && (
            <p role="status" className="notice notice-warning">
              {removalNotice}
            </p>
          )}
          <ErrorNotice error={error} />
          <div className="flex flex-wrap items-center gap-4">
            <Button
              type="submit"
              disabled={!isDirty || busy || !connectionReady(info)}
              loading={saving}
            >
              <FloppyDiskIcon aria-hidden="true" />
              Save
            </Button>
            {showForget && (
              <ConfirmAction
                title="Forget saved credentials?"
                description="Removes every debrid key and announce URL saved on this browser. Links already installed keep working."
                label="Forget credentials"
                variant="warning"
                trigger={
                  <Button type="button" variant="warning" disabled={busy}>
                    <EraserIcon aria-hidden="true" />
                    Forget saved credentials
                  </Button>
                }
                action={async () => onForget()}
              />
            )}
            <FormStatus dirty={isDirty} saving={saving} saved={savedFeedback} />
          </div>
        </section>
      </fieldset>
    </form>
  )
}

export function VisitorDebridSettingsCard(props: CredentialCardProps) {
  const saved = usePublicCredential(props.info.credential_scope)
  const connectedServices = saved?.services ?? emptyIDs
  return (
    <VisitorCredentialCard
      {...props}
      mode="debrid"
      formLabel="Debrid configuration"
      title="Debrid settings"
      help={
        <>
          <p>
            Personal service keys are encrypted and stored only on this browser, then reused across
            Trending, Search and Stremio.
          </p>
          <p>
            Request history retains media, results and errors for the instance’s configured
            retention period without identifying you.
          </p>
        </>
      }
      badges={
        connectedServices.length > 0 ? (
          <div className="flex flex-wrap items-center gap-1.5">
            {connectedServices.map((id) => (
              <Badge key={id} variant="success">
                {serviceNames[id] ?? id}
              </Badge>
            ))}
          </div>
        ) : undefined
      }
      items={props.info.providers}
      savedIDs={connectedServices}
      emptyError="Enter at least one service key."
      removalNotice="Save your changes to remove these saved keys."
      unsavedLabel="debrid settings"
      renderField={(provider, { retained, removed, onRemove }) => {
        const details = debridProviders.find((item) => item.id === provider.id)
        return (
          <div key={provider.id} className="min-w-0 space-y-1">
            <div className="field">
              <Label
                htmlFor={`public-${provider.id}`}
                help={details && 'hint' in details ? details.hint : undefined}
              >
                {`${provider.name} API key`}
              </Label>
              <div className="flex min-w-0 flex-col gap-2 sm:flex-row">
                <Input
                  key={removed ? 'removed' : 'current'}
                  id={`public-${provider.id}`}
                  name={provider.id}
                  type="password"
                  revealLabel={`${provider.name} API key`}
                  autoComplete="off"
                  spellCheck={false}
                  autoCapitalize="off"
                  maxLength={512}
                  autoFocus={removed}
                  placeholder={
                    retained
                      ? 'Saved on this browser · enter a key to replace it'
                      : `Enter ${provider.name} API key`
                  }
                />
                {retained && (
                  <Button
                    type="button"
                    variant="warning"
                    size="sm"
                    className="self-start sm:self-auto"
                    onClick={onRemove}
                  >
                    <TrashIcon aria-hidden="true" />
                    Remove key
                  </Button>
                )}
              </div>
            </div>
            {details && (
              <CredentialPageLink href={details.credentialUrl}>
                Get {provider.name} API key
              </CredentialPageLink>
            )}
          </div>
        )
      }}
    />
  )
}

export function VisitorPrivatePlaybackCard(
  props: CredentialCardProps & { sources: readonly { id: string; name: string }[] },
) {
  const saved = usePublicCredential(props.info.credential_scope)
  const savedAnnounces = saved?.announces ?? emptyIDs
  return (
    <VisitorCredentialCard
      {...props}
      mode="announces"
      sectionId="public-announce-settings"
      formLabel="Private source playback"
      title="Private source playback"
      help={
        <>
          <p>
            For uncached private torrents, enter the complete announce URL, including its passkey.
            The URL is used exactly as supplied by the tracker, whatever the position of the
            passkey.
          </p>
          <p>
            Personal announce URLs are encrypted and stored only on this browser, then reused across
            Trending, Search, Stremio and Torznab. Without one, private sources are limited to known
            cached results.
          </p>
        </>
      }
      badges={
        savedAnnounces.length > 0 ? (
          <div className="flex flex-wrap items-center gap-1.5">
            <Badge variant="outline">
              {savedAnnounces.length} private{' '}
              {savedAnnounces.length === 1 ? 'announce' : 'announces'}
            </Badge>
          </div>
        ) : undefined
      }
      items={props.sources}
      savedIDs={savedAnnounces}
      emptyError="Enter at least one announce URL."
      removalNotice="Save your changes to remove these saved announces."
      unsavedLabel="private source playback"
      renderField={(source, { retained, removed, onRemove }) => (
        <div className="field" key={source.id}>
          <Label htmlFor={`public-announce-${source.id}`}>{source.name} announce URL</Label>
          <div className="flex min-w-0 flex-col gap-2 sm:flex-row">
            <Input
              key={removed ? 'removed' : 'current'}
              id={`public-announce-${source.id}`}
              name={`announce:${source.id}`}
              type="password"
              revealLabel={`${source.name} announce URL`}
              autoComplete="off"
              spellCheck={false}
              autoCapitalize="off"
              placeholder={
                retained
                  ? 'Saved on this browser · enter a URL to replace it'
                  : 'https://tracker.example/announce?passkey=…'
              }
              maxLength={8192}
              autoFocus={removed}
            />
            {retained && (
              <Button
                type="button"
                variant="warning"
                size="sm"
                className="self-start sm:self-auto"
                onClick={onRemove}
              >
                <TrashIcon aria-hidden="true" />
                Remove announce
              </Button>
            )}
          </div>
        </div>
      )}
    />
  )
}
