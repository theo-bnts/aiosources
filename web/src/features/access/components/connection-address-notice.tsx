import type { PublicInfo } from '@/features/connections/lib/public-types'

// Only trusted accounts depend on the configured address; public pages are
// unavailable without one.
export function connectionReady(info: PublicInfo) {
  return info.connection_ready !== false
}

export function ConnectionAddressNotice({ info }: { info: PublicInfo }) {
  if (connectionReady(info)) return null
  return (
    <section role="status" className="notice notice-warning space-y-1">
      <h2 className="font-medium">Instance address required</h2>
      <p>
        Ask the administrator to configure the instance address before saving keys or creating
        links.
      </p>
    </section>
  )
}
