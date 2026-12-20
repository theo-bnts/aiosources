import { TrashIcon } from '@phosphor-icons/react'
import { MaintenanceStatus } from '@/features/metadata/components/maintenance-status'
import { ConfirmAction } from '@/components/common'
import { Button } from '@/components/ui/button'
import { Disclosure } from '@/components/ui/disclosure'
import type { MainScope, useSourceSettings } from '@/features/metadata/lib/use-source-settings'
import type { Controls } from '@/features/metadata/lib/types'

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
          {section === 'videos' && (
            <ConfirmAction
              title="Reset video information?"
              description="Information updates and identification will be stopped first. Film and series information, related automatic and manual identifications, availability observations and video operation history will be removed. Torrent records, book information, settings and files in your debrid accounts are retained. Automatic video updates can import the catalog again."
              label="Reset video information"
              variant="destructive"
              action={() => action.mutateAsync('reset-videos')}
              trigger={
                <Button variant="destructive" disabled={maintenanceBusy}>
                  <TrashIcon aria-hidden="true" />
                  Reset video information
                </Button>
              }
            />
          )}
          {section === 'games' && (
            <ConfirmAction
              title="Reset game information?"
              description="Information updates and identification will be stopped first. IGDB information, related automatic and manual identifications, availability observations and game operation history will be removed. Source files, video, software, music and book information, settings and files in your debrid accounts are retained. Automatic game updates can import the catalog again."
              label="Reset game information"
              variant="destructive"
              action={() => action.mutateAsync('reset-games')}
              trigger={
                <Button variant="destructive" disabled={maintenanceBusy}>
                  <TrashIcon aria-hidden="true" />
                  Reset game information
                </Button>
              }
            />
          )}
          {section === 'software' && (
            <ConfirmAction
              title="Reset software information?"
              description="Information updates and identification will be stopped first. NVD CPE, WinGet, Homebrew Cask, and WinGet and CaskFlow icon metadata, related automatic and manual identifications, availability observations and software operation history will be removed. Source records, video, game, music and book information, settings and files in your debrid accounts are retained. Automatic software updates can import the catalog again."
              label="Reset software information"
              variant="destructive"
              action={() => action.mutateAsync('reset-software')}
              trigger={
                <Button variant="destructive" disabled={maintenanceBusy}>
                  <TrashIcon aria-hidden="true" />
                  Reset software information
                </Button>
              }
            />
          )}
          {section === 'books' && (
            <ConfirmAction
              title="Reset book information?"
              description="Information updates and identification will be stopped first. Open Library information, related automatic and manual identifications, availability observations and book operation history will be removed. Torrent records, film & series information, settings and files in your debrid accounts are retained. Automatic book updates can import the catalog again."
              label="Reset book information"
              variant="destructive"
              action={() => action.mutateAsync('reset-books')}
              trigger={
                <Button variant="destructive" disabled={maintenanceBusy}>
                  <TrashIcon aria-hidden="true" />
                  Reset book information
                </Button>
              }
            />
          )}
          {section === 'music' && (
            <ConfirmAction
              title="Reset music information?"
              description="Information updates and identification will be stopped first. MusicBrainz and Cover Art Archive metadata, related automatic and manual identifications, availability observations and music operation history will be removed. Source records, video, game and book information, settings and files in your debrid accounts are retained. Automatic music updates can import the catalog again."
              label="Reset music information"
              variant="destructive"
              action={() => action.mutateAsync('reset-music')}
              trigger={
                <Button variant="destructive" disabled={maintenanceBusy}>
                  <TrashIcon aria-hidden="true" />
                  Reset music information
                </Button>
              }
            />
          )}
          {section === 'identification' && (
            <ConfirmAction
              title="Reset title matches?"
              description="Information updates and identification will be stopped first. Automatic correspondences will be recomputed from the local information catalog. Manual choices are retained. No metadata download is needed."
              label="Reset matches"
              variant="destructive"
              action={() => action.mutateAsync('reset-mapping')}
              trigger={
                <Button variant="destructive" disabled={maintenanceBusy}>
                  <TrashIcon aria-hidden="true" />
                  Reset matches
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
