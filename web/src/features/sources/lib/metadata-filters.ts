import { identificationResults } from '../../metadata/lib/identification.ts'
import type { IdentificationStatus } from '../../../lib/types.ts'
import type { MultiSelectOption } from '../../../lib/multi-select-values.ts'

const metadataIdentificationOrder: readonly IdentificationStatus[] = [
  'unmatched',
  'ambiguous',
  'pending',
  'matched',
]

export const metadataIdentificationOptions: MultiSelectOption[] = metadataIdentificationOrder.map(
  (status) => ({
    value: status,
    label: identificationResults[status].label,
  }),
)

export function formatIdentificationStatuses(statuses?: readonly IdentificationStatus[]): string {
  if (!statuses?.length) return ''
  return statuses.map((status) => identificationResults[status]?.label ?? status).join(', ')
}
