import { useState } from 'react'
import { Link } from 'react-router-dom'
import { TrashIcon } from '@phosphor-icons/react'
import { isRevisionConflict } from '@/lib/api'
import { number, useDate } from '@/lib/format'
import { useNotification } from '@/lib/notifications'
import { routes } from '@/app/navigation/routes'
import { useUnsavedChanges } from '@/lib/unsaved-changes'
import {
  useClearVirusTotalCache,
  useSaveVirusTotal,
  useVirusTotalSettings,
} from '@/features/administration/lib/virustotal-settings'
import {
  VIRUSTOTAL_MAX_MIB,
  virusTotalCategoryOptions,
  type VirusTotalSettings,
} from '@/features/administration/lib/virustotal-types'
import { chartColors } from '@/lib/charts'
import { ProgressMeter } from '@/components/charts'
import { ConfirmAction, ErrorNotice, Loading } from '@/components/common'
import { CredentialPageLink } from '@/features/connections/components/credential-page-link'
import { RevisionFormFooter } from '@/components/revision-form-footer'
import { SecretPicker } from '@/features/administration/components/secret-picker'
import { SettingsSections } from '@/features/settings/components/settings-sections'
import { StatisticGroup, StatisticItem } from '@/components/statistic'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Disclosure } from '@/components/ui/disclosure'
import { InfoTip } from '@/components/ui/info-tip'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { MultiSelect } from '@/components/ui/multi-select'
import { Switch } from '@/components/ui/switch'

type Scope = 'provider' | 'audience' | 'limits' | 'requests'
const allScopes: readonly Scope[] = ['provider', 'audience', 'limits', 'requests']
type Draft = { base: VirusTotalSettings; value: VirusTotalSettings }

function sameSettings(a: VirusTotalSettings, b: VirusTotalSettings): boolean {
  return JSON.stringify(a) === JSON.stringify(b)
}

function quotaBarColor(used: number, limit: number): string {
  if (limit <= 0) return chartColors.positive
  const ratio = used / limit
  if (ratio >= 0.95) return chartColors.danger
  if (ratio >= 0.75) return chartColors.warning
  return chartColors.accent
}

function statusBadgeProps(saved: VirusTotalSettings): {
  variant: 'success' | 'warning' | 'secondary'
  label: string
} {
  if (!saved.enabled) return { variant: 'secondary', label: 'Disabled' }
  if (!saved.api_key_secret) return { variant: 'warning', label: 'Missing API key' }
  return { variant: 'success', label: 'Active' }
}

function applyScopePayload(scope: Scope, draft: Draft): VirusTotalSettings {
  switch (scope) {
    case 'provider':
      return {
        ...draft.base,
        enabled: draft.value.enabled,
        api_key_secret: draft.value.api_key_secret,
      }
    case 'audience':
      return {
        ...draft.base,
        allow_admin: draft.value.allow_admin,
        allow_trusted: draft.value.allow_trusted,
        allow_public: draft.value.allow_public,
      }
    case 'limits':
      return {
        ...draft.base,
        max_file_mib: draft.value.max_file_mib,
        cache_hours: draft.value.cache_hours,
        categories: draft.value.categories,
      }
    case 'requests':
      return {
        ...draft.base,
        requests_per_minute: draft.value.requests_per_minute,
        daily_limit: draft.value.daily_limit,
        monthly_limit: draft.value.monthly_limit,
      }
  }
}

