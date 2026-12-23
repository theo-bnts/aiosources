import test from 'node:test'
import assert from 'node:assert/strict'
import { formatMetadataFiltersSummary } from '../src/features/sources/lib/metadata-filters.ts'

test('metadata run filters are summarized with the identification labels', () => {
  assert.deepEqual(formatMetadataFiltersSummary(undefined), [])
  assert.deepEqual(
    formatMetadataFiltersSummary({
      categories: ['2000', '5000'],
      identification_statuses: ['unmatched', 'ambiguous'],
    }),
    ['Identification: Not identified, Needs review', 'Categories: 2000, 5000'],
  )
})
