export const chartColors = {
  positive: 'var(--chart-positive)',
  warning: 'var(--chart-warning)',
  danger: 'var(--chart-danger)',
  info: 'var(--chart-info)',
  neutral: 'var(--chart-neutral)',
  neutralSoft: 'var(--chart-neutral-soft)',
  track: 'var(--chart-track)',
  accent: 'var(--primary)',
  accentSecondary: 'var(--chart-accent-2)',
} as const

// Balanced dark-glass pastel tones matching the luminance register of accentPresets
// (each offers >= 9.5:1 contrast with dark #0d0f12 ink for inline labels).
export const categoricalPalette = [
  '#93c5fd', // sky
  '#c4b5fd', // lavender
  '#7dd3c0', // mint
  '#f2bfa0', // peach
  '#f0b3c8', // blush
  '#efe0a3', // butter
  '#a5b4fc', // periwinkle
  '#9ee0b4', // sage
  '#7dd3fc', // ice
  '#f5cba7', // apricot
] as const

export const identificationColors = {
  matched: chartColors.positive,
  ambiguous: chartColors.warning,
  unmatched: chartColors.neutral,
  pending: chartColors.info,
} as const

const storageCategoryColors: Record<string, string> = {
  sources: '#93c5fd',
  metadata: '#c4b5fd',
  debrid: '#7dd3c0',
  stremio: '#f2bfa0',
  sharing: '#f0b3c8',
  access: '#a5b4fc',
  logs: '#efe0a3',
  other: '#9ee0b4',
  overhead: chartColors.neutral,
}

const metadataCatalogColors: Record<string, string> = {
  videos: '#93c5fd',
  games: '#c4b5fd',
  software: '#7dd3c0',
  music: '#f2bfa0',
  books: '#efe0a3',
}

function stableIndex(key: string, length: number) {
  let hash = 0
  for (let i = 0; i < key.length; i++) hash = (hash * 31 + key.charCodeAt(i)) >>> 0
  return hash % length
}

export function storageCategoryColor(key: string): string {
  return (
    storageCategoryColors[key] ?? categoricalPalette[stableIndex(key, categoricalPalette.length)]
  )
}

export function metadataCatalogColor(type: string): string {
  return (
    metadataCatalogColors[type] ?? categoricalPalette[stableIndex(type, categoricalPalette.length)]
  )
}

export function categoricalColor(index: number): string {
  const safe =
    ((index % categoricalPalette.length) + categoricalPalette.length) % categoricalPalette.length
  return categoricalPalette[safe]
}

export function headroomColor(availableRatio: number): string {
  if (!Number.isFinite(availableRatio) || availableRatio <= 0.1) return chartColors.danger
  if (availableRatio <= 0.25) return chartColors.warning
  return chartColors.positive
}

export type SegmentLayoutItem<T> = {
  item: T
  share: number
  widthPercent: number
}

// Distributes positive segments inside [0, 100] while ensuring tiny non-zero slices
// stay visible and hoverable via an iterative minimum-width floor stolen only from
// segments comfortably above the floor.
export function computeSegmentLayout<T extends { value: number }>(
  items: readonly T[],
  options?: { total?: number; minPercent?: number },
): { items: SegmentLayoutItem<T>[]; total: number; sum: number } {
  const positive = items.filter((item) => Number.isFinite(item.value) && item.value > 0)
  const sum = positive.reduce((acc, item) => acc + item.value, 0)
  const total =
    options?.total !== undefined && Number.isFinite(options.total) && options.total > 0
      ? Math.max(options.total, sum)
      : sum
  if (!positive.length || total <= 0) return { items: [], total: 0, sum: 0 }

  const targetSpan = (sum / total) * 100
  const requestedMin = Math.max(0, options?.minPercent ?? 0.8)
  const effectiveMin = Math.min(requestedMin, targetSpan / positive.length)

  const widths = positive.map((item) => (item.value / total) * 100)
  const locked = new Array<boolean>(positive.length).fill(false)

  for (let pass = 0; pass < positive.length; pass++) {
    let changed = false
    let lockedWidth = 0
    let unlockedSum = 0
    for (let i = 0; i < positive.length; i++) {
      if (locked[i]) {
        lockedWidth += widths[i]
      } else if (widths[i] < effectiveMin) {
        widths[i] = effectiveMin
        locked[i] = true
        lockedWidth += effectiveMin
        changed = true
      } else {
        unlockedSum += positive[i].value
      }
    }
    const remaining = Math.max(0, targetSpan - lockedWidth)
    if (unlockedSum > 0) {
      for (let i = 0; i < positive.length; i++) {
        if (!locked[i]) widths[i] = (positive[i].value / unlockedSum) * remaining
      }
    }
    if (!changed) break
  }

  return {
    total,
    sum,
    items: positive.map((item, index) => ({
      item,
      share: item.value / total,
      widthPercent: widths[index],
    })),
  }
}

