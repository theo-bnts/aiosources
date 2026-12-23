import { QUERY_KEYS } from '@/lib/query-keys'
import { useNotification } from '@/lib/notifications'
import { useQuery } from '@tanstack/react-query'
import { SignOutIcon } from '@phosphor-icons/react'
import { api, queryClient, expireSession, AUTO_REFRESH_INTERVAL } from '@/lib/api'
import { useDate } from '@/lib/format'
import type { Items } from '@/lib/types'
import type { AdminSession } from '@/features/administration/lib/security-types'
import { PublicRequestLimitsPanel } from '@/features/administration/components/public-request-limits'
import { SecretsManager } from '@/features/administration/components/secrets/secrets-manager'
import {
  VirusTotalSettingsPanel,
  VirusTotalStatisticsPanel,
} from '@/features/administration/components/virustotal-settings'
import { Button } from '@/components/ui/button'
import { Badge } from '@/components/ui/badge'
import { RuntimeSettingsPanel } from '@/features/settings/components/runtime-settings'
import { SettingsSections } from '@/features/settings/components/settings-sections'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import {
  ConfirmAction,
  Empty,
  ErrorNotice,
  Loading,
  PageHeaderVisibility,
  ResultCount,
} from '@/components/common'

export function SecuritySecretsPage() {
  return (
    <div className="page">
      <PageHeaderVisibility.Provider value={{ title: false, description: false }}>
        <section id="secrets" aria-label="Secrets" className="min-w-0 scroll-mt-20">
          <SecretsManager embedded />
        </section>
      </PageHeaderVisibility.Provider>
    </div>
  )
}

export function SecurityAntivirusStatisticsPage() {
  return (
    <div className="page">
      <VirusTotalStatisticsPanel />
    </div>
  )
}

export function SecurityAntivirusSettingsPage() {
  return (
    <div className="page">
      <VirusTotalSettingsPanel />
    </div>
  )
}

export function SecurityLimitsPage() {
  return (
    <div className="page">
      <SettingsSections>
        <RuntimeSettingsPanel section="security" />
        <RuntimeSettingsPanel section="trusted_security" />
        <PublicRequestLimitsPanel />
        <RuntimeSettingsPanel section="payloads" />
      </SettingsSections>
    </div>
  )
}
export function SecuritySessionsPage() {
  const date = useDate()
  const notify = useNotification()
  const sessions = useQuery({
    queryKey: [...QUERY_KEYS.security, 'sessions'],
    queryFn: ({ signal }) => api<Items<AdminSession>>('/security/sessions', { signal }),
    refetchInterval: AUTO_REFRESH_INTERVAL,
  })
  const sessionItems = sessions.data?.items ?? []
  const refresh = () => queryClient.invalidateQueries({ queryKey: QUERY_KEYS.security })
  const signedOut = expireSession
  return (
    <div className="page" id="sessions">
      <section className="space-y-4" aria-label="Active sessions">
        <ErrorNotice error={sessions.error} retry={() => void sessions.refetch()} />
        {sessions.data && <ResultCount total={sessionItems.length} label="sessions" />}
        {sessions.isPending ? (
          <Loading label="Loading sessions" />
        ) : (
          sessions.data &&
          (sessionItems.length ? (
            <div className="table-frame">
              <Table stacked>
                <TableHeader>
                  <TableRow>
                    <TableHead>Device</TableHead>
                    <TableHead>Created</TableHead>
                    <TableHead>Last seen</TableHead>
                    <TableHead>Expires</TableHead>
                    <TableHead>Access</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {sessionItems.map((item) => (
                    <TableRow key={item.id}>
                      <TableCell>
                        <div className="flex flex-wrap items-center gap-2">
                          <span>{item.user_agent}</span>
                          {item.current && <Badge variant="info">This session</Badge>}
                        </div>
                        <p className="mt-1 font-mono text-xs text-muted-foreground">
                          {item.id.slice(0, 12)}
                        </p>
                      </TableCell>
                      <TableCell label="Created" className="text-xs text-muted-foreground">
                        {date(item.created_at)}
                      </TableCell>
                      <TableCell label="Last seen" className="text-xs text-muted-foreground">
                        {date(item.last_seen_at)}
                      </TableCell>
                      <TableCell label="Expires" className="text-xs text-muted-foreground">
                        {date(item.expires_at)}
                      </TableCell>
                      <TableCell>
                        <ConfirmAction
                          title={item.current ? 'Sign out this session?' : 'Revoke this session?'}
                          description={
                            item.current
                              ? 'You will be returned to sign-in immediately.'
                              : `The ${item.user_agent} session created ${date(item.created_at)} will lose access.`
                          }
                          label={item.current ? 'Sign out' : 'Revoke session'}
                          variant="warning"
                          trigger={
                            <Button variant="warning" size="sm">
                              <SignOutIcon aria-hidden="true" />
                              {item.current ? 'Sign out' : 'Revoke'}
                            </Button>
                          }
                          action={async () => {
                            await api<void>(`/security/sessions/${item.id}`, { method: 'DELETE' })
                            if (item.current) signedOut()
                            else {
                              notify({ message: 'Session revoked.' })
                              await refresh()
                            }
                          }}
                        />
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          ) : (
            <Empty title="No active sessions" />
          ))
        )}
      </section>
    </div>
  )
}
