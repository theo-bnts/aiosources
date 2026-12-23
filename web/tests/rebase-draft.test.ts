import assert from 'node:assert/strict'
import test from 'node:test'

import { rebaseDraft } from '../src/lib/rebase-draft.ts'

test('rebaseDraft keeps edited fields and adopts every other latest value', () => {
  const base = { name: 'One', enabled: true, config: { topic: 'a' }, revision: 1 }
  const latest = { name: 'Two', enabled: false, config: { topic: 'b' }, revision: 2 }
  assert.deepEqual(rebaseDraft({ ...base, name: 'Mine' }, base, latest), {
    ...latest,
    name: 'Mine',
  })
  assert.deepEqual(rebaseDraft({ ...base, config: { topic: 'mine' } }, base, latest), {
    ...latest,
    config: { topic: 'mine' },
  })
  assert.deepEqual(rebaseDraft(base, base, latest), latest)
})
