import type { TrustedPermissions } from '@/lib/types'
import { trustedPermissionControls } from '@/features/access/lib/trusted-users'
import { Switch } from '@/components/ui/switch'
import { Label } from '@/components/ui/label'

export function AccessPermissions({
  id,
  value,
  onChange,
  disabled,
  includeAlerts = false,
  antivirus,
}: {
  id: string
  value: Pick<
    TrustedPermissions,
    | 'trending_enabled'
    | 'search_enabled'
    | 'seeders_enabled'
    | 'torznab_enabled'
    | 'stremio_enabled'
    | 'catalog_enabled'
  > & { alerts_enabled?: boolean }
  onChange: (value: Partial<TrustedPermissions>) => void
  disabled?: boolean
  includeAlerts?: boolean
  antivirus?: {
    checked: boolean
    onChange: (checked: boolean) => void
    help: string
    scanningEnabled: boolean
  }
}) {
  const controls = includeAlerts
    ? trustedPermissionControls
    : trustedPermissionControls.filter(([key]) => key !== 'alerts_enabled')
  return (
    <div className="space-y-2">
      {controls.map(([key, label, help]) => (
        <div className="switch-row" key={key}>
          <Label htmlFor={`${id}-${key.replaceAll('_', '-')}`} help={help}>
            {label}
          </Label>
          <Switch
            id={`${id}-${key.replaceAll('_', '-')}`}
            checked={Boolean(value[key])}
            disabled={disabled}
            onCheckedChange={(checked) => onChange({ [key]: checked })}
          />
        </div>
      ))}
      {antivirus && (
        <div className="switch-row">
          <Label
            htmlFor={`${id}-antivirus-enabled`}
            help={
              antivirus.scanningEnabled
                ? antivirus.help
                : 'Antivirus scanning is off for this instance. Turn it on in Administration → Security → Antivirus first.'
            }
          >
            Allow antivirus scanning
          </Label>
          <Switch
            id={`${id}-antivirus-enabled`}
            checked={antivirus.checked}
            disabled={disabled || !antivirus.scanningEnabled}
            onCheckedChange={antivirus.onChange}
          />
        </div>
      )}
    </div>
  )
}
