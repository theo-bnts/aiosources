import { importSettings } from '@/lib/contracts.generated'
import { ImportFilters, type ImportFilterProps } from './import-filters'
import { Switch } from '@/components/ui/switch'
import { MultiSelect } from '@/components/ui/multi-select'
import { Label } from '@/components/ui/label'
import type { Config } from '@/features/metadata/lib/types'

type Selection = Pick<
  Config,
  | 'software_include_nvd'
  | 'software_exclude_plugins'
  | 'software_include_os'
  | 'software_include_icons'
  | 'software_platforms'
>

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
  saving,
  footer,
}: ImportFilterProps<Selection>) {
  const platforms = value.software_platforms.length
    ? value.software_platforms
    : [...importSettings.softwarePlatforms]
  return (
    <ImportFilters
      busy={busy}
      saving={saving}
      footer={footer}
      help="Only selected software sources, categories and operating systems are kept in the local catalog."
    >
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
          disabled={busy || !value.software_include_nvd}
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
          disabled={busy || !value.software_include_nvd}
          onCheckedChange={(checked) => onChange({ software_include_os: checked })}
        />
      </div>
      <div className="switch-row">
        <Label
          htmlFor="software_include_icons"
          help="Imports lightweight icon metadata from CaskFlow (MIT), Microsoft WinGet (MIT) and Wikidata (CC0). Remote icons stay external and are never downloaded or stored on disk."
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
        <Label
          htmlFor="software_platforms"
          help="When a platform is left out, software without platform information is excluded too. Many NVD entries do not state one."
        >
          Platforms
        </Label>
        <MultiSelect
          id="software_platforms"
          label="Platforms"
          allLabel="All platforms"
          value={platforms}
          disabled={busy}
          options={softwarePlatformOptions}
          onChange={(selected) =>
            onChange({
              software_platforms: selected.length
                ? selected
                : [...importSettings.softwarePlatforms],
            })
          }
        />
      </div>
    </ImportFilters>
  )
}
