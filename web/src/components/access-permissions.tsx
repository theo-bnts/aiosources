import type { TrustedPermissions } from '@/lib/trusted-users'
import { trustedPermissionControls } from '@/lib/trusted-users'
import { Switch } from '@/components/ui/switch'
import { Label } from '@/components/ui/label'

export function AccessPermissions({
  id,
  value,
  onChange,
  disabled,
  includeAlerts = false,
}: {
  id: string
  value: Pick<
    TrustedPermissions,
    | 'trending_enabled'
    | 'search_enabled'
    | 'torznab_enabled'
    | 'stremio_enabled'
    | 'catalog_enabled'
  > & { alerts_enabled?: boolean }
  onChange: (value: Partial<TrustedPermissions>) => void
  disabled?: boolean
  includeAlerts?: boolean
}) {
  const controls = includeAlerts
    ? trustedPermissionControls
    : trustedPermissionControls.filter(([key]) => key !== 'alerts_enabled')
  return (
    <div className="space-y-5">
      {controls.map(([key, label, help]) => (
        <div className="flex items-center gap-3" key={key}>
          <Switch
            id={`${id}-${key.replaceAll('_', '-')}`}
            checked={Boolean(value[key])}
            disabled={disabled}
            onCheckedChange={(checked) => onChange({ [key]: checked })}
          />
          <Label htmlFor={`${id}-${key.replaceAll('_', '-')}`} help={help}>
            {label}
          </Label>
        </div>
      ))}
    </div>
  )
}
