import { ArrowClockwiseIcon } from '@phosphor-icons/react'
import { debridProviders, type DebridSecret } from '@/lib/debrid-providers'
import { BookImportFilters } from '@/features/metadata/components/book-import-filters'
import { SoftwareImportFilters } from '@/features/metadata/components/software-import-filters'
import { MusicImportFilters } from '@/features/metadata/components/music-import-filters'
import { SettingsSections } from '@/features/settings/components/settings-sections'
import { RuntimeSettingsPanel } from '@/features/settings/components/runtime-settings'
import { routes } from '@/app/navigation/routes'
import type { ReactNode } from 'react'
import { Link } from 'react-router'
import { Loading, ErrorNotice } from '@/components/common'
import { Button } from '@/components/ui/button'
import { Disclosure } from '@/components/ui/disclosure'
import { Label } from '@/components/ui/label'
import { InfoTip } from '@/components/ui/info-tip'
import { Switch } from '@/components/ui/switch'
import { SecretPicker } from '@/features/administration/components/secret-picker'
import { CredentialPageLink } from '@/features/connections/components/credential-page-link'
import type { Config, Tracker } from '@/features/metadata/lib/types'
import { isWholeNumberString } from '@/lib/format'
import { SharingPage } from '@/app/navigation/route-prefetch'
import {
  type MainScope,
  type FormScope,
  applyChanges,
  defaultTracker,
  useSourceSettings,
} from '@/features/metadata/lib/use-source-settings'

import { MetadataActions } from '../components/metadata-actions'
import { SourceMaintenance } from '../components/source-maintenance'
import { RevisionFormFooter } from '@/components/revision-form-footer'
import { WholeNumberField } from '@/components/whole-number-field'

// The range the server accepts, then the default shown in an empty field.
const numberFields = {
  sync_minutes: [5, 1440, 15],
  match_seconds: [5, 86400, 30],
  tmdb_requests_per_second: [1, 40, 35],
  cache_minutes: [5, 43200, 4320],
  uncached_percent: [1, 100, 1],
  uncached_minutes: [1, 43200, 15],
  igdb_minutes: [5, 1440, 15],
  igdb_requests_per_second: [1, 4, 3],
  igdb_reconcile_days: [1, 30, 7],
  software_minutes: [15, 1440, 360],
  openlibrary_minutes: [5, 1440, 15],
  musicbrainz_minutes: [15, 1440, 60],
} as const
type NumberField = keyof typeof numberFields

function Panel({
  title,
  help,
  children,
}: {
  title: string
  help?: ReactNode
  children: ReactNode
}) {
  return (
    <section className="section-card">
      <div className="flex items-center gap-1.5">
        <h2 className="section-title">{title}</h2>
        {help && <InfoTip label={title}>{help}</InfoTip>}
      </div>
      {children}
    </section>
  )
}

