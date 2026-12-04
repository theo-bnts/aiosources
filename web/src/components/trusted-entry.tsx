import type { ReactNode } from 'react'
import { VisitorEntry } from '@/components/visitor-entry'

export function TrustedEntry({ layout }: { layout: (children: ReactNode) => ReactNode }) {
  return <VisitorEntry trusted layout={layout} />
}
