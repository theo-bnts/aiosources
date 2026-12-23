import { importSettings } from '../../../lib/contracts.generated.ts'

export const importNumberFields = {
  workers: {
    label: 'Simultaneous imports',
    defaultValue: importSettings.defaultWorkers,
    min: 1,
    max: importSettings.maxWorkers,
    help: 'Shared maximum across this database. Per-source request pacing is unchanged.',
  },
  max_quota_retries: {
    label: 'Automatic retries after HTTP 429',
    defaultValue: 3,
    min: 0,
    max: importSettings.maxQuotaRetries,
    help: '0 = no automatic retry. Server quota deadlines are always respected.',
  },
  max_quota_wait_seconds: {
    label: 'Maximum automatic quota wait (seconds)',
    defaultValue: 0,
    min: 0,
    max: importSettings.maxQuotaWaitSeconds,
    help: '0 = up to 24 hours. A longer server-requested wait pauses the run after saving its status and deadline, not its response body. Explicit Resume accepts that wait without shortening the server deadline.',
  },
  no_progress_requests: {
    label: 'Responses without new source IDs',
    defaultValue: 1000,
    min: 0,
    max: importSettings.maxNoProgressRequests,
    help: '0 = disabled. Counts successful data responses without a previously unseen native ID, not quota errors or auxiliary/control responses.',
  },
} as const
