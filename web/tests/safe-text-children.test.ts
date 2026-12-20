import test from 'node:test'
import assert from 'node:assert/strict'
import { createElement, Fragment, isValidElement, type ReactElement, type ReactNode } from 'react'
import { wrapTextNodes } from '../src/lib/safe-text-children.ts'

function isSpan(node: ReactNode): node is ReactElement<{ children?: ReactNode }> {
  return isValidElement<{ children?: ReactNode }>(node) && node.type === 'span'
}

test('wraps single string and number primitives while passing through empty or element nodes', () => {
  assert.equal(wrapTextNodes(null), null)
  assert.equal(wrapTextNodes(undefined), undefined)
  assert.equal(wrapTextNodes(false), false)
  assert.equal(wrapTextNodes(true), true)
  assert.equal(wrapTextNodes('   '), '   ')

  const icon = createElement('svg', { 'data-icon': true })
  assert.equal(wrapTextNodes(icon), icon)

  const str = wrapTextNodes('Save')
  assert.ok(isSpan(str))
  assert.equal(str.props.children, 'Save')

  const num = wrapTextNodes(42)
  assert.ok(isSpan(num))
  assert.equal(num.props.children, 42)
})

test('merges adjacent text primitives into a single span and drops whitespace-only runs', () => {
  const icon = createElement('svg', { 'data-icon': 'plus' })
  const badge = createElement('kbd', { key: 'k' }, 'Ctrl K')

  const merged = wrapTextNodes([icon, 'Add ', 'title', ' check'])
  assert.ok(Array.isArray(merged))
  assert.equal(merged.length, 2)
  assert.ok(isValidElement(merged[0]) && merged[0].type === 'svg')
  assert.ok(isSpan(merged[1]))
  assert.equal(merged[1].props.children, 'Add title check')

  const spaced = wrapTextNodes([icon, '   ', badge])
  assert.ok(Array.isArray(spaced))
  assert.deepEqual(spaced[1], null)
  assert.equal(spaced[2], badge)
})

test('preserves slot-indexed keys across conditional siblings before text', () => {
  const icon = createElement('svg', { 'data-icon': 'active' })
  const idle = wrapTextNodes([false, 'Idle'])
  const running = wrapTextNodes([icon, 'Running'])

  assert.ok(Array.isArray(idle))
  assert.ok(Array.isArray(running))
  assert.equal(idle[0], null)
  assert.ok(isSpan(idle[1]))
  assert.ok(isSpan(running[1]))
  assert.equal(idle[1].key, 't1')
  assert.equal(running[1].key, 't1')
})

test('recurses into fragments and assigns stable keys to unkeyed elements in arrays', () => {
  const wrapped = wrapTextNodes(createElement(Fragment, null, createElement('svg'), 'Download'))
  assert.ok(isValidElement(wrapped) && wrapped.type === Fragment)
  const children = (wrapped.props as { children?: ReactNode }).children
  assert.ok(Array.isArray(children))
  assert.ok(isValidElement(children[0]) && children[0].key === 'f.e0')
  assert.ok(isSpan(children[1]))
  assert.equal(children[1].key, 'f.t1')
  assert.equal(children[1].props.children, 'Download')

  const explicit = createElement('svg', { key: 'custom' })
  const list = wrapTextNodes([explicit, 'Label'])
  assert.ok(Array.isArray(list))
  assert.equal((list[0] as ReactElement).key, 'custom')
})
