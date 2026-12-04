export type { Setting, SettingsEntity } from './settings-catalog/types.ts'
export {
  createSettingsIndex,
  normalizeSettingQuery,
  searchSettings,
  settingByID,
  settingFromHash,
  settingsCatalog,
  settingsHash,
  settingURL,
  visibleSettings,
  type SettingsVisibility,
} from './settings-catalog/search.ts'
