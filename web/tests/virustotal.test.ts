import assert from 'node:assert/strict'
import test from 'node:test'
import {
  buildVerdictSegments,
  createScanPollLoop,
  isSafeVirusTotalURL,
  isScanActive,
  nextScanPollDelay,
  reportCautionNote,
  SCAN_FAST_POLL_MS,
  SCAN_SLOW_POLL_MS,
  scanStatsSummary,
  shouldShowScanPill,
  uploadProgressPercent,
  verdictPresentation,
  VIRUSTOTAL_PARTIAL_COVERAGE_BYTES,
  type VirusTotalScanStatus,
} from '../src/features/administration/lib/virustotal-types.ts'

test('scanStatsSummary and buildVerdictSegments produce compact bar data', () => {
  const stats = {
    malicious: 2,
    suspicious: 1,
    undetected: 60,
    harmless: 5,
    timeout: 2,
    confirmed_timeout: 0,
    failure: 1,
    type_unsupported: 3,
  }
  const summary = scanStatsSummary(stats)
  assert.deepEqual(summary, {
    malicious: 2,
    suspicious: 1,
    clean: 65,
    unscanned: 6,
    flagged: 3,
    scanned: 68,
    total: 74,
  })
  const segments = buildVerdictSegments(stats)
  assert.deepEqual(
    segments.map((s) => [s.id, s.value]),
    [
      ['malicious', 2],
      ['suspicious', 1],
      ['clean', 65],
      ['unscanned', 6],
    ],
  )
})

test('verdictPresentation, URL guard, progress and caution notes behave safely', () => {
  assert.equal(verdictPresentation('clean').badgeVariant, 'success')
  assert.equal(verdictPresentation('suspicious').badgeVariant, 'warning')
  assert.equal(verdictPresentation('malicious').badgeVariant, 'destructive')
  assert.equal(verdictPresentation('inconclusive').badgeVariant, 'secondary')

  assert.equal(isScanActive('uploading'), true)
  assert.equal(isScanActive('analyzing'), true)
  assert.equal(isScanActive('completed'), false)
  assert.equal(isScanActive('unavailable'), false)

  assert.equal(
    isSafeVirusTotalURL(
      'https://www.virustotal.com/gui/file/275a021bbfb6489e54d471899f7db9d1663fc695ec2fe2a2c4538aabf651fd0f',
    ),
    true,
  )
  assert.equal(isSafeVirusTotalURL('https://evil.example/file/abc'), false)
  assert.equal(isSafeVirusTotalURL('javascript:alert(1)'), false)

  assert.equal(
    uploadProgressPercent({
      id: '1',
      status: 'uploading',
      file_size: 200,
      bytes_uploaded: 150,
      started_at: '',
      updated_at: '',
    }),
    75,
  )

  const baseReport = {
    sha256: 'a'.repeat(64),
    verdict: 'clean' as const,
    stats: {
      malicious: 0,
      suspicious: 0,
      undetected: 60,
      harmless: 0,
      timeout: 0,
      confirmed_timeout: 0,
      failure: 0,
      type_unsupported: 0,
    },
    scanned_at: '2026-12-07T00:00:00Z',
  }
  assert.match(
    reportCautionNote({ ...baseReport, filename: 'bundle.zip' }) ?? '',
    /Password-protected/i,
  )
  assert.match(
    reportCautionNote({
      ...baseReport,
      filename: 'installer.exe',
      file_size: VIRUSTOTAL_PARTIAL_COVERAGE_BYTES + 1,
    }) ?? '',
    /200 MB/,
  )
  assert.equal(
    reportCautionNote({ ...baseReport, filename: 'installer.exe', file_size: 1024 }),
    null,
  )
})

