import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import test from 'node:test'
import { sourceFieldLabels } from '../src/features/sources/lib/source-fields.ts'
import { supportsMetadata } from '../src/features/sources/lib/collection-types.ts'

test('every suggested mapping field is one the server reads', () => {
  const storage = readFileSync(join(import.meta.dirname, '../../internal/model/storage.go'), 'utf8')
  const keys = /var compactTorrentKeys = \[\]string\{([^}]+)\}/.exec(storage)
  assert.ok(keys, 'the server list of torrent fields moved')
  const known = new Set([...keys[1].matchAll(/"([^"]+)"/g)].map((match) => match[1]))
  for (const field of Object.keys(sourceFieldLabels)) assert.ok(known.has(field), field)
})

test('metadata runs need a JSON source with an identifier recovery and fields to enrich', () => {
  const traversal = { id_recovery: {}, enrich_fields: ['imdb_id'] }
  const supported = (source: unknown) => supportsMetadata(source as never)
  assert.equal(supported({ adapter: 'json', http: {}, traversal }), true)
  assert.equal(supported({ adapter: 'http_json', traversal }), true)
  assert.equal(supported({ adapter: 'html', http: {}, traversal }), false)
  assert.equal(supported({ adapter: 'json', http: { catalog: true }, traversal }), false)
  assert.equal(supported({ adapter: 'json', traversal: { enrich_fields: ['imdb_id'] } }), false)
  assert.equal(
    supported({ adapter: 'json', traversal: { ...traversal, enrich_fields: [] } }),
    false,
  )
  assert.equal(supported({ adapter: 'json', http: null, traversal: null }), false)
  assert.equal(supported(undefined), false)
})
