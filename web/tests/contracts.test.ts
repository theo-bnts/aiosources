import assert from 'node:assert/strict'
import test from 'node:test'
import { runtimeFields } from '../src/lib/contracts.generated.ts'
import { runtimeSections } from '../src/features/settings/lib/runtime-settings-definitions.ts'

test('each runtime setting appears once with the server limits and default', () => {
  assert.deepEqual(Object.keys(runtimeSections).sort(), Object.keys(runtimeFields).sort())
  for (const [section, { fields }] of Object.entries(runtimeSections)) {
    const expected: Record<string, readonly number[]> =
      runtimeFields[section as keyof typeof runtimeFields]
    assert.deepEqual(fields.map(([key]) => key).sort(), Object.keys(expected).sort(), section)
    for (const [key, , min, max, initial] of fields) {
      assert.deepEqual([min, max, initial], expected[key], section + '.' + key)
    }
  }
})