export default function AIOSourcesPage({ section }: { section: MainScope | 'stremio' }) {
  const settings = useSourceSettings(section)
  const {
    usesSecrets,
    usesProviders,
    manualActionsOpen,
    setManualActionsOpen,
    query,
    secrets,
    providers,
    drafts,
    feedback,
    metadata,
    scope,
    formConfig,
    config,
    automaticScope,
    trackersConfig,
    save,
    review,
    conflict,
    action,
    update,
  } = settings
  const secret = (
    label: string,
    key:
      | 'tmdb_secret'
      | 'igdb_client_id_secret'
      | 'igdb_secret'
      | 'software_nvd_secret'
      | 'musicbrainz_secret'
      | DebridSecret,
    help?: ReactNode,
  ) => (
    <SecretPicker
      inputId={key}
      label={label}
      help={help}
      value={config?.[key] ?? ''}
      savedValue={query.data?.config[key] ?? ''}
      onChange={(reference) => update(scope, { [key]: reference })}
      prefix={
        key === 'igdb_client_id_secret'
          ? 'igdb_client_id'
          : key === 'igdb_secret'
            ? 'igdb_client_secret'
            : key === 'tmdb_secret'
              ? 'tmdb_api_token'
              : key === 'software_nvd_secret'
                ? 'software_nvd_api_key'
                : key === 'musicbrainz_secret'
                  ? 'musicbrainz_replication_token'
                  : `${key.replace('_secret', '')}_api_key`
      }
      addLabel={`Add ${
        key === 'igdb_client_id_secret'
          ? 'Twitch client ID'
          : key === 'igdb_secret'
            ? 'Twitch client secret'
            : key === 'tmdb_secret'
              ? 'TMDB token'
              : key === 'software_nvd_secret'
                ? 'NVD API key'
                : key === 'musicbrainz_secret'
                  ? 'MetaBrainz token'
                  : `${debridProviders.find((provider) => provider.secret === key)?.name} key`
      }`}
      valueLabel={label}
      disabled={save.isPending}
    />
  )
  const number = (label: string, key: NumberField, form: FormScope = scope, help?: ReactNode) => {
    const [min, max, defaultValue] = numberFields[key]
    const value = formConfig(form)?.[key] ?? NaN
    return (
      <WholeNumberField
        id={key}
        label={label}
        help={help}
        min={min}
        max={max}
        placeholder={String(defaultValue)}
        value={Number.isNaN(value) ? '' : String(value)}
        disabled={save.isPending}
        onChange={(next) => update(form, { [key]: next === '' ? NaN : Number(next) })}
      />
    )
  }
  const toggle = (
    label: string,
    key:
      | 'igdb_enabled'
      | 'software_enabled'
      | 'auto_sync'
      | 'auto_match'
      | 'auto_cache'
      | 'auto_seeders'
      | 'openlibrary_enabled'
      | 'musicbrainz_enabled',
    form: FormScope = scope,
    help?: ReactNode,
  ) => (
    <div className="switch-row">
      <Label htmlFor={`aiosources-toggle-${key}`} help={help}>
        {label}
      </Label>
      <Switch
        id={`aiosources-toggle-${key}`}
        checked={formConfig(form)?.[key] ?? false}
        disabled={save.isPending}
        onCheckedChange={(checked) => update(form, { [key]: checked })}
      />
    </div>
  )
  if (query.isPending)
    return (
      <div className="page">
        <Loading />
      </div>
    )
  if (!config || !query.data)
    return (
      <div className="page">
        <ErrorNotice error={query.error} retry={() => void query.refetch()} scope="blocking" />
      </div>
    )
  const status = query.data

  const resetting = status.maintenance?.status === 'running'

  const invalidNumbers = (form: FormScope) =>
    Object.entries(drafts[form]?.changes ?? {}).some(([key, value]) => {
      const field = numberFields[key as NumberField]
      return field && !isWholeNumberString(String(value), field[0], field[1])
    })
  const submit = (form: FormScope) => {
    const local = drafts[form]
    if (local && !save.isPending && !review.isPending && !conflict(form) && !invalidNumbers(form)) {
      save.mutate({ scope: form, value: applyChanges(local.base, local.changes) })
    }
  }
  // Import filters cannot change under a running import or reset.
  const catalogBusy = (form: FormScope) =>
    (form === 'software-catalog' && (Boolean(status.software?.running) || resetting)) ||
    (form === 'book-catalog' && (Boolean(status.books?.running) || resetting)) ||
    (form === 'music-catalog' && (Boolean(status.music?.running) || resetting))
  const footer = (form: FormScope) => (
    <>
      {review.variables === form && <ErrorNotice error={review.error} />}
      <RevisionFormFooter
        conflict={conflict(form)}
        subject="These settings"
        reload="keep"
        reloading={review.isPending && review.variables === form}
        onReload={() => review.mutate(form)}
        error={feedback[form]?.error}
        dirty={Boolean(drafts[form])}
        invalid={invalidNumbers(form)}
        invalidMessage="Enter whole numbers within the allowed ranges."
        saving={save.isPending && save.variables?.scope === form}
        saved={Boolean(feedback[form]?.saved)}
        busy={save.isPending || review.isPending || catalogBusy(form)}
      />
    </>
  )
  if (section === 'search') {
    return (
      <div className="page">
        <ErrorNotice error={query.error} retry={() => void query.refetch()} />
        <SettingsSections>
          <Disclosure title="Availability checks">
            <form
              aria-label="Availability checks"
              className="space-y-5"
              onSubmit={(event) => {
                event.preventDefault()
                submit('search')
              }}
            >
              {toggle(
                'Automatically check seeders',
                'auto_seeders',
                'search',
                <>
                  <p>
                    The server checks trackers for seeder counts in title and torrent searches. When
                    off, sorting by seeders asks for confirmation for that search only. Debrid
                    availability checks are independent.
                  </p>
                  <p>
                    Manage access for public visitors and individual accounts under{' '}
                    <Link className="data-link" to={routes.administration.users}>
                      Users
                    </Link>
                    .
                  </p>
                </>,
              )}
              {footer('search')}
            </form>
          </Disclosure>
        </SettingsSections>
      </div>
    )
  }
  const settingsForm = (
    <>
      <form
        aria-label={metadata ? `${metadata.label} configuration` : 'Debrid configuration'}
        onSubmit={(e) => {
          e.preventDefault()
          submit(scope)
        }}
      >
        <fieldset disabled={save.isPending} className="min-w-0 space-y-5">
          <Panel
            title={
              metadata
                ? section === 'identification'
                  ? 'Automatic identification'
                  : 'Information settings'
                : 'Debrid settings'
            }
            help={
              section === 'games'
                ? 'IGDB supplies game titles, platforms and cover references. Use a confidential Twitch application; no OAuth redirect or browser sign-in is required. Images stay remote.'
                : section === 'software'
                  ? 'Software combines local bulk catalogs from NIST NVD CPE 2.0 (US Gov Public Domain), Microsoft WinGet (MIT) and Homebrew Cask (BSD-2-Clause), plus optional remote icon metadata from CaskFlow (MIT), Microsoft WinGet and Wikidata (CC0). No external requests are made per torrent or per search. Adding an optional free NVD API key accelerates incremental NVD updates from 5 to 50 requests per 30 seconds.'
                  : section === 'books'
                    ? 'Open Library supplies book and audiobook information without an API key. The first import can take hours; later updates follow recent changes. Cover images stay remote.'
                    : section === 'music'
                      ? 'MusicBrainz supplies album, artist, label, Discogs and Wikidata metadata, plus optional Cover Art Archive front-cover flags (CC BY-NC-SA 3.0, non-commercial use). Twice-weekly CC0 core exports work without any token; adding an optional free MetaBrainz Live Data Feed token enables hourly global updates (CC BY-NC-SA 3.0) without querying external APIs per torrent. Cover images stay remote.'
                      : undefined
            }
          >
            {section === 'videos' && (
              <div className="min-w-0 space-y-1">
                {secret('TMDB read access token', 'tmdb_secret')}
                <CredentialPageLink href="https://www.themoviedb.org/settings/api/request">
                  Get TMDB read access token
                </CredentialPageLink>
              </div>
            )}
            {section === 'games' && (
              <div className="space-y-2">
                <div className="form-grid-wide">
                  {secret('Twitch client ID', 'igdb_client_id_secret')}
                  {secret('Twitch client secret', 'igdb_secret')}
                </div>
                <CredentialPageLink href="https://dev.twitch.tv/console/apps/create">
                  Get Twitch credentials
                </CredentialPageLink>
              </div>
            )}
            {section === 'software' && (
              <div className="min-w-0 space-y-1">
                {secret(
                  'NVD API key (optional)',
                  'software_nvd_secret',
                  'Optional. Leave blank to sync NVD CPE at the public rate (5 requests per 30 seconds). With a free NVD API key, incremental updates run at up to 50 requests per 30 seconds. Long pauses (> 110 days) automatically recover from a fresh full snapshot.',
                )}
                <CredentialPageLink href="https://nvd.nist.gov/developers/request-an-api-key">
                  Get NVD API key
                </CredentialPageLink>
              </div>
            )}
            {section === 'music' && (
              <div className="min-w-0 space-y-1">
                {secret(
                  'MetaBrainz Live Data Feed token (optional)',
                  'musicbrainz_secret',
                  'Optional. Leave blank to stay on twice-weekly full exports. With a free non-commercial MetaBrainz Live Data Feed token, AIOSources applies hourly global replication packets (CC BY-NC-SA 3.0) and automatically recovers via a full export after long pauses.',
                )}
                <CredentialPageLink href="https://metabrainz.org/profile">
                  Get MetaBrainz Live Data Feed token
                </CredentialPageLink>
              </div>
            )}
            {section === 'debrid' && (
              <div className="form-grid-wide">
                {debridProviders.map((provider) => (
                  <div key={provider.id} className="min-w-0 space-y-1">
                    {secret(
                      `${provider.name} API key`,
                      provider.secret,
                      'hint' in provider ? provider.hint : undefined,
                    )}
                    <CredentialPageLink href={provider.credentialUrl}>
                      Get {provider.name} API key
                    </CredentialPageLink>
                  </div>
                ))}
              </div>
            )}
            {section === 'videos' &&
              toggle('Automatically update film & series information', 'auto_sync')}
            {section === 'games' && toggle('Automatically update game information', 'igdb_enabled')}
            {section === 'software' &&
              toggle('Automatically update software information', 'software_enabled')}
            {section === 'books' &&
              toggle('Automatically update book information', 'openlibrary_enabled')}
            {section === 'music' &&
              toggle('Automatically update music information', 'musicbrainz_enabled')}
            {section === 'identification' &&
              toggle('Automatically identify torrents', 'auto_match')}
            {footer(scope)}
          </Panel>
        </fieldset>
      </form>
      {metadata && (
        <SettingsSections>
          {section === 'software' && (
            <form
              aria-label="Software catalog filters"
              onSubmit={(event) => {
                event.preventDefault()
                submit('software-catalog')
              }}
            >
              <SoftwareImportFilters
                value={formConfig('software-catalog')!}
                onChange={(patch) => update('software-catalog', patch)}
                busy={catalogBusy('software-catalog')}
                saving={save.isPending}
                footer={footer('software-catalog')}
              />
            </form>
          )}
          {section === 'books' && (
            <form
              aria-label="Books catalog filters"
              onSubmit={(event) => {
                event.preventDefault()
                submit('book-catalog')
              }}
            >
              <BookImportFilters
                value={formConfig('book-catalog')!}
                onChange={(patch) => update('book-catalog', patch)}
                busy={catalogBusy('book-catalog')}
                saving={save.isPending}
                footer={footer('book-catalog')}
              />
            </form>
          )}
          {section === 'music' && (
            <form
              aria-label="Music catalog filters"
              onSubmit={(event) => {
                event.preventDefault()
                submit('music-catalog')
              }}
            >
              <MusicImportFilters
                value={formConfig('music-catalog')!}
                onChange={(patch) => update('music-catalog', patch)}
                busy={catalogBusy('music-catalog')}
                saving={save.isPending}
                footer={footer('music-catalog')}
              />
            </form>
          )}
          <Disclosure
            title="Automatic updates"
            help={
              section === 'identification'
                ? 'Pending work and timing survive restarts. This interval applies to videos, games, software, music and books; manual actions run immediately.'
                : undefined
            }
          >
            <form
              aria-label={`${metadata.label} automatic updates`}
              className="space-y-5"
              onSubmit={(event) => {
                event.preventDefault()
                submit(automaticScope)
              }}
            >
              {section === 'videos' &&
                number('Information update interval (minutes)', 'sync_minutes', automaticScope)}
              {section === 'games' && (
                <div className="form-grid">
                  {number(
                    'Game information update interval (minutes)',
                    'igdb_minutes',
                    automaticScope,
                  )}
                  {number(
                    'Full catalog reconciliation (days)',
                    'igdb_reconcile_days',
                    automaticScope,
                    'Refresh all game details periodically to catch deleted records and changes to related information. Progress resumes after an interruption.',
                  )}
                </div>
              )}
              {section === 'software' &&
                number(
                  'Software information update interval (minutes)',
                  'software_minutes',
                  automaticScope,
                  'Checks NVD CPE incremental changes, WinGet, Homebrew Cask and remote icon indexes (CaskFlow and WinGet) on this interval (default 360 minutes), and Wikidata icons once a day. Conditional requests skip unchanged bulk feeds.',
                )}
              {section === 'books' &&
                number(
                  'Book information update interval (minutes)',
                  'openlibrary_minutes',
                  automaticScope,
                )}
              {section === 'music' &&
                number(
                  'Music information update interval (minutes)',
                  'musicbrainz_minutes',
                  automaticScope,
                  'With a MetaBrainz Live Data Feed token, hourly packets are checked on this interval (default 60 minutes). Without a token, AIOSources checks twice-weekly full exports at most every 6 hours.',
                )}
              {section === 'identification' &&
                number('Identification interval (seconds)', 'match_seconds', automaticScope)}
              {footer(automaticScope)}
            </form>
          </Disclosure>
          {section === 'games' && (
            <Disclosure title="Request limits">
              <form
                aria-label="Games request limits"
                className="space-y-5"
                onSubmit={(e) => {
                  e.preventDefault()
                  submit('games-requests')
                }}
              >
                {number(
                  'IGDB requests per second',
                  'igdb_requests_per_second',
                  'games-requests',
                  'IGDB allows up to four requests per second per application. Use a lower limit if this Twitch application is shared with other services.',
                )}
                {footer('games-requests')}
              </form>
            </Disclosure>
          )}
          {section === 'videos' && (
            <Disclosure title="Request limits">
              <form
                aria-label="Videos request limits"
                className="space-y-5"
                onSubmit={(event) => {
                  event.preventDefault()
                  submit('videos-requests')
                }}
              >
                {number(
                  'TMDB requests per second',
                  'tmdb_requests_per_second',
                  'videos-requests',
                  'Lower this rate if several applications use the same TMDB token or if TMDB regularly limits requests.',
                )}
                {footer('videos-requests')}
              </form>
            </Disclosure>
          )}
        </SettingsSections>
      )}
    </>
  )
  const maintenance = section !== 'stremio' && (
    <SourceMaintenance section={section} settings={settings} status={status} />
  )
  return (
    <div className="page">
      <ErrorNotice
        error={
          query.error ??
          (usesSecrets ? secrets.error : null) ??
          (usesProviders ? providers.error : null)
        }
        retry={() => {
          if (query.error) void query.refetch()
          if (usesSecrets && secrets.error) void secrets.refetch()
          if (usesProviders && providers.error) void providers.refetch()
        }}
      />
      <ErrorNotice
        error={action.variables && !action.variables.startsWith('reset-') ? action.error : null}
        scope="action"
      />
      {metadata && (
        <>
          {settingsForm}
          <SettingsSections>
            {section === 'videos' && <RuntimeSettingsPanel section="metadata" />}
            {(section === 'videos' ||
              section === 'games' ||
              section === 'software' ||
              section === 'music' ||
              section === 'books') && (
              <RuntimeSettingsPanel
                section="metadata_retries"
                scopeHelp="These settings apply to video, game, software, music and book information updates."
              />
            )}
            {section === 'identification' && (
              <>
                <RuntimeSettingsPanel section="identification" />
                <RuntimeSettingsPanel section="matching" />
              </>
            )}
            <MetadataActions section={section} settings={settings} status={status} />
            {maintenance}
          </SettingsSections>
        </>
      )}
      {section === 'stremio' && (
        <>
          <SharingPage
            format="stremio"
            services={[
              ...debridProviders.filter((provider) => config[provider.secret]),
              { id: 'direct', name: 'Direct torrents' },
            ]}
          />
          <SettingsSections>
            <RuntimeSettingsPanel section="stremio" />
          </SettingsSections>
        </>
      )}
      {section === 'debrid' && (
        <>
          {settingsForm}
          <form
            aria-label="Announce URLs"
            onSubmit={(e) => {
              e.preventDefault()
              submit('trackers')
            }}
          >
            <fieldset disabled={save.isPending} className="min-w-0 space-y-5">
              <Panel
                title="Announce URLs"
                help={
                  <>
                    <p>
                      Add the complete announce URL of a source in{' '}
                      <Link className="data-link" to={routes.administration.security.secrets}>
                        Secrets
                      </Link>
                      , or directly below, then save. The URL is used exactly as supplied by the
                      tracker, whatever the position of the passkey.
                    </p>
                    <p>
                      Seeder checks contact this tracker only. Uncached torrents from a private
                      source also need it. For a public source it is optional and never added to
                      downloads.
                    </p>
                  </>
                }
              >
                <div className="space-y-4">
                  {providers.data?.items?.length === 0 && (
                    <p className="text-sm text-muted-foreground">
                      Add your own sources first. No tracker is bundled.
                    </p>
                  )}
                  {providers.data?.items?.map((p) => {
                    const saved = status.config.trackers[p.id] ?? defaultTracker
                    const tracker = trackersConfig?.trackers[p.id] ?? defaultTracker
                    const change = (patch: Partial<Tracker>) =>
                      update('trackers', { trackers: { [p.id]: patch } })
                    return (
                      <div
                        key={p.id}
                        id={`tracker-${p.id}`}
                        className="space-y-3 border-t border-white/[0.06] pt-4 first:border-t-0 first:pt-0"
                      >
                        <h3 className="font-medium">{p.name}</h3>
                        <div className="switch-row">
                          <Label htmlFor={`tracker-private-${p.id}`}>Private source</Label>
                          <Switch
                            id={`tracker-private-${p.id}`}
                            checked={tracker.private}
                            // A private URL can hold a passkey: never reuse it for a public source.
                            onCheckedChange={(checked) =>
                              change({
                                private: checked,
                                announce_secret:
                                  checked === saved.private ? saved.announce_secret : '',
                              })
                            }
                          />
                        </div>
                        <SecretPicker
                          inputId={`announce-${p.id}`}
                          label="Announce URL secret"
                          value={tracker.announce_secret}
                          savedValue={saved.announce_secret}
                          onChange={(reference) => change({ announce_secret: reference })}
                          prefix={`${p.id}_announce_url`}
                          addLabel="Add announce URL"
                          valueLabel="Complete announce URL"
                          valuePlaceholder={
                            tracker.private
                              ? 'https://tracker.example/announce?passkey=…'
                              : 'https://tracker.example/announce'
                          }
                          disabled={save.isPending}
                        />
                      </div>
                    )
                  })}
                  {footer('trackers')}
                </div>
              </Panel>
            </fieldset>
          </form>
          <SettingsSections>
            <Disclosure title="Cache availability">
              <form
                aria-label="Cache availability"
                className="space-y-5"
                onSubmit={(event) => {
                  event.preventDefault()
                  submit('cache-availability')
                }}
              >
                {number(
                  'Cache validity (minutes)',
                  'cache_minutes',
                  'cache-availability',
                  'How long a debrid service’s answer is reused before it is asked again. Results that are not cached can expire sooner, never later.',
                )}
                <div className="field">
                  <Label
                    htmlFor="uncached_mode"
                    help="When a result that is not cached is checked again. An old release rarely becomes cached, so a share of its age checks it less often: at 1%, a release published 10 days ago is checked again after about 2 hours and 24 minutes. Once a service accepts a download from AIOSources, the release counts as new."
                  >
                    Recheck uncached results
                  </Label>
                  <select
                    id="uncached_mode"
                    className="native-select w-full"
                    value={formConfig('cache-availability')?.uncached_mode}
                    disabled={save.isPending}
                    onChange={(event) =>
                      // The hidden number returns to its saved value, so that an
                      // invalid one cannot block the form.
                      update('cache-availability', {
                        uncached_mode: event.target.value as Config['uncached_mode'],
                        uncached_percent: status.config.uncached_percent,
                        uncached_minutes: status.config.uncached_minutes,
                      })
                    }
                  >
                    <option value="release_age">After a share of the release age</option>
                    <option value="fixed">After a fixed time</option>
                  </select>
                </div>
                {formConfig('cache-availability')?.uncached_mode === 'fixed'
                  ? number(
                      'Uncached result validity (minutes)',
                      'uncached_minutes',
                      'cache-availability',
                    )
                  : number(
                      'Share of the release age (%)',
                      'uncached_percent',
                      'cache-availability',
                    )}
                {toggle(
                  'Automatically recheck availability',
                  'auto_cache',
                  'cache-availability',
                  'Retry incomplete checks made with your configured accounts, and refresh cached results in the background once half of their lifetime has passed. A visitor’s request refreshes them with the account it uses: that visitor’s own key, which is never stored, or yours if you share your accounts. Alerts that wait for a cached release and temporary-item cleanup keep working when this is off.',
                )}
                {footer('cache-availability')}
              </form>
            </Disclosure>
            <RuntimeSettingsPanel section="debrid" />
            <RuntimeSettingsPanel section="debrid_retries" />
            <Disclosure
              title="Manual actions"
              open={manualActionsOpen}
              onOpenChange={setManualActionsOpen}
            >
              <Button
                disabled={action.isPending || !status.config.alldebrid_secret}
                loading={action.isPending && action.variables === 'retry-cleanup'}
                onClick={() => action.mutate('retry-cleanup')}
              >
                <ArrowClockwiseIcon aria-hidden="true" />
                Retry temporary cleanup
              </Button>
            </Disclosure>
            {maintenance}
          </SettingsSections>
        </>
      )}
    </div>
  )
}
