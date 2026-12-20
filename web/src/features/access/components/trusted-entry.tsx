import type { ReactNode } from 'react'
import { VisitorEntry } from '@/features/access/components/visitor-entry'

export function TrustedEntry({ layout }: { layout: (children: ReactNode) => ReactNode }) {
  return <VisitorEntry trusted layout={layout} />
}
