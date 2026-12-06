import { PublicAccessSettings } from '@/components/public-access-settings'
import { PublicCatalogSettings } from '@/components/public-catalog-settings'
import { SettingsSections } from '@/components/settings-sections'

export default function PublicAccessPage() {
  return (
    <div className="page">
      <PublicAccessSettings />
      <SettingsSections>
        <PublicCatalogSettings />
      </SettingsSections>
    </div>
  )
}
