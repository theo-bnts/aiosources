import { useLocation } from 'react-router-dom'
import { ImportSettingsSections } from '@/features/sources/components/import-settings'
import { RuntimeSettingsPanel } from '@/features/settings/components/runtime-settings'
import { SettingsSections } from '@/features/settings/components/settings-sections'

export function SourceImportSettings() {
  const location = useLocation()
  const legacyBookmark =
    location.hash === '#advanced-import-settings' ||
    (!location.hash && new URLSearchParams(location.search).get('settings') === 'advanced')
  return (
    <SettingsSections>
      <ImportSettingsSections legacyBookmark={legacyBookmark} />
      <RuntimeSettingsPanel section="source_retries" />
    </SettingsSections>
  )
}
