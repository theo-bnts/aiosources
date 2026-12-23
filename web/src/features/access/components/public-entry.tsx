import type { ReactNode } from 'react'
import { VisitorEntry } from '@/features/access/components/visitor-entry'

export function PublicEntry({
  layout = (content) => content,
  loginFallback,
}: {
  layout?: (content: ReactNode) => ReactNode
  loginFallback?: ReactNode
}) {
  return <VisitorEntry trusted={false} layout={layout} loginFallback={loginFallback} />
}
