export const MOBILE_TAB_SWIPE_QUERY = '(hover: none) and (pointer: coarse)'
export const TAB_SWIPE_MIN_DISTANCE = 56
export const TAB_SWIPE_DIRECTION_RATIO = 1.5
export const TAB_SWIPE_MAX_DURATION_MS = 900

export function resolveSwipeDirection(dx: number, dy: number, durationMs: number): -1 | 0 | 1 {
  if (durationMs < 0 || durationMs > TAB_SWIPE_MAX_DURATION_MS) return 0
  const absX = Math.abs(dx)
  const absY = Math.abs(dy)
  if (absX < TAB_SWIPE_MIN_DISTANCE) return 0
  if (absX < absY * TAB_SWIPE_DIRECTION_RATIO) return 0
  return dx < 0 ? 1 : -1
}

export function pickAdjacentTabIndex(
  currentIndex: number,
  direction: -1 | 1,
  disabledFlags: readonly boolean[],
): number {
  if (currentIndex < 0 || currentIndex >= disabledFlags.length) return -1
  for (
    let index = currentIndex + direction;
    index >= 0 && index < disabledFlags.length;
    index += direction
  ) {
    if (!disabledFlags[index]) return index
  }
  return -1
}

export function canScrollElementInDirection(
  element: { scrollLeft: number; scrollWidth: number; clientWidth: number },
  overflowX: string,
  swipeDeltaX: number,
): boolean {
  if (overflowX !== 'auto' && overflowX !== 'scroll') return false
  if (element.scrollWidth <= element.clientWidth + 1) return false
  if (swipeDeltaX < 0) {
    return element.scrollLeft + element.clientWidth < element.scrollWidth - 1
  }
  if (swipeDeltaX > 0) {
    return element.scrollLeft > 1
  }
  return false
}
