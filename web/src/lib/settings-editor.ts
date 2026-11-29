import { settingFromHash } from './settings-catalog.ts'

export const settingsEditorEntities = ['remote', 'stremio', 'torznab', 'share', 'proxy'] as const

export type SettingsEditorIdentity = {
  entity: (typeof settingsEditorEntities)[number]
  id: string
}

export function isSettingsEditorEntity(
  value: string | undefined,
): value is SettingsEditorIdentity['entity'] {
  return value !== undefined && (settingsEditorEntities as readonly string[]).includes(value)
}

type EditorLocation = { pathname: string; search: string; hash: string; state?: unknown }

export function settingsEditorNavigationKey(location: EditorLocation) {
  const state = location.state as { settingsNavigationId?: unknown } | null
  return JSON.stringify([
    location.pathname,
    new URLSearchParams(location.search).get('configure'),
    location.hash,
    typeof state?.settingsNavigationId === 'string' ? state.settingsNavigationId : '',
  ])
}

export function settingsEditorDestination(
  location: EditorLocation,
): SettingsEditorIdentity | undefined {
  const setting = settingFromHash(location.hash)
  const id = new URLSearchParams(location.search).get('configure')
  if (
    !id ||
    !isSettingsEditorEntity(setting?.entity) ||
    setting.route.split('?')[0] !== location.pathname
  )
    return undefined
  return { entity: setting.entity, id }
}

// Directory filters do not replace an editor. A different connection or a
// destination outside that editor can, including when reached with Back/Forward.
export function changesSettingsEditor(
  current: EditorLocation,
  next: EditorLocation,
  editor: SettingsEditorIdentity,
) {
  if (settingsEditorNavigationKey(current) === settingsEditorNavigationKey(next)) return false
  if (settingFromHash(next.hash)?.public === 'interface') return false
  const destination = settingsEditorDestination(next)
  return destination?.entity !== editor.entity || destination?.id !== editor.id
}
