import test from 'node:test'
import assert from 'node:assert/strict'
import { readNavigationPreferences } from '../src/app/navigation/navigation-preferences.ts'

function storage(entries: [string, string][]) {
  const values = new Map(entries)
  return {
    getItem: (key: string) => values.get(key) ?? null,
    setItem: (key: string, value: string) => void values.set(key, value),
    removeItem: (key: string) => void values.delete(key),
  }
}

test('reads saved navigation preferences for the requested key', () => {
  const saved = storage([['aiosources.navigation.groups', '{"sources":true,"metadata":false}']])
  assert.deepEqual(readNavigationPreferences(saved, 'aiosources.navigation.groups'), {
    sources: true,
    metadata: false,
  })
  assert.equal(readNavigationPreferences(saved, 'aiosources.public.navigation.groups'), undefined)
})
