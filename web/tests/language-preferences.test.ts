import test from 'node:test'
import assert from 'node:assert/strict'
import {
  defaultLanguagePreferences,
  normalizeLanguageCode,
  normalizeLanguageMode,
  resolvedLanguage,
} from '../src/lib/language-preferences.ts'
import { preferenceManifest, preferenceManifestError } from '../src/lib/stremio-manifest.ts'
import { buildStremioInstallURL } from '../src/features/connections/lib/connection-options.ts'

test('installation preferences use the browser locale and replace prior choices without touching credentials', () => {
  Object.defineProperty(globalThis, 'navigator', {
    configurable: true,
    value: { languages: ['fr-CA'], language: 'en-US' },
  })
  assert.equal(resolvedLanguage({ language: '', mode: 'unknown' }), 'fr')
  assert.equal(
    preferenceManifest('/stremio/opaque-token/manifest.json', { language: '', mode: 'unknown' }),
    '/stremio/opaque-token~fr~unknown/manifest.json',
  )
  assert.equal(
    preferenceManifest(
      'https://site.example/public/stremio/encrypted-token~fr~unknown/manifest.json',
      { language: 'de', mode: 'all' },
    ),
    'https://site.example/public/stremio/encrypted-token~de~all/manifest.json',
  )
})

test('connection filters travel in independent URLs and replace prior URL options', () => {
  const first = preferenceManifest(
    '/stremio/opaque-token/manifest.json',
    { language: 'fr', mode: 'unknown' },
    { sources: ['alpha', 'beta'], services: ['torbox'], types: ['movie'], cached_only: true },
  )
  assert.match(first, /^\/stremio\/opaque-token~v1~[A-Za-z0-9_-]+\/manifest.json$/)
  const decoded = JSON.parse(Buffer.from(first.split('~')[2].split('/')[0], 'base64url').toString())
  assert.deepEqual(decoded, {
    language: 'fr',
    mode: 'unknown',
    sources: ['alpha', 'beta'],
    services: ['torbox'],
    types: ['movie'],
    cached_only: true,
  })
  const second = preferenceManifest(first, { language: 'en', mode: 'all' }, { sources: ['beta'] })
  assert.equal((second.match(/~v1~/g) || []).length, 1)
  assert.equal(
    preferenceManifest(second, { language: 'en', mode: 'all' }, {}),
    '/stremio/opaque-token~en~all/manifest.json',
  )
  assert.notEqual(first, second)
})

test('oversized connection selections cannot produce an installable link', () => {
  const options = { sources: Array.from({ length: 101 }, (_, i) => 'source-' + i) }
  assert.ok(preferenceManifestError('', options))
  assert.ok(preferenceManifestError('/stremio/token~v1~' + 'a'.repeat(5463) + '/manifest.json', {}))
  assert.equal(preferenceManifestError('/stremio/token~fr~all/manifest.json', {}), null)
})

test('saved-only cache checks survive an otherwise unrestricted public Stremio URL', () => {
  const path = preferenceManifest(
    '/public/stremio/synthetic/manifest.json',
    { language: '', mode: 'all' },
    { skip_cache_check: true },
  )
  const options = JSON.parse(
    Buffer.from(path.split('~v1~')[1].split('/')[0], 'base64url').toString(),
  )
  assert.equal(options.skip_cache_check, true)
  assert.match(
    preferenceManifest(path, { language: '', mode: 'all' }, {}),
    /synthetic~[^/~]*~all\/manifest\.json$/,
  )
})

test('new language filters are disabled without changing the browser locale fallback', () => {
  assert.deepEqual(defaultLanguagePreferences(), { language: '', mode: 'all' })
})

test('hiding Stremio error messages encodes in versioned URLs while visible errors stay compact', () => {
  assert.equal(
    preferenceManifest('/stremio/opaque-token/manifest.json', { language: 'en', mode: 'all' }, {}),
    '/stremio/opaque-token~en~all/manifest.json',
  )
  const hidden = preferenceManifest(
    '/stremio/opaque-token/manifest.json',
    { language: 'en', mode: 'all' },
    { hide_errors: true },
  )
  assert.match(hidden, /^\/stremio\/opaque-token~v1~[A-Za-z0-9_-]+\/manifest\.json$/)
  const decoded = JSON.parse(
    Buffer.from(hidden.split('~v1~')[1].split('/')[0], 'base64url').toString(),
  )
  assert.equal(decoded.hide_errors, true)
})

test('no extra checks is a choice of the link, while an empty field follows the instance', () => {
  const link = '/stremio/opaque-token/manifest.json'
  const language = { language: 'en', mode: 'all' } as const
  assert.equal(
    preferenceManifest(link, language, { extra_checks: undefined }),
    '/stremio/opaque-token~en~all/manifest.json',
  )
  const stopped = preferenceManifest(link, language, { extra_checks: 0 })
  const decoded = JSON.parse(
    Buffer.from(stopped.split('~v1~')[1].split('/')[0], 'base64url').toString(),
  )
  assert.equal(decoded.extra_checks, 0)
  assert.equal(preferenceManifestError(stopped, { extra_checks: 0 }), null)
  for (const extra_checks of [-1, 1.5, 1001])
    assert.match(preferenceManifestError(stopped, { extra_checks }) ?? '', /between 0 and 1,000/)
})

test('language normalization rejects invalid codes and modes before building manifest links', () => {
  Object.defineProperty(globalThis, 'navigator', {
    configurable: true,
    value: { languages: ['fr-FR'], language: 'en-US' },
  })
  assert.equal(normalizeLanguageCode(' FR '), 'fr')
  assert.equal(normalizeLanguageCode('eng'), 'eng')
  assert.equal(normalizeLanguageCode('fr-CA'), '')
  assert.equal(normalizeLanguageCode('../x'), '')
  assert.equal(normalizeLanguageMode('preferred'), 'preferred')
  assert.equal(normalizeLanguageMode('multi'), 'multi')
  assert.equal(normalizeLanguageMode('unknown'), 'unknown')
  assert.equal(normalizeLanguageMode('invalid'), 'all')
  assert.equal(
    preferenceManifest('/stremio/opaque-token/manifest.json', {
      language: 'bad/lang',
      mode: 'bogus' as 'all',
    }),
    '/stremio/opaque-token~fr~all/manifest.json',
  )
  const withOptions = preferenceManifest(
    '/stremio/opaque-token/manifest.json',
    { language: 'de/../../x', mode: 'bogus' as 'all' },
    { cached_only: true },
  )
  const decoded = JSON.parse(
    Buffer.from(withOptions.split('~v1~')[1].split('/')[0], 'base64url').toString(),
  )
  assert.equal(decoded.language, 'fr')
  assert.equal(decoded.mode, 'all')
})

test('Stremio install URLs only accept absolute HTTP(S) manifests without userinfo', () => {
  assert.equal(
    buildStremioInstallURL('https://site.example:8443/public/stremio/tok~v1~abc/manifest.json?x=1'),
    'stremio://site.example:8443/public/stremio/tok~v1~abc/manifest.json?x=1',
  )
  assert.equal(
    buildStremioInstallURL('http://127.0.0.1:8080/stremio/tok~fr~all/manifest.json'),
    'stremio://127.0.0.1:8080/stremio/tok~fr~all/manifest.json',
  )
  for (const invalid of [
    '',
    '/stremio/tok/manifest.json',
    'javascript:alert(1)',
    'data:text/html,<script>alert(1)</script>',
    'https://user:pass@site.example/stremio/tok/manifest.json',
    'https://[::1',
  ]) {
    assert.equal(buildStremioInstallURL(invalid), '', invalid)
  }
})
