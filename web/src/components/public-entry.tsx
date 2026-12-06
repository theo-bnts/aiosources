import type { ReactNode } from 'react'
import { VisitorEntry } from '@/components/visitor-entry'

export { PublicStremioEntry } from '@/components/public-stremio-entry'

export function PublicEntry({
  layout = (content) => content,
  loginFallback,
}: {
  layout?: (content: ReactNode) => ReactNode
  loginFallback?: ReactNode
}) {
  return <VisitorEntry trusted={false} layout={layout} loginFallback={loginFallback} />
}
