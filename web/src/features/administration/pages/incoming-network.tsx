import { QUERY_KEYS } from '@/lib/query-keys'
import { RuntimeSettingsPanel } from '@/features/settings/components/runtime-settings'
import { SettingsSections } from '@/features/settings/components/settings-sections'
import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { api, AUTO_REFRESH_INTERVAL, isRevisionConflict } from '@/lib/api'
import { useUnsavedChanges } from '@/lib/unsaved-changes'
import type { IncomingNetwork, NetworkSettings } from '@/features/administration/lib/network-types'
import { ErrorNotice, Loading } from '@/components/common'
import { RevisionFormFooter } from '@/components/revision-form-footer'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { useNetworkSettings, useSaveNetwork } from '@/features/administration/lib/network-settings'

export default function IncomingNetworkPage() {
  const query = useNetworkSettings()
  const status = useQuery({
    queryKey: QUERY_KEYS.networkIncomingStatus,
    queryFn: ({ signal }) =>
      api<{ connection_ip: string; visitor_ip: string }>('/settings/network/incoming', { signal }),
    refetchInterval: AUTO_REFRESH_INTERVAL,
  })
  const [draft, setDraft] = useState<{
    base: NetworkSettings
    value: IncomingNetwork
    trusted: string
  } | null>(null)
  const save = useSaveNetwork(() => setDraft(null))
  const current = draft?.value ?? query.data?.incoming
  const trusted = draft?.trusted ?? current?.trusted_proxies.join('\n') ?? ''
  const value = current && {
    ...current,
    trusted_proxies: trusted
      .split(/\r?\n/)
      .map((s) => s.trim())
      .filter(Boolean),
  }
  const dirty = Boolean(draft && JSON.stringify(value) !== JSON.stringify(query.data?.incoming))
  const activeDraft = dirty ? draft : null
  const conflict = isRevisionConflict(
    dirty ? draft?.base.revision : undefined,
    query.data?.revision,
    save.error,
  )
  useUnsavedChanges(dirty, 'incoming proxy settings', save.isPending)
  function change(change: Partial<IncomingNetwork>, text?: string) {
    if (!query.data || !current) return
    const base = activeDraft?.base ?? query.data
    const nextValue = { ...current, ...change }
    const nextTrusted = text ?? trusted
    const nextNormalized = {
      ...nextValue,
      trusted_proxies: nextTrusted
        .split(/\r?\n/)
        .map((s) => s.trim())
        .filter(Boolean),
    }
    if (
      base.revision === query.data.revision &&
      JSON.stringify(nextNormalized) === JSON.stringify(query.data.incoming) &&
      nextTrusted === query.data.incoming.trusted_proxies.join('\n')
    ) {
      setDraft(null)
    } else {
      setDraft({
        base,
        value: nextValue,
        trusted: nextTrusted,
      })
    }
    save.reset()
  }
  return (
    <div className="page">
      <ErrorNotice error={query.error} retry={() => void query.refetch()} />
      <ErrorNotice error={status.error} retry={() => void status.refetch()} />
      {query.isPending ? (
        <Loading label="Loading incoming proxy settings" />
      ) : (
        current &&
        value && (
          <section className="section-card" aria-label="Trusted proxy">
            <form
              className="space-y-5"
              aria-label="Incoming proxy settings"
              onSubmit={(event) => {
                event.preventDefault()
                if (dirty && draft && !conflict && !save.isPending)
                  save.mutate({ ...draft.base, incoming: value })
              }}
            >
              <h2 className="section-title">Trusted proxy</h2>
              <div className="switch-row">
                <Label
                  htmlFor="incoming-enabled"
                  help="Use the visitor’s IP for public request limits and sign-in protection. Only headers received from the trusted proxies below are accepted."
                >
                  Trust an incoming proxy header
                </Label>
                <Switch
                  id="incoming-enabled"
                  checked={current.enabled}
                  disabled={save.isPending}
                  onCheckedChange={(enabled) => change({ enabled })}
                />
              </div>
              <div className="form-grid">
                <div className="field min-w-0">
                  <Label htmlFor="incoming-header">IP address header</Label>
                  <Input
                    id="incoming-header"
                    list="incoming-header-options"
                    required
                    maxLength={128}
                    value={current.ip_header}
                    disabled={save.isPending}
                    placeholder="X-Forwarded-For"
                    onChange={(event) => {
                      const ip_header = event.target.value
                      const common = ip_header.toLowerCase()
                      change({
                        ip_header,
                        ...(['cf-connecting-ip', 'x-real-ip'].includes(common)
                          ? { format: 'single' as const }
                          : common === 'x-forwarded-for'
                            ? { format: 'chain' as const }
                            : {}),
                      })
                    }}
                  />
                  <datalist id="incoming-header-options">
                    <option value="CF-Connecting-IP" />
                    <option value="X-Real-IP" />
                    <option value="X-Forwarded-For" />
                  </datalist>
                </div>
                <div className="field min-w-0">
                  <Label
                    htmlFor="incoming-format"
                    help="Cloudflare uses CF-Connecting-IP with a single address. X-Forwarded-For chains are read from the nearest proxy back to the first untrusted address. Missing or invalid headers use the direct connection address. IPv4 and IPv6 are supported."
                  >
                    Header format
                  </Label>
                  <select
                    id="incoming-format"
                    className="native-select w-full"
                    value={current.format}
                    disabled={save.isPending}
                    onChange={(event) =>
                      change({ format: event.target.value as IncomingNetwork['format'] })
                    }
                  >
                    <option value="single">Single IP address</option>
                    <option value="chain">Comma-separated IP chain</option>
                  </select>
                </div>
              </div>
              <div className="field">
                <Label
                  htmlFor="incoming-proxies"
                  help={
                    <>
                      <p>
                        One IP address or CIDR network per line. For a tunnel, enter the cloudflared
                        address seen by AIOSources. For Cloudflare’s standard proxy, use its{' '}
                        <a
                          className="data-link"
                          href="https://www.cloudflare.com/ips/"
                          target="_blank"
                          rel="noopener noreferrer"
                        >
                          published IP ranges
                        </a>
                        . Trust only proxies you control or explicitly authorize.
                      </p>
                      {status.data && (
                        <p className="break-words">
                          Direct connection address:{' '}
                          <span className="mono">{status.data.connection_ip}</span>. Visitor address
                          using saved settings:{' '}
                          <span className="mono">{status.data.visitor_ip}</span>.
                        </p>
                      )}
                    </>
                  }
                >
                  Trusted proxy addresses
                </Label>
                <Textarea
                  id="incoming-proxies"
                  value={trusted}
                  disabled={save.isPending}
                  rows={5}
                  required={current.enabled}
                  placeholder={'192.0.2.10\n10.0.0.0/24'}
                  onChange={(event) => change({}, event.target.value)}
                />
              </div>
              <RevisionFormFooter
                conflict={conflict}
                conflictMessage="Network settings changed. Your draft is preserved; discard it to load the saved settings."
                reloadLabel="Discard changes and reload"
                reloadInToolbar
                onReload={() => {
                  setDraft(null)
                  save.reset()
                }}
                error={save.error}
                dirty={dirty}
                saving={save.isPending}
                saved={save.isSuccess}
              />
            </form>
          </section>
        )
      )}
      <SettingsSections>
        <RuntimeSettingsPanel section="connections" />
        <RuntimeSettingsPanel section="downloads" />
      </SettingsSections>
    </div>
  )
}