test('nextScanPollDelay and shouldShowScanPill reflect active and background verdicts', () => {
  assert.equal(nextScanPollDelay([]), null)
  assert.equal(nextScanPollDelay(['completed', 'failed', 'unavailable', 'canceled']), null)
  assert.equal(nextScanPollDelay(['pending']), SCAN_FAST_POLL_MS)
  assert.equal(nextScanPollDelay(['queued', 'uploading']), SCAN_FAST_POLL_MS)
  assert.equal(nextScanPollDelay(['queued']), SCAN_SLOW_POLL_MS)
  assert.equal(nextScanPollDelay(['analyzing', 'completed']), SCAN_SLOW_POLL_MS)

  assert.equal(shouldShowScanPill({ id: 'a', status: 'queued' }), true)
  assert.equal(shouldShowScanPill({ id: 'a', status: 'completed' }), true)
  assert.equal(shouldShowScanPill({ id: 'a', status: 'failed' }), true)
  assert.equal(shouldShowScanPill({ id: 'a', status: 'unavailable' }), true)
  assert.equal(shouldShowScanPill({ id: 'a', status: 'canceled' }), false)
  assert.equal(shouldShowScanPill({ id: 'a', status: 'completed' }, { dismissed: true }), false)
  assert.equal(shouldShowScanPill({ id: 'a', status: 'queued' }, { modalScanID: 'a' }), false)
  assert.equal(shouldShowScanPill({ id: 'a', status: 'completed' }, { modalScanID: 'b' }), true)
})

test('createScanPollLoop keeps polling across repeated statuses and transient failures until completed', async () => {
  const scheduled: Array<{ id: number; ms: number; fn: () => void }> = []
  let nextTimerID = 1
  const cleared: number[] = []
  let current: VirusTotalScanStatus = 'pending'
  const sequence: Array<VirusTotalScanStatus | 'error'> = [
    'pending',
    'uploading',
    'uploading',
    'queued',
    'error',
    'queued',
    'analyzing',
    'analyzing',
    'completed',
  ]
  const observedDelays: number[] = []
  let calls = 0

  const loop = createScanPollLoop({
    getStatuses: () => [current],
    pollOnce: async () => {
      const next = sequence[calls++]!
      if (next === 'error') throw new Error('temporary network error')
      current = next
      return [current]
    },
    setTimer: (fn, ms) => {
      const id = nextTimerID++
      scheduled.push({ id, ms, fn })
      observedDelays.push(ms)
      return id
    },
    clearTimer: (id) => {
      cleared.push(id)
      const idx = scheduled.findIndex((entry) => entry.id === id)
      if (idx >= 0) scheduled.splice(idx, 1)
    },
  })

  loop.schedule()
  while (scheduled.length > 0) {
    const entry = scheduled.shift()!
    entry.fn()
    await new Promise((resolve) => setImmediate(resolve))
  }

  assert.equal(calls, sequence.length)
  assert.equal(current, 'completed')
  assert.deepEqual(observedDelays, [
    SCAN_FAST_POLL_MS, // initial pending
    SCAN_FAST_POLL_MS, // still pending
    SCAN_FAST_POLL_MS, // uploading
    SCAN_FAST_POLL_MS, // still uploading
    SCAN_SLOW_POLL_MS, // queued
    SCAN_SLOW_POLL_MS, // after transient error while queued
    SCAN_SLOW_POLL_MS, // still queued
    SCAN_SLOW_POLL_MS, // analyzing
    SCAN_SLOW_POLL_MS, // still analyzing
  ])
  assert.equal(scheduled.length, 0)
  assert.equal(cleared.length, 0)
})

test('createScanPollLoop deduplicates overlapping triggerNow calls and stops cleanly', async () => {
  let scheduledCount = 0
  let clearedCount = 0
  let release!: () => void
  let pollCalls = 0
  const status: VirusTotalScanStatus = 'queued'

  const loop = createScanPollLoop({
    getStatuses: () => [status],
    pollOnce: () => {
      pollCalls += 1
      return new Promise((resolve) => {
        release = () => resolve(['queued'])
      })
    },
    setTimer: () => {
      scheduledCount += 1
      return scheduledCount
    },
    clearTimer: () => {
      clearedCount += 1
    },
  })

  loop.schedule()
  assert.equal(scheduledCount, 1)
  loop.triggerNow()
  loop.triggerNow()
  assert.equal(pollCalls, 1)
  assert.equal(clearedCount, 1)

  loop.stop()
  release()
  await new Promise((resolve) => setImmediate(resolve))
  assert.equal(scheduledCount, 1)
})
