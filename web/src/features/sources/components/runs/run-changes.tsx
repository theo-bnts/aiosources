import { ArrowRightIcon } from '@phosphor-icons/react'
import { useState } from 'react'
import { ResultCount, ListEmpty, Pager } from '@/components/common'
import { chartColors } from '@/lib/charts'
import { useSourceNames } from '@/lib/source-names'
import type { RunChanges } from '@/features/activity/lib/history-types'
import { OccurrenceLink } from '@/app/navigation/occurrence-navigation'
import { exactField } from '@/features/sources/lib/lossless-json'
import { number, percentage, useDate } from '@/lib/format'
import { SegmentedBar, TooltipMetric } from '@/components/charts'
import { StatisticGroup, StatisticItem } from '@/components/statistic'
import { Button } from '@/components/ui/button'
import { InfoTip } from '@/components/ui/info-tip'
import { ChangeEntry } from '@/features/sources/components/torrents/torrent-changes'

export function RunPublicationCounts({ data }: { data: RunChanges }) {
  const date = useDate()
  const [activeKind, setActiveKind] = useState<string | null>(null)
  const total = data.counts.added + data.counts.updated + data.counts.deleted
  const meta = {
    added: { label: 'Added', color: chartColors.positive },
    updated: { label: 'Updated', color: chartColors.info },
    deleted: { label: 'Deleted', color: chartColors.danger },
  } as const
  const kinds = ['added', 'updated', 'deleted'] as const
  return (
    <section className="space-y-3" aria-labelledby="publication-counts-title">
      <h2 id="publication-counts-title" className="section-title">
        Published changes
      </h2>
      {!data.history_complete && (
        <div className="notice flex flex-wrap items-center gap-1.5">
          <p>Partial history{data.history_since ? ` since ${date(data.history_since)}` : ''}.</p>
          <InfoTip label="Partial history">
            This run predates complete history tracking
            {data.history_since ? ` (${date(data.history_since)})` : ''}. The values below show only
            recorded changes, not a reconstructed total for the run.
          </InfoTip>
        </div>
      )}
      <StatisticGroup
        title={data.history_complete ? 'Change breakdown' : 'Recorded changes'}
        columns={3}
        footer={
          total > 0 ? (
            <SegmentedBar
              tooltipSide="bottom"
              label="Published change breakdown"
              total={total}
              activeId={activeKind}
              onActiveChange={setActiveKind}
              segments={kinds.map((kind) => ({
                id: kind,
                label: meta[kind].label,
                value: data.counts[kind],
                color: meta[kind].color,
                detail: `of ${number(total)} ${data.history_complete ? 'changes' : 'recorded changes'}`,
              }))}
            />
          ) : undefined
        }
      >
        {kinds.map((kind) => {
          const count = data.counts[kind]
          const { label, color } = meta[kind]
          return (
            <StatisticItem
              key={kind}
              label={`${label}${!data.history_complete ? ' (recorded)' : ''}`}
              value={count}
              indicator={total > 0 ? color : undefined}
              dimmed={activeKind !== null && activeKind !== kind}
              onHighlight={count > 0 ? (active) => setActiveKind(active ? kind : null) : undefined}
              tooltip={
                total > 0 ? (
                  <TooltipMetric
                    color={color}
                    label={label}
                    value={number(count)}
                    share={percentage(count, total)}
                    detail={`of ${number(total)} ${data.history_complete ? 'changes' : 'recorded changes'}`}
                  />
                ) : undefined
              }
            />
          )
        })}
      </StatisticGroup>
    </section>
  )
}

export function RunChangesList({
  data,
  busy,
  onPage,
}: {
  data: RunChanges
  busy: boolean
  onPage: (offset: number) => void
}) {
  const sourceName = useSourceNames()
  return (
    <div className="space-y-4">
      <ResultCount total={data.total} label="changes" />
      {data.items?.length ? (
        data.items.map((change) => (
          <section className="space-y-3" key={change.id}>
            <div className="flex flex-wrap items-start justify-between gap-3">
              <div className="min-w-0 flex-1">
                <h3 className="break-words text-sm font-medium">
                  {(change.after ?? change.before)?.title == null
                    ? 'Untitled occurrence'
                    : exactField((change.after ?? change.before)?.title)}
                </h3>
                <p className="mono mt-1 break-all text-muted-foreground">
                  {sourceName(change.provider_id)} · {change.source_id}
                </p>
              </div>
              <Button variant="outline" size="sm" asChild>
                <OccurrenceLink occurrenceId={change.occurrence_id} tab="history">
                  Occurrence history
                  <ArrowRightIcon aria-hidden="true" />
                </OccurrenceLink>
              </Button>
            </div>
            <ChangeEntry change={change} />
          </section>
        ))
      ) : (
        <ListEmpty
          title={
            data.offset
              ? 'No changes on this page'
              : data.history_complete
                ? 'No published changes'
                : 'No tracked changes for this run'
          }
          description={
            data.history_complete
              ? 'This run has not committed any additions, field updates, or deletions. Processed records are shown separately.'
              : 'Earlier publications were not fully tracked. No change totals have been inferred from processed record counts.'
          }
          offset={data.offset}
          onFirstPage={() => onPage(0)}
        />
      )}
      <Pager
        total={data.total}
        limit={data.limit}
        offset={data.offset}
        busy={busy}
        onChange={onPage}
      />
    </div>
  )
}
