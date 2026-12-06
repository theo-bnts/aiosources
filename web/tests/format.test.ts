import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  bytes,
  dateTimeToISO,
  localDateTime,
  messageText,
  modeLabels,
  percentage,
  runModeLabel,
} from '../src/lib/format.ts'

test('historical diagnostics use sentence case without changing the rest of the message', () => {
  assert.equal(
    messageText('source response could not be processed'),
    'Source response could not be processed',
  )
  assert.equal(
    messageText('page budget reached; resume to continue.'),
    'Page budget reached; resume to continue.',
  )
  assert.equal(messageText('TMDB returned HTTP 429.'), 'TMDB returned HTTP 429.')
  assert.equal(messageText('  échec de la requête.'), '  Échec de la requête.')
  assert.equal(messageText('123: invalid response.'), '123: invalid response.')
  assert.equal(messageText(''), '')
})

test('statistics use their own denominators and never display NaN for empty catalogues', () => {
  assert.equal(percentage(2333, 5555), '42%')
  assert.equal(percentage(1, 3), '33.3%')
  assert.equal(percentage(0, 0), '0%')
  assert.equal(percentage(2, 2), '100%')
  assert.equal(percentage(1, 10000), '<0.1%')
})

test('date fields follow browser local time, including daylight saving and expiration seconds', () => {
  const original = process.env.TZ
  try {
    process.env.TZ = 'Europe/Paris'
    assert.equal(localDateTime('2026-01-02T03:04:05Z'), '2026-01-02T04:04')
    assert.equal(localDateTime('2026-07-02T03:04:05Z'), '2026-07-02T05:04')
    assert.equal(localDateTime('2026-07-02T03:04:05Z', 'seconds'), '2026-07-02T05:04:05')
    const repeatedHour = '2026-10-25T01:30:10.123Z'
    assert.equal(
      dateTimeToISO(localDateTime(repeatedHour, 'seconds'), repeatedHour, 'seconds'),
      repeatedHour,
    )
    assert.equal(
      dateTimeToISO('2026-10-25T03:30:10', repeatedHour, 'seconds'),
      '2026-10-25T02:30:10.000Z',
    )
    assert.equal(dateTimeToISO('', repeatedHour, 'seconds'), null)
    assert.equal(dateTimeToISO('invalid', repeatedHour, 'seconds'), null)
    process.env.TZ = 'UTC'
    assert.equal(localDateTime('2026-07-02T03:04:05Z', 'seconds'), '2026-07-02T03:04:05')
    for (const value of [undefined, null, '', 'invalid', '+010000-01-01T00:00:00Z'])
      assert.equal(localDateTime(value), '')
  } finally {
    if (original === undefined) delete process.env.TZ
    else process.env.TZ = original
  }
})

test('storage values keep their existing units and distinguish unknown sizes from zero', () => {
  assert.equal(bytes(undefined), 'Not provided')
  assert.equal(bytes(null), 'Not provided')
  assert.equal(bytes(0), '0 B')
  assert.equal(bytes(1023), '1,023 B')
  assert.equal(bytes(1024), '1 KiB')
  assert.equal(bytes(1536), '1.5 KiB')
  assert.equal(bytes(1024 ** 4), '1 TiB')
})

test('run mode labels use (Re)build for local full runs and keep remote and metadata labels', () => {
  assert.deepEqual(modeLabels, {
    preview: 'Preview',
    incremental: 'Update',
    full: '(Re)build',
    metadata: 'Fetch source details',
  })
  assert.equal(runModeLabel({ mode: 'full', remote_catalog: false }), '(Re)build')
  assert.equal(runModeLabel({ mode: 'metadata', remote_catalog: false }), 'Fetch source details')
  assert.equal(runModeLabel({ mode: 'full', remote_catalog: true }), 'Full sync')
  assert.equal(runModeLabel({ mode: 'incremental', remote_catalog: true }), 'Sync changes')
})
