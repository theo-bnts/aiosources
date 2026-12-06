import { serviceNames } from '@/lib/debrid'
import { usePublicCredential } from '@/lib/public-credentials'
import {
  PublicAnnounceFields,
  hasVisitorPersonalDebrid,
  type PublicInfo,
} from '@/components/public-connection-fields'
import { PublicCredentialsForm } from '@/components/public-credentials-form'
import { Badge } from '@/components/ui/badge'
import { InfoTip } from '@/components/ui/info-tip'

export function PublicDebridEntry({ info }: { info: PublicInfo }) {
  const saved = usePublicCredential(info.credential_scope)
  const showDebridKeys = hasVisitorPersonalDebrid(info)
  const privateSources = info.private_sources ?? []
  const connectedServices = saved?.services ?? []
  const savedAnnounces = saved?.announces ?? []
  return (
    <div className="page">
      <section className="section-card">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex min-w-0 items-center gap-1.5">
            <h2 className="section-title">
              {showDebridKeys ? 'Debrid settings' : 'Private source playback'}
            </h2>
            <InfoTip label={showDebridKeys ? 'Debrid settings' : 'Private source playback'}>
              <p>
                {showDebridKeys
                  ? 'Personal service keys and optional private announce URLs are encrypted and stored only on this browser, then reused across Trending, Search, Stremio and Torznab.'
                  : 'Personal announce URLs are encrypted and stored only on this browser, then reused across Trending, Search, Stremio and Torznab.'}
              </p>
              {showDebridKeys && (
                <p>
                  Request history retains media, results and errors for the instance’s configured
                  retention period without identifying you.
                </p>
              )}
            </InfoTip>
          </div>
          {(connectedServices.length > 0 || savedAnnounces.length > 0) && (
            <div className="flex flex-wrap items-center gap-1.5">
              {connectedServices.map((id) => (
                <Badge key={id} variant="success">
                  {serviceNames[id] ?? id}
                </Badge>
              ))}
              {savedAnnounces.length > 0 && (
                <Badge variant="outline">
                  {savedAnnounces.length} private{' '}
                  {savedAnnounces.length === 1 ? 'announce' : 'announces'}
                </Badge>
              )}
            </div>
          )}
        </div>
        <PublicCredentialsForm info={info} connection="search" submitLabel="Save">
          <PublicAnnounceFields
            sources={privateSources}
            pending={false}
            scope={info.credential_scope}
            showHeading={showDebridKeys}
          />
        </PublicCredentialsForm>
      </section>
    </div>
  )
}
