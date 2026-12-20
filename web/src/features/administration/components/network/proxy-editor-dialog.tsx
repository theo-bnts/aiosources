import { FloppyDiskIcon, XIcon } from '@phosphor-icons/react'
import { useEffect, useState } from 'react'
import { ApiError } from '@/lib/api'
import type { NetworkProxy, NetworkSettings } from '@/features/administration/lib/network-types'
import { useNetworkSettings, useSaveNetwork } from '@/features/administration/lib/network-settings'
import { ErrorNotice } from '@/components/common'
import { SecretPicker } from '@/features/administration/components/secret-picker'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Disclosure } from '@/components/ui/disclosure'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

export function ProxyEditor({
  initial,
  snapshot,
  onClose,
}: {
  initial: NetworkProxy
  snapshot: NetworkSettings
  onClose: () => void
}) {
  const query = useNetworkSettings()
  const [base, setBase] = useState(snapshot)
  const [draft, setDraft] = useState(initial)
  const mediaFlow = draft.type === 'mediaflow'
  const save = useSaveNetwork(onClose)
  const savedProxy = base.proxies.find((proxy) => proxy.id === draft.id)
  const existing = Boolean(savedProxy)
  const dirty = JSON.stringify(draft) !== JSON.stringify(savedProxy ?? initial)
  useEffect(() => {
    if (
      query.data &&
      query.data.revision !== base.revision &&
      !dirty &&
      !(save.error instanceof ApiError && save.error.status === 409)
    ) {
      const current = query.data.proxies.find((proxy) => proxy.id === draft.id)
      if (!existing || current) {
        setBase(query.data)
        if (existing && current) setDraft(current)
      }
    }
  }, [query.data, base.revision, dirty, save.error, existing, draft.id])
  const conflict =
    Boolean(query.data && query.data.revision !== base.revision) ||
    (save.error instanceof ApiError && save.error.status === 409)
  function update(change: Partial<NetworkProxy>) {
    save.reset()
    setDraft((current) => {
      const next = { ...current, ...change }
      if (!next.type) delete next.type
      if (!next.username_ref) delete next.username_ref
      if (!next.password_ref) delete next.password_ref
      if (!next.api_password_ref) delete next.api_password_ref
      return next
    })
  }
  return (
    <Dialog
      open
      unsavedChanges={{ dirty, label: 'proxy settings', pending: save.isPending }}
      onOpenChange={(open) => {
        if (!open && !save.isPending) onClose()
      }}
    >
      <DialogContent
        aria-describedby={undefined}
        data-settings-editor="proxy"
        data-settings-entity={existing ? initial.id : 'new'}
        showCloseButton={!save.isPending}
      >
        <DialogHeader>
          <DialogTitle>{existing ? 'Edit proxy' : 'Add proxy'}</DialogTitle>
        </DialogHeader>
        <form
          className="space-y-4"
          onSubmit={(event) => {
            event.preventDefault()
            if ((!existing || dirty) && !conflict && !save.isPending)
              save.mutate({
                ...base,
                proxies: existing
                  ? base.proxies.map((item) => (item.id === draft.id ? draft : item))
                  : [...base.proxies, draft],
              })
          }}
        >
          <div className="form-grid">
            <div className="field">
              <Label htmlFor="proxy-name">Name</Label>
              <Input
                id="proxy-name"
                required
                maxLength={160}
                placeholder="Cloudflare WARP"
                value={draft.name}
                disabled={save.isPending}
                onChange={(event) => update({ name: event.target.value })}
              />
            </div>
            <div className="field">
              <Label htmlFor="proxy-type">Proxy type</Label>
              <select
                id="proxy-type"
                className="native-select w-full"
                value={draft.type ?? ''}
                disabled={save.isPending}
                onChange={(event) =>
                  update({
                    type: event.target.value === 'mediaflow' ? 'mediaflow' : undefined,
                    username_ref: undefined,
                    password_ref: undefined,
                    api_password_ref: undefined,
                  })
                }
              >
                <option value="">HTTP / SOCKS5</option>
                <option value="mediaflow">MediaFlow Proxy</option>
              </select>
            </div>
          </div>
          <div className="field">
            <Label
              htmlFor="proxy-url"
              help={
                mediaFlow
                  ? 'Use MediaFlow Proxy Light. On the relay, turn off redirects (APP__PROXY__FOLLOW_REDIRECTS=false) and access logs (RUST_LOG=info,actix_web::middleware::logger=off). Use HTTPS across untrusted networks.'
                  : 'Connect to an existing HTTP(S) CONNECT or SOCKS5 proxy, including WARP local proxy mode. Use an address reachable from AIOSources. Keep credentials in Secrets.'
              }
            >
              Proxy URL
            </Label>
            <Input
              id="proxy-url"
              required
              maxLength={2048}
              placeholder={mediaFlow ? 'http://mediaflow-proxy:8888' : 'socks5://warp:40000'}
              value={draft.url}
              autoComplete="off"
              spellCheck={false}
              disabled={save.isPending}
              onChange={(event) => update({ url: event.target.value })}
            />
          </div>
          {mediaFlow ? (
            <SecretPicker
              label="API password"
              inputId="proxy-password"
              value={draft.api_password_ref ?? ''}
              savedValue={savedProxy?.api_password_ref ?? ''}
              onChange={(api_password_ref) => update({ api_password_ref })}
              prefix={`${draft.name || draft.id}_api_password`}
              addLabel="Add API password"
              valueLabel="MediaFlow Proxy API password"
              disabled={save.isPending}
              required
            />
          ) : (
            <Disclosure title="Authentication">
              <SecretPicker
                label="Username"
                value={draft.username_ref ?? ''}
                savedValue={savedProxy?.username_ref ?? ''}
                onChange={(username_ref) => update({ username_ref })}
                prefix={`${draft.name || draft.id}_username`}
                addLabel="Add username"
                valueLabel="Proxy username"
                disabled={save.isPending}
              />
              <SecretPicker
                label="Password"
                inputId="proxy-password"
                value={draft.password_ref ?? ''}
                savedValue={savedProxy?.password_ref ?? ''}
                onChange={(password_ref) => update({ password_ref })}
                prefix={`${draft.name || draft.id}_password`}
                addLabel="Add password"
                valueLabel="Proxy password"
                disabled={save.isPending}
              />
            </Disclosure>
          )}
          {conflict && (
            <div role="alert" className="notice notice-warning space-y-3">
              <p>
                Network settings changed. Your draft is preserved; reload the saved settings before
                saving.
              </p>
              <Button
                type="button"
                variant="outline"
                disabled={save.isPending || !query.data}
                onClick={() => {
                  if (!query.data) return
                  const current = query.data.proxies.find((proxy) => proxy.id === draft.id)
                  if (existing && !current) {
                    onClose()
                    return
                  }
                  setBase(query.data)
                  setDraft(current ?? initial)
                  save.reset()
                }}
              >
                <XIcon aria-hidden="true" />
                Discard changes and reload
              </Button>
            </div>
          )}
          <ErrorNotice error={save.error} />
          <DialogFooter>
            <Button
              type="submit"
              disabled={conflict || (existing && !dirty)}
              loading={save.isPending}
            >
              <FloppyDiskIcon aria-hidden="true" />
              Save
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
