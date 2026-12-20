import { Switch } from '@/components/ui/switch'
import { Label } from '@/components/ui/label'

export type CredentialPolicy = { use_instance_debrid: boolean; use_instance_announces: boolean }
export function CredentialPolicyControls({
  value,
  onChange,
  disabled = false,
  id,
}: {
  value: CredentialPolicy
  onChange: (value: Partial<CredentialPolicy>) => void
  disabled?: boolean
  id: string
}) {
  return (
    <div className="space-y-2">
      <div className="switch-row">
        <Label
          htmlFor={`${id}-debrid`}
          help="When enabled, playback and availability checks use the instance’s debrid accounts. API keys remain on the server. When disabled, users provide their own keys, remembered only in their encrypted browser configuration. Provider account and connection restrictions still apply."
        >
          Use instance debrid accounts
        </Label>
        <Switch
          id={`${id}-debrid`}
          checked={value.use_instance_debrid}
          disabled={disabled}
          onCheckedChange={(use_instance_debrid) => onChange({ use_instance_debrid })}
        />
      </div>
      <div className="switch-row">
        <Label
          htmlFor={`${id}-announces`}
          help="When enabled, uncached private-source downloads can use the instance’s announce URLs. Torznab clients receive the full URL in magnets, including any passkey. When disabled, users need personal announce URLs for uncached private sources. Cached-only results omit announce URLs."
        >
          Use instance announce URLs
        </Label>
        <Switch
          id={`${id}-announces`}
          checked={value.use_instance_announces}
          disabled={disabled}
          onCheckedChange={(use_instance_announces) => onChange({ use_instance_announces })}
        />
      </div>
    </div>
  )
}