export function VirusTotalStatisticsPanel() {
  const query = useVirusTotalSettings()
  const formatDate = useDate()
  const saved = query.data?.settings
  const quota = query.data?.quota
  const ready = Boolean(saved && quota)
  const loadingLabel = query.isPending ? 'Loading antivirus statistics' : undefined

  return (
    <div className="space-y-6">
      <ErrorNotice error={query.error} retry={() => void query.refetch()} />
      {quota?.auth_error && (
        <p role="alert" className="notice notice-error">
          VirusTotal rejected the last request using the configured API key.{' '}
          <Link to={routes.administration.security.antivirus.settings} className="data-link">
            Review API key in Settings
          </Link>
        </p>
      )}

      {quota?.cooldown_until && (
        <p role="status" className="notice notice-warning">
          {quota.cooldown_reason || 'VirusTotal rate limit active.'} Resumes after{' '}
          {formatDate(quota.cooldown_until)}.
        </p>
      )}

      <div className="grid items-stretch gap-4 xl:grid-cols-5">
        <StatisticGroup
          title="Overview"
          columns={2}
          className="xl:col-span-2"
          action={
            saved ? (
              <Badge variant={statusBadgeProps(saved).variant}>
                {statusBadgeProps(saved).label}
              </Badge>
            ) : undefined
          }
        >
          <StatisticItem
            label="Active scans"
            value={quota ? quota.active_scans : 'Not available'}
            loadingLabel={loadingLabel}
            detail={quota ? `of ${number(quota.max_concurrent_scans)}` : undefined}
            footer={
              quota && quota.max_concurrent_scans > 0 ? (
                <ProgressMeter
                  value={quota.active_scans}
                  total={quota.max_concurrent_scans}
                  label="Active concurrent antivirus scans"
                  color={quotaBarColor(quota.active_scans, quota.max_concurrent_scans)}
                />
              ) : undefined
            }
          />
          <StatisticItem
            label="Cached verdicts"
            value={quota ? quota.cached_verdicts : 'Not available'}
            loadingLabel={loadingLabel}
            detail={
              saved
                ? saved.cache_hours > 0
                  ? `${number(saved.cache_hours)}h retention`
                  : 'Cache off'
                : undefined
            }
            to={
              ready ? `${routes.administration.security.antivirus.settings}#maintenance` : undefined
            }
            linkLabel={ready ? 'Manage cached verdicts in Settings' : undefined}
          />
        </StatisticGroup>

        <StatisticGroup
          title="Tracked quota"
          columns={3}
          className="xl:col-span-3"
          help="VirusTotal’s public free tier does not expose a live quota API (returns 403), so AIOSources tracks requests made by this instance and respects upstream HTTP 429 cooldowns automatically."
        >
          <StatisticItem
            label="Per minute"
            value={quota ? quota.minute_used : 'Not available'}
            loadingLabel={loadingLabel}
            detail={quota ? `/ ${number(quota.minute_limit)}` : undefined}
            footer={
              quota ? (
                <ProgressMeter
                  value={quota.minute_used}
                  total={Math.max(1, quota.minute_limit)}
                  label="Requests this minute"
                  color={quotaBarColor(quota.minute_used, quota.minute_limit)}
                  detail={
                    quota.minute_reset_seconds > 0
                      ? `Next slot in ${quota.minute_reset_seconds}s`
                      : undefined
                  }
                />
              ) : undefined
            }
          />
          <StatisticItem
            label="Today (UTC)"
            value={quota ? quota.daily_used : 'Not available'}
            loadingLabel={loadingLabel}
            detail={
              quota
                ? quota.daily_limit > 0
                  ? `/ ${number(quota.daily_limit)}`
                  : 'unlimited'
                : undefined
            }
            footer={
              quota && quota.daily_limit > 0 ? (
                <ProgressMeter
                  value={quota.daily_used}
                  total={quota.daily_limit}
                  label="Daily antivirus API requests"
                  color={quotaBarColor(quota.daily_used, quota.daily_limit)}
                  detail={`Resets ${formatDate(quota.daily_reset_at)}`}
                />
              ) : undefined
            }
          />
          <StatisticItem
            label="This month (UTC)"
            value={quota ? quota.monthly_used : 'Not available'}
            loadingLabel={loadingLabel}
            detail={
              quota
                ? quota.monthly_limit > 0
                  ? `/ ${number(quota.monthly_limit)}`
                  : 'unlimited'
                : undefined
            }
            footer={
              quota && quota.monthly_limit > 0 ? (
                <ProgressMeter
                  value={quota.monthly_used}
                  total={quota.monthly_limit}
                  label="Monthly antivirus API requests"
                  color={quotaBarColor(quota.monthly_used, quota.monthly_limit)}
                  detail={`Resets ${formatDate(quota.monthly_reset_at)}`}
                />
              ) : undefined
            }
          />
        </StatisticGroup>
      </div>
    </div>
  )
}

