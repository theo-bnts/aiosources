import assert from 'node:assert/strict'
import test from 'node:test'
import {
  buildVerdictSegments,
  isSafeVirusTotalURL,
  isScanActive,
  reportCautionNote,
  scanStatsSummary,
  uploadProgressPercent,
  verdictPresentation,
  VIRUSTOTAL_PARTIAL_COVERAGE_BYTES,
} from '../src/lib/virustotal-types.ts'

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
