import type { ReactNode } from 'react'
import { InfoTip } from '@/components/ui/info-tip'
import { Badge } from '@/components/ui/badge'
import { Label } from '@/components/ui/label'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { cn } from '@/lib/utils'
import { useMediaQuery } from '@/lib/use-media-query'
import { debridProviders } from '@/lib/debrid-providers'
import type { TrustedUser } from '@/lib/types'
import {
  inheritedCellFallback,
  routeLabel,
  type MatrixCellScope,
} from '@/features/administration/lib/network-routing'
import type { NetworkSettings } from '@/features/administration/lib/network-types'
import { matrixPrefixes, type MatrixKind } from '@/features/administration/lib/routing-draft'
import type { useRoutingDrafts } from '@/features/administration/lib/use-routing-drafts'
import { RouteSelectOptions } from './route-options'

type Props = {
  kind: MatrixKind
  title: string
  help: string
  counts: { total: number; customUsers: number }
  settings: NetworkSettings
  routing: ReturnType<typeof useRoutingDrafts>
  trusted?: TrustedUser
  selector: ReactNode
}

export function DebridRoutingMatrix({
  kind,
  title,
  help,
  counts,
  settings,
  routing,
  trusted,
  selector,
}: Props) {
  const divider = kind !== 'api'
  const clientDirect = kind === 'stremio' ? 'player' : kind === 'downloads' ? 'browser' : undefined
  const trustedScope: MatrixCellScope = trusted
    ? { kind: 'trusted-user', userID: trusted.id }
    : { kind: 'trusted-default' }
  const rows = debridProviders.map(({ id, name }) => {
    const target = matrixPrefixes[kind] + id
    // Both layouts edit the same three routes and preview the same inheritance.
    const cells = [
      {
        label: 'Admin',
        scope: { kind: 'admin' },
        value: routing.adminValue(target),
        change: (value: string) => routing.setAdminMatrixRoute(target, value),
      },
      {
        label: 'Trusted',
        scope: trustedScope,
        value: trusted
          ? routing.userValue(trusted.id, target)
          : routing.roleValue('trusted', target),
        change: (value: string) =>
          trusted
            ? routing.setUserMatrixRoute(trusted.id, target, value)
            : routing.setRoleMatrixRoute('trusted', target, value),
      },
      {
        label: 'Public',
        scope: { kind: 'public' },
        value: routing.roleValue('public', target),
        change: (value: string) => routing.setRoleMatrixRoute('public', target, value),
      },
    ] as const
    return { name, target, cells }
  })

  const isDesktop = useMediaQuery('(min-width: 768px)')

  function inheritLabel(scope: MatrixCellScope, target: string) {
    const fallback = inheritedCellFallback(settings, scope, target)
    const label = routeLabel(fallback.route, settings.proxies, {
      compact: true,
      playback: kind === 'stremio',
    })
    return fallback.isDefault ? `Default (${label})` : `Inherit (${label})`
  }

  type Row = (typeof rows)[number]
  const controlID = (row: Row, cell: Row['cells'][number]) =>
    `network-${row.target}${cell.label === 'Admin' ? '' : `-${cell.label.toLowerCase()}`}`
  function select(row: Row, cell: Row['cells'][number]) {
    const audience = cell.label === 'Trusted' ? (trusted?.email ?? 'Trusted default') : cell.label
    return (
      <select
        id={controlID(row, cell)}
        aria-label={`${row.name} ${title} for ${audience}`}
        className={cn('native-select w-full', cell.value && 'font-medium ring-1 ring-primary/50')}
        value={cell.value}
        disabled={routing.saving}
        onChange={(event) => cell.change(event.target.value)}
      >
        <RouteSelectOptions
          proxies={settings.proxies}
          inheritLabel={inheritLabel(cell.scope, row.target)}
          debridAPI={kind === 'api'}
          clientDirect={clientDirect}
          compact
        />
      </select>
    )
  }

  return (
    <div className={cn('space-y-3', divider && 'border-t border-white/[0.06] pt-5')}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-1.5">
          <h3 className="text-xs font-medium text-muted-foreground">{title}</h3>
          <InfoTip label={title} size="sm">
            {help}
          </InfoTip>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {counts.customUsers > 0 && (
            <Badge variant="secondary">
              {counts.customUsers} custom user{counts.customUsers === 1 ? '' : 's'}
            </Badge>
          )}
          {counts.total > 0 && (
            <Badge variant="outline">
              {counts.total} override{counts.total === 1 ? '' : 's'}
            </Badge>
          )}
        </div>
      </div>

      {isDesktop ? (
        <div className="table-frame">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="w-36">Service</TableHead>
                <TableHead>Admin</TableHead>
                <TableHead className="w-[34%] py-2">{selector}</TableHead>
                <TableHead>Public</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((row) => (
                <TableRow key={row.target}>
                  <TableCell className="font-medium text-foreground">{row.name}</TableCell>
                  {row.cells.map((cell) => (
                    <TableCell key={cell.label}>{select(row, cell)}</TableCell>
                  ))}
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      ) : (
        <div className="space-y-3">
          {rows.map((row) => (
            <div
              key={row.target}
              className="space-y-2.5 rounded-xl bg-white/[0.03] p-3.5 ring-1 ring-inset ring-white/[0.08]"
            >
              <div className="text-sm font-medium text-foreground">{row.name}</div>
              <div className="grid gap-2.5 sm:grid-cols-3">
                {row.cells.map((cell) => (
                  <div className="field" key={cell.label}>
                    <Label htmlFor={controlID(row, cell)} className="truncate">
                      {cell.label === 'Trusted'
                        ? (trusted?.email ?? 'Trusted (default)')
                        : cell.label}
                    </Label>
                    {select(row, cell)}
                  </div>
                ))}
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  )
}
