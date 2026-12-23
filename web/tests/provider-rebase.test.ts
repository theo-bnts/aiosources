import test from 'node:test'
import assert from 'node:assert/strict'
import {
  decodeProviderJSON,
  parseProviderJSON,
  rebaseProviderJSON,
} from '../src/features/sources/lib/provider-json.ts'

test('source edits merge with concurrent settings without rounding numbers or rewriting custom cron', () => {
  const base =
    '{"name":"Before","schedule":{"cron":" 15  5 * * 1-5 ","max_pages":7,"known_pages":3},"options":{"exact":9007199254740993}}'
  const local = base.replace('"max_pages":7', '"max_pages":12')
  const remote = base.replace('Before', 'After').replace('"known_pages":3', '"known_pages":9')
  const merged = rebaseProviderJSON(base, local, remote)
  assert.deepEqual(merged.conflicts, [])
  assert.equal(merged.json, remote.replace('"max_pages":7', '"max_pages":12'))
})

test('conflicting values, removed objects and array edits require explicit review', () => {
  for (const [base, local, remote] of [
    ['{"schedule":{"every":"1h"}}', '{"schedule":{"every":"2h"}}', '{"schedule":{"every":"3h"}}'],
    ['{"auth":{"type":"bearer"}}', '{}', '{"auth":{"type":"query"}}'],
    ['{"items":[1,2]}', '{"items":[1,3]}', '{"items":[0,1,2]}'],
    ['{"n":9007199254740992}', '{"n":9007199254740993}', '{"n":9007199254740994}'],
  ])
    assert.equal(rebaseProviderJSON(base, local, remote).conflicts.length, 1)
})

test('independent additions and deletions merge while format-only edits preserve server data', () => {
  const merged = rebaseProviderJSON('{"obsolete":1}', '{ "local": 2 }', '{"obsolete":1,"remote":3}')
  assert.deepEqual(merged.conflicts, [])
  assert.deepEqual(JSON.parse(merged.json), { local: 2, remote: 3 })
  assert.equal(rebaseProviderJSON('{"n":1}', '{ "n" : 1 }', '{"n":2}').json, '{"n":2}')
  const nullBase = rebaseProviderJSON(
    '{"mapping":{"fields":null}}',
    '{"mapping":{"fields":{"title":"/title"}}}',
    '{"mapping":{"fields":{"size":"/size"}}}',
  )
  assert.deepEqual(nullBase.conflicts, [])
  assert.deepEqual(JSON.parse(nullBase.json), {
    mapping: { fields: { size: '/size', title: '/title' } },
  })
  const doc = parseProviderJSON('{"mapping":null}')
  doc.setRawIn(['mapping', 'fields', 'title'], '"/title"')
  assert.deepEqual(JSON.parse(doc.toString()), { mapping: { fields: { title: '/title' } } })
})

test('invalid source versions cannot be merged into a valid local draft', () => {
  for (const versions of [
    ['{invalid', '{"name":"local"}', '{"name":"remote"}'],
    ['{}', '{"duplicate":1,"duplicate":2}', '{}'],
    ['{}', '{"name":"local"}', '[]'],
  ])
    assert.throws(() => rebaseProviderJSON(...(versions as [string, string, string])))
})

test('an imported file may start with a byte order mark and its mistakes are explained in words', () => {
  const encode = (text: string) => new TextEncoder().encode(text).buffer as ArrayBuffer
  const source = decodeProviderJSON(encode('\ufeff{"name":"Été"}'))
  assert.equal(source, '{"name":"Été"}')
  assert.deepEqual(parseProviderJSON(source).errors, [])
  assert.throws(
    () => decodeProviderJSON(new Uint8Array([0x7b, 0xff, 0x7d]).buffer),
    /must be valid UTF-8/,
  )
  assert.deepEqual(parseProviderJSON('{\n  "name": Example\n}').errors, [
    'Unexpected text at line 2, column 11.',
    'A value is missing at line 3, column 1.',
  ])
  assert.deepEqual(parseProviderJSON('{"a":1,}').errors, [
    'A property name in double quotes is missing at line 1, column 8.',
    'A value is missing at line 1, column 8.',
  ])
})
