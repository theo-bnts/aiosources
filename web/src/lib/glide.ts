/** Eases an element from how it looked to its current styles, even if those keep changing. */
export function glide(element: HTMLElement, from: Keyframe) {
  if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) return
  element.animate([from, {}], { duration: 260, easing: 'cubic-bezier(0.22, 1, 0.36, 1)' })
}
