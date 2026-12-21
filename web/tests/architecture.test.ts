import assert from 'node:assert/strict'
import { globSync, readFileSync } from 'node:fs'
import { dirname, join, relative, sep } from 'node:path'
import test from 'node:test'
import { parseSync } from 'vite'

const root = join(import.meta.dirname, '../src')
const sources = globSync('**/*.{ts,tsx}', { cwd: root }).map((file) => ({
  file,
  code: readFileSync(join(root, file), 'utf8'),
}))

function localImports(file: string, code: string) {
  const { module, errors } = parseSync(file, code)
  assert.deepEqual(errors, [], file)
  const requests = [
    ...module.staticImports.map((entry) => entry.moduleRequest.value),
    ...module.staticExports.flatMap(({ entries }) =>
      entries.map((entry) => entry.moduleRequest?.value),
    ),
    ...module.dynamicImports.map(({ moduleRequest: { start, end } }) =>
      code.slice(start + 1, end - 1),
    ),
  ]
  return requests.flatMap((request) => {
    if (request?.startsWith('@/')) return [request.slice(2)]
    if (!request?.startsWith('.')) return []
    const path = join(root, dirname(file), request)
    return [relative(root, path).split(sep).join('/')]
  })
}

test('shared modules stay independent of features and the application shell', () => {
  const graph = new Map<string, Set<string>>()
  for (const { file, code } of sources) {
    const [layer, feature] = file.split(sep)
    for (const target of localImports(file, code)) {
      const [to, name] = target.split('/')
      const edge = `${file} imports ${target}`
      if (layer === 'lib') assert.equal(to, 'lib', edge)
      if (layer === 'components') assert.ok(to === 'lib' || to === 'components', edge)
      if (layer !== 'features') continue
      if (to === 'app') assert.equal(name, 'navigation', edge)
      if (to !== 'features' || name === feature) continue
      if (!graph.has(feature)) graph.set(feature, new Set())
      graph.get(feature)!.add(name)
    }
  }

  const visited = new Set<string>()
  function visit(feature: string, path: string[]) {
    assert.ok(
      !path.includes(feature),
      `Circular feature imports: ${[...path, feature].join(' -> ')}`,
    )
    if (visited.has(feature)) return
    for (const dependency of graph.get(feature) ?? []) visit(dependency, [...path, feature])
    visited.add(feature)
  }
  for (const feature of graph.keys()) visit(feature, [])
})

test('queries and direct cache reads and writes use the query key registry', () => {
  const literalRoot = /(?:\bqueryKey\s*:|\b(?:get|set)QueryData(?:<[^\n]*?>)?\s*\()\s*\[\s*['"`]/
  for (const { file, code } of sources) assert.doesNotMatch(code, literalRoot, file)
})

test('web modules and API requests use the plural project name', () => {
  for (const { file, code } of sources) {
    assert.doesNotMatch(file, /aio[ _-]?source(?!s)/i)
    assert.doesNotMatch(code, /aio[ _-]?source(?!s)/i, file)
  }
})
