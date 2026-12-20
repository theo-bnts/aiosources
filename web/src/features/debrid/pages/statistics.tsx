import { QUERY_KEYS } from '@/lib/query-keys'
import { useQuery } from '@tanstack/react-query'
import { api, AUTO_REFRESH_INTERVAL, LIVE_REFRESH_INTERVAL } from '@/lib/api'
import type { DebridControls } from '@/features/metadata/lib/types'
import { ErrorNotice } from '@/components/common'
import { DebridStatistics } from '@/features/debrid/components/debrid-statistics'

export function DebridStatisticsPage() {
  const query = useQuery({
    queryKey: QUERY_KEYS.debridControls,
    gcTime: 0,
    queryFn: ({ signal }) => api<DebridControls>('/debrid/controls', { signal }),
    refetchInterval: (current) =>
      current.state.data?.syncing ||
      current.state.data?.matching ||
      current.state.data?.maintenance?.status === 'running'
        ? LIVE_REFRESH_INTERVAL()
        : AUTO_REFRESH_INTERVAL(),
  })
  const status = query.data
  return (
    <div className="page">
      <ErrorNotice error={query.error} retry={() => void query.refetch()} />
      <DebridStatistics
        config={status?.config}
        controlsPending={query.isPending}
        allDebridCleanup={status?.cleanup}
      />
    </div>
  )
}
