import type { ReactNode } from 'react'
import { VisitorEntry } from '@/components/visitor-entry'

export { PublicStremioEntry } from '@/components/public-stremio-entry'

export function PublicEntry({
  layout = (content) => content,
}: {
  layout?: (content: ReactNode) => ReactNode
}) {
  return <VisitorEntry trusted={false} layout={layout} />
}