export type DonutArcItem<T> = {
  item: T
  share: number
  dashLength: number
  dashGap: number
  dashOffset: number
}

// Computes stroke-dasharray / stroke-dashoffset geometry for an SVG ring starting at 12 o'clock
// (with the SVG circle rotated -90deg around its center).
export function computeDonutArcs<T extends { value: number }>(
  items: readonly T[],
  options: { total?: number; radius: number; gapPx?: number; minAngleDeg?: number },
): { arcs: DonutArcItem<T>[]; circumference: number; total: number } {
  const circumference = 2 * Math.PI * options.radius
  const positive = items.filter((item) => Number.isFinite(item.value) && item.value > 0)
  const sum = positive.reduce((acc, item) => acc + item.value, 0)
  const total =
    options.total !== undefined && Number.isFinite(options.total) && options.total > 0
      ? Math.max(options.total, sum)
      : sum
  if (!positive.length || total <= 0 || circumference <= 0) {
    return { arcs: [], circumference, total: 0 }
  }

  const fullCircle = positive.length === 1 && Math.abs(sum - total) < 1e-9
  const minPercent = fullCircle ? 0 : ((options.minAngleDeg ?? 4) / 360) * 100
  const layout = computeSegmentLayout(positive, { total, minPercent })
  const gapPx = fullCircle
    ? 0
    : Math.min(options.gapPx ?? 2.5, circumference / (layout.items.length * 3))

  let cursor = 0
  const arcs: DonutArcItem<T>[] = layout.items.map(({ item, share, widthPercent }) => {
    const rawLength = (widthPercent / 100) * circumference
    const dashLength = fullCircle ? circumference : Math.max(1.5, rawLength - gapPx)
    const dashGap = Math.max(0, circumference - dashLength)
    const dashOffset = fullCircle ? 0 : -(cursor + gapPx / 2)
    cursor += rawLength
    return { item, share, dashLength, dashGap, dashOffset }
  })

  return { arcs, circumference, total }
}

export type GroupedSegment<T> = {
  id: string
  label: string
  value: number
  color: string
  groupedCount: number
  source?: T
}

export function groupTopSegments<T extends { id: string; label: string; value: number }>(
  items: readonly T[],
  options?: { maxItems?: number; otherLabel?: string; otherId?: string },
): { segments: GroupedSegment<T>[]; colorById: Map<string, string>; otherIds: Set<string> } {
  const maxItems = Math.max(2, options?.maxItems ?? 8)
  const otherLabel = options?.otherLabel ?? 'Other'
  const otherId = options?.otherId ?? '__other__'
  const positive = items
    .filter((item) => Number.isFinite(item.value) && item.value > 0)
    .sort((a, b) => b.value - a.value || a.label.localeCompare(b.label))

  const colorById = new Map<string, string>()
  const otherIds = new Set<string>()
  const segments: GroupedSegment<T>[] = []

  const needsOther = positive.length > maxItems
  const directCount = needsOther ? maxItems - 1 : positive.length

  for (let i = 0; i < directCount; i++) {
    const item = positive[i]
    const color = categoricalColor(i)
    colorById.set(item.id, color)
    segments.push({
      id: item.id,
      label: item.label,
      value: item.value,
      color,
      groupedCount: 1,
      source: item,
    })
  }

  if (needsOther) {
    let otherValue = 0
    for (let i = directCount; i < positive.length; i++) {
      otherValue += positive[i].value
      colorById.set(positive[i].id, chartColors.neutral)
      otherIds.add(positive[i].id)
    }
    const count = positive.length - directCount
    segments.push({
      id: otherId,
      label: `${otherLabel} (${count})`,
      value: otherValue,
      color: chartColors.neutral,
      groupedCount: count,
    })
  }

  return { segments, colorById, otherIds }
}