export function VirusTotalSettingsPanel() {
  const query = useVirusTotalSettings()
  const notify = useNotification()
  const [drafts, setDrafts] = useState<Partial<Record<Scope, Draft>>>({})
  const [savedScope, setSavedScope] = useState<Scope | null>(null)
  const [savingScope, setSavingScope] = useState<Scope | null>(null)
  const [errorScope, setErrorScope] = useState<Scope | null>(null)

  const save = useSaveVirusTotal((updated) => {
    const scope = savingScope
    setDrafts((prev) => {
      const next = { ...prev }
      if (scope) delete next[scope]
      for (const sibling of allScopes) {
        const entry = next[sibling]
        if (entry && entry.base.revision === updated.settings.revision - 1) {
          next[sibling] = { ...entry, base: updated.settings }
        }
      }
      return next
    })
    if (scope) setSavedScope(scope)
    setSavingScope(null)
    setErrorScope(null)
  })
  const clearCache = useClearVirusTotalCache()

  const saved = query.data?.settings
  const quota = query.data?.quota

  const scopeValue = (scope: Scope) => drafts[scope]?.value ?? saved
  const scopeDirty = (scope: Scope) =>
    Boolean(drafts[scope] && saved && !sameSettings(drafts[scope]!.value, drafts[scope]!.base))
  const anyDirty = allScopes.some(scopeDirty)
  useUnsavedChanges(anyDirty, 'antivirus settings', save.isPending)

  function updateScope(scope: Scope, patch: Partial<VirusTotalSettings>) {
    if (!saved) return
    setSavedScope((current) => (current === scope ? null : current))
    setErrorScope((current) => (current === scope ? null : current))
    setDrafts((prev) => {
      const base = prev[scope]?.base ?? saved
      const nextValue = { ...(prev[scope]?.value ?? saved), ...patch }
      if (base.revision === saved.revision && sameSettings(nextValue, saved)) {
        const copy = { ...prev }
        delete copy[scope]
        return copy
      }
      return { ...prev, [scope]: { base, value: nextValue } }
    })
  }

  function submitScope(scope: Scope) {
    const draft = drafts[scope]
    if (!draft || !saved || save.isPending) return
    setSavingScope(scope)
    setErrorScope(null)
    save.mutate(applyScopePayload(scope, draft), {
      onError: () => {
        setSavingScope(null)
        setErrorScope(scope)
      },
    })
  }

  function resetScope(scope: Scope) {
    setDrafts((prev) => {
      const next = { ...prev }
      delete next[scope]
      return next
    })
    setSavedScope((current) => (current === scope ? null : current))
    setErrorScope((current) => (current === scope ? null : current))
    save.reset()
  }

  function renderFooter(scope: Scope) {
    if (!saved) return null
    const draft = drafts[scope]
    const scopeError = errorScope === scope ? save.error : undefined
    return (
      <RevisionFormFooter
        conflict={Boolean(
          draft && isRevisionConflict(draft.base.revision, saved.revision, scopeError),
        )}
        conflictMessage="Antivirus settings changed elsewhere. Discard your draft to load the latest values."
        reloadLabel="Discard changes and reload"
        reloadInToolbar
        onReload={() => resetScope(scope)}
        error={scopeError}
        dirty={scopeDirty(scope)}
        saving={save.isPending && savingScope === scope}
        saved={savedScope === scope}
        busy={save.isPending}
      />
    )
  }

  const providerValue = scopeValue('provider')
  const audienceValue = scopeValue('audience')
  const limitsValue = scopeValue('limits')
  const requestsValue = scopeValue('requests')

  return (
    <div className="space-y-6">
      <ErrorNotice error={query.error} retry={() => void query.refetch()} />
      {query.isPending ? (
        <Loading label="Loading antivirus settings" />
      ) : (
        saved &&
        providerValue &&
        audienceValue &&
        limitsValue &&
        requestsValue && (
          <>
            <section className="section-card" aria-label="Information settings">
              <form
                aria-label="Information settings"
                className="space-y-5"
                onSubmit={(event) => {
                  event.preventDefault()
                  if (scopeDirty('provider')) submitScope('provider')
                }}
              >
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <div className="flex min-w-0 items-center gap-1.5">
                    <h2 className="section-title">Information settings</h2>
                    <InfoTip label="Information settings">
                      Streams browser downloads to VirusTotal in parallel using zero disk space.
                      Requires server-relayed downloads (files sent via Direct to browser bypass the
                      server and cannot be scanned). Free public keys are limited to 650 MB per
                      file, 4 requests/min, 500/day, non-commercial use, and uploaded files are
                      shared with the VirusTotal community.
                    </InfoTip>
                  </div>
                  <Badge variant={statusBadgeProps(saved).variant}>
                    {statusBadgeProps(saved).label}
                  </Badge>
                </div>

                {quota?.auth_error && (
                  <p role="alert" className="notice notice-error">
                    VirusTotal rejected the last request using this API key. Replace the key or save
                    an updated secret.
                  </p>
                )}

                <div className="min-w-0 space-y-1">
                  <SecretPicker
                    inputId="vt-api-key"
                    label="VirusTotal API key"
                    help="API v3 key from your VirusTotal account. Stored encrypted in Secrets."
                    prefix="virustotal"
                    value={providerValue.api_key_secret}
                    savedValue={saved.api_key_secret}
                    addLabel="Add API key"
                    valueLabel="VirusTotal API key"
                    valuePlaceholder="64-character hex API key"
                    disabled={save.isPending}
                    onChange={(api_key_secret) => updateScope('provider', { api_key_secret })}
                  />
                  <CredentialPageLink href="https://www.virustotal.com/gui/my-apikey">
                    Get VirusTotal API key
                  </CredentialPageLink>
                </div>

                <div className="switch-row">
                  <Label
                    htmlFor="vt-enabled"
                    help="When enabled, allowed users are offered an optional antivirus scan dialog before browser downloads start."
                  >
                    Enable antivirus scanning
                  </Label>
                  <Switch
                    id="vt-enabled"
                    checked={providerValue.enabled}
                    disabled={save.isPending}
                    onCheckedChange={(enabled) => updateScope('provider', { enabled })}
                  />
                </div>

                {renderFooter('provider')}
              </form>
            </section>

            <SettingsSections>
              <Disclosure
                id="antivirus-access"
                data-settings-section="Access by audience"
                title="Access by audience"
                help="Default visibility for the optional antivirus scan dialog. Direct-to-browser downloads bypass the server and cannot be scanned."
              >
                <form
                  aria-label="Access by audience"
                  className="space-y-5"
                  onSubmit={(event) => {
                    event.preventDefault()
                    if (scopeDirty('audience')) submitScope('audience')
                  }}
                >
                  <div className="space-y-2">
                    <div className="switch-row">
                      <Label htmlFor="vt-allow-admin">Administrator</Label>
                      <Switch
                        id="vt-allow-admin"
                        checked={audienceValue.allow_admin}
                        disabled={save.isPending}
                        onCheckedChange={(allow_admin) => updateScope('audience', { allow_admin })}
                      />
                    </div>
                    <div className="switch-row">
                      <Label
                        htmlFor="vt-allow-trusted"
                        help="Default permission for trusted user accounts without an explicit choice in Users."
                      >
                        Trusted users (default)
                      </Label>
                      <Switch
                        id="vt-allow-trusted"
                        checked={audienceValue.allow_trusted}
                        disabled={save.isPending}
                        onCheckedChange={(allow_trusted) =>
                          updateScope('audience', { allow_trusted })
                        }
                      />
                    </div>
                    <div className="switch-row">
                      <Label
                        htmlFor="vt-allow-public"
                        help="Allows anonymous visitors to spend this instance’s VirusTotal quota. Use with caution on free API keys (4 req/min)."
                      >
                        Public visitors
                      </Label>
                      <Switch
                        id="vt-allow-public"
                        checked={audienceValue.allow_public}
                        disabled={save.isPending}
                        onCheckedChange={(allow_public) =>
                          updateScope('audience', { allow_public })
                        }
                      />
                    </div>
                  </div>

                  {audienceValue.allow_public && requestsValue.requests_per_minute <= 4 && (
                    <p role="status" className="notice notice-warning">
                      Public visitors can quickly exhaust a free 4 req/min VirusTotal key. Consider
                      keeping public scanning off or monitoring your quota.
                    </p>
                  )}

                  {renderFooter('audience')}
                </form>
              </Disclosure>

              <Disclosure
                id="antivirus-limits"
                data-settings-section="Scan limits"
                title="Scan limits"
              >
                <form
                  aria-label="Scan limits"
                  className="space-y-5"
                  onSubmit={(event) => {
                    event.preventDefault()
                    if (scopeDirty('limits')) submitScope('limits')
                  }}
                >
                  <div className="form-grid">
                    <div className="field">
                      <Label
                        htmlFor="vt-max-size"
                        help="VirusTotal accepts direct uploads up to 32 MB and pre-signed uploads up to 650 MB. Above 200 MB some engines skip deep inspection."
                      >
                        Maximum file size (MB)
                      </Label>
                      <Input
                        id="vt-max-size"
                        type="number"
                        min={1}
                        max={VIRUSTOTAL_MAX_MIB}
                        value={limitsValue.max_file_mib}
                        disabled={save.isPending}
                        onChange={(e) =>
                          updateScope('limits', {
                            max_file_mib: Math.max(
                              1,
                              Math.min(VIRUSTOTAL_MAX_MIB, Number(e.target.value) || 1),
                            ),
                          })
                        }
                      />
                    </div>
                    <div className="field">
                      <Label
                        htmlFor="vt-cache-hours"
                        help="Reuse recent verdicts by file hash or torrent file path without re-uploading. Set to 0 to disable caching."
                      >
                        Verdict cache retention (hours)
                      </Label>
                      <Input
                        id="vt-cache-hours"
                        type="number"
                        min={0}
                        max={720}
                        value={limitsValue.cache_hours}
                        disabled={save.isPending}
                        onChange={(e) =>
                          updateScope('limits', {
                            cache_hours: Math.max(0, Math.min(720, Number(e.target.value) || 0)),
                          })
                        }
                      />
                    </div>
                    <div className="field">
                      <Label
                        htmlFor="vt-categories"
                        help="Choose which media categories trigger the optional scan prompt on download. Leave empty for all categories."
                      >
                        Media categories
                      </Label>
                      <MultiSelect
                        id="vt-categories"
                        label="Media categories"
                        allLabel="All categories"
                        value={limitsValue.categories}
                        options={virusTotalCategoryOptions}
                        disabled={save.isPending}
                        onChange={(categories) => updateScope('limits', { categories })}
                      />
                    </div>
                  </div>
                  {renderFooter('limits')}
                </form>
              </Disclosure>

              <Disclosure
                id="antivirus-request-limits"
                data-settings-section="Request limits"
                title="Request limits"
              >
                <form
                  aria-label="Request limits"
                  className="space-y-5"
                  onSubmit={(event) => {
                    event.preventDefault()
                    if (scopeDirty('requests')) submitScope('requests')
                  }}
                >
                  <div className="form-grid">
                    <div className="field">
                      <Label
                        htmlFor="vt-rpm"
                        help="Free public API allows 4 requests per minute. Increase only for paid VirusTotal tiers."
                      >
                        Requests per minute
                      </Label>
                      <Input
                        id="vt-rpm"
                        type="number"
                        min={1}
                        max={10000}
                        value={requestsValue.requests_per_minute}
                        disabled={save.isPending}
                        onChange={(e) =>
                          updateScope('requests', {
                            requests_per_minute: Math.max(
                              1,
                              Math.min(10000, Number(e.target.value) || 1),
                            ),
                          })
                        }
                      />
                    </div>
                    <div className="field">
                      <Label
                        htmlFor="vt-daily"
                        help="Free public API allows 500 requests per UTC day. Set to 0 for unlimited."
                      >
                        Daily request limit (UTC)
                      </Label>
                      <Input
                        id="vt-daily"
                        type="number"
                        min={0}
                        max={10000000}
                        value={requestsValue.daily_limit}
                        disabled={save.isPending}
                        onChange={(e) =>
                          updateScope('requests', {
                            daily_limit: Math.max(
                              0,
                              Math.min(10000000, Number(e.target.value) || 0),
                            ),
                          })
                        }
                      />
                    </div>
                    <div className="field">
                      <Label
                        htmlFor="vt-monthly"
                        help="Free public API allows ~15,500 requests per UTC month. Set to 0 for unlimited."
                      >
                        Monthly request limit (UTC)
                      </Label>
                      <Input
                        id="vt-monthly"
                        type="number"
                        min={0}
                        max={100000000}
                        value={requestsValue.monthly_limit}
                        disabled={save.isPending}
                        onChange={(e) =>
                          updateScope('requests', {
                            monthly_limit: Math.max(
                              0,
                              Math.min(100000000, Number(e.target.value) || 0),
                            ),
                          })
                        }
                      />
                    </div>
                  </div>
                  {renderFooter('requests')}
                </form>
              </Disclosure>

              {quota && (
                <Disclosure
                  id="maintenance"
                  data-settings-section="Maintenance"
                  title="Maintenance"
                >
                  <p className="help">
                    {number(quota.cached_verdicts)} cached verdict
                    {quota.cached_verdicts === 1 ? '' : 's'} stored locally.
                  </p>
                  <div className="flex flex-wrap gap-3">
                    <ConfirmAction
                      title="Clear cached antivirus verdicts?"
                      description="Saved SHA-256 scan results will be removed. Future downloads will upload files again if scanned."
                      label="Clear scan cache"
                      variant="destructive"
                      trigger={
                        <Button
                          variant="destructive"
                          disabled={quota.cached_verdicts === 0 || clearCache.isPending}
                        >
                          <TrashIcon aria-hidden="true" />
                          Clear scan cache
                        </Button>
                      }
                      action={async () => {
                        const res = await clearCache.mutateAsync()
                        notify(
                          `Removed ${res.removed} cached antivirus verdict${res.removed === 1 ? '' : 's'}.`,
                        )
                      }}
                    />
                  </div>
                </Disclosure>
              )}
            </SettingsSections>
          </>
        )
      )}
    </div>
  )
}
