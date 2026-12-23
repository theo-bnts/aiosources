import { Link } from 'react-router-dom'
import { ErrorNotice } from '@/components/common'
import type { Status } from '@/features/metadata/lib/types'
import { useDate } from '@/lib/format'
import { routes } from '@/app/navigation/routes'

const labels = {
  games: 'Game information',
  software: 'Software information',
  music: 'Music information',
  books: 'Book information',
  videos: 'Video information',
  metadata: 'Video, game, software, music and book information',
  mapping: 'Identifications',
  cache: 'Cache observations',
}

export function MaintenanceStatus({
  value,
  scope,
}: {
  value: Status['maintenance']
  scope: Exclude<NonNullable<Status['maintenance']>['scope'], ''>
}) {
  const date = useDate()
  if (!value?.scope || !value.status || (value.status !== 'running' && value.scope !== scope))
    return null
  const stopping = value.status === 'running' && value.phase === 'stopping'
  const finished = value.finished_at ? ` on ${date(value.finished_at)}` : ''
  const failed = value.status !== 'running' && value.status !== 'succeeded'
  return (
    <div className="space-y-2" aria-label="Maintenance status">
      <p role={failed ? 'alert' : 'status'} className={failed ? 'notice notice-error' : 'help'}>
        {stopping
          ? `Stopping information updates and identification before resetting ${labels[value.scope].toLowerCase()}. You can leave this page while the reset completes.`
          : `${labels[value.scope]} ${
              value.status === 'running'
                ? `${value.scope === 'mapping' || value.scope === 'cache' ? 'are' : 'is'} being reset. You can leave this page while the reset completes.`
                : value.status === 'succeeded'
                  ? `reset completed${finished}.`
                  : `reset did not complete${finished}.`
            }`}{' '}
        <Link to={routes.administration.logs} className="data-link">
          View logs
        </Link>
      </p>
      <ErrorNotice error={value.error} scope="action" />
    </div>
  )
}
