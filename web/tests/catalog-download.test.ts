import test from 'node:test'
import assert from 'node:assert/strict'
import {
  archiveDownloadTitle,
  buildCatalogDownloadRequest,
  resolveCatalogArchiveState,
  totalCatalogFileSize,
} from '../src/features/catalog/lib/catalog-download.ts'

test('totalCatalogFileSize sums positive finite file sizes only', () => {
  assert.equal(totalCatalogFileSize([]), 0)
  assert.equal(
    totalCatalogFileSize([
      { size: 100 },
      { size: 0 },
      { size: -5 },
      { size: Number.NaN },
      { size: 250 },
    ]),
    350,
  )
})

test('resolveCatalogArchiveState prefers loaded file list and server feedback', () => {
  const initial = resolveCatalogArchiveState(
    { file_count: 10, archive_available: true },
    [],
    {},
    null,
  )
  assert.deepEqual(initial, {
    fileCount: 10,
    totalSize: 0,
    archiveAvailable: true,
    archiveReason: undefined,
  })

  const loaded = resolveCatalogArchiveState(
    { file_count: 10, archive_available: true },
    [
      { path: 'a.exe', size: 1024 },
      { path: 'b.dll', size: 2048 },
    ],
    { available: false, reason: 'Direct routing active.' },
    null,
  )
  assert.deepEqual(loaded, {
    fileCount: 2,
    totalSize: 3072,
    archiveAvailable: false,
    archiveReason: 'Direct routing active.',
  })

  const fromReady = resolveCatalogArchiveState(
    {},
    [],
    {},
    { archive: true, file_count: 6, size: 4096 },
  )
  assert.equal(fromReady.fileCount, 6)
  assert.equal(fromReady.archiveAvailable, false)
})

test('archiveDownloadTitle describes file count and optional total size', () => {
  assert.equal(archiveDownloadTitle(10), 'Download all 10 files as a .zip archive')
  assert.equal(archiveDownloadTitle(1), 'Download all files as a .zip archive')
  assert.equal(archiveDownloadTitle(4, 2048), 'Download all 4 files as a .zip archive (2 KiB)')
})

test('buildCatalogDownloadRequest preserves empty readiness payload and supports archive toggles', () => {
  const release = {
    occurrence_id: 'occ-1',
    fingerprint: 'fp-1',
    download_token: 'tok-1',
  }

  // Admin readiness check keeps exact `{}` body expected by continuation contracts.
  assert.deepEqual(
    buildCatalogDownloadRequest({
      visitor: false,
      workID: '42',
      release,
      service: 'alldebrid',
      selection: { all_files: true },
      operationID: 'op-1',
      intent: { allowUncached: false, action: 'check' },
    }),
    { path: '/operations/op-1/download', body: {} },
  )

  // Admin fresh one-click Download all.
  assert.deepEqual(
    buildCatalogDownloadRequest({
      visitor: false,
      workID: '42',
      release,
      service: 'alldebrid',
      selection: {},
      intent: { allowUncached: false, allFiles: true, action: 'archive' },
    }),
    {
      path: '/catalog/42/download',
      body: {
        all_files: true,
        occurrence_id: 'occ-1',
        fingerprint: 'fp-1',
        service: 'alldebrid',
        allow_uncached: false,
      },
    },
  )

  // Admin continuation switching from ready archive back to Choose file sends all_files: false.
  assert.deepEqual(
    buildCatalogDownloadRequest({
      visitor: false,
      workID: '42',
      release,
      service: 'alldebrid',
      selection: {},
      preparationOperationID: 'op-1',
      intent: { allowUncached: false, resetSelection: true, action: 'choose' },
    }),
    { path: '/operations/op-1/download', body: { all_files: false } },
  )

  // Selecting a single file does not inherit stale selection.all_files.
  assert.deepEqual(
    buildCatalogDownloadRequest({
      visitor: false,
      workID: '42',
      release,
      service: 'alldebrid',
      selection: { all_files: true },
      intent: { allowUncached: false, file: 'App/setup.exe', action: 'file' },
    }),
    {
      path: '/catalog/42/download',
      body: {
        file: 'App/setup.exe',
        occurrence_id: 'occ-1',
        fingerprint: 'fp-1',
        service: 'alldebrid',
        allow_uncached: false,
      },
    },
  )

  // Visitor continuation requesting Download all.
  assert.deepEqual(
    buildCatalogDownloadRequest({
      visitor: true,
      workID: '42',
      release,
      service: 'alldebrid',
      selection: {},
      preparationID: 'prep-1',
      intent: { allowUncached: false, allFiles: true, action: 'archive' },
    }),
    {
      path: '/catalog/42/download',
      body: { preparation_id: 'prep-1', all_files: true },
    },
  )

  // Visitor fresh Download all.
  assert.deepEqual(
    buildCatalogDownloadRequest({
      visitor: true,
      workID: 'torrents',
      release,
      service: 'torbox',
      selection: {},
      intent: { allowUncached: false, allFiles: true, action: 'archive' },
    }),
    {
      path: '/catalog/torrents/download',
      body: {
        all_files: true,
        download_token: 'tok-1',
        service: 'torbox',
        allow_uncached: false,
      },
    },
  )
})
