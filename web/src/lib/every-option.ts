// The server refuses a saved form without one of its options: a page opened
// before an update does not know it and would remove it. Null means "not set".
// Installation links keep their compact format and never use this.
export function everyOption<T extends object>(value: T, options: Record<keyof T, true>) {
  return Object.fromEntries(
    (Object.keys(options) as (keyof T)[]).map((option) => [option, value[option] ?? null]),
  )
}
