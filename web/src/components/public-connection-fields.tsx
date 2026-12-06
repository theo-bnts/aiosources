import { TrashIcon } from '@phosphor-icons/react'
import { useQuery } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { api, LIVE_REFRESH_INTERVAL } from '@/lib/api'
import { usePublicCredential } from '@/lib/public-credentials'
import type { PublicInfo } from '@/lib/public-types'
import { InfoTip } from '@/components/ui/info-tip'
import { Label } from '@/components/ui/label'
import { Input } from '@/components/ui/input'
import { Button } from '@/components/ui/button'

export { useSessionExpired } from '@/lib/session-events'
export { useRequestController } from '@/lib/use-request-controller'
export {
  hasVisitorDebridTab,
  hasVisitorPersonalAnnounces,
  hasVisitorPersonalDebrid,
  pruneVisitorOptions,
  resolveVisitorSection,
  type PublicInfo,
  type VisitorSection,
} from '@/lib/public-types'

export function useVisitorConfig(trusted = false, enabled = true) {
  return useQuery({
    queryKey: trusted ? ['trusted-config'] : ['public-config'],
    queryFn: ({ signal }) =>
      api<PublicInfo>(trusted ? '/trusted/config' : '/public/config', {
        signal,
        cache: 'no-store',
      }),
    enabled,
    refetchInterval: LIVE_REFRESH_INTERVAL,
    retry: false,
  })
}

// Clear personal inputs without resetting the controlled, non-secret filters.
export function clearPublicCredentials(form: HTMLFormElement) {
  for (const input of form.querySelectorAll<HTMLInputElement>('input[data-sensitive][name]')) {
    input.value = ''
    input.dispatchEvent(new Event('reset-sensitive'))
  }
}

export function PublicAnnounceFields({
  sources,
  pending,
  torznab = false,
  scope,
  showHeading = false,
}: {
  sources: { id: string; name: string }[]
  pending: boolean
  torznab?: boolean
  scope?: string
  showHeading?: boolean
}) {
  const saved = usePublicCredential(scope)
  const [removed, setRemoved] = useState<string[]>([])
  useEffect(() => setRemoved([]), [saved])
  if (!sources.length) return null
  return (
    <div
      id="public-announce-settings"
      className={showHeading ? 'space-y-4 border-t border-white/[0.06] pt-5' : 'space-y-4'}
    >
      {showHeading && (
        <div className="flex min-w-0 items-center gap-1.5">
          <h3 className="text-base font-medium tracking-tight">Private source playback</h3>
          <InfoTip label="Private source playback">
            Announce URLs are remembered in your encrypted browser configuration and included in
            your connection links. Without one, private sources are limited to known cached results.
          </InfoTip>
        </div>
      )}
      <div className="form-grid-wide">
        {sources.map((source) => {
          const retained = saved?.announces?.includes(source.id) && !removed.includes(source.id)
          const fieldHelp = !showHeading
            ? `Your announce URL unlocks uncached private-source downloads. ${
                torznab
                  ? 'Your client receives your announce in its magnets.'
                  : 'These URLs are sent only to your debrid account when needed.'
              }`
            : undefined
          return (
            <div className="field" key={source.id}>
              <Label htmlFor={`public-announce-${source.id}`} help={fieldHelp}>
                {source.name} announce URL
              </Label>
              <div className="flex min-w-0 flex-col gap-2 sm:flex-row">
                <Input
                  key={retained ? 'remembered' : 'new'}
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
                  disabled={pending}
                  autoFocus={removed.includes(source.id)}
                />
                {retained && (
                  <Button
                    type="button"
                    variant="warning"
                    size="sm"
                    className="self-start sm:self-auto"
                    disabled={pending}
                    onClick={() =>
                      setRemoved((ids) => (ids.includes(source.id) ? ids : [...ids, source.id]))
                    }
                  >
                    <TrashIcon aria-hidden="true" />
                    Remove announce
                  </Button>
                )}
              </div>
            </div>
          )
        })}
      </div>
      {removed.map((id) => (
        <input key={id} type="hidden" name="remove_announce" value={id} />
      ))}
      {removed.length > 0 && (
        <p className="help">Save your changes to remove these saved announces.</p>
      )}
    </div>
  )
}
