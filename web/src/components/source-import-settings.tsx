import { useLocation } from 'react-router-dom'
import { ImportSettingsSections } from '@/components/import-settings'
import { RuntimeSettingsPanel } from '@/components/runtime-settings'
import { SettingsSections } from '@/components/settings-sections'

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
