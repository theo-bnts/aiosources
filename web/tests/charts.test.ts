import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  categoricalPalette,
  chartColors,
  computeSegmentLayout,
  decideTouchTooltipAction,
  groupTopSegments,
  headroomColor,
} from '../src/lib/charts.ts'
import {
  identificationColors,
  metadataCatalogColor,
  softwareSourceColors,
  storageCategoryColor,
} from '../src/lib/chart-categories.ts'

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

test('a source keeps its color across local, remote, file and storage rankings', () => {
  const categoryIds = ['beta', 'remote', 'alpha']
  const alpha = { id: 'alpha', label: 'Alpha', value: 4 }
  const beta = { id: 'beta', label: 'Beta', value: 2 }
  const remote = { id: 'remote', label: 'Remote', value: 8 }
  const files = groupTopSegments([alpha, beta, remote], { categoryIds })
  const local = groupTopSegments([beta, alpha], { categoryIds })
  const catalogs = groupTopSegments([remote], { categoryIds })
  const storage = groupTopSegments([{ ...beta, value: 42 }, alpha, remote], {
    categoryIds: [...categoryIds].reverse(),
  })
  assert.equal(files.segments[0].id, 'remote')
  assert.equal(storage.segments[0].id, 'beta')
  assert.deepEqual(files.colorById, storage.colorById)
  assert.equal(files.colorById.get('alpha'), local.colorById.get('alpha'))
  assert.equal(files.colorById.get('beta'), local.colorById.get('beta'))
  assert.equal(files.colorById.get('remote'), catalogs.colorById.get('remote'))
})

test('visible sources stay distinct when more sources are configured than palette colors', () => {
  const categoryIds = Array.from({ length: 14 }, (_, i) => String(i).padStart(2, '0'))
  const items = ['00', '10', '01', '11'].map((id, i) => ({ id, label: id, value: 4 - i }))
  const { colorById } = groupTopSegments(items, { categoryIds })
  assert.equal(new Set(colorById.values()).size, items.length)
  const reversed = items.map((item) => ({ ...item, value: 5 - item.value }))
  assert.deepEqual(groupTopSegments(reversed, { categoryIds }).colorById, colorById)
})

test('recurring categories follow the same palette independently of the theme', () => {
  assert.deepEqual(
    ['videos', 'games', 'software', 'music', 'books'].map(metadataCatalogColor),
    categoricalPalette.slice(0, 5),
  )
  assert.deepEqual(
    [softwareSourceColors.nvd, softwareSourceColors.winget, softwareSourceColors.homebrew],
    categoricalPalette.slice(0, 3),
  )
  assert.equal(softwareSourceColors.caskflow, softwareSourceColors.homebrew)
  assert.equal(softwareSourceColors.wikidata, categoricalPalette[3])
  assert.equal(storageCategoryColor('other'), chartColors.neutral)
  assert.equal(storageCategoryColor('overhead'), chartColors.neutral)
  assert.equal(storageCategoryColor('sources'), categoricalPalette[0])
  assert.equal(storageCategoryColor('metadata'), categoricalPalette[1])
  assert.equal(storageCategoryColor('custom-bucket'), storageCategoryColor('custom-bucket'))
})

test('semantic color helpers keep stable, unambiguous meanings independent of accent preset', () => {
  assert.equal(identificationColors.matched, chartColors.positive)
  assert.equal(identificationColors.ambiguous, chartColors.warning)
  assert.equal(identificationColors.unmatched, chartColors.danger)
  assert.equal(identificationColors.pending, chartColors.info)

  assert.equal(headroomColor(0.5), chartColors.accent)
  assert.equal(headroomColor(0.1), chartColors.accent)
  assert.equal(headroomColor(0.09), chartColors.warning)
  assert.equal(headroomColor(Number.NaN), chartColors.warning)
})
