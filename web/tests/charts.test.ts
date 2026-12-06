import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  categoricalPalette,
  chartColors,
  computeSegmentLayout,
  decideTouchTooltipAction,
  groupTopSegments,
  headroomColor,
  identificationColors,
  metadataCatalogColor,
  storageCategoryColor,
} from '../src/lib/charts.ts'

test('computeSegmentLayout handles empty, zero and non-finite inputs cleanly', () => {
  assert.deepEqual(computeSegmentLayout([]), { items: [], total: 0, sum: 0 })
  assert.deepEqual(
    computeSegmentLayout([
      { id: 'a', value: 0 },
      { id: 'b', value: -5 },
      { id: 'c', value: Number.NaN },
    ]),
    { items: [], total: 0, sum: 0 },
  )
})

test('computeSegmentLayout preserves exact sum while giving tiny slices a visible floor', () => {
  const layout = computeSegmentLayout(
    [
      { id: 'matched', value: 9998 },
      { id: 'ambiguous', value: 1 },
      { id: 'pending', value: 1 },
    ],
    { minPercent: 2 },
  )
  assert.equal(layout.total, 10000)
  assert.equal(layout.items.length, 3)
  assert.equal(layout.items[1].widthPercent, 2)
  assert.equal(layout.items[2].widthPercent, 2)
  assert.ok(Math.abs(layout.items[0].widthPercent - 96) < 1e-9)
  assert.equal(layout.items[1].share, 0.0001)
  const totalWidth = layout.items.reduce((acc, entry) => acc + entry.widthPercent, 0)
  assert.ok(Math.abs(totalWidth - 100) < 1e-9)
})

test('computeSegmentLayout respects an explicit larger total for partial tracks', () => {
  const layout = computeSegmentLayout(
    [
      { id: 'a', value: 25 },
      { id: 'b', value: 25 },
    ],
    { total: 100, minPercent: 1 },
  )
  assert.equal(layout.total, 100)
  assert.equal(layout.sum, 50)
  assert.equal(layout.items[0].widthPercent, 25)
  assert.equal(layout.items[1].widthPercent, 25)
})

test('computeSegmentLayout clamps minPercent when many small segments share the bar', () => {
  const items = Array.from({ length: 10 }, (_, index) => ({ id: `s${index}`, value: 1 }))
  const layout = computeSegmentLayout(items, { minPercent: 25 })
  const totalWidth = layout.items.reduce((acc, entry) => acc + entry.widthPercent, 0)
  assert.ok(Math.abs(totalWidth - 100) < 1e-9)
  for (const entry of layout.items) assert.ok(Math.abs(entry.widthPercent - 10) < 1e-9)
})

test('groupTopSegments sorts descending and preserves grouped overflow items', () => {
  const items = [
    { id: 'tiny-b', label: 'Tiny B', value: 2 },
    { id: 'big', label: 'Big', value: 100 },
    { id: 'tiny-a', label: 'Tiny A', value: 3 },
    { id: 'mid', label: 'Mid', value: 50 },
    { id: 'zero', label: 'Zero', value: 0 },
  ]
  const grouped = groupTopSegments(items, { maxItems: 3, otherLabel: 'Other sources' })
  assert.deepEqual(
    grouped.segments.map((segment) => ({
      id: segment.id,
      label: segment.label,
      value: segment.value,
      groupedCount: segment.groupedCount,
    })),
    [
      { id: 'big', label: 'Big', value: 100, groupedCount: 1 },
      { id: 'mid', label: 'Mid', value: 50, groupedCount: 1 },
      { id: '__other__', label: 'Other sources (2)', value: 5, groupedCount: 2 },
    ],
  )
  assert.deepEqual(
    grouped.segments[2].groupedItems?.map((entry) => entry.id),
    ['tiny-a', 'tiny-b'],
  )
  assert.equal(grouped.colorById.get('big'), categoricalPalette[0])
  assert.equal(grouped.colorById.get('mid'), categoricalPalette[1])
  assert.equal(grouped.colorById.get('tiny-a'), chartColors.neutral)
  assert.equal(grouped.colorById.get('tiny-b'), chartColors.neutral)
  assert.equal(grouped.otherIds.has('tiny-a'), true)
  assert.equal(grouped.otherIds.has('big'), false)
})

test('decideTouchTooltipAction shows preview on first tap and activates or closes on second tap', () => {
  assert.equal(decideTouchTooltipAction(false, true), 'open')
  assert.equal(decideTouchTooltipAction(false, false), 'open')
  assert.equal(decideTouchTooltipAction(true, true), 'activate')
  assert.equal(decideTouchTooltipAction(true, false), 'close')
})

test('semantic color helpers keep stable, unambiguous meanings independent of accent preset', () => {
  assert.equal(identificationColors.matched, chartColors.positive)
  assert.equal(identificationColors.ambiguous, chartColors.warning)
  assert.equal(identificationColors.unmatched, chartColors.danger)
  assert.equal(identificationColors.pending, chartColors.info)

  assert.equal(headroomColor(0.5), chartColors.positive)
  assert.equal(headroomColor(0.2), chartColors.warning)
  assert.equal(headroomColor(0.05), chartColors.danger)
  assert.equal(headroomColor(Number.NaN), chartColors.danger)

  assert.equal(storageCategoryColor('overhead'), chartColors.neutral)
  assert.notEqual(storageCategoryColor('sources'), storageCategoryColor('metadata'))
  assert.equal(storageCategoryColor('custom-bucket'), storageCategoryColor('custom-bucket'))
  assert.notEqual(metadataCatalogColor('videos'), metadataCatalogColor('books'))
})
