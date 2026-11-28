type PreferenceStorage = Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>

export function readNavigationPreferences(storage: PreferenceStorage, key: string): unknown {
  const current = storage.getItem(key)
  if (current === null) return undefined
  return JSON.parse(current)
}
