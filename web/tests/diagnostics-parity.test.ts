import assert from 'node:assert/strict'
import { globSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import test from 'node:test'
import { matchingReasons } from '../src/features/metadata/lib/matching-reasons.ts'
import { runDiagnosticReasons } from '../src/features/sources/lib/run-diagnostic-reasons.ts'

const repoRoot = join(import.meta.dirname, '../..')

test('every backend matching reason has a human-readable UI description', () => {
  const files = globSync('internal/matching/*.go', { cwd: repoRoot }).filter(
    (file) => !file.endsWith('_test.go'),
  )
  const literals = new Set<string>()
  const pairAssign = /\b(?:Status|status),\s*[\w.]*(?:Reason|reason)\s*=\s*"[^"]+"\s*,\s*"([^"]+)"/
  const idMatchAssign = /\bidMatch,\s*[\w.]*reason\s*=\s*true\s*,\s*"([^"]+)"/
  const singleAssign = /\b(?:Reason|reason)\s*(?::?=|:)\s*"([^"]+)"/g
  for (const file of files) {
    for (const line of readFileSync(join(repoRoot, file), 'utf8').split('\n')) {
      const pair = pairAssign.exec(line)
      if (pair) {
        literals.add(pair[1])
        continue
      }
      const idMatch = idMatchAssign.exec(line)
      if (idMatch) {
        literals.add(idMatch[1])
        continue
      }
      for (const match of line.matchAll(singleAssign)) {
        literals.add(match[1])
      }
    }
  }
  assert.ok(literals.size >= 40, `expected >=40 matching reasons, found ${literals.size}`)
  for (const reason of literals) {
    assert.ok(
      Object.hasOwn(matchingReasons, reason) && matchingReasons[reason].trim().length > 0,
      `missing UI label for matching reason: ${JSON.stringify(reason)}`,
    )
  }
})

test('every backend diagnostic failure reason has a human-readable UI label', () => {
  const code = readFileSync(join(repoRoot, 'internal/diagnostics/diagnostics.go'), 'utf8')
  const fnStart = code.indexOf('func FailureReasonMessage(')
  assert.ok(fnStart >= 0, 'FailureReasonMessage not found')
  const fnEnd = code.indexOf('\n}', fnStart)
  assert.ok(fnEnd > fnStart, 'FailureReasonMessage closing brace not found')
  const body = code.slice(fnStart, fnEnd)
  const reasons = [...body.matchAll(/case\s+"([^"]+)":/g)].map((match) => match[1])
  assert.ok(reasons.length >= 20, `expected >=20 diagnostic reasons, found ${reasons.length}`)
  for (const reason of reasons) {
    assert.ok(
      Object.hasOwn(runDiagnosticReasons, reason) && runDiagnosticReasons[reason].trim().length > 0,
      `missing UI label for diagnostic failure_reason: ${JSON.stringify(reason)}`,
    )
  }
})
