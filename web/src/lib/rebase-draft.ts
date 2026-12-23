// Keeps the fields changed since `base` and takes every other one from `latest`.
export function rebaseDraft<T extends object>(draft: T, base: T, latest: T): T {
  const next = { ...latest }
  for (const key of Object.keys(draft) as (keyof T)[])
    if (JSON.stringify(draft[key]) !== JSON.stringify(base[key])) next[key] = draft[key]
  return next
}
