import { useState, type ReactNode } from 'react'
import { Switch } from '@/components/ui/switch'
import { MultiSelect } from '@/components/ui/multi-select'
import { Label } from '@/components/ui/label'
import { Disclosure } from '@/components/ui/disclosure'
import type { Config } from '@/features/metadata/lib/types'

type Selection = Pick<
  Config,
  | 'software_include_nvd'
  | 'software_exclude_plugins'
  | 'software_include_os'
  | 'software_include_icons'
  | 'software_platforms'
>

const defaultSoftwarePlatforms = ['windows', 'macos', 'linux', 'android', 'ios']

const softwarePlatformOptions = [
  { value: 'windows', label: 'Windows' },
  { value: 'macos', label: 'macOS' },
  { value: 'linux', label: 'Linux' },
  { value: 'android', label: 'Android' },
  { value: 'ios', label: 'iOS' },
]

export function SoftwareImportFilters({
  value,
  onChange,
  busy,
  footer,
}: {
  value: Selection
  onChange: (patch: Partial<Selection>) => void
  busy: boolean
  footer?: ReactNode
}) {
  const [open, setOpen] = useState(false)
  const platforms = value.software_platforms.length
    ? value.software_platforms
    : defaultSoftwarePlatforms
  return (
    <Disclosure
      title="Catalog filters"
      open={open}
      onOpenChange={setOpen}
      help="Only selected software sources, categories and operating systems are projected into the local catalog. Changing filters triggers an automatic re-projection or refresh; entries outside the selection are removed only after the new catalog finishes building. Source records and other metadata catalogs are retained."
    >
      <div className="min-w-0 space-y-4">
        <div className="switch-row">
          <Label
            htmlFor="software_include_nvd"
            help="Include NIST NVD Official CPE Dictionary 2.0 entries (US Gov Public Domain) alongside Microsoft WinGet and Homebrew Cask for broad commercial and cross-platform software coverage."
          >
            Include commercial &amp; vendor catalog (NVD CPE)
          </Label>
          <Switch
            id="software_include_nvd"
            checked={value.software_include_nvd}
            disabled={busy}
            onCheckedChange={(checked) => onChange({ software_include_nvd: checked })}
          />
        </div>
        <div className="switch-row">
          <Label
            htmlFor="software_exclude_plugins"
            help="Filter out WordPress, Drupal, Joomla and Jenkins plugins, npm/PyPI/RubyGems/Maven libraries, browser add-ons and hardware firmwares from NVD CPE so the catalog stays focused on real software applications."
          >
            Exclude web plugins, CMS extensions and developer libraries
          </Label>
          <Switch
            id="software_exclude_plugins"
            checked={value.software_exclude_plugins}
            disabled={busy}
            onCheckedChange={(checked) => onChange({ software_exclude_plugins: checked })}
          />
        </div>
        <div className="switch-row">
          <Label
            htmlFor="software_include_os"
            help="Include NVD CPE operating system entries (cpe:2.3:o:) to identify Windows, Linux and macOS installation ISOs."
          >
            Include operating systems
          </Label>
          <Switch
            id="software_include_os"
            checked={value.software_include_os}
            disabled={busy}
            onCheckedChange={(checked) => onChange({ software_include_os: checked })}
          />
        </div>
        <div className="switch-row">
          <Label
            htmlFor="software_include_icons"
            help="Imports lightweight icon metadata from Microsoft WinGet (MIT) and CaskFlow (MIT). Remote icons stay external and are never downloaded or stored on disk."
          >
            Include software icons index
          </Label>
          <Switch
            id="software_include_icons"
            checked={value.software_include_icons}
            disabled={busy}
            onCheckedChange={(checked) => onChange({ software_include_icons: checked })}
          />
        </div>
        <div className="field">
          <Label htmlFor="software_platforms">Platforms</Label>
          <MultiSelect
            id="software_platforms"
            label="Platforms"
            allLabel="All platforms"
            value={platforms}
            disabled={busy}
            options={softwarePlatformOptions}
            onChange={(selected) =>
              onChange({
                software_platforms: selected.length ? selected : defaultSoftwarePlatforms,
              })
            }
          />
        </div>
      </div>
      {busy && (
        <p role="status" className="notice notice-warning">
          Wait for the current update or reset to finish before changing catalog filters.
        </p>
      )}
      {footer}
    </Disclosure>
  )
}
