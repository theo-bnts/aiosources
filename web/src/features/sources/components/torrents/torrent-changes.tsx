import { ArrowRightIcon } from '@phosphor-icons/react'
import { Link, useLocation } from 'react-router-dom'
import type { CatalogOrigin } from '@/lib/types'
import type { TorrentChange } from '@/features/activity/lib/history-types'
import { exactJSON, fieldChanges } from '@/features/sources/lib/lossless-json'
import { useDate } from '@/lib/format'
import { useListViewState } from '@/app/navigation/detail-navigation'
import { routes, runDetailPath } from '@/app/navigation/routes'
import { Badge } from '@/components/ui/badge'
import { Disclosure } from '@/components/ui/disclosure'
import { InfoTip } from '@/components/ui/info-tip'

export function Provenance({
  origin,
  title = 'Original provenance',
}: {
  origin?: CatalogOrigin
  title?: string
}) {
  if (!origin) return null
  return (
    <section className="notice space-y-3">
      <div className="flex min-w-0 items-center gap-1.5">
        <h3 className="font-medium">{title}</h3>
        <InfoTip label={title}>
          Read-only imported values. The original identity is preserved independently of every other
          source occurrence.
        </InfoTip>
      </div>

      <dl className="grid gap-3 text-xs sm:grid-cols-3">
        {(
          [
            ['Origin instance', origin.instance_id],
            ['Origin provider', origin.provider_id],
            ['Origin record', origin.source_id],
          ] as const
        ).map(([label, value]) => (
          <div className="min-w-0" key={label}>
            <dt className="text-muted-foreground">{label}</dt>
            <dd className="mono mt-1 break-all">{value}</dd>
          </div>
        ))}
      </dl>
    </section>
  )
}

function ChangeFieldDiff({ change }: { change: TorrentChange }) {
  const differences = fieldChanges(change.before, change.after)
  const provenanceChanged =
    change.before_origin?.instance_id !== change.origin?.instance_id ||
    change.before_origin?.provider_id !== change.origin?.provider_id ||
    change.before_origin?.source_id !== change.origin?.source_id
  return (
    <div className="space-y-4">
      {differences.length ? (
        <div className="glass-surface divide-y divide-white/[0.05] rounded-2xl">
          {differences.map((difference) => (
            <div className="space-y-3 p-3" key={difference.key}>
              <div className="flex flex-wrap items-center gap-2">
                <code className="break-all text-xs">{difference.key}</code>
                <Badge variant="outline">{difference.kind}</Badge>
              </div>
              <div className="grid gap-3 md:grid-cols-2">
                <div className="min-w-0">
                  <p className="mb-1 text-xs text-muted-foreground">Before</p>
                  {difference.had ? (
                    <pre className="max-h-64 overflow-auto whitespace-pre-wrap break-all rounded bg-muted/40 p-3 font-mono text-xs">
                      {exactJSON(difference.before)}
                    </pre>
                  ) : (
                    <p className="rounded-2xl bg-black/25 p-3 text-xs text-muted-foreground">
                      Field absent
                    </p>
                  )}
                </div>
                <div className="min-w-0">
                  <p className="mb-1 text-xs text-muted-foreground">After</p>
                  {difference.has ? (
                    <pre className="max-h-64 overflow-auto whitespace-pre-wrap break-all rounded bg-muted/40 p-3 font-mono text-xs">
                      {exactJSON(difference.after)}
                    </pre>
                  ) : (
                    <p className="rounded-2xl bg-black/25 p-3 text-xs text-muted-foreground">
                      Field absent
                    </p>
                  )}
                </div>
              </div>
            </div>
          ))}
        </div>
      ) : (
        <p className="help">
          No mapped field differences. This transition may change the occurrence’s publication state
          or provenance.
        </p>
      )}
      <Disclosure title="Complete before / after snapshots" variant="inline" lazy>
        <div className="grid gap-3 md:grid-cols-2">
          {(['before', 'after'] as const).map((key) => (
            <div className="min-w-0" key={key}>
              <p className="mb-1 text-xs text-muted-foreground">
                {key === 'before' ? 'Before' : 'After'}
              </p>
              {change[key] === null ? (
                <p className="help">Occurrence not published in this state.</p>
              ) : (
                <pre className="max-h-96 overflow-auto whitespace-pre-wrap break-all rounded bg-muted/40 p-3 font-mono text-xs">
                  {exactJSON(change[key])}
                </pre>
              )}
            </div>
          ))}
        </div>
      </Disclosure>
      {provenanceChanged ? (
        <div className="space-y-3">
          {change.before_origin ? (
            <Provenance origin={change.before_origin} title="Provenance before publication" />
          ) : (
            <p className="notice">
              {change.before === null
                ? 'Before: no published occurrence.'
                : 'Before: local source provenance.'}
            </p>
          )}
          {change.origin ? (
            <Provenance origin={change.origin} title="Provenance after publication" />
          ) : (
            <p className="notice">
              {change.after === null
                ? 'After: no published occurrence.'
                : 'After: local source provenance.'}
            </p>
          )}
        </div>
      ) : (
        <Provenance origin={change.origin} />
      )}
    </div>
  )
}

export function ChangeEntry({ change }: { change: TorrentChange }) {
  const date = useDate()
  const location = useLocation()
  const listState = useListViewState()
  const isRemote = location.pathname.startsWith(routes.sources.remoteCatalogs.history)
  return (
    <Disclosure
      title={
        <>
          <span className="flex flex-wrap items-center gap-x-3 gap-y-2">
            <Badge
              variant="outline"
              className={change.kind === 'deleted' ? 'border-destructive/30 text-destructive' : ''}
            >
              {change.kind === 'added'
                ? 'Added'
                : change.kind === 'deleted'
                  ? 'Deleted'
                  : 'Updated'}
            </Badge>
            <span>{date(change.occurred_at)}</span>
            <span className="text-xs text-muted-foreground">View field differences</span>
          </span>
        </>
      }
    >
      {change.run_id ? (
        <Link
          className="data-link inline-flex items-center gap-2 break-all text-xs"
          to={`${runDetailPath(change.run_id, isRemote)}?tab=changes`}
          state={listState}
        >
          Run {change.run_id}
          <ArrowRightIcon aria-hidden="true" className="shrink-0" />
        </Link>
      ) : (
        <p className="help">No run attribution recorded for this publication.</p>
      )}
      <ChangeFieldDiff change={change} />
    </Disclosure>
  )
}
