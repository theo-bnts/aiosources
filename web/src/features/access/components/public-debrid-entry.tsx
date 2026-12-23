import { useState } from 'react'
import {
  forgetPublicCredential,
  usePublicCredential,
} from '@/features/connections/lib/public-credentials'
import {
  hasVisitorPersonalAnnounces,
  hasVisitorPersonalDebrid,
  type PublicInfo,
} from '@/features/connections/components/public-connection-fields'
import { ConnectionAddressNotice } from '@/features/access/components/connection-address-notice'
import {
  VisitorDebridSettingsCard,
  VisitorPrivatePlaybackCard,
} from '@/features/access/components/public-credentials-form'

export function PublicDebridEntry({ info }: { info: PublicInfo }) {
  const saved = usePublicCredential(info.credential_scope)
  const [savingScope, setSavingScope] = useState<'debrid' | 'trackers' | null>(null)
  const [resetNonce, setResetNonce] = useState(0)
  const showDebridKeys = hasVisitorPersonalDebrid(info)
  const showAnnounces = hasVisitorPersonalAnnounces(info)
  const privateSources = showAnnounces ? (info.private_sources ?? []) : []
  const connectedServices = saved?.services ?? []
  const savedAnnounces = saved?.announces ?? []
  const showForgetInDebrid = Boolean(
    saved &&
    showDebridKeys &&
    (connectedServices.length > 0 || !showAnnounces || savedAnnounces.length === 0),
  )
  const showForgetInAnnounces = Boolean(saved && showAnnounces && !showForgetInDebrid)
  const busy = savingScope !== null

  const handleForget = () => {
    forgetPublicCredential(undefined, info.credential_scope)
    setResetNonce((count) => count + 1)
  }

  return (
    <div className="page">
      <ConnectionAddressNotice info={info} />
      {showDebridKeys && (
        <VisitorDebridSettingsCard
          info={info}
          saving={savingScope === 'debrid'}
          busy={busy}
          showForget={showForgetInDebrid}
          resetNonce={resetNonce}
          onPendingChange={(pending) =>
            setSavingScope((current) =>
              pending ? 'debrid' : current === 'debrid' ? null : current,
            )
          }
          onForget={handleForget}
        />
      )}
      {showAnnounces && (
        <VisitorPrivatePlaybackCard
          info={info}
          sources={privateSources}
          saving={savingScope === 'trackers'}
          busy={busy}
          showForget={showForgetInAnnounces}
          resetNonce={resetNonce}
          onPendingChange={(pending) =>
            setSavingScope((current) =>
              pending ? 'trackers' : current === 'trackers' ? null : current,
            )
          }
          onForget={handleForget}
        />
      )}
    </div>
  )
}
