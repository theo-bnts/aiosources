import type { ReactNode } from 'react'
import { CopyButton } from '@/components/copy-button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { parseHttpEndpoint } from '@/features/connections/lib/connection-options'

// Prowlarr and similar clients ask for the address and the path separately.
export function TorznabAddressFields({
  id,
  url,
  help,
  placeholder,
}: {
  id: string
  url?: string
  help?: ReactNode
  placeholder?: string
}) {
  const endpoint = parseHttpEndpoint(url ?? '')
  return (
    <div className="form-grid">
      {[
        { key: 'url', label: 'URL', value: endpoint?.origin, help },
        { key: 'path', label: 'API path', value: endpoint?.pathname },
      ].map((field) => (
        <div className="field" key={field.key}>
          <Label htmlFor={`${id}-${field.key}`} help={field.help}>
            {field.label}
          </Label>
          <Input
            id={`${id}-${field.key}`}
            readOnly
            value={field.value ?? ''}
            placeholder={placeholder}
            className="font-mono text-xs"
          />
          <CopyButton value={field.value ?? ''} label={`Copy ${field.label}`} />
        </div>
      ))}
    </div>
  )
}
