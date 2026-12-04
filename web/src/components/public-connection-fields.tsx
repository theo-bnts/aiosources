import { TrashIcon } from '@phosphor-icons/react'
import { useQuery } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { api, LIVE_REFRESH_INTERVAL } from '@/lib/api'
import { usePublicCredential } from '@/lib/public-credentials'
import type { PublicInfo } from '@/lib/public-types'
import { Disclosure } from '@/components/ui/disclosure'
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
  collapsible = true,
}: {
  sources: { id: string; name: string }[]
  pending: boolean
  torznab?: boolean
  scope?: string
  collapsible?: boolean
}) {
  const saved = usePublicCredential(scope)
  const [removed, setRemoved] = useState<string[]>([])
  useEffect(() => setRemoved([]), [saved])
  if (!sources.length) return null
  const fields = (
    <>
      <p className="help">
        Your announce URL unlocks uncached private-source downloads.{' '}
        {torznab
          ? 'Your client receives your announce in its magnets.'
          : 'These URLs are sent only to your debrid account when needed.'}{' '}
      </p>
      {sources.map((source) => {
        const retained = saved?.announces?.includes(source.id) && !removed.includes(source.id)
        return (
          <div className="field" key={source.id}>
            <Label htmlFor={`public-announce-${source.id}`}>{source.name} announce URL</Label>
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
                    : 'Complete announce URL'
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
      {removed.map((id) => (
        <input key={id} type="hidden" name="remove_announce" value={id} />
      ))}
      {removed.length > 0 && (
        <p className="help">Save your changes to remove these saved announces.</p>
      )}
    </>
  )
  if (!collapsible)
    return (
      <div id="public-announce-settings" className="space-y-4">
        {fields}
      </div>
    )
  return (
    <Disclosure
      id="public-announce-settings"
      title="Private source playback"
      help="Announce URLs are remembered in your encrypted browser configuration and included in your connection links. Without one, private sources are limited to known cached results."
    >
      {fields}
    </Disclosure>
  )
}
