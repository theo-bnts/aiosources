import { TrashIcon } from '@phosphor-icons/react'
import { MaintenanceStatus } from '@/features/metadata/components/maintenance-status'
import { ConfirmAction } from '@/components/common'
import { Button } from '@/components/ui/button'
import { Disclosure } from '@/components/ui/disclosure'
import type { MainScope, useSourceSettings } from '@/features/metadata/lib/use-source-settings'
import { activeAlerts } from '@/lib/format'
import type { Controls } from '@/features/metadata/lib/types'

const informationResets: Partial<
  Record<MainScope | 'stremio', { name: string; removed: string; history: string; media: string[] }>
> = {
  videos: {
    name: 'video',
    removed: 'Film and series information',
    history: 'video operation and Stremio request history',
    media: ['movie', 'tv'],
  },
  games: {
    name: 'game',
    removed: 'IGDB information',
    history: 'game operation history',
    media: ['game'],
  },
  software: {
    name: 'software',
    removed: 'NVD CPE, WinGet, Homebrew Cask and icon information',
    history: 'software operation history',
    media: ['software'],
  },
  music: {
    name: 'music',
    removed: 'MusicBrainz and Cover Art Archive information',
    history: 'music operation history',
    media: ['music'],
  },
  books: {
    name: 'book',
    removed: 'Open Library information',
    history: 'book operation history',
    media: ['book'],
  },
}

export function SourceMaintenance({
  section,
  settings,
  status,
}: {
  section: Exclude<MainScope, 'search'> | 'stremio'
  settings: ReturnType<typeof useSourceSettings>
  status: Controls
}) {
  const { maintenanceOpen, setMaintenanceOpen, metadata, action } = settings
  const resetting = status.maintenance?.status === 'running'
  const maintenanceBusy = resetting || action.isPending
  const reset = informationResets[section]
  const alerts = (reset?.media ?? []).reduce(
    (total, type) => total + (status.status.release_alerts[type] ?? 0),
    0,
  )
  return (
    <Disclosure
      id="maintenance"
      title="Maintenance"
      open={maintenanceOpen}
      onOpenChange={setMaintenanceOpen}
      help={
        metadata
          ? undefined
          : 'Available, absent and unknown results stay distinct. Cache observations and retries survive restart and are isolated by provider account.'
      }
    >
      <MaintenanceStatus
        value={status.maintenance}
        scope={
          section === 'identification'
            ? 'mapping'
            : section === 'debrid' || section === 'stremio'
              ? 'cache'
              : section
        }
      />
      {metadata && (
        <div className="flex flex-wrap gap-3">
          {reset && (
            <ConfirmAction
              title={`Reset ${reset.name} information?`}
              description={`Information updates and identification will be stopped first. ${reset.removed}, related automatic and manual identifications, torrents excluded from correspondences, availability observations and ${reset.history} will be removed${alerts ? `, along with ${activeAlerts(alerts)}` : ''}. Other information catalogs, sources, settings and files in your debrid accounts are retained. Automatic ${reset.name} updates can import the catalog again.`}
              label={`Reset ${reset.name} information`}
              variant="destructive"
              action={() => action.mutateAsync(`reset-${section}`)}
              trigger={
                <Button variant="destructive" disabled={maintenanceBusy}>
                  <TrashIcon aria-hidden="true" />
                  Reset {reset.name} information
                </Button>
              }
            />
          )}
          {section === 'identification' && (
            <ConfirmAction
              title="Reset identifications?"
              description={`Information updates and identification will be stopped first. Every torrent, including those you identified by hand, leaves search and your apps until it is identified again from the local information catalogs, without any download. Manual choices are retained and applied again.${status.config.auto_match ? '' : ' Automatic identification is off: run Identify torrents afterwards.'}`}
              label="Reset identifications"
              variant="destructive"
              action={() => action.mutateAsync('reset-mapping')}
              trigger={
                <Button variant="destructive" disabled={maintenanceBusy}>
                  <TrashIcon aria-hidden="true" />
                  Reset identifications
                </Button>
              }
            />
          )}
        </div>
      )}
      {section === 'debrid' && (
        <div className="flex flex-wrap items-center gap-4">
          <ConfirmAction
            title="Reset cache observations?"
            description="Availability will be checked again on the next search. Temporary magnet ownership records are preserved."
            label="Reset cache"
            variant="destructive"
            action={() => action.mutateAsync('reset-cache')}
            trigger={
              <Button variant="destructive" disabled={action.isPending || resetting}>
                <TrashIcon aria-hidden="true" />
                Reset cache
              </Button>
            }
          />
        </div>
      )}
    </Disclosure>
  )
}
