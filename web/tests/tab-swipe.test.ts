import assert from 'node:assert/strict'
import test from 'node:test'

import {
  MOBILE_TAB_SWIPE_QUERY,
  canScrollElementInDirection,
  pickAdjacentTabIndex,
  resolveSwipeDirection,
} from '../src/app/navigation/tab-swipe.ts'

test('mobile tab swipe targets coarse non-hover touch devices only', () => {
  assert.equal(MOBILE_TAB_SWIPE_QUERY, '(hover: none) and (pointer: coarse)')
})

test('resolveSwipeDirection detects deliberate horizontal swipes and ignores vertical or slow gestures', () => {
  assert.equal(resolveSwipeDirection(-80, 10, 200), 1)
  assert.equal(resolveSwipeDirection(80, -15, 250), -1)
  // Too short
  assert.equal(resolveSwipeDirection(-40, 0, 150), 0)
  // Too vertical / diagonal
  assert.equal(resolveSwipeDirection(-70, 60, 200), 0)
  // Too slow
  assert.equal(resolveSwipeDirection(-120, 0, 1200), 0)
})

test('pickAdjacentTabIndex skips disabled tabs and never wraps past bounds', () => {
  assert.equal(pickAdjacentTabIndex(0, 1, [false, false, false]), 1)
  assert.equal(pickAdjacentTabIndex(0, -1, [false, false, false]), -1)
  assert.equal(pickAdjacentTabIndex(2, 1, [false, false, false]), -1)
  assert.equal(pickAdjacentTabIndex(0, 1, [false, true, false]), 2)
  assert.equal(pickAdjacentTabIndex(2, -1, [false, true, false]), 0)
  assert.equal(pickAdjacentTabIndex(0, 1, [false, true, true]), -1)
})

test('canScrollElementInDirection yields to inner horizontal scrollers only when room remains in that direction', () => {
  const rail = { scrollLeft: 100, scrollWidth: 800, clientWidth: 300 }
  assert.equal(canScrollElementInDirection(rail, 'auto', -80), true)
  assert.equal(canScrollElementInDirection(rail, 'auto', 80), true)
  // At left edge: swiping right cannot scroll rail left -> allow tab switch
  assert.equal(canScrollElementInDirection({ ...rail, scrollLeft: 0 }, 'auto', 80), false)
  assert.equal(canScrollElementInDirection({ ...rail, scrollLeft: 0 }, 'auto', -80), true)
  // At right edge: swiping left cannot scroll rail right -> allow tab switch
  assert.equal(canScrollElementInDirection({ ...rail, scrollLeft: 500 }, 'scroll', -80), false)
  assert.equal(canScrollElementInDirection({ ...rail, scrollLeft: 500 }, 'scroll', 80), true)
  // Non-scrollable overflow never blocks
  assert.equal(canScrollElementInDirection(rail, 'hidden', -80), false)
})
