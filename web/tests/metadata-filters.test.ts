import test from 'node:test'
import assert from 'node:assert/strict'
import { formatIdentificationStatuses } from '../src/features/sources/lib/metadata-filters.ts'

test('metadata run filters use the identification labels', () => {
  assert.equal(formatIdentificationStatuses(undefined), '')
  assert.equal(
    formatIdentificationStatuses(['unmatched', 'ambiguous']),
    'Not identified, Needs review',
  )
})
