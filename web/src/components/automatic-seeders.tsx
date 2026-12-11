import { saveBrowserPreferences, useBrowserPreferences } from '@/lib/browser-preferences'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'

export function AutomaticSeeders({ id }: { id: string }) {
  const preferences = useBrowserPreferences()
  return (
    <div className="switch-row sm:col-span-2">
      <Label
        htmlFor={id}
        help="Check trackers for seeder counts in title and torrent searches on this browser. When off, sorting by seeders asks for permission first."
      >
        Automatically check seeders
      </Label>
      <Switch
        id={id}
        checked={preferences.automaticSeeders}
        onCheckedChange={(automaticSeeders) =>
          saveBrowserPreferences({ ...preferences, automaticSeeders })
        }
      />
    </div>
  )
}
