import { metadataSections } from '@/app/navigation/metadata-navigation'
import { ArrowClockwiseIcon, LinkIcon, MagnifyingGlassIcon, StopIcon } from '@phosphor-icons/react'
import { messageText, number as formatNumber } from '@/lib/format'
import { Link } from 'react-router-dom'
import { Button } from '@/components/ui/button'
import { Disclosure } from '@/components/ui/disclosure'
import {
  musicRecoveryMessage,
  softwareRecoveryMessage,
} from '@/features/metadata/lib/information-sync'
import type { MainScope, useSourceSettings } from '@/features/metadata/lib/use-source-settings'
import type { Controls } from '@/features/metadata/lib/types'

export function MetadataActions({
  section,
  settings,
  status,
}: {
  section: MainScope | 'stremio'
  settings: ReturnType<typeof useSourceSettings>
  status: Controls
}) {
  const { metadata, action, dirty } = settings
  if (!metadata) return null
  const catalogRecovery =
    section === 'music'
      ? musicRecoveryMessage(status.music)
      : section === 'software'
        ? softwareRecoveryMessage(status.software)
        : undefined
  const missing =
    section === 'videos' && !status.config.tmdb_secret
      ? 'Choose a TMDB read access token above to update film & series information.'
      : section === 'games' && !(status.config.igdb_client_id_secret && status.config.igdb_secret)
        ? 'Choose a Twitch client ID and client secret above to update game information.'
        : section === 'identification' && !status.status.has_information
          ? 'Import an information catalog before identifying torrents.'
          : undefined
  const resetting = status.maintenance?.status === 'running'
  return (
    <Disclosure
      title="Manual actions"
      help={
        <>
          <p>
            Run a task now without changing its automatic settings. Stopping the current task
            preserves committed progress; disable its automatic option to stop future runs.
          </p>
          {section === 'books' && (
            <p>Progress is saved automatically and continues after an interruption.</p>
          )}
          {(section === 'software' || section === 'music') && (
            <p>Existing entries remain searchable during import.</p>
          )}
        </>
      }
    >
      {section === 'videos' && status.recovery_required && (
        <p role="status" className="notice notice-warning">
          Video information needs recovery. Existing data, books and manual choices are retained.{' '}
          {status.config.auto_sync
            ? 'Automatic recovery continues.'
            : 'Enable automatic video updates or run Update film & series information.'}
        </p>
      )}
      {section === 'books' && Boolean(status.books?.skipped) && (
        <p role="status" className="notice notice-warning">
          {formatNumber(status.books!.skipped)} unreadable or oversized book records were skipped.{' '}
          <Link className="data-link" to={metadataSections.books.history}>
            View history
          </Link>
        </p>
      )}
      {section === 'books' && status.books?.needs_export && (
        <p role="status" className="notice notice-warning">
          A newer Open Library export is needed to recover a missing update period. Existing data is
          retained.{' '}
          {status.config.openlibrary_enabled
            ? 'Recent updates continue while recovery waits.'
            : 'Enable automatic book updates or run Update book information.'}
        </p>
      )}
      {catalogRecovery && (
        <p role="status" className="notice notice-warning">
          {catalogRecovery}
        </p>
      )}
      {section === 'music' && status.music?.schema_unsupported && (
        <div role="status" className="notice notice-warning flex flex-wrap items-center gap-1.5">
          <p>
            MusicBrainz published a newer database schema that this AIOSources version does not
            support yet. Existing music information is preserved until you upgrade AIOSources.
          </p>
        </div>
      )}
      {Boolean(
        section === 'videos'
          ? status.status.sync_error
          : section === 'games'
            ? status.games?.error
            : section === 'software'
              ? status.software?.error
              : section === 'books'
                ? status.books?.error
                : section === 'music'
                  ? status.music?.error
                  : status.matching_error,
      ) && (
        <p role="status" className="notice notice-warning">
          {messageText(
            section === 'videos'
              ? status.status.sync_error
              : section === 'games'
                ? status.games?.error || ''
                : section === 'software'
                  ? status.software?.error || ''
                  : section === 'books'
                    ? status.books?.error || ''
                    : section === 'music'
                      ? status.music?.error || ''
                      : status.matching_error || '',
          )}{' '}
          <Link className="data-link" to={metadata.history}>
            View history
          </Link>
        </p>
      )}
      {missing && (
        <p role="status" className="notice notice-warning">
          {missing}
        </p>
      )}
      {dirty && (
        <p role="status" className="notice notice-warning">
          Save your changes before starting a run.
        </p>
      )}
      <div className="flex flex-wrap gap-3">
        {section === 'videos' && (
          <>
            <Button
              disabled={Boolean(
                status.syncing || resetting || action.isPending || dirty || missing,
              )}
              loading={action.isPending && action.variables === 'sync'}
              onClick={() => action.mutate('sync')}
            >
              <ArrowClockwiseIcon aria-hidden="true" />
              Update film & series information
            </Button>
            {status.syncing && (
              <Button
                variant="warning"
                disabled={action.isPending}
                loading={action.isPending && action.variables === 'stop-sync'}
                onClick={() => action.mutate('stop-sync')}
              >
                <StopIcon aria-hidden="true" />
                Stop film & series information update
              </Button>
            )}
          </>
        )}
        {section === 'games' && (
          <>
            <Button
              disabled={Boolean(
                status.games?.running || resetting || action.isPending || dirty || missing,
              )}
              loading={action.isPending && action.variables === 'sync-games'}
              onClick={() => action.mutate('sync-games')}
            >
              <ArrowClockwiseIcon aria-hidden="true" />
              Update game information
            </Button>
            {status.games?.running && (
              <Button
                variant="warning"
                disabled={action.isPending}
                loading={action.isPending && action.variables === 'stop-games'}
                onClick={() => action.mutate('stop-games')}
              >
                <StopIcon aria-hidden="true" />
                Stop game information update
              </Button>
            )}
          </>
        )}
        {section === 'software' && (
          <>
            <Button
              disabled={Boolean(status.software?.running || resetting || action.isPending || dirty)}
              loading={action.isPending && action.variables === 'sync-software'}
              onClick={() => action.mutate('sync-software')}
            >
              <ArrowClockwiseIcon aria-hidden="true" />
              Update software information
            </Button>
            {status.software?.running && (
              <Button
                variant="warning"
                disabled={action.isPending}
                loading={action.isPending && action.variables === 'stop-software'}
                onClick={() => action.mutate('stop-software')}
              >
                <StopIcon aria-hidden="true" />
                Stop software information update
              </Button>
            )}
          </>
        )}
        {section === 'books' && (
          <>
            <Button
              disabled={Boolean(status.books?.running || resetting || action.isPending || dirty)}
              loading={action.isPending && action.variables === 'sync-books'}
              onClick={() => action.mutate('sync-books')}
            >
              <ArrowClockwiseIcon aria-hidden="true" />
              Update book information
            </Button>
            {status.books?.running && (
              <Button
                variant="warning"
                disabled={action.isPending}
                loading={action.isPending && action.variables === 'stop-books'}
                onClick={() => action.mutate('stop-books')}
              >
                <StopIcon aria-hidden="true" />
                Stop book information update
              </Button>
            )}
          </>
        )}
        {section === 'music' && (
          <>
            <Button
              disabled={Boolean(status.music?.running || resetting || action.isPending || dirty)}
              loading={action.isPending && action.variables === 'sync-music'}
              onClick={() => action.mutate('sync-music')}
            >
              <ArrowClockwiseIcon aria-hidden="true" />
              Update music information
            </Button>
            {status.music?.running && (
              <Button
                variant="warning"
                disabled={action.isPending}
                loading={action.isPending && action.variables === 'stop-music'}
                onClick={() => action.mutate('stop-music')}
              >
                <StopIcon aria-hidden="true" />
                Stop music information update
              </Button>
            )}
          </>
        )}
        {section === 'identification' && (
          <>
            <Button
              disabled={Boolean(
                status.matching || resetting || action.isPending || dirty || missing,
              )}
              loading={action.isPending && action.variables === 'match'}
              onClick={() => action.mutate('match')}
            >
              <MagnifyingGlassIcon aria-hidden="true" />
              Identify torrents
            </Button>
            <Button
              variant="outline"
              disabled={Boolean(status.matching || resetting || action.isPending || dirty)}
              loading={action.isPending && action.variables === 'recompute-correspondences'}
              onClick={() => action.mutate('recompute-correspondences')}
            >
              <LinkIcon aria-hidden="true" />
              Recompute correspondences
            </Button>
            {status.matching && (
              <Button
                variant="warning"
                disabled={action.isPending}
                loading={action.isPending && action.variables === 'stop-matching'}
                onClick={() => action.mutate('stop-matching')}
              >
                <StopIcon aria-hidden="true" />
                Stop identification
              </Button>
            )}
          </>
        )}
      </div>
    </Disclosure>
  )
}
